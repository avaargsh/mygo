package main

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/internal/wait"
)

func TestWorkspaceRequestBudgetPreservesDeniedInputs(t *testing.T) {
	s := closeFixture(t)
	defer s.closeChats()
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		wait.Until(t, "all fixture workers to exit", func() bool { return s.modelRequests.InUse() == 0 })
	}()
	var occupied [model.MaxConcurrentModelRequests]model.ChatSession
	for i := range occupied {
		_, err := occupied[i].StartRunWithBudget(&s.modelRequests, ctx, func(ctx context.Context, _ string, _ []model.Message, _ func(string) error) (model.Completion, error) {
			<-ctx.Done()
			return model.Completion{}, ctx.Err()
		}, "", "fixture", "", nil)
		if err != nil {
			t.Fatal(err)
		}
	}

	s.open("chat")
	ch := s.chatSession()
	ch.endpoint, ch.modelName = "https://example.invalid/v1/chat/completions", "local"
	ch.draft, ch.apiKey = "keep draft", "keep-key"
	ch.searchExcerpt = &chatSearchExcerpt{source: "fixture", text: "keep excerpt"}
	s.syncChatCredential(ch)
	ch.archiveConfirm = true
	s.sendChat(ch)
	if !strings.Contains(s.status, model.ErrModelRequestLimit.Error()) || ch.draft != "keep draft" || ch.apiKey != "keep-key" || ch.searchExcerpt == nil || !ch.archiveConfirm || ch.boundEndpoint != "" || len(s.chatRuns) != 0 || ch.chat.Snapshot().Active {
		t.Fatal("rejected Chat consumed input or created a run")
	}
	s.startModelInferenceTest(ch)
	if !strings.Contains(s.status, model.ErrModelRequestLimit.Error()) || ch.apiKey != "keep-key" || ch.connectionTest.Active() || ch.connectionTest.Snapshot().State != model.ConnectionTestIdle {
		t.Fatal("rejected probe consumed credential or changed evidence")
	}
	if s.modelRequests.InUse() != model.MaxConcurrentModelRequests {
		t.Fatal("rejected request changed admission count")
	}
}
