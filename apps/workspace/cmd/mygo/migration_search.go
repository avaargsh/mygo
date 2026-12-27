package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/egoist/mygo/plugins/xerj"
	"github.com/egoist/mygo/ui"
)

type managedSearchPhase string

const (
	managedAvailable managedSearchPhase = "Awaiting explicit start"
	managedStarting  managedSearchPhase = "Starting"
	managedReady     managedSearchPhase = "Ready"
	managedStopping  managedSearchPhase = "Stopping"
	managedStopped   managedSearchPhase = "Stopped"
	managedFailed    managedSearchPhase = "Unavailable"
)

// Only immutable functions/channels cross the UI/worker boundary.
// Close must reap the owned process and not depend on the UI event loop.
type managedSearchRun struct {
	search func(context.Context, string, int) xerj.WorkspaceSearchResult
	done   <-chan struct{}
	close  func() error
}

type managedSearch struct {
	choice  xerj.MigrationRuntimeChoice
	version string
	root    string
	phase   managedSearchPhase
	launch  func(context.Context) (managedSearchRun, error)

	cancel   context.CancelFunc
	started  <-chan managedSearchRun
	finished <-chan error
	run      managedSearchRun
	err      error
}

func (f *searchSession) startManaged(wake func()) {
	f.collect()
	m := f.managed
	if m == nil || m.phase != managedAvailable || f.pending != nil || f.draining != nil {
		return
	}
	f.stop()
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan managedSearchRun, 1)
	finished := make(chan error, 1)
	launch := m.launch
	m.phase, m.cancel, m.started, m.finished = managedStarting, cancel, started, finished
	m.launch = nil // one explicit attempt, never replay/restart in this process
	go func() {
		defer close(finished)
		notify := func() {
			if wake != nil {
				wake()
			}
		}
		run, err := launch(ctx)
		if err == nil {
			started <- run
			notify()
			select {
			case <-ctx.Done():
			case <-run.done:
			}
			err = run.close()
		}
		if err != nil {
			log.Print("managed migration runtime: ", err)
		}
		finished <- err
		notify()
	}()
}

func (f *searchSession) collectManaged() {
	m := f.managed
	if m == nil {
		return
	}
	// A completion always wins over a late startup notification.
	select {
	case err := <-m.finished:
		if m.cancel != nil {
			m.cancel()
		}
		m.cancel, m.started, m.finished = nil, nil, nil
		m.run = managedSearchRun{}
		m.err = err
		if err != nil {
			m.phase = managedFailed
		} else {
			m.phase = managedStopped
		}
		f.stop()
		return
	default:
	}
	select {
	case run := <-m.started:
		m.started = nil
		if m.phase == managedStarting {
			m.run = run
			m.phase = managedReady
		}
	default:
	}
	if m.phase == managedReady {
		select {
		case <-m.run.done:
			f.stopManaged()
		default:
		}
	}
}

// stopManaged revokes admission and visible results immediately, without
// blocking the app thread. A start racing with revocation cannot publish.
func (f *searchSession) stopManaged() {
	m := f.managed
	if m == nil {
		return
	}
	f.stop()
	switch m.phase {
	case managedAvailable:
		m.launch = nil
		m.phase = managedStopped
	case managedStarting, managedReady:
		m.phase = managedStopping
		m.cancel()
		m.run = managedSearchRun{}
	}
}

// Only use at final application quit, when no worker can need UI callbacks.
// A buffered completion is sent after cleanup, not merely after cancellation.
func (f *searchSession) drainManaged() error {
	if f.managed == nil {
		return nil
	}
	f.stopManaged()
	m := f.managed
	if m.finished != nil {
		if err := <-m.finished; err != nil {
			m.err = err
			m.phase = managedFailed
		} else {
			m.phase = managedStopped
		}
		m.finished, m.started, m.cancel = nil, nil, nil
	}
	// Drain any canceled read as well. No native work is awaited.
	if f.draining != nil {
		<-f.draining
		f.draining = nil
	}
	return m.err
}

func (s *shell) migrationSearchWake() func() {
	if s.window != nil {
		return s.window.Invalidate
	}
	return nil
}

func (s *shell) renderManagedSearch(c *ui.Context, f *searchSession) {
	m := f.managed
	ui.Text(c, "Managed migration search").Bold()
	ui.Text(c, fmt.Sprintf("Target: %s · %s", m.choice, m.version))
	ui.Text(c, "Data root: "+m.root).FontSize(fontSmall)
	ui.Text(c, "Runtime: "+string(m.phase))
	switch m.phase {
	case managedAvailable:
		ui.Text(c, "Start only if you independently approved this exact target, stopped previous engines, and exclusively control the local data roots and node. The historical receipt is not authorization.")
		ui.PrimaryButton(c, "Start selected migration runtime").OnClick(func() { f.startManaged(s.migrationSearchWake()) })
	case managedStarting, managedReady:
		ui.Button(c, "Stop migration runtime").OnClick(f.stopManaged)
	case managedFailed:
		// Keep details in local logs; do not expose raw process or journal errors
		// in the UI, which may be shared with other views.
		if errors.Is(m.err, xerj.ErrMigrationRuntimeRecoveryRequired) {
			ui.Text(c, "Runtime recovery required or another owner is active. Stop all former engines, verify cold data, and use explicit offline recovery. Nothing will restart automatically.")
		} else {
			ui.Text(c, "Runtime start or cleanup failed. See local application logs.")
		}
	case managedStopped:
		ui.Text(c, "Runtime stopped. A new explicitly authorized launch is required; no automatic fallback.")
	}
}

func managedSearchResult(r xerj.WorkspaceSearchResult) ([]xerj.Hit, error) {
	switch r.State {
	case xerj.SearchMatches, xerj.SearchEmpty:
		return r.Hits, nil
	default:
		return nil, errors.New("managed search: " + string(r.State))
	}
}
