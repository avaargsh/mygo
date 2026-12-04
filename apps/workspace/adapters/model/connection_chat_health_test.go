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

func TestChatFailureInvalidatesSuccessfulProbe(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 2 {
			http.Error(w, "private fixture failure", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"OK\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	endpoint := server.URL + "/v1/chat/completions"
	var probe ConnectionTestSession
	startProbe := func() ConnectionTestSnapshot {
		t.Helper()
		if err := probe.Start(context.Background(), endpoint, "local", "fixture-key"); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for probe.Active() && time.Now().Before(deadline) {
			probe.Poll(endpoint, "local")
			time.Sleep(time.Millisecond)
		}
		if probe.Active() {
			t.Fatal("probe did not settle")
		}
		return probe.Snapshot()
	}
	first := startProbe()
	if first.State != ConnectionTestSucceeded {
		t.Fatalf("initial probe: %+v", first)
	}
	client, err := NewClient(endpoint, "local")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var chat ChatSession
	run, err := chat.StartRun(context.Background(), client.Stream, "fixture-key", "chat prompt", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	probe.TrackChatRun(run, endpoint, "local")
	select {
	case <-run.done:
	case <-time.After(3 * time.Second):
		t.Fatal("chat did not settle")
	}
	if run.State() != ChatFailed {
		t.Fatal("expected failed chat")
	}
	probe.Poll(endpoint, "local")
	got := probe.Snapshot()
	if got.State != ConnectionTestStale || got.CheckedAt != first.CheckedAt || got.Duration != first.Duration ||
		got.Message != "Chat failed after the last successful model test; test again if needed." {
		t.Fatalf("chat failure did not invalidate readiness: %+v", got)
	}
	if requests.Load() != 2 {
		t.Fatal("health update dispatched an extra request")
	}
	recovered := startProbe()
	if recovered.State != ConnectionTestSucceeded || requests.Load() != 3 {
		t.Fatalf("explicit recovery failed: %+v", recovered)
	}
}

func TestChatHealthIgnoresUnrelatedOrNonfailedRuns(t *testing.T) {
	const endpoint = "https://example.invalid/v1/chat/completions"
	for _, tc := range []struct {
		name, endpoint, model string
		state                 ChatState
	}{
		{"completed", endpoint, "local", ChatCompleted},
		{"canceled", endpoint, "local", ChatCanceled},
		{"other endpoint", "https://other.invalid/v1/chat/completions", "local", ChatFailed},
		{"other model", endpoint, "other", ChatFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkedAt := time.Now()
			probe := ConnectionTestSession{
				endpoint: endpoint, model: "local", state: ConnectionTestSucceeded,
				checkedAt: checkedAt, duration: time.Second,
			}
			run := &ChatRun{session: &ChatSession{}, state: tc.state}
			probe.TrackChatRun(run, tc.endpoint, tc.model)
			probe.Poll(endpoint, "local")
			got := probe.Snapshot()
			if got.State != ConnectionTestSucceeded || got.CheckedAt != checkedAt || got.Duration != time.Second {
				t.Fatalf("unrelated outcome changed probe evidence: %+v", got)
			}
		})
	}
}

func TestChatHealthConsumesPriorRunBeforeTrackingNext(t *testing.T) {
	const endpoint = "https://example.invalid/v1/chat/completions"
	probe := ConnectionTestSession{endpoint: endpoint, model: "local", state: ConnectionTestSucceeded, checkedAt: time.Now()}
	first := &ChatRun{session: &ChatSession{}, state: ChatRunning}
	probe.TrackChatRun(first, endpoint, "local")
	first.state = ChatFailed
	second := &ChatRun{session: &ChatSession{}, state: ChatCompleted}
	probe.TrackChatRun(second, endpoint, "local")
	probe.Poll(endpoint, "local")
	if got := probe.Snapshot(); got.State != ConnectionTestStale {
		t.Fatalf("next run swallowed earlier failure: %+v", got)
	}
}

func TestChatHealthDoesNotPublishOldRunAfterInvalidation(t *testing.T) {
	const endpoint = "https://example.invalid/v1/chat/completions"
	probe := ConnectionTestSession{endpoint: endpoint, model: "local", state: ConnectionTestSucceeded, checkedAt: time.Now()}
	run := &ChatRun{session: &ChatSession{}, state: ChatRunning}
	probe.TrackChatRun(run, endpoint, "local")
	probe.Invalidate()
	// A later successful probe for the same endpoint is new evidence.
	probe.endpoint, probe.model, probe.state, probe.checkedAt = endpoint, "local", ConnectionTestSucceeded, time.Now()
	run.state = ChatFailed
	probe.Poll(endpoint, "local")
	if got := probe.Snapshot(); got.State != ConnectionTestSucceeded {
		t.Fatalf("superseded run changed new evidence: %+v", got)
	}
}
