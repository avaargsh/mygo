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

func TestProviderFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		kind   FailureKind
		status int
	}{
		{"none", nil, FailureNone, 0},
		{"timeout", fmt.Errorf("private: %w", context.DeadlineExceeded), FailureTimeout, 0},
		{"canceled", context.Canceled, FailureCanceled, 0},
		{"auth", modelHTTPStatusError(401), FailureAuth, 401},
		{"permissions", modelHTTPStatusError(403), FailurePermission, 403},
		{"not found", modelHTTPStatusError(404), FailureNotFound, 404},
		{"rate limit", modelHTTPStatusError(429), FailureRateLimit, 429},
		{"server", modelHTTPStatusError(503), FailureUnavailable, 503},
		{"request", modelHTTPStatusError(400), FailureRequest, 400},
		{"redirect", modelHTTPStatusError(307), FailureRedirect, 307},
		{"untrusted error", errors.New("model HTTP status 401 private key"), FailureUnknown, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyProviderFailure(tc.err); got != (ProviderFailure{Kind: tc.kind, HTTPStatus: tc.status}) {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestProviderFailureTransportPaths(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status       int
		body         string
		stream       bool
		kind         FailureKind
		missingBytes int // simulate a transport truncation using Content-Length
	}{
		{"stream unauthorized", 401, "private-body", true, FailureAuth, 0},
		{"complete rate limit", 429, "private-body", false, FailureRateLimit, 0},
		{"stream malformed", 200, "data: private-body\n\n", true, FailureProtocol, 0},
		{"complete malformed", 200, "private-body", false, FailureProtocol, 0},
		{"stream missing finish", 200, "data: [DONE]\n\n", true, FailureProtocol, 0},
		{"stream oversized line", 200, "data: " + strings.Repeat("private-body", maxStreamEventBytes/len("private-body")+1) + "\n\n", true, FailureProtocol, 0},
		{"stream oversized event", 200, strings.Repeat("data: "+strings.Repeat("private-body", 100)+"\n", maxStreamEventBytes/1200+1) + "\n", true, FailureProtocol, 0},
		{"stream wire limit", 200, strings.Repeat(": private-body\n", maxStreamWireBytes/len(": private-body\n")+1), true, FailureProtocol, 0},
		{"stream truncated transport", 200, "data: private-body\n", true, FailureTransport, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.missingBytes > 0 {
					w.Header().Set("Content-Length", fmt.Sprint(len(tc.body)+tc.missingBytes))
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			client, err := NewClient(server.URL+"/v1/chat/completions", "local")
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			messages := []Message{{Role: "user", Content: "hello"}}
			if tc.stream {
				_, err = client.Stream(context.Background(), "fixture-key", messages, func(string) error { return nil })
			} else {
				_, err = client.Complete(context.Background(), "fixture-key", messages)
			}
			if err == nil || ClassifyProviderFailure(err).Kind != tc.kind || strings.Contains(err.Error(), "private-body") || strings.Contains(err.Error(), "fixture-key") {
				t.Fatalf("unexpected failure: %v / %+v", err, ClassifyProviderFailure(err))
			}
		})
	}
}

func TestProviderFailureLifecycle(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private-body", 429)
	}))
	defer server.Close()
	endpoint := server.URL + "/v1/chat/completions"
	client, err := NewClient(endpoint, "local")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var chat ChatSession
	run, err := chat.StartRun(context.Background(), client.Stream, "fixture-key", "hello", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-run.done:
	case <-time.After(3 * time.Second):
		t.Fatal("chat did not settle")
	}
	want := ProviderFailure{Kind: FailureRateLimit, HTTPStatus: 429}
	if chat.Snapshot().Failure != want || run.Failure() != want {
		t.Fatal("chat failure lost")
	}
	if err := chat.Clear(); err != nil {
		t.Fatal(err)
	}
	if chat.Snapshot().Failure != (ProviderFailure{}) || run.Failure() != want {
		t.Fatal("clearing chat mutated run evidence or retained latest failure")
	}
	var probe ConnectionTestSession
	if err := probe.Start(context.Background(), endpoint, "local", "fixture-key"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for probe.Active() && time.Now().Before(deadline) {
		probe.Poll(endpoint, "local")
		time.Sleep(time.Millisecond)
	}
	if probe.Active() || probe.Snapshot().Failure != want {
		t.Fatal("probe failure lost")
	}
	probe.Invalidate()
	if probe.Snapshot().Failure != (ProviderFailure{}) {
		t.Fatal("invalidation retained failure")
	}
}
