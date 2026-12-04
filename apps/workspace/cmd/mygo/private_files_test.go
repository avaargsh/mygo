package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceRestoredNoteRejectsLinkAndRecovers(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	w, err := core.NewWorkspace("root")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Open("root", core.Tab{ID: "note-tab", SessionID: "notes"}); err != nil {
		t.Fatal(err)
	}
	if err := core.SaveState(state, w, "system"); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(other, []byte("other workspace note"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "notes.md")
	if err := os.Symlink(other, path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
	h, err := newWorkspaceHost(dir)
	if err != nil {
		t.Fatal(err)
	}
	if h.current.note() != nil || !strings.Contains(h.current.status, "Restore content failed") {
		t.Fatal("restored tab exposed a different workspace note or hid the error")
	}
	tt := ui.NewTester(h.view, 1000, 680)
	tt.Frame()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("recovered local note"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Retry content"); err != nil {
		t.Fatal(err)
	}
	if note := h.current.note(); note == nil || note.Text != "recovered local note" || note.Dirty() {
		t.Fatal("retry did not recover the correct local note")
	}
	if before, err := os.ReadFile(other); err != nil || string(before) != "other workspace note" {
		t.Fatal("recovery modified the other workspace")
	}
}
