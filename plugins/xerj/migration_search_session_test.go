package xerj

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

type migrationSearchFixture struct {
	j              *MigrationJournal
	id             MigrationIdentity
	p              OfflineMigrationPlan
	receipt, index string
	expected       map[string]TextIndexVerifier
}

func newMigrationSearchFixture(t *testing.T) migrationSearchFixture {
	t.Helper()
	j, id, p, receipt := runtimeTargetFixture(t)
	index := p.FreshPrefix + "-docs"
	return migrationSearchFixture{j, id, p, receipt, index, map[string]TextIndexVerifier{
		index: {Expected: map[string]string{"fixture.txt": fmt.Sprintf("%x", sha256.Sum256([]byte("approved bytes")))}},
	}}
}

func (f migrationSearchFixture) prepare(t *testing.T) *MigrationSearchActivation {
	t.Helper()
	a, err := f.j.PrepareMigrationSearchActivation(context.Background(), f.id, f.p, f.receipt, MigrationRuntimeCandidate, "fixture-workspace", f.expected)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

type migrationSearchHTTP struct {
	catalogs, verifies, queries atomic.Int32
	mode                        string
	started, release, canceled  chan struct{}
}

func (f *migrationSearchHTTP) server(t *testing.T, index string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_cat/indices":
			calls := f.catalogs.Add(1)
			if f.mode == "extra" || f.mode == "final-extra" && calls == 2 {
				fmt.Fprintf(w, `[{"index":%q},{"index":%q}]`, index, strings.TrimSuffix(index, "-docs")+"-unexpected")
			} else {
				fmt.Fprintf(w, `[{"index":%q},{"index":"other-docs"}]`, index)
			}
		case "/" + index + "/_search":
			var b struct {
				Query map[string]json.RawMessage `json:"query"`
			}
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			if _, ok := b.Query["match_all"]; ok {
				f.verifies.Add(1)
				body := "approved bytes"
				if f.mode == "drift" {
					body = "not approved"
				}
				fmt.Fprintf(w, `{"hits":{"total":{"value":1,"relation":"eq"},"hits":[{"_index":%q,"_source":{"ax_path":"fixture.txt","body":%q}}]}}`, index, body)
				return
			}
			f.queries.Add(1)
			if f.started != nil {
				close(f.started)
				select {
				case <-f.release:
				case <-r.Context().Done():
					if f.canceled != nil {
						close(f.canceled)
					}
					return
				}
			}
			fmt.Fprintf(w, `{"hits":{"hits":[{"_index":%q,"_source":{"ax_path":"fixture.txt"},"fields":{"_passage":{"text":"approved passage","start_offset":0}}}]}}`, index)
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			w.WriteHeader(400)
		}
	}))
}

func TestMigrationSearchActivationAndGuardedQueries(t *testing.T) {
	f := newMigrationSearchFixture(t)
	a := f.prepare(t)
	copiedActivation := *a
	// Preparation takes an immutable snapshot of caller-owned expected maps.
	f.expected[f.index].Expected["fixture.txt"] = strings.Repeat("0", 64)
	h := &migrationSearchHTTP{}
	server := h.server(t, f.index)
	defer server.Close()
	var guardCalls atomic.Int32
	guard := func(ctx context.Context, target MigrationRuntimeTarget, endpoint string) error {
		guardCalls.Add(1)
		if endpoint != server.URL || target != a.Target() || target.DataRoot != f.p.CandidateData {
			return errors.New("wrong runtime binding")
		}
		return ctx.Err()
	}
	session, err := a.Activate(context.Background(), server.URL, guard)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if _, err = a.Activate(context.Background(), server.URL, guard); err == nil {
		t.Fatal("reused activation")
	}
	if _, err = copiedActivation.Activate(context.Background(), server.URL, guard); err == nil {
		t.Fatal("reused copied activation")
	}
	if got := session.Service().Search(context.Background(), "needle", 5); got.State != SearchMatches || len(got.Hits) != 1 || got.Hits[0].Index != f.index {
		t.Fatalf("search %+v", got)
	}
	if h.catalogs.Load() != 2 || h.verifies.Load() != 1 || h.queries.Load() != 1 || guardCalls.Load() != 4 {
		t.Fatalf("catalog %d verify %d query %d guard %d", h.catalogs.Load(), h.verifies.Load(), h.queries.Load(), guardCalls.Load())
	}
	session.Close()
	if got := session.Service().Search(context.Background(), "needle", 5); got.State != SearchNotReady || len(got.Hits) != 0 || h.queries.Load() != 1 {
		t.Fatalf("closed search %+v", got)
	}
}

func TestMigrationSearchActivationRejectsUnsafeInputs(t *testing.T) {
	for _, name := range []string{"wrong-prefix", "empty", "nil-guard", "invalid-endpoint", "guard-pre", "guard-post", "extra", "final-extra", "drift", "journal-drift", "canceled"} {
		t.Run(name, func(t *testing.T) {
			f := newMigrationSearchFixture(t)
			if name == "wrong-prefix" || name == "empty" {
				if name == "wrong-prefix" {
					f.expected["other-docs"] = f.expected[f.index]
					delete(f.expected, f.index)
				} else {
					f.expected = nil
				}
				if a, err := f.j.PrepareMigrationSearchActivation(context.Background(), f.id, f.p, f.receipt, MigrationRuntimeCandidate, "fixture-workspace", f.expected); err == nil || a != nil {
					t.Fatal("invalid preparation accepted")
				}
				return
			}
			a := f.prepare(t)
			h := &migrationSearchHTTP{mode: name}
			server := h.server(t, f.index)
			defer server.Close()
			var calls atomic.Int32
			var guard MigrationRuntimeGuard = func(ctx context.Context, target MigrationRuntimeTarget, endpoint string) error {
				c := calls.Add(1)
				if name == "guard-pre" || name == "guard-post" && c == 2 {
					return errors.New("identity mismatch")
				}
				return ctx.Err()
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			endpoint := server.URL
			switch name {
			case "nil-guard":
				guard = nil
			case "invalid-endpoint":
				endpoint = "http://example.com:80"
			case "journal-drift":
				if err := os.WriteFile(f.j.path, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "canceled":
				cancel()
			}
			if session, err := a.Activate(ctx, endpoint, guard); err == nil || session != nil {
				t.Fatalf("unsafe activation %+v %v", session, err)
			}
			if session, err := a.Activate(context.Background(), server.URL, func(context.Context, MigrationRuntimeTarget, string) error { return nil }); err == nil || session != nil {
				t.Fatal("failed activation was reusable")
			}
			if h.queries.Load() != 0 {
				t.Fatal("activation executed a user query")
			}
			if (name == "guard-pre" || name == "nil-guard" || name == "journal-drift" || name == "canceled" || name == "invalid-endpoint") && h.catalogs.Load() != 0 {
				t.Fatal("precheck contacted endpoint")
			}
		})
	}
}

func TestMigrationSearchRuntimeLossDiscardsAndFences(t *testing.T) {
	for _, name := range []string{"pre-query", "post-query", "journal-drift", "close-in-flight", "request-canceled"} {
		t.Run(name, func(t *testing.T) {
			f := newMigrationSearchFixture(t)
			a := f.prepare(t)
			h := &migrationSearchHTTP{}
			if name == "close-in-flight" {
				h.started, h.release, h.canceled = make(chan struct{}), make(chan struct{}), make(chan struct{})
			}
			server := h.server(t, f.index)
			defer server.Close()
			var calls atomic.Int32
			var lost atomic.Bool
			guard := func(ctx context.Context, target MigrationRuntimeTarget, endpoint string) error {
				c := calls.Add(1)
				if lost.Load() || name == "post-query" && c == 4 {
					return errors.New("identity lost")
				}
				return ctx.Err()
			}
			session, err := a.Activate(context.Background(), server.URL, guard)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			s := session.Service()
			switch name {
			case "pre-query":
				lost.Store(true)
			case "journal-drift":
				if err := os.WriteFile(f.j.path, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "close-in-flight":
				results := make(chan WorkspaceSearchResult, 1)
				go func() { results <- s.Search(context.Background(), "needle", 5) }()
				<-h.started
				session.Close()
				if got := <-results; len(got.Hits) != 0 || got.State != SearchStale {
					t.Fatalf("in-flight result %+v", got)
				}
				<-h.canceled
				close(h.release)
			case "request-canceled":
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				if got := s.Search(ctx, "needle", 5); got.State != SearchCanceled {
					t.Fatalf("canceled %+v", got)
				}
				if got := s.Search(context.Background(), "needle", 5); got.State != SearchMatches {
					t.Fatalf("cancellation revoked session %+v", got)
				}
				return
			}
			if name != "close-in-flight" {
				if got := s.Search(context.Background(), "needle", 5); got.State != SearchUnavailable || len(got.Hits) != 0 {
					t.Fatalf("unsafe result %+v", got)
				}
			}
			want := int32(0)
			if name == "close-in-flight" || name == "post-query" {
				want = 1
			}
			if h.queries.Load() != want {
				t.Fatalf("queries %d want %d", h.queries.Load(), want)
			}
			lost.Store(false)
			if got := s.Search(context.Background(), "needle", 5); got.State != SearchNotReady || len(got.Hits) != 0 || h.queries.Load() != want {
				t.Fatalf("revoked result %+v", got)
			}
		})
	}
}
