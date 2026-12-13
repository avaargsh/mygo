package model

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestRetryDraftRequiresExplicitSend(t *testing.T) {
	var chat ChatSession
	calls := 0
	stream := func(_ context.Context, key string, messages []Message, emit func(string) error) (Completion, error) {
		calls++
		switch calls {
		case 1:
			if err := emit("prior reply"); err != nil {
				return Completion{}, err
			}
			return Completion{Text: "prior reply", FinishReason: "stop"}, nil
		case 2:
			if key != "old-key" || len(messages) != 3 {
				return Completion{}, errors.New("unexpected initial request")
			}
			if err := emit("partial failed reply"); err != nil {
				return Completion{}, err
			}
			return Completion{}, modelHTTPStatusError(429)
		case 3:
			want := []Message{{Role: "user", Content: "prior question"}, {Role: "assistant", Content: "prior reply"}, {Role: "user", Content: "retry question"}}
			if key != "new-key" || !reflect.DeepEqual(messages, want) {
				return Completion{}, errors.New("retry reused old evidence or credential")
			}
			if err := emit("recovered"); err != nil {
				return Completion{}, err
			}
			return Completion{Text: "recovered", FinishReason: "stop"}, nil
		default:
			return Completion{}, errors.New("unexpected request")
		}
	}
	run, err := chat.StartRun(context.Background(), stream, "", "prior question", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-run.done
	run, err = chat.StartRun(context.Background(), stream, "old-key", "retry question", "private old excerpt", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-run.done
	before := chat.Snapshot()
	old := run.Snapshot()
	if old.State != ChatFailed || old.Failure.Kind != FailureRateLimit {
		t.Fatalf("unexpected initial failure: %+v", old)
	}
	prompt, ok := chat.RetryDraft()
	if !ok || prompt != "retry question" || calls != 2 || !reflect.DeepEqual(before, chat.Snapshot()) {
		t.Fatal("draft preparation dispatched a request or mutated evidence")
	}
	next, err := chat.StartRun(context.Background(), stream, "new-key", prompt, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-next.done
	if next.State() != ChatCompleted || calls != 3 || run.Snapshot() != old {
		t.Fatal("explicit retry failed or modified earlier run")
	}
	if _, ok := chat.RetryDraft(); ok {
		t.Fatal("completed turn offered as retry")
	}
}

func TestRetryDraftRejectsNonLiveFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		chat *ChatSession
	}{
		{name: "empty", chat: &ChatSession{}},
		{name: "archived failure", chat: &ChatSession{turns: []ChatTurn{{User: "archived", State: ChatFailed}}}},
		{name: "canceled", chat: &ChatSession{turns: []ChatTurn{{User: "canceled", State: ChatCanceled}}}},
		{name: "completed", chat: &ChatSession{turns: []ChatTurn{{User: "completed", State: ChatCompleted}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if prompt, ok := tc.chat.RetryDraft(); ok || prompt != "" {
				t.Fatal("ineligible retry draft offered")
			}
		})
	}
	var chat ChatSession
	run, err := chat.StartRun(context.Background(), func(ctx context.Context, _ string, _ []Message, _ func(string) error) (Completion, error) {
		<-ctx.Done()
		return Completion{}, ctx.Err()
	}, "", "active", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := chat.RetryDraft(); ok {
		t.Error("active generation offered as retry")
	}
	run.Cancel()
	<-run.done
	if _, ok := chat.RetryDraft(); ok {
		t.Error("canceled generation offered as retry")
	}
	if err := chat.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, ok := chat.RetryDraft(); ok {
		t.Fatal("cleared generation offered as retry")
	}
}
