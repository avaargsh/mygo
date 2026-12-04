package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceChatArchiveExplicitSaveLoad(t *testing.T) {
	s := closeFixture(t)
	s.open("chat")
	ch := s.chatSession()
	ch.endpoint, ch.modelName = "https://example.invalid/v1/chat/completions", "fixture"
	ch.boundEndpoint, ch.boundModel = ch.endpoint, ch.modelName
	done, err := ch.chat.Start(context.Background(), func(_ context.Context, _ string, _ []model.Message, emit func(string) error) (model.Completion, error) {
		return model.Completion{Text: "reply", FinishReason: "stop"}, emit("reply")
	}, "", "hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("fixture did not settle")
	}
	ch.apiKey, ch.draft = "credential-fixture", "unsent-fixture"
	path := filepath.Join(filepath.Dir(s.statePath), "chat.json")
	tt := ui.NewTester(s.view, 1600, 1000)
	if err := tt.Click("Save chat archive"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("saved without confirmation")
	}
	if err := tt.Click("Confirm archive save"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		t.Fatalf("archive not saved: %v", err)
	}
	if bytes.Contains(data, []byte("credential-fixture")) || bytes.Contains(data, []byte("unsent-fixture")) {
		t.Fatal("archive included credentials or drafts")
	}
	// An occupied session cannot be replaced by a loaded archive.
	s.loadChatArchive(ch)
	if ch.apiKey != "credential-fixture" || ch.draft != "unsent-fixture" || len(ch.chat.Snapshot().Turns) != 1 {
		t.Fatal("load replaced live conversation")
	}
	restored, err := builtInContent(filepath.Dir(s.statePath))
	if err != nil {
		t.Fatal(err)
	}
	s.content = restored
	s.open("chat")
	ch = s.chatSession()
	if len(ch.chat.Snapshot().Turns) != 0 {
		t.Fatal("archive was loaded automatically")
	}
	tt = ui.NewTester(s.view, 1600, 1000)
	if err := tt.Click("Load chat archive"); err != nil {
		t.Fatal(err)
	}
	ch = s.chatSession()
	if len(ch.chat.Snapshot().Turns) != 1 || ch.apiKey != "" || ch.draft != "" || !ch.confirmConnection {
		t.Fatal("archive did not restore safely")
	}
	ch.draft = "next"
	s.sendChat(ch)
	if ch.chat.Snapshot().Active || ch.draft != "next" {
		t.Fatal("unconfirmed connection allowed sending")
	}
	tt = ui.NewTester(s.view, 1600, 1000)
	if err := tt.Click("Confirm restored model"); err != nil {
		t.Fatal(err)
	}
	if ch.confirmConnection {
		t.Fatal("connection confirmation did not take effect")
	}
}

func TestWorkspaceChatArchiveRejectsLinkedArchive(t *testing.T) {
	s := closeFixture(t)
	s.open("chat")
	ch := s.chatSession()
	initialEndpoint, initialModel := ch.endpoint, ch.modelName
	foreign := filepath.Join(t.TempDir(), "chat.json")
	const data = `{"version":1,"endpoint":"https://example.invalid/v1/chat/completions","model":"other-model","turns":[{"User":"other workspace","Assistant":"reply","State":"completed","FinishReason":"stop"}]}`
	if err := os.WriteFile(foreign, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	path := s.chatArchivePath(ch)
	if err := os.Symlink(foreign, path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
	tt := ui.NewTester(s.view, 1600, 1000)
	if err := tt.Click("Load chat archive"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.status, "Chat archive load failed: chat archive is not a regular file") ||
		len(ch.chat.Snapshot().Turns) != 0 || ch.confirmConnection || ch.endpoint != initialEndpoint || ch.modelName != initialModel {
		t.Fatalf("linked archive changed the empty chat or its binding: %q", s.status)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// A repaired local archive should remain loadable without restarting.
	const local = `{"version":1,"endpoint":"https://example.invalid/v1/chat/completions","model":"local-model","turns":[{"User":"local workspace","Assistant":"reply","State":"completed","FinishReason":"stop"}]}`
	if err := os.WriteFile(path, []byte(local), 0600); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Load chat archive"); err != nil {
		t.Fatal(err)
	}
	state := ch.chat.Snapshot()
	if len(state.Turns) != 1 || state.Turns[0].User != "local workspace" || !ch.confirmConnection || ch.modelName != "local-model" {
		t.Fatal("repair did not restore the local archive and require confirmation")
	}
	if after, err := os.ReadFile(foreign); err != nil || string(after) != data {
		t.Fatal("foreign archive changed")
	}
}
