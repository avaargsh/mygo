package model

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func settleHealthProbe(t *testing.T, s *ConnectionTestSession, endpoint, modelName string) ConnectionTestSnapshot {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for s.Active() && time.Now().Before(deadline) {
		s.Poll(endpoint, modelName)
		time.Sleep(time.Millisecond)
	}
	if s.Active() {
		t.Fatal("probe did not settle")
	}
	return s.Snapshot()
}

func TestConnectionHealthFreshnessAndExplicitRecovery(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 2 {
			http.Error(w, "fixture-only failure", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"OK\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	endpoint := server.URL + "/v1/chat/completions"
	var s ConnectionTestSession
	probe := func() ConnectionTestSnapshot {
		t.Helper()
		if err := s.Start(context.Background(), endpoint, "local", "fixture-key"); err != nil {
			t.Fatal(err)
		}
		if running := s.Snapshot(); running.State != ConnectionTestRunning || !running.CheckedAt.IsZero() || running.Duration != 0 {
			t.Fatalf("old timing survived new request: %+v", running)
		}
		return settleHealthProbe(t, &s, endpoint, "local")
	}
	first := probe()
	if first.State != ConnectionTestSucceeded || first.CheckedAt.IsZero() || first.Duration <= 0 {
		t.Fatalf("missing success evidence: %+v", first)
	}
	if got := s.snapshotAt(first.CheckedAt.Add(ConnectionTestFreshness - time.Nanosecond)); got.State != ConnectionTestSucceeded {
		t.Fatalf("premature expiry: %+v", got)
	}
	if got := s.snapshotAt(first.CheckedAt.Add(ConnectionTestFreshness)); got.State != ConnectionTestStale || got.CheckedAt != first.CheckedAt || got.Duration != first.Duration {
		t.Fatalf("expired evidence was not marked stale: %+v", got)
	}
	if requests.Load() != 1 || s.Active() {
		t.Fatal("expiry triggered network traffic")
	}
	failed := probe()
	if failed.State != ConnectionTestFailed || failed.CheckedAt.Before(first.CheckedAt) || failed.Duration <= 0 {
		t.Fatalf("failure did not replace old evidence: %+v", failed)
	}
	if got := s.snapshotAt(failed.CheckedAt.Add(24 * time.Hour)); got.State != ConnectionTestFailed {
		t.Fatal("historical failure was converted to success or stale success")
	}
	if requests.Load() != 2 {
		t.Fatal("failure triggered automatic retry")
	}
	recovered := probe()
	if recovered.State != ConnectionTestSucceeded || recovered.CheckedAt.Before(failed.CheckedAt) || requests.Load() != 3 {
		t.Fatalf("explicit recovery failed: %+v", recovered)
	}
	s.Invalidate()
	if got := s.Snapshot(); got.State != ConnectionTestIdle || !got.CheckedAt.IsZero() || got.Duration != 0 || got.Endpoint != "" {
		t.Fatalf("invalidation retained prior evidence: %+v", got)
	}
}

func TestConnectionHealthDiscardsQueuedOutcomeAfterInvalidation(t *testing.T) {
	var s ConnectionTestSession
	// Inject a completed outcome that has not yet been consumed by the UI.
	s.pending = &connectionTestJob{cancel: func() {}, done: make(chan connectionTestOutcome, 1)}
	s.endpoint, s.model, s.state = "fixture-endpoint", "local", ConnectionTestRunning
	s.pending.done <- connectionTestOutcome{checkedAt: time.Now(), duration: time.Second}
	s.Invalidate()
	if !s.Active() {
		t.Fatal("invalidation released worker admission before draining")
	}
	s.Poll("fixture-endpoint", "local")
	if got := s.Snapshot(); s.Active() || got.State != ConnectionTestIdle || !got.CheckedAt.IsZero() || got.Duration != 0 {
		t.Fatalf("late outcome republished readiness: %+v", got)
	}
}
