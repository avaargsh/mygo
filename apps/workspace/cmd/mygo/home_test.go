package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceHomeFirstChatAndRestore(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var body struct {
			Model    string          `json:"model"`
			Messages []model.Message `json:"messages"`
			Stream   bool            `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Method != "POST" || r.URL.Path != "/v1/chat/completions" ||
			body.Model != "first-model" || !body.Stream || len(body.Messages) != 1 || body.Messages[0].Content != "first message" ||
			r.Header.Get("Authorization") != "Bearer transient-home-key" {
			t.Error("unexpected first-chat request")
			http.Error(w, "bad fixture request", 400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"first reply\"}}]}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	dir := t.TempDir()
	h, err := newWorkspaceHost(dir)
	if err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(h.view, 1000, 680)
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}
	field := func(label, value string) { t.Helper(); click(label); tt.Type(value); tt.Frame() }
	// Home must be a passive view until the user chooses a task.
	tt.Frame()
	s := h.current
	if s.chatSession() != nil || requests.Load() != 0 || s.dirty {
		t.Fatal("fresh Home opened content or changed state")
	}
	click("Open model chat")
	ch := s.chatSession()
	if ch == nil || ch.endpoint != "" || ch.modelName != "" || requests.Load() != 0 {
		t.Fatal("Home did not open a blank, passive Chat")
	}
	field("Chat completions endpoint", server.URL+"/v1/chat/completions")
	field("Model name", "first-model")
	field("Message", "first message")
	field("API key (optional; cleared on send or test)", "transient-home-key")
	if requests.Load() != 0 {
		t.Fatal("editing automatically sent a request")
	}
	click("Send message")
	wait.Until(t, "first response", func() bool {
		tt.Frame()
		state := ch.chat.Snapshot()
		return !state.Active && len(state.Turns) == 1
	})
	if requests.Load() != 1 || ch.chat.Snapshot().Turns[0].Assistant != "first reply" || ch.apiKey != "" {
		t.Fatal("first send failed or retained credential")
	}
	click("Save chat archive")
	if _, err := os.Stat(filepath.Join(dir, "chat.json")); !os.IsNotExist(err) {
		t.Fatal("archive written before confirmation")
	}
	click("Confirm archive save")
	raw, err := os.ReadFile(filepath.Join(dir, "chat.json"))
	if err != nil || strings.Contains(string(raw), "transient-home-key") {
		t.Fatal("archive missing or contains credential")
	}
	click("Close Chat")
	click("Save workspace")
	h, err = newWorkspaceHost(dir)
	if err != nil {
		t.Fatal(err)
	}
	s = h.current
	tt = ui.NewTester(h.view, 1000, 680)
	if s.chatSession() != nil {
		t.Fatal("restart loaded closed Chat")
	}
	click("Browse saved chats")
	click("Open saved Chat")
	ch = s.chatSession()
	if ch == nil || len(ch.chat.Snapshot().Turns) != 0 || requests.Load() != 1 {
		t.Fatal("history opened or sent archive implicitly")
	}
	click("Load chat archive")
	if len(ch.chat.Snapshot().Turns) != 1 || ch.chat.Snapshot().Turns[0].Assistant != "first reply" || !ch.confirmConnection || ch.apiKey != "" || requests.Load() != 1 {
		t.Fatal("archive was not restored without network activity")
	}
	click("Confirm restored model")
	if ch.confirmConnection || requests.Load() != 1 {
		t.Fatal("confirmation sent model traffic")
	}
}

func TestWorkspaceHomeActionsRespectPaneAndExistingChat(t *testing.T) {
	h, err := newWorkspaceHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := h.current
	tt := ui.NewTester(h.view, 1000, 680)
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}
	click("Open model chat")
	ch := s.chatSession()
	ch.draft = "keep my draft"
	click("Home")
	// Visibly split above/below: focus is now in a different empty pane.
	click("Split down")
	if s.workspace.Snapshot().ActivePane == "pane-root" {
		t.Fatal("expected new focused pane")
	}
	click("Open model chat")
	snap := s.workspace.Snapshot()
	if snap.ActivePane != "pane-root" || s.chatSession() != ch || ch.draft != "keep my draft" {
		t.Fatal("Home launched into another pane or reset existing Chat")
	}
	if s.content.Session("search") != nil || s.content.Session("files") != nil {
		t.Fatal("Home opened unrelated content")
	}
}

func TestWorkspaceHomeLocalActionsRemainExplicit(t *testing.T) {
	h, err := newWorkspaceHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := h.current
	tt := ui.NewTester(h.view, 1000, 680)
	// Exercise lower actions through the scrolling Home even when the top
	// pane is short. Choose the home tab in the pane, not a command handler.
	if err := tt.Click("Split down"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, action := range []struct{ label, session string }{
		{"Browse local files", "files"},
		{"Search indexed passages", "search"},
		{"Write a note", "notes"},
		{"Inspect chat runs", "runs"},
		{"Inspect runtime", "runtime"},
	} {
		anchor, ok := tt.Access("Home content")
		if !ok {
			t.Fatal("missing Home viewport")
		}
		x, y := anchor.Bounds.X+10, anchor.Bounds.Y+16
		tt.Scroll(x, y, 0, -10000)
		found := false
		for i := 0; i < 60; i++ {
			tt.Frame()
			if el, ok := tt.Access(action.label); ok && !el.Offscreen && el.Bounds.H >= 16 && tt.Click(action.label) == nil {
				found = true
				break
			}
			tt.Scroll(x, y, 0, 32)
		}
		if !found {
			t.Fatalf("Home action is unreachable: %s", action.label)
		}
		if s.content.Session(action.session) == nil || s.workspace.Snapshot().ActivePane != "pane-root" {
			t.Fatalf("wrong session or pane for %s", action.label)
		}
		if f := s.filesSession(); f != nil && (f.browser != nil || f.pending != nil) {
			t.Fatal("Home accessed a folder without consent")
		}
		if f := s.searchSession(); f != nil && (f.pending != nil || f.result != nil) {
			t.Fatal("Home launched a query without consent")
		}
		tt.Frame()
		if err := tt.Click("Close " + s.content.Session(action.session).Title); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if s.chatSession() != nil || s.chatHistory.open || len(s.chatRuns) != 0 {
		t.Fatal("local actions opened or sent Chat")
	}
}
