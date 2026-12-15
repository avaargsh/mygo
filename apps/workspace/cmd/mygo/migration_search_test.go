package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/plugins/xerj"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceManagedMigrationUI(t *testing.T) {
	h, err := newWorkspaceHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := h.current
	if _, err := s.content.Open("search"); err != nil {
		t.Fatal(err)
	}
	f := s.searchSession()
	launched, release, dead, closed := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	f.managed = &managedSearch{phase: managedAvailable, choice: xerj.MigrationRuntimeCandidate, version: "v1.0.0-rc.105", root: "/fixture/data", launch: func(ctx context.Context) (managedSearchRun, error) {
		calls.Add(1)
		close(launched)
		<-release
		return managedSearchRun{
			done: dead, close: func() error { close(closed); return nil },
			search: func(ctx context.Context, q string, n int) xerj.WorkspaceSearchResult {
				if q != "needle" || n != 10 {
					t.Errorf("unexpected guarded request: %q %d", q, n)
				}
				return xerj.WorkspaceSearchResult{State: xerj.SearchMatches, Hits: []xerj.Hit{{Index: "approved-docs", Path: "approved.md", Text: "Managed exact passage"}}}
			},
		}, nil
	}}
	defer f.drainManaged()
	tt := ui.NewTester(h.view, 1000, 680)
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v (%v)", label, err, tt.Texts())
		}
	}
	click("Search")
	if !tt.HasText("Runtime: Awaiting explicit start") || tt.HasText("Local XERJ endpoint") || tt.HasText("Exact index name") || calls.Load() != 0 {
		t.Fatal("managed route was not opt-in or exposed manual controls")
	}
	f.query = "needle"
	f.start(nil)
	if f.pending != nil {
		t.Fatal("unstarted managed search admitted")
	}
	click("Start selected migration runtime")
	wait.For(t, "managed launch starts", launched)
	tt.Frame()
	if !tt.HasText("Runtime: Starting") {
		t.Fatal("startup blocked UI or state missing")
	}
	close(release)
	wait.Until(t, "ready view", func() bool { tt.Frame(); return tt.HasText("Runtime: Ready") })
	f.endpoint = "http://example.invalid:9200"
	f.index = "wrong"
	click("Find passages")
	wait.Until(t, "managed result", func() bool { tt.Frame(); return tt.HasText("Managed exact passage") })
	if f.result == nil || f.result.err != nil || len(f.result.hits) != 1 || f.result.hits[0].Index != "approved-docs" {
		t.Fatalf("wrong route: %+v", f.result)
	}
	click("Close Search")
	click("Sessions")
	click("Stop hidden migration runtime")
	wait.For(t, "owned cleanup", closed)
	wait.Until(t, "stopped", func() bool { f.collect(); return f.managed.phase == managedStopped })
	if f.result != nil || f.pending != nil {
		t.Fatal("revocation retained results")
	}
	f.startManaged(nil)
	f.start(nil)
	if calls.Load() != 1 || f.pending != nil {
		t.Fatal("unsafe replay/fallback")
	}
	click("Explorer")
	click("Search")
	if tt.HasText("Managed exact passage") || tt.HasText("Local XERJ endpoint") || !tt.HasText("Runtime: Stopped") {
		t.Fatal("stopped route fell back")
	}
}

func TestWorkspaceManagedMigrationSwitchDuringStart(t *testing.T) {
	h, err := newWorkspaceHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := h.current
	old.content.Open("search")
	f := old.searchSession()
	entered, canceled, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	f.managed = &managedSearch{phase: managedAvailable, launch: func(ctx context.Context) (managedSearchRun, error) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		// Deliberately return a late successful launch after cancellation.
		return managedSearchRun{done: make(chan struct{}), close: func() error { close(closed); return nil }, search: func(context.Context, string, int) xerj.WorkspaceSearchResult {
			t.Error("late run queried")
			return xerj.WorkspaceSearchResult{}
		}}, nil
	}}
	f.startManaged(nil)
	wait.For(t, "start", entered)
	profile, err := h.catalog.Create("Other")
	if err != nil {
		t.Fatal(err)
	}
	if err = h.useWorkspace(profile); err != nil {
		t.Fatal(err)
	}
	wait.For(t, "switch revokes starting runtime", canceled)
	h.current.content.Open("search")
	if h.current.searchSession().managed != nil {
		t.Fatal("runtime leaked between workspaces")
	}
	close(release)
	wait.For(t, "late child cleaned", closed)
	if err = h.useWorkspace(old.profile); err != nil {
		t.Fatal(err)
	}
	wait.Until(t, "stopped late launch", func() bool { f.collect(); return f.managed.phase == managedStopped })
	f.start(nil)
	f.startManaged(nil)
	if f.result != nil || f.pending != nil || f.managed.run.search != nil {
		t.Fatal("late startup published")
	}
	h.drainManagedSearch()
}

func TestWorkspaceManagedMigrationExitAndQuitDrain(t *testing.T) {
	for _, unexpected := range []bool{false, true} {
		name := "quit"
		if unexpected {
			name = "unexpected-exit"
		}
		t.Run(name, func(t *testing.T) {
			h, err := newWorkspaceHost(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			s := h.current
			s.content.Open("search")
			f := s.searchSession()
			dead, closing, release, querying, queryCanceled := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
			f.managed = &managedSearch{phase: managedAvailable, launch: func(context.Context) (managedSearchRun, error) {
				return managedSearchRun{done: dead, close: func() error {
					close(closing)
					<-release
					if unexpected {
						return errors.New("child exited")
					}
					return nil
				},
					search: func(ctx context.Context, _ string, _ int) xerj.WorkspaceSearchResult {
						close(querying)
						<-ctx.Done()
						close(queryCanceled)
						return xerj.WorkspaceSearchResult{State: xerj.SearchMatches, Hits: []xerj.Hit{{Text: "obsolete"}}}
					}}, nil
			}}
			f.startManaged(nil)
			wait.Until(t, "ready", func() bool { f.collect(); return f.managed.phase == managedReady })
			f.query = "needle"
			f.start(nil)
			wait.For(t, "query started", querying)
			if unexpected {
				close(dead)
				f.collect()
			} else {
				s.closeContent()
			}
			wait.For(t, "runtime closing", closing)
			wait.For(t, "query cancellation", queryCanceled)
			if f.managed.phase != managedStopping || f.result != nil || f.pending != nil {
				t.Fatal("cleanup did not fence view")
			}
			complete := make(chan struct{})
			go func() { h.drainManagedSearch(); close(complete) }()
			select {
			case <-complete:
				t.Fatal("quit finished before child cleanup")
			default:
			}
			close(release)
			wait.For(t, "quit drain", complete)
			if f.draining != nil || f.managed.finished != nil || f.result != nil {
				t.Fatal("cleanup not drained")
			}
			if unexpected && f.managed.phase != managedFailed || !unexpected && f.managed.phase != managedStopped {
				t.Fatalf("final phase %s", f.managed.phase)
			}
		})
	}
}

func TestWorkspaceManagedMigrationRecoveryRequiredUI(t *testing.T) {
	h, err := newWorkspaceHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.current.content.Open("search"); err != nil {
		t.Fatal(err)
	}
	f := h.current.searchSession()
	f.managed = &managedSearch{phase: managedAvailable, choice: xerj.MigrationRuntimeCandidate, launch: func(context.Context) (managedSearchRun, error) {
		return managedSearchRun{}, errors.Join(errors.New("fixture"), xerj.ErrMigrationRuntimeRecoveryRequired)
	}}
	defer f.drainManaged()
	tt := ui.NewTester(h.view, 1000, 680)
	tt.Frame()
	if err = tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err = tt.Click("Start selected migration runtime"); err != nil {
		t.Fatal(err)
	}
	wait.Until(t, "recovery required", func() bool { tt.Frame(); return tt.HasText("Runtime: Unavailable") })
	if !tt.HasText("Runtime recovery required or another owner is active. Stop all former engines, verify cold data, and use explicit offline recovery. Nothing will restart automatically.") ||
		tt.HasText("Start selected migration runtime") || tt.HasText("Local XERJ endpoint") || f.pending != nil || f.result != nil {
		t.Fatal("recovery fence not explained or fallback exposed")
	}
}
