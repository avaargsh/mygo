package model

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestChatFailureHints(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{
		{401, "Authentication failed (HTTP 401). Check your API key."},
		{403, "Access denied (HTTP 403). Check model permissions."},
		{404, "Model or endpoint not found (HTTP 404). Check the connection settings."},
		{429, "Rate limited (HTTP 429). Wait or check your quota before retrying."},
		{503, "Model service unavailable (HTTP 503). Check the server and try again."},
		{400, "Model request rejected (HTTP 400). Check the model and request settings."},
		{200, "Generation failed. Check the connection and streaming response."},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprint(w, "private-server-detail")
			}))
			defer server.Close()
			client, err := NewClient(server.URL+"/v1/chat/completions", "local")
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			var chat ChatSession
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			done, err := chat.Start(ctx, client.Stream, "private-key", "hello", nil)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal("chat did not settle")
			}
			snapshot := chat.Snapshot()
			if snapshot.Active || len(snapshot.Turns) != 1 || snapshot.Turns[0].State != ChatFailed || snapshot.FailureHint != tc.want {
				t.Fatalf("unexpected failure state: %+v", snapshot)
			}
			if strings.Contains(snapshot.FailureHint, "private-") {
				t.Fatal("private detail leaked")
			}
		})
	}
}

func TestChatFailureHintClearedOnRetryAndClear(t *testing.T) {
	var chat ChatSession
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	wait := func(done <-chan struct{}, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal("chat did not settle")
		}
	}
	fail := func(context.Context, string, []Message, func(string) error) (Completion, error) {
		return Completion{}, errors.New("private-server-detail")
	}
	wait(chat.Start(ctx, fail, "", "first", nil))
	if chat.Snapshot().FailureHint != "Generation failed. Check the connection and streaming response." {
		t.Fatal("unsafe or missing generic hint")
	}
	wait(chat.Start(ctx, func(_ context.Context, _ string, m []Message, emit func(string) error) (Completion, error) {
		if len(m) != 1 || m[0].Content != "retry" || chat.Snapshot().FailureHint != "" {
			return Completion{}, errors.New("failed turn or hint retained")
		}
		if err := emit("ok"); err != nil {
			return Completion{}, err
		}
		return Completion{Text: "ok", FinishReason: "stop"}, nil
	}, "", "retry", nil))
	snapshot := chat.Snapshot()
	if snapshot.FailureHint != "" || snapshot.Turns[1].State != ChatCompleted {
		t.Fatalf("retry did not clear hint: %+v", snapshot)
	}
	wait(chat.Start(ctx, fail, "", "third", nil))
	if err := chat.Clear(); err != nil || chat.Snapshot().FailureHint != "" {
		t.Fatal("clear retained hint")
	}
}
