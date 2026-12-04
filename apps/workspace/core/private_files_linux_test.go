//go:build linux

package core

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWorkspacePrivateFilesRejectNamedPipes(t *testing.T) {
	for _, name := range []string{"state.json", "notes.md"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			w, err := NewWorkspace("root")
			if err != nil {
				t.Fatal(err)
			}
			note, err := OpenNote(path)
			if err != nil {
				t.Fatal(err)
			}
			note.Text = "unsaved local draft"
			if err := syscall.Mkfifo(path, 0600); err != nil {
				t.Fatal(err)
			}
			if name == "state.json" {
				if got, _, err := LoadState(path); err == nil || got != nil {
					t.Error("FIFO accepted as state")
				}
				if err := SaveState(path, w, "system"); err == nil {
					t.Error("FIFO overwritten by state")
				}
			} else {
				if got, err := OpenNote(path); err == nil || got != nil {
					t.Error("FIFO accepted as note")
				}
				if err := note.Save(); err == nil || !note.Dirty() {
					t.Error("FIFO overwritten by note or dirty draft lost")
				}
			}
			info, err := os.Lstat(path)
			if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
				t.Fatal("FIFO not preserved")
			}
		})
	}
}
