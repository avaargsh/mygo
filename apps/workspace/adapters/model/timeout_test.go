package model

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func TestModelTransportPreservesTimeout(t *testing.T) {
	for _, tc := range []struct {
		name          string
		stream, flush bool
	}{
		{"stream headers", true, false},
		{"stream body", true, true},
		{"complete headers", false, false},
		{"complete body", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if tc.flush {
					if tc.stream {
						w.Header().Set("Content-Type", "text/event-stream")
						fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"partial\"}}]}\n\n")
					} else {
						fmt.Fprint(w, "{")
					}
					w.(http.Flusher).Flush()
				}
				<-r.Context().Done()
			}))
			defer server.Close()
			client, err := NewClient(server.URL+"/v1/chat/completions", "local")
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			client.http.Timeout = 250 * time.Millisecond
			messages := []Message{{Role: "user", Content: "hello"}}
			var result Completion
			var partial string
			if tc.stream {
				result, err = client.Stream(context.Background(), "", messages, func(delta string) error { partial += delta; return nil })
			} else {
				result, err = client.Complete(context.Background(), "", messages)
			}
			if result != (Completion{}) || err != context.DeadlineExceeded {
				t.Fatalf("expected sanitized timeout and no completion, got %+v, %v", result, err)
			}
			if tc.stream && tc.flush && partial != "partial" {
				t.Fatalf("partial reply lost: %q", partial)
			}
		})
	}
}

func TestChatDeadlineIsFailureAndRetryExcludesPartial(t *testing.T) {
	var chat ChatSession
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	done, err := chat.Start(ctx, func(ctx context.Context, _ string, _ []Message, emit func(string) error) (Completion, error) {
		if err := emit("partial"); err != nil {
			return Completion{}, err
		}
		<-ctx.Done()
		return Completion{}, ctx.Err()
	}, "", "timed-out prompt", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	snapshot := chat.Snapshot()
	if snapshot.Active || snapshot.Turns[0].State != ChatFailed || snapshot.Turns[0].Assistant != "partial" || snapshot.FailureHint != "Model request timed out. Check the server and try again." {
		t.Fatalf("timeout misclassified: %+v", snapshot)
	}
	done, err = chat.Start(context.Background(), func(_ context.Context, _ string, messages []Message, emit func(string) error) (Completion, error) {
		if !reflect.DeepEqual(messages, []Message{{Role: "user", Content: "retry"}}) {
			return Completion{}, errors.New("timed-out history resent")
		}
		return Completion{Text: "ok", FinishReason: "stop"}, emit("ok")
	}, "", "retry", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	snapshot = chat.Snapshot()
	if snapshot.Active || snapshot.FailureHint != "" || snapshot.Turns[1].State != ChatCompleted {
		t.Fatalf("retry failed: %+v", snapshot)
	}
}

func TestChatExplicitCancelRemainsCanceled(t *testing.T) {
	var chat ChatSession
	entered := make(chan struct{})
	done, err := chat.Start(context.Background(), func(ctx context.Context, _ string, _ []Message, _ func(string) error) (Completion, error) {
		close(entered)
		<-ctx.Done()
		return Completion{}, ctx.Err()
	}, "", "cancel", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	if !chat.Cancel() {
		t.Fatal("cancel rejected")
	}
	<-done
	snapshot := chat.Snapshot()
	if snapshot.Active || snapshot.Turns[0].State != ChatCanceled || snapshot.FailureHint != "" {
		t.Fatalf("explicit cancel misclassified: %+v", snapshot)
	}
}

func TestChatTransportTimeoutHint(t *testing.T) {
	var chat ChatSession
	done, err := chat.Start(context.Background(), func(context.Context, string, []Message, func(string) error) (Completion, error) {
		return Completion{}, context.DeadlineExceeded
	}, "", "timeout", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	snapshot := chat.Snapshot()
	if snapshot.Active || snapshot.Turns[0].State != ChatFailed || snapshot.FailureHint != "Model request timed out. Check the server and try again." {
		t.Fatalf("transport timeout misclassified: %+v", snapshot)
	}
}
