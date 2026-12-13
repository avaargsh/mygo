package model

import (
	"context"
	"errors"
)

// DiscoverySession is owned by one UI thread. Its zero value is idle. The
// worker communicates only through a buffered result channel. Cancel discards
// results immediately but retains the pending worker until Poll drains it.
// A catalog is bound to the exact requested endpoint, never to a credential.
type DiscoverySession struct {
	pending  *discoveryJob
	endpoint string
	ids      []string
	err      error
}

type discoveryJob struct {
	cancel    context.CancelFunc
	done      chan discoveryOutcome
	discarded bool
}

type discoveryOutcome struct {
	ids []string
	err error
}

func (s *DiscoverySession) Active() bool { return s.pending != nil }
func (s *DiscoverySession) Err() error   { return s.err }

// Models returns a detached catalog only for its original endpoint. A nil
// result means no catalog; an empty non-nil result is a successful empty list.
func (s *DiscoverySession) Models(endpoint string) []string {
	if s.ids == nil || endpoint != s.endpoint {
		return nil
	}
	return append([]string{}, s.ids...)
}

// Start explicitly requests a catalog without requiring a selected model.
// The placeholder model is never sent to the GET endpoint. Credentials are
// used only by this request and are not retained in the session state.
// Local validation failures do not replace a previously discovered catalog.
func (s *DiscoverySession) Start(ctx context.Context, endpoint, apiKey string) error {
	if s.Active() {
		return errors.New("model discovery is still active")
	}
	if ctx == nil {
		return errors.New("missing model discovery context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateCredential(apiKey); err != nil {
		return err
	}
	client, err := NewClient(endpoint, "catalog-discovery")
	if err != nil {
		return err
	}
	s.Cancel()
	ctx, cancel := context.WithCancel(ctx)
	job := &discoveryJob{cancel: cancel, done: make(chan discoveryOutcome, 1)}
	s.pending, s.endpoint = job, endpoint
	go func() {
		result, err := client.DiscoverModels(ctx, apiKey)
		client.Close()
		cancel()
		job.done <- discoveryOutcome{ids: result.IDs, err: err}
	}()
	return nil
}

// Poll never blocks the UI. Completion is published only after the client has
// closed idle connections, and canceled outcomes are discarded.
func (s *DiscoverySession) Poll() {
	if s.pending == nil {
		return
	}
	select {
	case result := <-s.pending.done:
		if !s.pending.discarded {
			s.ids, s.err = result.ids, result.err
		}
		s.pending = nil
	default:
	}
}

func (s *DiscoverySession) Cancel() {
	s.endpoint, s.ids, s.err = "", nil, nil
	if s.pending != nil {
		s.pending.discarded = true
		s.pending.cancel()
	}
}
