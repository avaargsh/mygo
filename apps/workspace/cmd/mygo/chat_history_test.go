package main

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

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

const historyID = "chat-instance-1234567890abcdef1234567890abcdef"
const historyOpenLabel = "Open saved Chat 1234567890abcdef1234567890abcdef"

func TestWorkspaceChatHistoryRecoversClosedArchiveAfterRestart(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct {
			Messages []model.Message `json:"messages"`
		}
		expected := []model.Message{
			{Role: "user", Content: "private archived prompt"},
			{Role: "assistant", Content: "private archived reply"},
			{Role: "user", Content: "follow up"},
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !reflect.DeepEqual(body.Messages, expected) || r.Header.Get("Authorization") != "" {
			t.Error("follow-up request did not contain exactly the explicitly restored history and prompt")
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"history follow-up reply\"}}]}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()

	dir := t.TempDir()
	h, err := newWorkspaceHost(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := h.current
	session, err := restoreContentSession(s.content, historyID)
	if err != nil {
		t.Fatal(err)
	}
	s.open(historyID)
	ch := session.Value.(*chatViewSession)
	ch.endpoint, ch.modelName = server.URL+"/v1/chat/completions", "history-model"
	ch.boundEndpoint, ch.boundModel = ch.endpoint, ch.modelName
	done, err := ch.chat.Start(t.Context(), func(_ context.Context, _ string, _ []model.Message, emit func(string) error) (model.Completion, error) {
		return model.Completion{Text: "private archived reply", FinishReason: "stop"}, emit("private archived reply")
	}, "", "private archived prompt", nil)
	if err != nil {
		t.Fatal(err)
	}
	wait.For(t, "seed history", done)
	ch.archiveConfirm = true
	s.saveChatArchive(ch)
	archiveBefore, err := os.ReadFile(s.chatArchivePath(ch))
	if err != nil {
		t.Fatal(err)
	}
	// Actual closed tab and saved layout with no reference to this session.
	tt := ui.NewTester(h.view, 1000, 680)
	if err := tt.Click("Close " + session.Title); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Save workspace"); err != nil {
		t.Fatal(err)
	}
	other, err := h.catalog.Create("Other")
	if err != nil {
		t.Fatal(err)
	}
	otherDir, err := h.catalog.Directory(other.ID)
	if err != nil {
		t.Fatal(err)
	}
	const otherID = "chat-instance-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := os.WriteFile(filepath.Join(otherDir, otherID+".json"), archiveBefore, 0600); err != nil {
		t.Fatal(err)
	}

	h, err = newWorkspaceHost(dir)
	if err != nil {
		t.Fatal(err)
	}
	s = h.current
	if s.content.Session(historyID) != nil || calls.Load() != 0 {
		t.Fatal("restart auto-opened or sent archived chat")
	}
	tt = ui.NewTester(h.view, 1000, 680)
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}
	click("Chat history")
	tt.Frame()
	if _, ok := tt.Access("Open saved Chat aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); ok {
		t.Fatal("history exposed another workspace")
	}
	if _, ok := tt.Access("private archived prompt"); ok {
		t.Fatal("history read or displayed private archive text before loading")
	}
	click(historyOpenLabel)
	ch = s.content.Session(historyID).Value.(*chatViewSession)
	if len(ch.chat.Snapshot().Turns) != 0 || ch.confirmConnection || calls.Load() != 0 {
		t.Fatal("opening a saved tab auto-loaded an archive or sent a request")
	}
	// Chat uses one bounded scrolling viewport; scroll to real controls.
	tt.Frame()
	anchor, ok := tt.Access("Chat content")
	if !ok {
		t.Fatal("missing restored Chat viewport")
	}
	x, y := anchor.Bounds.X+10, anchor.Bounds.Y+20
	walk := func(label string) {
		t.Helper()
		tt.Scroll(x, y, 0, -10000)
		for i := 0; i < 80; i++ {
			tt.Frame()
			n, ok := tt.Access(label)
			if ok && !n.Offscreen && n.Bounds.H >= 16 && tt.Click(label) == nil {
				return
			}
			tt.Scroll(x, y, 0, 32)
		}
		t.Fatalf("unreachable restored Chat control %q", label)
	}
	walk("Load chat archive")
	state := ch.chat.Snapshot()
	if len(state.Turns) != 1 || state.Turns[0].Assistant != "private archived reply" || !ch.confirmConnection || ch.apiKey != "" || ch.draft != "" || calls.Load() != 0 {
		t.Fatal("explicit load did not safely restore conversation")
	}
	ch.draft = "follow up"
	s.sendChat(ch)
	if calls.Load() != 0 || ch.draft != "follow up" || ch.chat.Snapshot().Active {
		t.Fatal("restored chat could send without confirmation")
	}
	// Reopening history while occupied must show the same retained session,
	// even if the user is focused on a different pane.
	click("Split right")
	click("Chat history")
	click(historyOpenLabel)
	if s.content.Session(historyID).Value != ch || ch.draft != "follow up" || len(ch.chat.Snapshot().Turns) != 1 {
		t.Fatal("history reopened and replaced occupied chat")
	}
	var references int
	snapshot := s.workspace.Snapshot()
	for _, pane := range snapshot.Panes {
		for _, tab := range pane.Tabs {
			if tab.SessionID == historyID {
				references++
			}
		}
	}
	if references != 1 || snapshot.ActivePane != "pane-root" {
		t.Fatal("history created a duplicate tab instead of focusing it")
	}
	tt.Frame()
	anchor, ok = tt.Access("Chat content")
	if !ok {
		t.Fatal("missing Chat viewport after focusing history")
	}
	x, y = anchor.Bounds.X+10, anchor.Bounds.Y+20
	walk("Confirm restored model")
	walk("Send message")
	wait.Until(t, "actual follow-up response", func() bool {
		state := ch.chat.Snapshot()
		return !state.Active && len(state.Turns) == 2
	})
	if calls.Load() != 1 || ch.chat.Snapshot().Turns[1].Assistant != "history follow-up reply" {
		t.Fatal("explicitly confirmed history follow-up failed")
	}
	data, err := os.ReadFile(s.chatArchivePath(ch))
	if err != nil || string(data) != string(archiveBefore) {
		t.Fatal("opening or sending silently rewrote the archive")
	}
}

func TestWorkspaceChatHistoryListsOnlySafeNamesAndHandlesStaleFiles(t *testing.T) {
	s := closeFixture(t)
	dir := filepath.Dir(s.statePath)
	for _, name := range []string{"chat.json", historyID + ".json", "chat-instance-short.json", strings.ToUpper(historyID) + ".json", "notes.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("not a validated archive"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const folderID = "chat-instance-ffffffffffffffffffffffffffffffff"
	if err := os.Mkdir(filepath.Join(dir, folderID+".json"), 0700); err != nil {
		t.Fatal(err)
	}
	const linkID = "chat-instance-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := os.Symlink(filepath.Join(dir, "chat.json"), filepath.Join(dir, linkID+".json")); err != nil {
		t.Logf("symlink unavailable: %v", err)
	}
	tt := ui.NewTester(s.view, 1000, 680)
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}
	click("Chat history")
	tt.Frame()
	for _, label := range []string{"Open saved Chat short", "Open saved Chat ffffffffffffffffffffffffffffffff", "Open saved Chat bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"} {
		if _, ok := tt.Access(label); ok {
			t.Fatalf("unsafe history name exposed: %q", label)
		}
	}
	if err := os.Remove(filepath.Join(dir, historyID+".json")); err != nil {
		t.Fatal(err)
	}
	click(historyOpenLabel)
	if s.content.Session(historyID) != nil {
		t.Fatal("stale archive created a chat session")
	}
	click("Refresh chat history")
	tt.Frame()
	if _, ok := tt.Access(historyOpenLabel); ok {
		t.Fatal("refresh retained removed archive")
	}
	click("Open saved Chat")
	ch := s.chatSession()
	s.loadChatArchive(ch)
	if len(ch.chat.Snapshot().Turns) != 0 || ch.confirmConnection || !strings.Contains(s.status, "Chat archive load failed") {
		t.Fatal("corrupt archive was loaded")
	}
}

func TestWorkspaceChatHistoryPagesWithoutAllocatingSessions(t *testing.T) {
	s := closeFixture(t)
	dir := filepath.Dir(s.statePath)
	for i := 0; i < 23; i++ {
		id := fmt.Sprintf("chat-instance-%032x", i+1)
		path := filepath.Join(dir, id+".json")
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		stamp := time.Unix(int64(1000+i), 0)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	tt := ui.NewTester(s.view, 1000, 680)
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}
	click("Chat history")
	click("Next archive page")
	click("Next archive page")
	tt.Frame()
	label := fmt.Sprintf("Open saved Chat %032x", 1)
	if _, ok := tt.Access(label); !ok {
		t.Fatal("oldest archive unreachable")
	}
	if len(s.content.SessionsForProvider("chat")) != 0 {
		t.Fatal("listing archives allocated live chats")
	}
	click(label)
	if s.content.Session(fmt.Sprintf("chat-instance-%032x", 1)) == nil || len(s.content.SessionsForProvider("chat")) != 1 {
		t.Fatal("opening archive did not allocate exactly one session")
	}
}

func TestWorkspaceChatHistoryLiveLimitAndDirectoryReplacement(t *testing.T) {
	s := closeFixture(t)
	dir := filepath.Dir(s.statePath)
	if err := os.WriteFile(filepath.Join(dir, historyID+".json"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxChatInstances; i++ {
		id := fmt.Sprintf("chat-instance-%032x", i+1)
		if _, err := restoreContentSession(s.content, id); err != nil {
			t.Fatal(err)
		}
	}
	s.showChatHistory()
	if len(s.chatHistory.entries) != 1 {
		t.Fatal("live limit hid an existing archive")
	}
	s.openSavedChat(historyID)
	if !s.chatHistory.open || !strings.Contains(s.chatHistory.err, "limit reached") || s.content.Session(historyID) != nil ||
		len(s.content.SessionsForProvider("chat")) != maxChatInstances {
		t.Fatal("opening archive exceeded live limit or hid the error")
	}
	// Test a real named workspace path replaced by a symlink to another
	// workspace; inventory, direct open and explicit load must all fail.
	h, err := newWorkspaceHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h.newName = "Research"
	h.createWorkspace()
	other := h.current
	other.open("chat")
	ch := other.chatSession()
	completedCloseChat(t, ch)
	ch.archiveConfirm = true
	other.saveChatArchive(ch)
	archive, err := os.ReadFile(other.chatArchivePath(ch))
	if err != nil {
		t.Fatal(err)
	}
	other.clearChat(ch)
	otherDir := filepath.Dir(other.statePath)
	foreign := t.TempDir()
	for _, name := range []string{historyID + ".json", "chat.json"} {
		if err := os.WriteFile(filepath.Join(foreign, name), archive, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(otherDir, otherDir+".original"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.Remove(otherDir)
		_ = os.Rename(otherDir+".original", otherDir)
	}()
	if err := os.Symlink(foreign, otherDir); err != nil {
		t.Logf("directory links unavailable: %v", err)
		return
	}
	other.showChatHistory()
	if len(other.chatHistory.entries) != 0 || other.chatHistory.err == "" {
		t.Fatal("history followed replaced workspace directory")
	}
	other.openSavedChat(historyID)
	if other.content.Session(historyID) != nil {
		t.Fatal("open followed replaced workspace directory")
	}
	other.loadChatArchive(ch)
	if len(ch.chat.Snapshot().Turns) != 0 || !strings.Contains(other.status, "Chat archive load failed") {
		t.Fatal("load followed replaced directory")
	}
	completedCloseChat(t, ch)
	completedCloseChat(t, ch)
	ch.archiveConfirm = true
	other.saveChatArchive(ch)
	got, err := os.ReadFile(filepath.Join(foreign, "chat.json"))
	if err != nil || string(got) != string(archive) || !strings.Contains(other.status, "Chat archive save failed") {
		t.Fatal("save changed the foreign archive through the replaced directory")
	}
}

func TestChatHistoryDirectoryLimit(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < maxChatHistoryDirectoryEntries-1; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("fixture-%04d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "chat.json"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	entries, err := listSavedChats(dir)
	if err != nil || len(entries) != 1 || entries[0].id != "chat" {
		t.Fatalf("exact directory limit failed: %d %v", len(entries), err)
	}
	if err := os.WriteFile(filepath.Join(dir, "one-more"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	entries, err = listSavedChats(dir)
	if err == nil || entries != nil {
		t.Fatal("oversized directory returned a partial inventory")
	}
}
