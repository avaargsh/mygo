package main

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
)

func providerFixture(t *testing.T) (model.WorkspaceProviderStore, model.ProviderProfile) {
	t.Helper()
	store := model.WorkspaceProviderStore{Directory: t.TempDir()}
	p := model.ProviderProfile{ID: "local", Name: "Local", Endpoint: "http://127.0.0.1:8000/v1/chat/completions", Model: "qwen"}
	if _, err := store.Put(p, true); err != nil {
		t.Fatal(err)
	}
	return store, p
}

func TestSelectProviderClearsCredentialAndPreservesDraft(t *testing.T) {
	store, p := providerFixture(t)
	ch := &chatViewSession{endpoint: "https://old.invalid/v1/chat/completions", modelName: "old", apiKey: "old-key", draft: "draft", searchExcerpt: &chatSearchExcerpt{text: "reference"}}
	if err := selectChatProvider(ch, store, p); err != nil {
		t.Fatal(err)
	}
	if ch.endpoint != p.Endpoint || ch.modelName != p.Model || ch.apiKey != "" || ch.draft != "draft" || ch.searchExcerpt == nil || ch.searchExcerpt.text != "reference" {
		t.Fatal("selection did not preserve draft or clear old credential")
	}
	if ch.chat.Snapshot().Active || len(ch.chat.Snapshot().Turns) != 0 || ch.boundEndpoint != "" {
		t.Fatal("selection started or bound a conversation")
	}
}

func TestSelectProviderRejectsStaleAndMissingProfile(t *testing.T) {
	store, p := providerFixture(t)
	ch := &chatViewSession{endpoint: "original", modelName: "original", apiKey: "original"}
	updated := p
	updated.Model = "changed"
	if _, err := store.Put(updated, false); err != nil {
		t.Fatal(err)
	}
	if err := selectChatProvider(ch, store, p); err == nil {
		t.Fatal("stale selection accepted")
	}
	if _, err := store.Remove(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := selectChatProvider(ch, store, updated); err == nil {
		t.Fatal("deleted selection accepted")
	}
	if ch.endpoint != "original" || ch.modelName != "original" || ch.apiKey != "original" {
		t.Fatal("rejected selection changed connection")
	}
}

func TestSelectProviderRejectsBoundAndRunningChat(t *testing.T) {
	store, p := providerFixture(t)
	ch := &chatViewSession{boundEndpoint: "bound"}
	if err := selectChatProvider(ch, store, p); err == nil {
		t.Fatal("bound chat changed model")
	}
	ch.boundEndpoint, ch.confirmConnection = "", true
	if err := selectChatProvider(ch, store, p); err == nil {
		t.Fatal("unconfirmed restored chat changed model")
	}
	ch.confirmConnection = false
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done, err := ch.chat.Start(ctx, func(ctx context.Context, _ string, _ []model.Message, _ func(string) error) (model.Completion, error) {
		<-ctx.Done()
		return model.Completion{}, ctx.Err()
	}, "", "prompt", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := selectChatProvider(ch, store, p); err == nil {
		t.Fatal("active chat changed model")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not exit")
	}
	if err := selectChatProvider(ch, store, p); err == nil {
		t.Fatal("existing history changed model")
	}
}

// A request action may arrive before the next render after an endpoint edit.
func TestSendChatRejectsCredentialFromPreviousBinding(t *testing.T) {
	ch := &chatViewSession{
		endpoint:  "https://old.invalid/v1/chat/completions",
		modelName: "old",
		draft:     "keep draft",
	}
	s := &shell{}
	s.syncChatCredential(ch)
	ch.apiKey = "old-key"
	ch.endpoint = "https://new.invalid/v1/chat/completions"
	s.sendChat(ch)
	if ch.apiKey != "" || ch.draft != "keep draft" || ch.chat.Snapshot().Active ||
		len(ch.chat.Snapshot().Turns) != 0 || ch.boundEndpoint != "" {
		t.Fatal("changed binding accepted a stale credential or modified the conversation")
	}
	if s.status != "Model connection changed; re-enter its API key if required" {
		t.Fatal("missing explicit credential re-entry guidance")
	}
}
