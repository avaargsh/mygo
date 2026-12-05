package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceChatReleaseMakesCapacityAndKeepsArchive(t *testing.T) {
	s := closeFixture(t)
	// Fill the existing named-session capacity. Each instance has a unique ID,
	// while the default Chat remains separately available.
	var target *core.ContentSession
	for i := 0; i < maxChatInstances; i++ {
		id := fmt.Sprintf("chat-instance-%08x000000000000000000000000", i+1)
		session, err := restoreContentSession(s.content, id)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			target = session
		}
	}
	ch := target.Value.(*chatViewSession)
	s.open(target.ID)
	ch.endpoint, ch.modelName = "https://example.invalid/v1/chat/completions", "fixture"
	ch.boundEndpoint, ch.boundModel = ch.endpoint, ch.modelName
	run, err := ch.chat.StartRunWithBudget(&s.modelRequests, t.Context(), func(_ context.Context, _ string, _ []model.Message, emit func(string) error) (model.Completion, error) {
		return model.Completion{Text: "saved reply", FinishReason: "stop"}, emit("saved reply")
	}, "", "saved prompt", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	s.recordChatRun(target.ID, run)
	wait.Until(t, "generation settles", func() bool { return !ch.chat.Snapshot().Active })
	ch.archiveConfirm = true
	s.saveChatArchive(ch)
	archivePath := s.chatArchivePath(ch)
	before, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	ch.apiKey = "ephemeral private key"

	tt := ui.NewTester(s.view, 1000, 680)
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}
	click("Close " + target.Title)
	click("Sessions")
	tt.Frame()
	click("Release " + target.Title)
	if s.content.Session(target.ID) != nil || len(s.content.SessionsForProvider("chat")) != maxChatInstances-1 {
		t.Fatal("release did not free exactly one named session")
	}
	if ch.apiKey != "" || len(ch.chat.Snapshot().Turns) != 0 || s.modelRequests.InUse() != 0 {
		t.Fatal("released session retained credential, transcript or admission slot")
	}
	if len(s.chatRuns) != 1 || s.chatRuns[0].run.Snapshot().State != model.ChatCompleted {
		t.Fatal("release erased settled diagnostic evidence")
	}
	got, err := os.ReadFile(archivePath)
	if err != nil || string(got) != string(before) {
		t.Fatal("release changed saved archive")
	}
	// Open saved history after freeing one slot. Reuse the identity, but create
	// a fresh idle session with no implicit archive load or connection.
	s.showChatHistory()
	s.openSavedChat(target.ID)
	reopened := s.content.Session(target.ID)
	if reopened == nil || reopened == target || len(s.content.SessionsForProvider("chat")) != maxChatInstances {
		t.Fatal("saved history could not reopen after release")
	}
	newChat := reopened.Value.(*chatViewSession)
	if len(newChat.chat.Snapshot().Turns) != 0 || newChat.apiKey != "" {
		t.Fatal("history reopened with live state")
	}
	s.loadChatArchive(newChat)
	if turns := newChat.chat.Snapshot().Turns; len(turns) != 1 || turns[0].Assistant != "saved reply" || !newChat.confirmConnection {
		t.Fatal("explicit archive restore failed")
	}
	// Close/release the same identity again and create a truly new named chat.
	snap := s.workspace.Snapshot()
	if err := s.workspace.Close(snap.ActivePane, snap.Panes[snap.ActivePane].ActiveTab); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	click("Release " + target.Title)
	s.newChat()
	if len(s.content.SessionsForProvider("chat")) != maxChatInstances || s.content.Session(target.ID) != nil {
		t.Fatal("new Chat could not use a released slot")
	}
}

func TestWorkspaceChatReleaseBlocksUnsavedAndMissingArchive(t *testing.T) {
	s := closeFixture(t)
	id := historyID
	target, err := restoreContentSession(s.content, id)
	if err != nil {
		t.Fatal(err)
	}
	ch := target.Value.(*chatViewSession)
	s.sidebar = panelSessions
	tt := ui.NewTester(s.view, 1000, 680)
	label := "Release " + target.Title
	blocked := func() {
		t.Helper()
		tt.Frame()
		button, ok := tt.Access(label)
		if !ok || !button.Disabled {
			t.Fatalf("unsafe release available: %+v", button)
		}
	}
	ch.draft = "unsent"
	blocked()
	ch.draft = ""
	ch.searchExcerpt = &chatSearchExcerpt{text: "private selected excerpt"}
	blocked()
	ch.searchExcerpt = nil
	completedCloseChat(t, ch)
	blocked()
	ch.archiveConfirm = true
	s.saveChatArchive(ch)
	path := s.chatArchivePath(ch)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	if s.content.Session(id) != target || len(ch.chat.Snapshot().Turns) != 1 {
		t.Fatal("release discarded the only copy of a conversation")
	}
	if err := os.WriteFile(path, []byte("corrupt archive"), 0600); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	if s.content.Session(id) != target {
		t.Fatal("release accepted corrupt archive")
	}
	// A different, valid archive with the same turn count is not enough.
	changed := strings.Replace(string(data), "private reply", "different reply", 1)
	if changed == string(data) {
		t.Fatal("fixture did not contain expected reply")
	}
	if err := os.WriteFile(path, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	if s.content.Session(id) != target || !strings.Contains(s.status, "does not match") {
		t.Fatal("release accepted a changed valid archive")
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	if s.content.Session(id) != nil {
		t.Fatal("repaired archive did not allow release")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(s.statePath), id+".json")); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceChatReleaseChecksAllTabReferencesAndStaleIdentity(t *testing.T) {
	s := closeFixture(t)
	session, err := restoreContentSession(s.content, historyID)
	if err != nil {
		t.Fatal(err)
	}
	s.open(session.ID)
	rootTab := s.workspace.Snapshot().Panes["root"].ActiveTab
	s.split(core.Horizontal)
	s.open(session.ID)
	snap := s.workspace.Snapshot()
	secondPane, secondTab := snap.ActivePane, snap.Panes[snap.ActivePane].ActiveTab
	// Both tabs are inactive but still refer to the same live Chat.
	s.open("home")
	if err := s.workspace.Focus("root"); err != nil {
		t.Fatal(err)
	}
	s.open("notes")
	if core.ResolveContentViews(s.workspace.Snapshot(), session.ID).TabReferences != 2 {
		t.Fatal("fixture did not create two references")
	}
	s.releaseNamedChat(session)
	if s.content.Session(session.ID) != session || !strings.Contains(s.status, "Close all") {
		t.Fatal("inactive tabs were treated as detached")
	}
	if err := s.workspace.Close("root", rootTab); err != nil {
		t.Fatal(err)
	}
	s.releaseNamedChat(session)
	if s.content.Session(session.ID) != session {
		t.Fatal("remaining reference did not prevent release")
	}
	if err := s.workspace.Close(secondPane, secondTab); err != nil {
		t.Fatal(err)
	}
	s.releaseNamedChat(session)
	if s.content.Session(session.ID) != nil {
		t.Fatal("fully detached empty session not released")
	}
	fresh, err := restoreContentSession(s.content, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.releaseNamedChat(session)
	if s.content.Session(session.ID) != fresh {
		t.Fatal("stale action removed a newly restored session")
	}
	s.open("chat")
	defaultSession := s.content.Session("chat")
	s.releaseNamedChat(defaultSession)
	if s.content.Session("chat") != defaultSession {
		t.Fatal("default Chat was evicted")
	}
}

func TestWorkspaceChatReleaseWaitsForWorkers(t *testing.T) {
	for _, kind := range []string{"generation", "probe", "discovery"} {
		t.Run(kind, func(t *testing.T) {
			s := closeFixture(t)
			session, err := restoreContentSession(s.content, historyID)
			if err != nil {
				t.Fatal(err)
			}
			ch := session.Value.(*chatViewSession)
			started := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				close(started)
				<-r.Context().Done()
			}))
			defer server.Close()
			defer s.closeChats()
			ch.endpoint, ch.modelName = server.URL+"/v1/chat/completions", "fixture"
			var settle func()
			switch kind {
			case "generation":
				ch.boundEndpoint, ch.boundModel = ch.endpoint, ch.modelName
				stopping, finish := make(chan struct{}), make(chan struct{})
				defer close(finish)
				run, err := ch.chat.StartRunWithBudget(&s.modelRequests, t.Context(), func(ctx context.Context, _ string, _ []model.Message, _ func(string) error) (model.Completion, error) {
					close(started)
					<-ctx.Done()
					close(stopping)
					<-finish
					return model.Completion{}, ctx.Err()
				}, "", "canceled prompt", "", nil)
				if err != nil {
					t.Fatal(err)
				}
				settle = func() {
					run.Cancel()
					wait.For(t, "generation stopping", stopping)
					s.releaseNamedChat(session)
					if s.content.Session(session.ID) != session || run.State() != model.ChatStopping || s.modelRequests.InUse() != 1 {
						t.Fatal("stopping generation freed session or budget")
					}
					// Return from controlled stream without double-closing a channel.
					finish <- struct{}{}
					wait.Until(t, "generation stopped", func() bool { return !ch.chat.Snapshot().Active })
					s.releaseNamedChat(session)
					if s.content.Session(session.ID) != session {
						t.Fatal("unarchived canceled turn was discarded")
					}
					ch.archiveConfirm = true
					s.saveChatArchive(ch)
				}
			case "probe":
				if err := ch.connectionTest.StartWithBudget(&s.modelRequests, t.Context(), ch.endpoint, ch.modelName, ""); err != nil {
					t.Fatal(err)
				}
				settle = func() {
					ch.connectionTest.Cancel()
					s.releaseNamedChat(session)
					if s.content.Session(session.ID) != session || !ch.connectionTest.Active() {
						t.Fatal("canceled but uncollected probe was evicted")
					}
					wait.Until(t, "probe drained", func() bool {
						ch.connectionTest.Poll(ch.endpoint, ch.modelName)
						return !ch.connectionTest.Active()
					})
				}
			case "discovery":
				if err := ch.providerPicker.discovery.Start(t.Context(), ch.endpoint, ""); err != nil {
					t.Fatal(err)
				}
				settle = func() {
					ch.providerPicker.discovery.Cancel()
					s.releaseNamedChat(session)
					if s.content.Session(session.ID) != session || !ch.providerPicker.discovery.Active() {
						t.Fatal("canceled but uncollected discovery was evicted")
					}
					wait.Until(t, "catalog drained", func() bool {
						ch.providerPicker.discovery.Poll()
						return !ch.providerPicker.discovery.Active()
					})
				}
			}
			wait.For(t, "worker starts", started)
			s.releaseNamedChat(session)
			if s.content.Session(session.ID) != session || !strings.Contains(s.status, "Wait for model requests") {
				t.Fatal("active worker was released")
			}
			settle()
			s.releaseNamedChat(session)
			if s.content.Session(session.ID) != nil || s.modelRequests.InUse() != 0 {
				t.Fatal("settled and saved session could not release")
			}
		})
	}
}
