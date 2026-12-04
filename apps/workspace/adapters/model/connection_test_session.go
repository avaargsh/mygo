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
}

// ConnectionTestSession is owned by one UI thread. Poll never blocks. A
// canceled or superseded worker remains pending until its result is drained,
// preventing overlapping probes and stale results from replacing a newer
// binding. Credentials are captured only by the in-flight request goroutine.
type ConnectionTestSession struct {
	pending   *connectionTestJob
	endpoint  string
	model     string
	state     ConnectionTestState
	message   string
	checkedAt time.Time
	duration  time.Duration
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
		CheckedAt: s.checkedAt, Duration: s.duration,
	}
}

// Start performs exactly one bounded streaming inference request using the same transport as Chat. It does not
// modify chat history, persist the credential, retry, or follow redirects.
func (s *ConnectionTestSession) Start(parent context.Context, endpoint, modelName, apiKey string) error {
	if s.Active() {
		return errors.New("model inference test is still active")
	}
	if parent == nil {
		return errors.New("missing model inference test context")
	}
	if err := parent.Err(); err != nil {
		return err
	}
	client, err := NewClient(endpoint, modelName)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	job := &connectionTestJob{cancel: cancel, done: make(chan connectionTestOutcome, 1)}
	s.pending = job
	s.endpoint, s.model = endpoint, modelName
	s.state, s.message = ConnectionTestRunning, "Testing model inference..."
	s.checkedAt, s.duration = time.Time{}, 0
	startedAt := time.Now()
	go func() {
		defer client.Close()
		completion, requestErr := client.StreamWithMaxTokens(ctx, apiKey, []Message{{Role: "user", Content: connectionTestPrompt}}, connectionTestMaxTokens, func(string) error { return nil })
		client.Close()
		cancel()
		if requestErr == nil && !connectionTestHasUsableReply(completion.Text) {
			requestErr = errors.New("model returned an empty inference response")
		}
		// Only the error outcome is retained. Generated text is not displayed,
		// archived, or added to the user's conversation.
		checkedAt := time.Now()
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

// Invalidate forgets the last readiness result even when a new profile uses
// the same endpoint and model. An in-flight worker must still be drained.
func (s *ConnectionTestSession) Invalidate() {
	s.endpoint, s.model = "", ""
	s.state, s.message = ConnectionTestIdle, ""
	s.checkedAt, s.duration = time.Time{}, 0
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
