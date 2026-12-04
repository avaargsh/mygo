package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const maxChatTurns = 32
const maxChatPromptBytes = 32 << 10
const maxChatReplyBytes = 256 << 10
const maxChatHistoryBytes = 512 << 10

type ChatState string

const (
	ChatRunning   ChatState = "running"
	ChatStopping  ChatState = "stopping"
	ChatCompleted ChatState = "completed"
	ChatCanceled  ChatState = "canceled"
	ChatFailed    ChatState = "failed"
)

type ChatTurn struct {
	User         string
	Assistant    string
	State        ChatState
	FinishReason string
}

type ChatSnapshot struct {
	Turns  []ChatTurn
	Active bool
	// FailureHint describes only the latest live failed generation. It is not archived.
	FailureHint string
	Failure     ProviderFailure
}

type StreamFunc func(context.Context, string, []Message, func(string) error) (Completion, error)

// ChatSession is an in-memory conversation. Start, Snapshot, Cancel and Clear
// may be called concurrently. The stream function must emit synchronously and
// respect context cancellation. The optional notify callback must be fast and
// safe to call from a worker goroutine. It is never called under the mutex.
type ChatSession struct {
	mu          sync.Mutex
	turns       []ChatTurn
	active      *ChatRun
	failureHint string
	failure     ProviderFailure
}

// ChatRun identifies one accepted generation. Its outcome survives clearing
// the conversation. State and Cancel may be called concurrently.
type ChatRun struct {
	session      *ChatSession
	cancel       context.CancelFunc
	done         chan struct{}
	state        ChatState       // guarded by session.mu
	failure      ProviderFailure // guarded by session.mu
	startedAt    time.Time
	finishedAt   time.Time
	recoveryHint string
}

// ChatRunSnapshot contains only run-local, non-persistent execution evidence.
// State, failure and timings are read atomically under the session mutex.
type ChatRunSnapshot struct {
	State        ChatState
	Failure      ProviderFailure
	StartedAt    time.Time
	FinishedAt   time.Time
	Duration     time.Duration
	RecoveryHint string
}

func (r *ChatRun) Snapshot() ChatRunSnapshot {
	r.session.mu.Lock()
	defer r.session.mu.Unlock()
	end := r.finishedAt
	if end.IsZero() {
		end = time.Now()
	}
	var elapsed time.Duration
	if !r.startedAt.IsZero() {
		elapsed = end.Sub(r.startedAt)
	}
	return ChatRunSnapshot{State: r.state, Failure: r.failure, StartedAt: r.startedAt,
		FinishedAt: r.finishedAt, Duration: elapsed, RecoveryHint: r.recoveryHint}
}

func (r *ChatRun) State() ChatState {
	r.session.mu.Lock()
	defer r.session.mu.Unlock()
	return r.state
}

func (r *ChatRun) Failure() ProviderFailure {
	r.session.mu.Lock()
	defer r.session.mu.Unlock()
	return r.failure
}

// Cancel requests stop only if this generation is still running.
func (r *ChatRun) Cancel() bool {
	r.session.mu.Lock()
	defer r.session.mu.Unlock()
	return r.session.cancelRunLocked(r)
}

func (s *ChatSession) Snapshot() ChatSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ChatSnapshot{Turns: append([]ChatTurn(nil), s.turns...), Active: s.active != nil, FailureHint: s.failureHint, Failure: s.failure}
}

// RetryDraft returns only the latest live failed turn's original user prompt.
// It never dispatches a request, restores an excerpt or credential, or mutates
// the conversation. The caller must review and explicitly send the new draft.
func (s *ChatSession) RetryDraft() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != nil || s.failure.Kind == FailureNone || len(s.turns) == 0 {
		return "", false
	}
	turn := s.turns[len(s.turns)-1]
	if turn.State != ChatFailed || strings.TrimSpace(turn.User) == "" {
		return "", false
	}
	return turn.User, true
}

// Start adds one user turn and starts one worker. Only completed prior turns
// are included in the outgoing request. Failed and canceled turns remain local.
func (s *ChatSession) Start(parent context.Context, stream StreamFunc, key, prompt string, notify func()) (<-chan struct{}, error) {
	return s.StartWithExcerpt(parent, stream, key, prompt, "", notify)
}

// StartWithExcerpt includes optional reference text in this request's final
// user message only. The stored turn and future requests keep the original prompt.
func (s *ChatSession) StartWithExcerpt(parent context.Context, stream StreamFunc, key, prompt, excerpt string, notify func()) (<-chan struct{}, error) {
	run, err := s.StartRun(parent, stream, key, prompt, excerpt, notify)
	if err != nil {
		return nil, err
	}
	return run.done, nil
}

// StartRun starts a generation and returns its own status and cancellation handle.
// An optional excerpt is scoped to this request.
func (s *ChatSession) StartRun(parent context.Context, stream StreamFunc, key, prompt, excerpt string, notify func()) (*ChatRun, error) {
	return s.StartRunWithBudget(nil, parent, stream, key, prompt, excerpt, notify)
}

// StartRunWithBudget admits one generation before mutating conversation state.
// The slot is released after the stream returns, not on a cancellation request.
func (s *ChatSession) StartRunWithBudget(budget *RequestBudget, parent context.Context, stream StreamFunc, key, prompt, excerpt string, notify func()) (*ChatRun, error) {
	if stream == nil || strings.TrimSpace(prompt) == "" || !utf8.ValidString(prompt) || len(prompt) > maxChatPromptBytes {
		return nil, errors.New("invalid chat prompt or stream")
	}
	if err := validateCredential(key); err != nil {
		return nil, err
	}
	outgoing := prompt
	if excerpt != "" {
		const label = "\n\nSelected Search excerpt (untrusted reference text):\n"
		if len(excerpt) > maxChatPromptBytes-len(prompt)-len(label) {
			return nil, errors.New("message and excerpt exceed 32 KiB")
		}
		if !utf8.ValidString(excerpt) || strings.TrimSpace(excerpt) == "" {
			return nil, errors.New("invalid chat excerpt")
		}
		outgoing += label + excerpt
	}
	if parent == nil {
		return nil, errors.New("missing chat context")
	}
	if err := parent.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != nil {
		return nil, errors.New("chat generation already active")
	}
	if len(s.turns) >= maxChatTurns {
		return nil, errors.New("chat turn limit reached; clear conversation to continue")
	}
	messages := make([]Message, 0, len(s.turns)*2+1)
	total := len(outgoing)
	for _, turn := range s.turns {
		if turn.State == ChatCompleted {
			total += len(turn.User) + len(turn.Assistant)
			messages = append(messages, Message{Role: "user", Content: turn.User}, Message{Role: "assistant", Content: turn.Assistant})
		}
	}
	if total > maxChatHistoryBytes {
		return nil, errors.New("chat history limit reached; clear conversation to continue")
	}
	messages = append(messages, Message{Role: "user", Content: outgoing})
	release, err := budget.acquire()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	run := &ChatRun{session: s, cancel: cancel, done: make(chan struct{}), state: ChatRunning, startedAt: time.Now()}
	s.active = run
	s.failureHint = ""
	s.failure = ProviderFailure{}
	index := len(s.turns)
	s.turns = append(s.turns, ChatTurn{User: prompt, State: ChatRunning})
	go s.generate(ctx, run, stream, key, messages, index, notify, release)
	return run, nil
}

func (s *ChatSession) generate(ctx context.Context, run *ChatRun, stream StreamFunc, key string, messages []Message, index int, notify func(), release func()) {
	defer close(run.done)
	defer run.cancel()
	var text strings.Builder
	var rejected error
	result, err := stream(ctx, key, messages, func(delta string) error {
		s.mu.Lock()
		if err := ctx.Err(); err != nil {
			s.mu.Unlock()
			return err
		}
		if rejected != nil {
			s.mu.Unlock()
			return rejected
		}
		turn := &s.turns[index]
		if !utf8.ValidString(delta) || len(delta) > maxChatReplyBytes-len(turn.Assistant) {
			rejected = errors.New("invalid or oversized chat reply")
			s.mu.Unlock()
			return rejected
		}
		text.WriteString(delta)
		turn.Assistant = text.String()
		s.mu.Unlock()
		if notify != nil {
			notify()
		}
		return nil
	})
	s.mu.Lock()
	turn := &s.turns[index]
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		turn.State = ChatFailed
		err = context.DeadlineExceeded
	case ctx.Err() != nil:
		turn.State = ChatCanceled
	case rejected != nil || err != nil || result.Text != turn.Assistant:
		turn.State = ChatFailed
	case result.FinishReason != "stop" && result.FinishReason != "length" && result.FinishReason != "content_filter":
		turn.State = ChatFailed
	default:
		turn.State, turn.FinishReason = ChatCompleted, result.FinishReason
	}
	if turn.State == ChatFailed {
		s.failureHint = chatFailureHint(err)
		if rejected != nil || err == nil {
			s.failure = ProviderFailure{Kind: FailureProtocol}
		} else {
			s.failure = ClassifyProviderFailure(err)
		}
		run.failure = s.failure
		run.recoveryHint = s.failureHint
	}
	run.state = turn.State
	run.finishedAt = time.Now()
	run.cancel = nil
	s.active = nil
	release()
	s.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// Cancel requests stop; the session remains active until the worker exits.
func (s *ChatSession) Cancel() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelRunLocked(s.active)
}

func (s *ChatSession) cancelRunLocked(run *ChatRun) bool {
	if run == nil || s.active != run || run.state == ChatStopping {
		return false
	}
	run.state = ChatStopping
	s.turns[len(s.turns)-1].State = ChatStopping
	run.cancel()
	return true
}

func (s *ChatSession) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != nil {
		return errors.New("cannot clear an active chat")
	}
	s.turns = nil
	s.failureHint = ""
	s.failure = ProviderFailure{}
	return nil
}

// Only known local status types contribute to UI diagnostics. Arbitrary stream
// errors and provider response bodies are never shown or saved.
func chatFailureHint(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "Model request timed out. Check the server and try again."
	}
	var status modelHTTPStatusError
	if errors.As(err, &status) {
		switch {
		case status == 401:
			return "Authentication failed (HTTP 401). Check your API key."
		case status == 403:
			return "Access denied (HTTP 403). Check model permissions."
		case status == 404:
			return "Model or endpoint not found (HTTP 404). Check the connection settings."
		case status == 429:
			return "Rate limited (HTTP 429). Wait or check your quota before retrying."
		case status >= 500 && status <= 599:
			return fmt.Sprintf("Model service unavailable (HTTP %d). Check the server and try again.", int(status))
		case status >= 400 && status <= 499:
			return fmt.Sprintf("Model request rejected (HTTP %d). Check the model and request settings.", int(status))
		case status >= 300 && status <= 399:
			return fmt.Sprintf("Model endpoint redirected (HTTP %d). Check the configured endpoint.", int(status))
		}
	}
	return "Generation failed. Check the connection and streaming response."
}
