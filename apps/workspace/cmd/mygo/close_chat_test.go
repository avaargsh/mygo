package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/internal/wait"
)

func completedCloseChat(t *testing.T, ch *chatViewSession) {
	t.Helper()
	ch.endpoint, ch.modelName = "https://example.invalid/v1/chat/completions", "fixture"
	ch.boundEndpoint, ch.boundModel = ch.endpoint, ch.modelName
	done, err := ch.chat.Start(t.Context(), func(_ context.Context, _ string, _ []model.Message, emit func(string) error) (model.Completion, error) {
		return model.Completion{Text: "private reply", FinishReason: "stop"}, emit("private reply")
	}, "", "private prompt", nil)
	if err != nil {
		t.Fatal(err)
	}
	wait.For(t, "chat completion", done)
}

func TestWorkspaceCloseProtectsChatOnly(t *testing.T) {
	for _, kind := range []string{"draft", "excerpt", "conversation", "active"} {
		t.Run(kind, func(t *testing.T) {
			s := closeFixture(t)
			s.open("chat")
			ch := s.chatSession()
			s.save()
			var activeDone <-chan struct{}
			switch kind {
			case "draft":
				ch.draft = "private draft"
			case "excerpt":
				ch.searchExcerpt = &chatSearchExcerpt{text: "private excerpt"}
			case "conversation":
				completedCloseChat(t, ch)
			case "active":
				done, err := ch.chat.Start(t.Context(), func(ctx context.Context, _ string, _ []model.Message, _ func(string) error) (model.Completion, error) {
					<-ctx.Done()
					return model.Completion{}, ctx.Err()
				}, "", "private request", nil)
				if err != nil {
					t.Fatal(err)
				}
				activeDone = done
				defer func() {
					ch.chat.Cancel()
					wait.For(t, "generation to stop", done)
				}()
			}
			ch.apiKey = "private credential"
			before := ch.chat.Snapshot()
			beforeDraft, beforeExcerpt := ch.draft, ch.searchExcerpt
			calls := 0
			choose := func(button int, err error) func(mygo.MessageOptions) (mygo.MessageResult, error) {
				return func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
					calls++
					if len(opts.Buttons) != 2 || opts.DefaultButton != 1 || opts.CancelButton != 1 ||
						opts.Buttons[1] != "Cancel" || len(opts.DestructiveButtons) != 1 || opts.DestructiveButtons[0] != 0 ||
						!strings.Contains(strings.ToLower(opts.Message), "chat") ||
						!strings.Contains(opts.Detail, "draft") || !strings.Contains(opts.Detail, "archive") {
						t.Fatalf("unsafe chat-only close dialog: %+v", opts)
					}
					if strings.Contains(opts.Message+opts.Detail, "private ") {
						t.Fatal("close dialog exposed chat data or credential")
					}
					return mygo.MessageResult{Button: button}, err
				}
			}
			if s.confirmClose(choose(1, nil)) || s.confirmClose(choose(-1, nil)) ||
				s.confirmClose(choose(0, errors.New("no dialog"))) || !s.confirmClose(choose(0, nil)) || calls != 4 {
				t.Fatalf("chat close decision incorrect: %d dialogs", calls)
			}
			after := ch.chat.Snapshot()
			if ch.draft != beforeDraft || ch.searchExcerpt != beforeExcerpt || ch.apiKey != "private credential" ||
				len(after.Turns) != len(before.Turns) || after.Active != before.Active || s.dirty {
				t.Fatal("confirmation changed retained live chat or layout")
			}
			if _, err := os.Stat(s.chatArchivePath(ch)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("close silently created a chat archive: %v", err)
			}
			// Only the actual window-closed callback requests cancellation.
			s.closeContent()
			if activeDone != nil {
				wait.For(t, "accepted close cancels generation", activeDone)
				if ch.chat.Snapshot().Active || ch.chat.Snapshot().Turns[0].State != model.ChatCanceled {
					t.Fatal("accepted close did not cancel the active run")
				}
			}
			if ch.apiKey != "" || ch.searchExcerpt != nil {
				t.Fatal("closing retained request-local data")
			}
		})
	}
}

func TestWorkspaceCloseChatArchiveTracksExplicitSaveAndLoad(t *testing.T) {
	s := closeFixture(t)
	s.open("chat")
	ch := s.chatSession()
	s.save()
	noPrompt := func(mygo.MessageOptions) (mygo.MessageResult, error) {
		t.Fatal("clean chat prompted")
		return mygo.MessageResult{}, nil
	}
	cancelPrompt := func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
		if !strings.Contains(strings.ToLower(opts.Message), "chat") {
			t.Fatalf("missing chat loss warning: %+v", opts)
		}
		return mygo.MessageResult{Button: opts.CancelButton}, nil
	}
	ch.apiKey = "credential only"
	if !s.confirmClose(noPrompt) {
		t.Fatal("credential-only close was blocked")
	}
	ch.apiKey = ""
	completedCloseChat(t, ch)
	if s.confirmClose(cancelPrompt) {
		t.Fatal("unarchived conversation closed")
	}
	// A failed write must not be mistaken for an archive.
	path := s.chatArchivePath(ch)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	ch.archiveConfirm = true
	s.saveChatArchive(ch)
	if s.confirmClose(cancelPrompt) {
		t.Fatal("failed archive save cleared the warning")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	ch.archiveConfirm = true
	s.saveChatArchive(ch)
	data, err := os.ReadFile(path)
	if err != nil || !s.confirmClose(noPrompt) {
		t.Fatalf("successful archive did not clear warning: %v", err)
	}
	s.clearChat(ch)
	s.loadChatArchive(ch)
	if !ch.confirmConnection || !s.confirmClose(noPrompt) {
		t.Fatal("explicitly restored archive was treated as unsaved")
	}
	ch.confirmConnection = false
	completedCloseChat(t, ch)
	if s.confirmClose(cancelPrompt) {
		t.Fatal("new turn after archive load did not prompt")
	}
	ch.archiveConfirm = true
	s.saveChatArchive(ch)
	if !s.confirmClose(noPrompt) {
		t.Fatal("second explicit archive did not clear warning")
	}
	ch.draft = "new unsent input"
	if s.confirmClose(cancelPrompt) {
		t.Fatal("archived conversation masked an unsent draft")
	}
	s.clearChat(ch)
	if !s.confirmClose(noPrompt) {
		t.Fatal("explicitly cleared conversation prompted")
	}
	completedCloseChat(t, ch)
	if s.confirmClose(cancelPrompt) {
		t.Fatal("clearing and starting a shorter conversation reused the old archive count")
	}
	if len(data) == 0 {
		t.Fatal("empty archive")
	}
}

func TestWorkspaceCloseMixedAndHiddenChat(t *testing.T) {
	h, err := newWorkspaceHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	original := h.current
	original.open("chat")
	original.newChat()
	pane := original.workspace.Snapshot().Panes["pane-root"]
	var named *chatViewSession
	for _, tab := range pane.Tabs {
		if tab.ID == pane.ActiveTab {
			named = original.content.Session(tab.SessionID).Value.(*chatViewSession)
		}
	}
	if named == nil || chatIdentity(named) == "chat" {
		t.Fatal("missing named chat")
	}
	named.draft = "private hidden draft"
	named.searchExcerpt = &chatSearchExcerpt{text: "private hidden excerpt"}
	if err := original.workspace.Close("pane-root", pane.ActiveTab); err != nil {
		t.Fatal(err)
	}
	original.save()
	h.newName = "Research"
	h.createWorkspace()
	if h.current == original || h.chooserErr != "" {
		t.Fatalf("switch: %s", h.chooserErr)
	}
	h.current.save()
	calls := 0
	if h.confirmClose(func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
		calls++
		if !strings.Contains(opts.Message, "Default") || len(opts.Buttons) != 2 {
			t.Fatalf("wrong workspace or dialog: %+v", opts)
		}
		return mygo.MessageResult{Button: opts.CancelButton}, nil
	}) || calls != 1 {
		t.Fatal("hidden named chat did not protect window from close")
	}
	if named.draft != "private hidden draft" || named.searchExcerpt == nil {
		t.Fatal("cancel discarded hidden content")
	}
	h.selectWorkspace(original.profile)
	original.open("notes")
	original.note().Text = "save this note"
	if h.confirmClose(func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
		return mygo.MessageResult{Button: opts.CancelButton}, nil
	}) || !original.note().Dirty() || named.draft != "private hidden draft" {
		t.Fatal("mixed cancellation lost unsaved content")
	}
	originalPath := original.statePath
	original.statePath = filepath.Join(t.TempDir(), "missing", "state.json")
	if h.confirmClose(func(mygo.MessageOptions) (mygo.MessageResult, error) {
		return mygo.MessageResult{Button: closeSave}, nil
	}) || !original.dirty || named.draft != "private hidden draft" {
		t.Fatal("mixed close allowed exit after layout save failed")
	}
	original.statePath = originalPath
	if !h.confirmClose(func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
		if len(opts.Buttons) != 3 || opts.DefaultButton != closeCancel || opts.CancelButton != closeCancel ||
			!strings.Contains(opts.Buttons[closeSave], "Discard Chat") || len(opts.DestructiveButtons) != 2 {
			t.Fatalf("mixed close hid chat loss: %+v", opts)
		}
		return mygo.MessageResult{Button: closeSave}, nil
	}) {
		t.Fatal("explicit mixed save/discard was blocked")
	}
	if data, err := os.ReadFile(filepath.Join(filepath.Dir(original.statePath), "notes.md")); err != nil || string(data) != "save this note" {
		t.Fatalf("note not saved: %v", err)
	}
	if _, err := os.Stat(original.chatArchivePath(named)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mixed close wrote an implicit archive: %v", err)
	}
}
