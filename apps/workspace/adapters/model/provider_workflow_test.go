package model

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise a first-use model workflow over real loopback HTTP and files.
// The server is a protocol fixture, not an inference engine or native UI.
func TestWorkspaceProviderWorkflow(t *testing.T) {
	var catalogs, generations atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			catalogs.Add(1)
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer catalog-fixture-key" {
				t.Error("unexpected catalog request")
			}
			fmt.Fprint(w, `{"object":"list","data":[{"id":"local-one"},{"id":"local-two"}]}`)
		case "/v1/chat/completions":
			n := generations.Add(1)
			var body struct {
				Model    string
				Messages []Message
				Stream   bool
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			want := []Message{{Role: "user", Content: "hello"}}
			if n == 2 {
				want = append(want, Message{Role: "assistant", Content: "fixture reply"}, Message{Role: "user", Content: "continue"})
			}
			if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer inference-fixture-key" || body.Model != "local-two" || !body.Stream || !reflect.DeepEqual(body.Messages, want) {
				t.Error("unexpected model binding, history or credential")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"fixture \"}}]}\n\n")
			fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"reply\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		default:
			t.Error("unexpected request path")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	endpoint := server.URL + "/v1/chat/completions"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store := WorkspaceProviderStore{Directory: t.TempDir()}
	other := WorkspaceProviderStore{Directory: t.TempDir()}
	var discovery DiscoverySession
	if err := discovery.Start(ctx, endpoint, "catalog-fixture-key"); err != nil {
		t.Fatal(err)
	}
	defer discovery.Cancel()
	waitDiscovery(t, &discovery)
	ids := discovery.Models(endpoint)
	if discovery.Err() != nil || !reflect.DeepEqual(ids, []string{"local-one", "local-two"}) {
		t.Fatalf("catalog: %v, %v", ids, discovery.Err())
	}
	profile := ProviderProfile{ID: "local", Name: "Local model", Endpoint: endpoint, Model: ids[1]}
	if _, err := store.Put(profile, true); err != nil {
		t.Fatal(err)
	}
	reopened := WorkspaceProviderStore{Directory: store.Directory}
	registry, err := reopened.Load()
	if err != nil {
		t.Fatal(err)
	}
	selected, ok := registry.Default()
	if !ok || selected != profile {
		t.Fatalf("wrong persisted profile: %+v", selected)
	}
	isolated, err := other.Load()
	if err != nil || len(isolated.Profiles()) != 0 {
		t.Fatal("other workspace should have no providers")
	}
	if catalogs.Load() != 1 || generations.Load() != 0 {
		t.Fatal("profile persistence or load made a network request")
	}
	client, err := NewClient(selected.Endpoint, selected.Model)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var chat ChatSession
	send := func(s *ChatSession, prompt string) {
		t.Helper()
		done, err := s.Start(ctx, client.Stream, "inference-fixture-key", prompt, nil)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal("chat did not complete")
		}
		snapshot := s.Snapshot()
		last := snapshot.Turns[len(snapshot.Turns)-1]
		if snapshot.Active || last.State != ChatCompleted || last.Assistant != "fixture reply" || last.FinishReason != "stop" {
			t.Fatalf("unexpected chat result: %+v", snapshot)
		}
	}
	send(&chat, "hello")
	archivePath := filepath.Join(store.Directory, "chat.json")
	if err := SaveChatArchive(archivePath, selected.Endpoint, selected.Model, &chat); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(store.Directory, "providers.json"), archivePath} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "catalog-fixture-key") || strings.Contains(string(data), "inference-fixture-key") {
			t.Fatal("credential persisted")
		}
	}
	var restored ChatSession
	gotEndpoint, gotModel, err := restored.RestoreArchive(archivePath)
	if err != nil || gotEndpoint != selected.Endpoint || gotModel != selected.Model || !reflect.DeepEqual(restored.Snapshot(), chat.Snapshot()) {
		t.Fatalf("archive restore mismatch: %v", err)
	}
	if generations.Load() != 1 || catalogs.Load() != 1 {
		t.Fatal("restore made a network request")
	}
	send(&restored, "continue")
	if generations.Load() != 2 || catalogs.Load() != 1 {
		t.Fatal("unexpected total requests")
	}
}
