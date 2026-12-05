package model

import (
	"context"
	"errors"
	"strings"
	"time"
)

// A connection test is an explicit, isolated inference request. It is not a
// catalog ping: it sends this fixed non-sensitive prompt to the selected model.
const connectionTestPrompt = "Reply with exactly OK."
const connectionTestMaxTokens = 8

// ConnectionTestFreshness limits how long a successful probe is shown as recent.
// It does not authorize requests or assert that the server is still available.
const ConnectionTestFreshness = 5 * time.Minute

type ConnectionTestState string

const (
	ConnectionTestIdle      ConnectionTestState = "idle"
	ConnectionTestRunning   ConnectionTestState = "running"
	ConnectionTestSucceeded ConnectionTestState = "succeeded"
	ConnectionTestStale     ConnectionTestState = "stale"
	ConnectionTestCanceled  ConnectionTestState = "canceled"
	ConnectionTestFailed    ConnectionTestState = "failed"
)

type ConnectionTestSnapshot struct {
	State     ConnectionTestState
	Endpoint  string
	Model     string
	Message   string
	CheckedAt time.Time
	Duration  time.Duration
	Failure   ProviderFailure
}

// ConnectionTestSession is owned by one UI thread. Poll never blocks. A
// canceled or superseded worker remains pending until its result is drained,
// preventing overlapping probes and stale results from replacing a newer
// binding. Credentials are captured only by the in-flight request goroutine.
type ConnectionTestSession struct {
	pending   *connectionTestJob
	chatRun   *ChatRun
	endpoint  string
	model     string
	state     ConnectionTestState
	message   string
	checkedAt time.Time
	duration  time.Duration
	failure   ProviderFailure
}

type connectionTestJob struct {
	cancel    context.CancelFunc
	done      chan connectionTestOutcome
	discarded bool
}

type connectionTestOutcome struct {
	err       error
	checkedAt time.Time
	duration  time.Duration
}

func (s *ConnectionTestSession) Active() bool { return s.pending != nil }

func (s *ConnectionTestSession) Snapshot() ConnectionTestSnapshot {
	return s.snapshotAt(time.Now())
}

func (s *ConnectionTestSession) snapshotAt(now time.Time) ConnectionTestSnapshot {
	state, message := s.state, s.message
	if state == "" {
		state = ConnectionTestIdle
	}
	if state == ConnectionTestSucceeded && !s.checkedAt.IsZero() && !now.Before(s.checkedAt.Add(ConnectionTestFreshness)) {
		state, message = ConnectionTestStale, "Last model inference test expired; test again if needed."
	}
	return ConnectionTestSnapshot{
		State: state, Endpoint: s.endpoint, Model: s.model, Message: message,
		CheckedAt: s.checkedAt, Duration: s.duration, Failure: s.failure,
	}
}

// Start performs exactly one bounded streaming inference request using the same transport as Chat. It does not
// modify chat history, persist the credential, retry, or follow redirects.
func (s *ConnectionTestSession) Start(parent context.Context, endpoint, modelName, apiKey string) error {
	return s.StartWithBudget(nil, parent, endpoint, modelName, apiKey)
}

// StartWithBudget shares workspace admission with chat generations. Rejection
// leaves the previous probe evidence unchanged and dispatches no request.
func (s *ConnectionTestSession) StartWithBudget(budget *RequestBudget, parent context.Context, endpoint, modelName, apiKey string) error {
	if s.Active() {
		return errors.New("model inference test is still active")
	}
	if parent == nil {
		return errors.New("missing model inference test context")
	}
	if err := parent.Err(); err != nil {
		return err
	}
	if err := validateCredential(apiKey); err != nil {
		return err
	}
	client, err := NewClient(endpoint, modelName)
	if err != nil {
		return err
	}
	release, err := budget.acquire()
	if err != nil {
		client.Close()
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	job := &connectionTestJob{cancel: cancel, done: make(chan connectionTestOutcome, 1)}
	s.pending = job
	s.chatRun = nil // A new explicit probe supersedes previous chat observations.
	s.endpoint, s.model = endpoint, modelName
	s.state, s.message = ConnectionTestRunning, "Testing model inference..."
	s.checkedAt, s.duration = time.Time{}, 0
	s.failure = ProviderFailure{}
	startedAt := time.Now()
	go func() {
		defer client.Close()
		completion, requestErr := client.StreamWithMaxTokens(ctx, apiKey, []Message{{Role: "user", Content: connectionTestPrompt}}, connectionTestMaxTokens, func(string) error { return nil })
		client.Close()
		cancel()
		if requestErr == nil && !connectionTestHasUsableReply(completion.Text) {
			requestErr = providerFailureError{FailureProtocol, "model returned an empty inference response"}
		}
		// Only the error outcome is retained. Generated text is not displayed,
		// archived, or added to the user's conversation.
		checkedAt := time.Now()
		release()
		job.done <- connectionTestOutcome{err: requestErr, checkedAt: checkedAt, duration: checkedAt.Sub(startedAt)}
	}()
	return nil
}

// Poll invalidates a result as soon as the editable endpoint/model binding
// changes, then drains a completed worker without blocking the UI.
func (s *ConnectionTestSession) Poll(endpoint, modelName string) {
	if s.endpoint != "" && (endpoint != s.endpoint || modelName != s.model) {
		s.Invalidate()
	}
	s.pollChatRun()
	if s.pending == nil {
		return
	}
	select {
	case result := <-s.pending.done:
		if !s.pending.discarded {
			switch {
			case errors.Is(result.err, context.Canceled):
				s.state, s.message = ConnectionTestCanceled, "Connection test canceled."
			case result.err != nil:
				s.checkedAt, s.duration = result.checkedAt, result.duration
				s.failure = ClassifyProviderFailure(result.err)
				s.state, s.message = ConnectionTestFailed, connectionTestFailureMessage(result.err)
			default:
				s.checkedAt, s.duration = result.checkedAt, result.duration
				s.state, s.message = ConnectionTestSucceeded, "Last model inference succeeded."
			}
		}
		s.pending.cancel()
		s.pending = nil
	default:
	}
}

// TrackChatRun attaches an accepted chat generation to existing successful
// probe evidence for the exact binding. The UI calls this after StartRun;
// Poll consumes the outcome on the UI thread, including in hidden chats.
// A normal completion or cancellation is not new probe evidence.
func (s *ConnectionTestSession) TrackChatRun(run *ChatRun, endpoint, modelName string) {
	s.pollChatRun()
	if run != nil && s.state == ConnectionTestSucceeded && s.pending == nil &&
		s.endpoint == endpoint && s.model == modelName {
		s.chatRun = run
		s.pollChatRun()
	}
}

func (s *ConnectionTestSession) pollChatRun() {
	if s.chatRun == nil {
		return
	}
	switch s.chatRun.State() {
	case ChatRunning, ChatStopping:
		return
	case ChatFailed:
		if s.state == ConnectionTestSucceeded {
			s.state, s.message = ConnectionTestStale, "Chat failed after the last successful model test; test again if needed."
		}
	}
	s.chatRun = nil
}

// Invalidate forgets the last readiness result even when a new profile uses
// the same endpoint and model. An in-flight worker must still be drained.
func (s *ConnectionTestSession) Invalidate() {
	s.chatRun = nil
	s.endpoint, s.model = "", ""
	s.state, s.message = ConnectionTestIdle, ""
	s.checkedAt, s.duration = time.Time{}, 0
	s.failure = ProviderFailure{}
	if s.pending != nil {
		s.pending.discarded = true
		s.pending.cancel()
	}
}

func (s *ConnectionTestSession) Cancel() {
	if s.pending == nil {
		return
	}
	s.pending.discarded = true
	s.pending.cancel()
	s.state, s.message = ConnectionTestCanceled, "Connection test canceled."
}

func connectionTestFailureMessage(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "Model inference test timed out. Check the server and try again."
	}
	return chatFailureHint(err)
}

// connectionTestHasUsableReply is kept separate from transport parsing so
// callers can test readiness without retaining or exposing generated text.
func connectionTestHasUsableReply(text string) bool {
	return strings.TrimSpace(text) != ""
}
