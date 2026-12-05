package model

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/wait"
)

func pollConnectionTest(t *testing.T, session *ConnectionTestSession, endpoint, modelName string) ConnectionTestSnapshot {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for session.Active() && time.Now().Before(deadline) {
		session.Poll(endpoint, modelName)
		time.Sleep(time.Millisecond)
	}
	session.Poll(endpoint, modelName)
	if session.Active() {
		t.Fatal("connection test worker did not settle")
	}
	return session.Snapshot()
}

func TestConnectionTestSessionRequiresExplicitInferenceAndDoesNotRetainCredential(t *testing.T) {
	const key = "connection-test-fixture-key"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+key {
			t.Errorf("unexpected authorization header: %q", got)
		}
		var body struct {
			Model     string    `json:"model"`
			Messages  []Message `json:"messages"`
			Stream    bool      `json:"stream"`
			MaxTokens int       `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Model != "local-model" || !body.Stream || body.MaxTokens != connectionTestMaxTokens || len(body.Messages) != 1 ||
			body.Messages[0].Role != "user" || body.Messages[0].Content != connectionTestPrompt {
			t.Errorf("unexpected probe request: %+v", body)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"OK\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()

	endpoint := server.URL + "/v1/chat/completions"
	var session ConnectionTestSession
	if session.Snapshot().State != ConnectionTestIdle || session.Active() {
		t.Fatal("zero value should be idle")
	}
	if requests.Load() != 0 {
		t.Fatal("connection test made a request without explicit Start")
	}
	if err := session.Start(context.Background(), endpoint, "local-model", key); err != nil {
		t.Fatal(err)
	}
	if got := session.Snapshot(); got.State != ConnectionTestRunning || got.Endpoint != endpoint || got.Model != "local-model" {
		t.Fatalf("unexpected running state: %+v", got)
	}
	got := pollConnectionTest(t, &session, endpoint, "local-model")
	if got.State != ConnectionTestSucceeded || got.Message != "Last model inference succeeded." {
		t.Fatalf("unexpected success state: %+v", got)
	}
	if requests.Load() != 1 {
		t.Fatalf("expected exactly one explicit inference request, got %d", requests.Load())
	}
	if strings.Contains(got.Message, key) {
		t.Fatal("credential leaked into the result")
	}
}

func TestConnectionTestSessionSanitizesProviderFailure(t *testing.T) {
	const secret = "private-provider-response"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(secret))
	}))
	defer server.Close()

	endpoint := server.URL + "/v1/chat/completions"
	var session ConnectionTestSession
	if err := session.Start(context.Background(), endpoint, "local-model", "fixture-key"); err != nil {
		t.Fatal(err)
	}
	got := pollConnectionTest(t, &session, endpoint, "local-model")
	if got.State != ConnectionTestFailed || got.Message != "Authentication failed (HTTP 401). Check your API key." {
		t.Fatalf("unexpected sanitized failure: %+v", got)
	}
	if strings.Contains(got.Message, secret) || strings.Contains(got.Message, "fixture-key") {
		t.Fatal("provider response or credential leaked")
	}
}

func TestConnectionTestSessionCancellationDiscardsLateResult(t *testing.T) {
	entered := make(chan struct{})
	canceled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Consume the request so net/http can observe a disconnected client.
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
			return
		}
		close(entered)
		<-r.Context().Done()
		close(canceled)
	}))
	defer server.Close()
	defer server.CloseClientConnections()

	endpoint := server.URL + "/v1/chat/completions"
	var session ConnectionTestSession
	if err := session.Start(context.Background(), endpoint, "local-model", ""); err != nil {
		t.Fatal(err)
	}
	wait.For(t, "probe request to reach the fixture", entered)
	session.Cancel()
	if got := session.Snapshot(); got.State != ConnectionTestCanceled {
		t.Fatalf("cancel was not reflected immediately: %+v", got)
	}
	if err := session.Start(context.Background(), endpoint, "local-model", ""); err == nil {
		t.Fatal("new probe started before the canceled worker was drained")
	}
	wait.For(t, "HTTP request to observe cancellation", canceled)
	got := pollConnectionTest(t, &session, endpoint, "local-model")
	if got.State != ConnectionTestCanceled || got.Message != "Connection test canceled." {
		t.Fatalf("late worker result overwrote cancellation: %+v", got)
	}
}

func TestConnectionTestSessionInvalidatesResultWhenBindingChanges(t *testing.T) {
	entered := make(chan struct{})
	canceled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Consume the request so net/http can observe a disconnected client.
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
			return
		}
		close(entered)
		<-r.Context().Done()
		close(canceled)
	}))
	defer server.Close()
	defer server.CloseClientConnections()

	endpoint := server.URL + "/v1/chat/completions"
	var session ConnectionTestSession
	if err := session.Start(context.Background(), endpoint, "local-model", ""); err != nil {
		t.Fatal(err)
	}
	wait.For(t, "probe request to start", entered)
	session.Poll(endpoint, "different-model")
	if got := session.Snapshot(); got.State != ConnectionTestIdle || got.Endpoint != "" {
		t.Fatalf("stale binding was not invalidated: %+v", got)
	}
	wait.For(t, "binding change to cancel the stale request", canceled)
	got := pollConnectionTest(t, &session, endpoint, "different-model")
	if got.State != ConnectionTestIdle || got.Endpoint != "" {
		t.Fatalf("stale result was published for a different model: %+v", got)
	}
}

func TestStreamWithMaxTokensRejectsOutOfRangeLimits(t *testing.T) {
	client, err := NewClient("https://example.org/v1/chat/completions", "model")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, limit := range []int{0, 257} {
		if _, err := client.StreamWithMaxTokens(context.Background(), "", []Message{{Role: "user", Content: "hello"}}, limit, func(string) error { return nil }); err == nil {
			t.Fatalf("accepted invalid max token limit %d", limit)
		}
	}
}

func TestConnectionTestSessionRejectsInvalidEndpointWithoutStarting(t *testing.T) {
	var session ConnectionTestSession
	if err := session.Start(context.Background(), "not-an-endpoint", "model", "secret"); err == nil {
		t.Fatal("invalid endpoint accepted")
	}
	if session.Active() || session.Snapshot().State != ConnectionTestIdle {
		t.Fatal("invalid configuration started a worker")
	}
}
