package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

func TestChatRetryDraftRequiresExplicitSend(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		switch n {
		case 1:
			http.Error(w, "private fixture error", http.StatusTooManyRequests)
		case 2:
			if r.Header.Get("Authorization") != "Bearer fresh-key" {
				t.Error("retry did not use newly entered credential")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"OK\"}}]}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		default:
			t.Error("unexpected extra request")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	s := closeFixture(t)
	defer s.closeChats()
	s.open("chat")
	ch := s.chatSession()
	ch.endpoint = server.URL + "/v1/chat/completions"
	ch.modelName, ch.draft = "local", "review this failed prompt"
	s.syncChatCredential(ch)
	ch.apiKey = "old-key"
	ch.searchExcerpt = &chatSearchExcerpt{source: "old evidence", text: "private old excerpt"}
	s.sendChat(ch)
	wait.Until(t, "failed generation", func() bool { return !ch.chat.Snapshot().Active })
	if requests.Load() != 1 || ch.chat.Snapshot().Failure.Kind != model.FailureRateLimit {
		t.Fatal("expected a failed request")
	}

	ch.draft = "keep unsent text"
	s.prepareChatRetry(ch)
	if ch.draft != "keep unsent text" {
		t.Fatal("retry preparation overwrote an unsent draft")
	}
	ch.draft = ""
	ch.searchExcerpt = &chatSearchExcerpt{source: "new evidence", text: "keep attachment"}
	s.prepareChatRetry(ch)
	if ch.searchExcerpt == nil || ch.draft != "" {
		t.Fatal("retry preparation overwrote an existing attachment")
	}
	ch.searchExcerpt = nil
	ch.confirmConnection = true
	s.prepareChatRetry(ch)
	if ch.draft != "" {
		t.Fatal("retry preparation ignored connection confirmation")
	}
	ch.confirmConnection = false
	ch.apiKey = "fresh-key"
	ch.archiveConfirm = true
	s.prepareChatRetry(ch)
	if ch.draft != "" || ch.apiKey != "fresh-key" || !ch.archiveConfirm {
		t.Fatal("retry preparation changed inputs during archive confirmation")
	}
	ch.archiveConfirm = false
	tt := ui.NewTester(s.view, 1000, 680)
	tt.Frame()
	if err := tt.Click("Prepare retry draft"); err != nil {
		t.Fatal(err)
	}
	if ch.draft != "review this failed prompt" || ch.apiKey != "fresh-key" || ch.searchExcerpt != nil || requests.Load() != 1 || ch.chat.Snapshot().Active {
		t.Fatal("retry preparation changed request state, discarded the fresh key, or restored an excerpt")
	}
	tt.Frame()
	if err := tt.Click("Send message"); err != nil {
		t.Fatal(err)
	}
	if ch.apiKey != "" {
		t.Fatal("accepted retry retained credential")
	}
	wait.Until(t, "explicit retry to finish", func() bool { return !ch.chat.Snapshot().Active })
	snapshot := ch.chat.Snapshot()
	if requests.Load() != 2 || len(snapshot.Turns) != 2 || snapshot.Turns[0].State != model.ChatFailed || snapshot.Turns[1].State != model.ChatCompleted {
		t.Fatal("explicit retry did not preserve failed history and complete a fresh request")
	}
}
