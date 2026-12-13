package model

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func waitDiscovery(t *testing.T, s *DiscoverySession) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for s.Active() {
		s.Poll()
		select {
		case <-deadline:
			t.Fatal("discovery did not settle")
		default:
			time.Sleep(time.Millisecond)
		}
	}
}

func TestDiscoverySessionExplicitSelection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("unexpected catalog request")
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"one"},{"id":"two"}]}`))
	}))
	defer server.Close()
	endpoint := server.URL + "/v1/chat/completions"
	var s DiscoverySession
	if s.Active() || s.Models(endpoint) != nil {
		t.Fatal("zero value not idle")
	}
	if err := s.Start(context.Background(), endpoint, "fixture-key"); err != nil {
		t.Fatal(err)
	}
	waitDiscovery(t, &s)
	ids := s.Models(endpoint)
	if s.Err() != nil || !reflect.DeepEqual(ids, []string{"one", "two"}) {
		t.Fatalf("unexpected catalog: %v, %v", ids, s.Err())
	}
	ids[0] = "changed"
	if s.Models(endpoint)[0] != "one" || s.Models(endpoint+"/") != nil {
		t.Fatal("catalog not detached or endpoint-bound")
	}
	s.Cancel()
	if s.Models(endpoint) != nil {
		t.Fatal("cancel retained catalog")
	}
}

func TestDiscoverySessionCancelAndRestart(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(canceled)
	}))
	defer server.Close()
	endpoint := server.URL + "/v1/chat/completions"
	var s DiscoverySession
	if err := s.Start(context.Background(), endpoint, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not start")
	}
	s.Cancel()
	if !s.Active() || s.Start(context.Background(), endpoint, "") == nil {
		t.Fatal("accepted another request before draining")
	}
	waitDiscovery(t, &s)
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP cancellation did not reach server")
	}
	if s.Err() != nil || s.Models(endpoint) != nil {
		t.Fatal("canceled result published")
	}
	next := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[]}`))
	}))
	defer next.Close()
	newEndpoint := next.URL + "/v1/chat/completions"
	if err := s.Start(context.Background(), newEndpoint, ""); err != nil {
		t.Fatal(err)
	}
	waitDiscovery(t, &s)
	if s.Err() != nil || s.Models(newEndpoint) == nil || len(s.Models(newEndpoint)) != 0 || s.Models(endpoint) != nil {
		t.Fatal("empty restarted catalog not correctly bound")
	}
	if err := s.Start(context.Background(), "invalid", ""); err == nil || s.Active() {
		t.Fatal("invalid endpoint started a worker")
	}
}

func TestDiscoverySessionCancelCompletedButUncollected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"late"}]}`))
	}))
	defer server.Close()
	endpoint := server.URL + "/v1/chat/completions"
	var s DiscoverySession
	if err := s.Start(context.Background(), endpoint, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-s.pending.done:
		if result.err != nil || len(result.ids) != 1 {
			t.Fatalf("unexpected worker result: %+v", result)
		}
		s.pending.done <- result
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not finish")
	}
	s.Cancel()
	s.Poll()
	if s.Active() || s.Err() != nil || s.Models(endpoint) != nil {
		t.Fatal("canceled completed result was published")
	}
}
