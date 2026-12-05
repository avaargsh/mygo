package model

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestChatRunEvidenceSurvivesClearAndProviderSwitch(t *testing.T) {
	failedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private-body-and-key", http.StatusTooManyRequests)
	}))
	defer failedServer.Close()
	goodServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"OK\"}}]}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer goodServer.Close()
	bad, err := NewClient(failedServer.URL+"/v1/chat/completions", "private-model-a")
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Close()
	good, err := NewClient(goodServer.URL+"/v1/chat/completions", "private-model-b")
	if err != nil {
		t.Fatal(err)
	}
	defer good.Close()
	var chat ChatSession
	before := time.Now()
	first, err := chat.StartRun(context.Background(), bad.Stream, "private-key-a", "private-prompt-a", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-first.done
	evidence := first.Snapshot()
	if evidence.State != ChatFailed || evidence.Failure != (ProviderFailure{Kind: FailureRateLimit, HTTPStatus: 429}) || evidence.StartedAt.Before(before) || evidence.FinishedAt.Before(evidence.StartedAt) || evidence.Duration != evidence.FinishedAt.Sub(evidence.StartedAt) || evidence.Duration <= 0 {
		t.Fatalf("invalid terminal evidence: %+v", evidence)
	}
	if !strings.Contains(evidence.RecoveryHint, "quota") {
		t.Fatalf("missing quota guidance: %+v", evidence)
	}
	for _, secret := range []string{"private-", failedServer.URL} {
		if strings.Contains(fmt.Sprintf("%+v", evidence), secret) {
			t.Fatal("run evidence leaked private data")
		}
	}
	if err := chat.Clear(); err != nil {
		t.Fatal(err)
	}
	second, err := chat.StartRun(context.Background(), good.Stream, "private-key-b", "private-prompt-b", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-second.done
	if got := second.Snapshot(); got.State != ChatCompleted || got.Failure != (ProviderFailure{}) || got.RecoveryHint != "" || got.Duration <= 0 {
		t.Fatalf("invalid second run: %+v", got)
	}
	if got := first.Snapshot(); got != evidence {
		t.Fatalf("old evidence changed: %+v", got)
	}
}

func TestChatRunEvidenceActiveAndCanceled(t *testing.T) {
	var chat ChatSession
	entered := make(chan struct{})
	run, err := chat.StartRun(context.Background(), func(ctx context.Context, _ string, _ []Message, _ func(string) error) (Completion, error) {
		close(entered)
		<-ctx.Done()
		return Completion{}, ctx.Err()
	}, "", "hello", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	if got := run.Snapshot(); got.State != ChatRunning || got.StartedAt.IsZero() || !got.FinishedAt.IsZero() || got.Duration < 0 || got.Failure != (ProviderFailure{}) || got.RecoveryHint != "" {
		t.Fatalf("invalid active evidence: %+v", got)
	}
	if !run.Cancel() {
		t.Fatal("cancel rejected")
	}
	<-run.done
	got := run.Snapshot()
	if got.State != ChatCanceled || got.FinishedAt.IsZero() || got.Duration != got.FinishedAt.Sub(got.StartedAt) || got.Failure != (ProviderFailure{}) || got.RecoveryHint != "" {
		t.Fatalf("invalid canceled evidence: %+v", got)
	}
	if run.Snapshot() != got {
		t.Fatal("terminal evidence changed")
	}
}
