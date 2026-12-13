package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func linkWorkspaceFile(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.Symlink(src, dst); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
}

func TestWorkspacePrivateFilesRejectLinks(t *testing.T) {
	for _, name := range []string{"state.json", "notes.md"} {
		t.Run(name, func(t *testing.T) {
			for _, dangling := range []bool{false, true} {
				label := "existing"
				if dangling {
					label = "dangling"
				}
				t.Run(label, func(t *testing.T) {
					src := filepath.Join(t.TempDir(), name)
					dst := filepath.Join(t.TempDir(), name)
					w, err := NewWorkspace("root")
					if err != nil {
						t.Fatal(err)
					}
					note, err := OpenNote(dst)
					if err != nil {
						t.Fatal(err)
					}
					note.Text = "unsaved local draft"
					if !dangling {
						if name == "state.json" {
							err = SaveState(src, w, "dark")
						} else {
							err = os.WriteFile(src, []byte("other workspace note"), 0600)
						}
						if err != nil {
							t.Fatal(err)
						}
					}
					var before []byte
					if !dangling {
						before, err = os.ReadFile(src)
						if err != nil {
							t.Fatal(err)
						}
					}
					linkWorkspaceFile(t, src, dst)
					if name == "state.json" {
						if got, _, err := LoadState(dst); err == nil || got != nil || errors.Is(err, os.ErrNotExist) {
							t.Errorf("linked state accepted or treated as missing: %v", err)
						}
						if err := SaveState(dst, w, "light"); err == nil {
							t.Error("linked state was overwritten")
						}
					} else {
						if got, err := OpenNote(dst); err == nil || got != nil || errors.Is(err, os.ErrNotExist) {
							t.Errorf("linked note accepted or treated as missing: %v", err)
						}
						if err := note.Save(); err == nil || !note.Dirty() {
							t.Error("linked note overwritten or unsaved draft marked clean")
						}
					}
					if got, err := os.Readlink(dst); err != nil || got != src {
						t.Error("workspace file link not preserved")
					}
					after, err := os.ReadFile(src)
					if dangling {
						if !errors.Is(err, os.ErrNotExist) {
							t.Fatal("dangling target created")
						}
					} else if err != nil || !bytes.Equal(before, after) {
						t.Fatal("other workspace file has changed")
					}
				})
			}
		})
	}
}

func TestWorkspaceSelectionRejectsLinkedReplacement(t *testing.T) {
	dir := t.TempDir()
	catalog, err := OpenWorkspaceCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := catalog.Create("Research")
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "active-workspace.json")
	if err := os.WriteFile(other, []byte(`{"version":1,"id":"default"}`), 0600); err != nil {
		t.Fatal(err)
	}
	dst := catalog.selectionPath()
	linkWorkspaceFile(t, other, dst)
	if err := catalog.Select(profile.ID); err == nil || catalog.Active().ID != DefaultWorkspaceID {
		t.Error("linked selection overwritten or selection changed in memory")
	}
	if got, err := os.Readlink(dst); err != nil || got != other {
		t.Error("selection link not preserved")
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Select(profile.ID); err != nil || catalog.Active().ID != profile.ID {
		t.Fatalf("selection failed after removing the link: %v", err)
	}
}
