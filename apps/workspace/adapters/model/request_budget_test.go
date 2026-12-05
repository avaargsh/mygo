package model

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRequestBudgetSharedAcrossChatAndProbe(t *testing.T) {
	var budget RequestBudget
	var chats [4]ChatSession
	var runs [3]*ChatRun
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	releaseFirst := make(chan struct{})
	defer func() {
		select {
		case <-releaseFirst:
		default:
			close(releaseFirst)
		}
	}()
	for i := range runs {
		stream := func(ctx context.Context, _ string, _ []Message, _ func(string) error) (Completion, error) {
			<-ctx.Done()
			if i == 0 {
				<-releaseFirst
			}
			return Completion{}, ctx.Err()
		}
		run, err := chats[i].StartRunWithBudget(&budget, ctx, stream, "", "pending", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		runs[i] = run
	}
	entered := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(entered)
		<-r.Context().Done()
	}))
	defer server.Close()
	var probe ConnectionTestSession
	defer probe.Cancel()
	endpoint := server.URL + "/v1/chat/completions"
	if err := probe.StartWithBudget(&budget, ctx, endpoint, "local", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("probe did not enter")
	}
	if budget.InUse() != MaxConcurrentModelRequests {
		t.Fatal("chat and probe did not share budget")
	}
	never := func(context.Context, string, []Message, func(string) error) (Completion, error) {
		t.Error("denied request was dispatched")
		return Completion{}, nil
	}
	if _, err := chats[3].StartRunWithBudget(&budget, ctx, never, "", "denied", "", nil); err != ErrModelRequestLimit {
		t.Fatalf("expected limit, got %v", err)
	}
	if got := chats[3].Snapshot(); got.Active || len(got.Turns) != 0 {
		t.Fatal("denial modified conversation")
	}
	var deniedProbe ConnectionTestSession
	if err := deniedProbe.StartWithBudget(&budget, ctx, endpoint, "local", ""); err != ErrModelRequestLimit || deniedProbe.Active() || deniedProbe.Snapshot().State != ConnectionTestIdle {
		t.Fatalf("probe denial mutated state: %v", err)
	}
	if !runs[0].Cancel() || runs[0].State() != ChatStopping {
		t.Fatal("cancel did not enter stopping")
	}
	if budget.InUse() != MaxConcurrentModelRequests {
		t.Fatal("cancel released slot before worker exited")
	}
	close(releaseFirst)
	select {
	case <-runs[0].done:
	case <-time.After(3 * time.Second):
		t.Fatal("canceled chat did not exit")
	}
	if budget.InUse() != 3 || runs[1].State() != ChatRunning || runs[2].State() != ChatRunning || !probe.Active() {
		t.Fatal("cancel affected another run")
	}
	recovered, err := chats[3].StartRunWithBudget(&budget, ctx, func(context.Context, string, []Message, func(string) error) (Completion, error) {
		return Completion{FinishReason: "stop"}, nil
	}, "", "fresh", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-recovered.done
	if recovered.State() != ChatCompleted || budget.InUse() != 3 {
		t.Fatal("completed request did not release slot")
	}
	probe.Cancel()
	deadline := time.Now().Add(3 * time.Second)
	for probe.Active() && time.Now().Before(deadline) {
		probe.Poll(endpoint, "local")
		time.Sleep(time.Millisecond)
	}
	if probe.Active() || budget.InUse() != 2 || runs[1].State() != ChatRunning || runs[2].State() != ChatRunning {
		t.Fatal("probe cancel affected another chat")
	}
	cancel()
	for _, run := range runs[1:] {
		<-run.done
	}
	if budget.InUse() != 0 {
		t.Fatal("slots leaked")
	}
}

func TestRequestBudgetRejectedValidationDoesNotConsumeSlot(t *testing.T) {
	var budget RequestBudget
	var chat ChatSession
	if _, err := chat.StartRunWithBudget(&budget, context.Background(), nil, "", "", "", nil); err == nil {
		t.Fatal("invalid chat accepted")
	}
	var probe ConnectionTestSession
	if err := probe.StartWithBudget(&budget, context.Background(), "not-an-endpoint", "local", ""); err == nil {
		t.Fatal("invalid probe accepted")
	}
	if budget.InUse() != 0 {
		t.Fatal("invalid request consumed slot")
	}
}

func TestRequestBudgetRejectsNilChatContext(t *testing.T) {
	var budget RequestBudget
	var chat ChatSession
	stream := func(context.Context, string, []Message, func(string) error) (Completion, error) {
		t.Error("invalid request was dispatched")
		return Completion{}, nil
	}
	run, err := chat.StartRunWithBudget(&budget, nil, stream, "", "prompt", "", nil)
	if run != nil || err == nil || budget.InUse() != 0 {
		t.Fatal("missing context accepted or consumed admission")
	}
	if state := chat.Snapshot(); state.Active || len(state.Turns) != 0 {
		t.Fatal("invalid request changed conversation")
	}
}
