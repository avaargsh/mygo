package model

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestChatArchiveTransportRoundTrip(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("missing explicit request credential")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, streamText)
	}))
	defer server.Close()
	endpoint := server.URL + "/v1/chat/completions"
	client, err := NewClient(endpoint, "fixture-model")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var session ChatSession
	done, err := session.Start(ctx, client.Stream, "fixture-key", "hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	want := ChatSnapshot{Turns: []ChatTurn{{User: "hello", Assistant: "hello world", State: ChatCompleted, FinishReason: "stop"}}}
	if !reflect.DeepEqual(session.Snapshot(), want) {
		t.Fatalf("unexpected chat state: %+v", session.Snapshot())
	}
	path := filepath.Join(t.TempDir(), "chat.json")
	if err := SaveChatArchive(path, endpoint, "fixture-model", &session); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte("fixture-key")) {
		t.Fatal("archive unreadable or contains request credential")
	}
	var restored ChatSession
	gotEndpoint, gotModel, err := restored.RestoreArchive(path)
	if err != nil || gotEndpoint != endpoint || gotModel != "fixture-model" || !reflect.DeepEqual(restored.Snapshot(), want) || calls.Load() != 1 {
		t.Fatalf("restore changed state, binding or request count: %v", err)
	}
}

func TestChatArchiveInvalidPortPreservesData(t *testing.T) {
	const validEndpoint = "https://example.invalid/v1/chat/completions"
	var session = &ChatSession{turns: []ChatTurn{{User: "hello", Assistant: "reply", State: ChatCompleted, FinishReason: "stop"}}}
	path := filepath.Join(t.TempDir(), "chat.json")
	if err := SaveChatArchive(path, validEndpoint, "model", session); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"https://example.invalid:0/v1/chat/completions", "https://example.invalid:65536/v1/chat/completions", "https://example.invalid:/v1/chat/completions"} {
		t.Run(endpoint, func(t *testing.T) {
			if err := SaveChatArchive(path, endpoint, "model", session); err == nil {
				t.Fatal("invalid binding saved")
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, original) {
				t.Fatal("invalid save changed the previous archive")
			}
			var archive chatArchive
			if err := json.Unmarshal(original, &archive); err != nil {
				t.Fatal(err)
			}
			archive.Endpoint = endpoint
			invalid, err := json.Marshal(archive)
			if err != nil {
				t.Fatal(err)
			}
			badPath := filepath.Join(t.TempDir(), "invalid.json")
			if err := os.WriteFile(badPath, invalid, 0600); err != nil {
				t.Fatal(err)
			}
			var target ChatSession
			if _, _, err := target.RestoreArchive(badPath); err == nil || !reflect.DeepEqual(target.Snapshot(), ChatSnapshot{}) {
				t.Fatal("invalid binding restored or modified the session")
			}
		})
	}
}
