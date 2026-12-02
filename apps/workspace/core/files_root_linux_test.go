//go:build linux

package core

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestFilesRejectStaleRootEntries(t *testing.T) {
	for _, kind := range []string{"file-link", "directory-link", "ancestor-link", "file-fifo", "directory-fifo", "current-fifo"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range []string{"docs", "other"} {
				if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, name, "file.txt"), []byte(name), 0600); err != nil {
					t.Fatal(err)
				}
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			b, err := NewFileBrowser(root)
			if err != nil {
				t.Fatal(err)
			}
			if kind != "directory-link" && kind != "directory-fifo" {
				if err := b.Enter("docs"); err != nil {
					t.Fatal(err)
				}
			}
			victim := filepath.Join(dir, "docs")
			if kind == "file-link" || kind == "file-fifo" {
				victim = filepath.Join(victim, "file.txt")
			}
			if err := os.Rename(victim, victim+".old"); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "file-link":
				err = os.Symlink("../other/file.txt", victim)
			case "directory-link", "ancestor-link":
				err = os.Symlink("other", victim)
			default:
				err = syscall.Mkfifo(victim, 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			path := b.Path()
			switch kind {
			case "file-link", "file-fifo", "ancestor-link":
				if data, err := b.ReadFile("file.txt", 64); err == nil || data != nil {
					t.Fatalf("stale preview accepted: %q (%v)", data, err)
				}
			case "directory-link", "directory-fifo":
				if err := b.Enter("docs"); err == nil {
					t.Fatal("stale directory accepted")
				}
			case "current-fifo":
				if err := b.Refresh(); err == nil {
					t.Fatal("stale current directory accepted")
				}
			}
			if b.Path() != path {
				t.Fatalf("failed operation changed path: %s", b.Path())
			}
			if err := os.Remove(victim); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(victim+".old", victim); err != nil {
				t.Fatal(err)
			}
			if err := b.Refresh(); err != nil {
				t.Fatalf("could not recover: %v", err)
			}
			if b.Path() == "." {
				if err := b.Enter("docs"); err != nil {
					t.Fatal(err)
				}
			}
			if data, err := b.ReadFile("file.txt", 64); err != nil || string(data) != "docs" {
				t.Fatalf("recovered preview = %q (%v)", data, err)
			}
		})
	}
}

// Replace the entry at the exact point between preflight and the real
// production opener. No scheduler race or FIFO writer is needed.
func TestFilesRejectReplacementDuringOpen(t *testing.T) {
	for _, kind := range []string{"file-fifo", "directory-fifo", "file-link", "file-replaced"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			victim := filepath.Join(dir, "entry")
			if kind == "directory-fifo" {
				if err := os.Mkdir(victim, 0700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(victim, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "other"), []byte("other"), 0600); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			b, err := NewFileBrowser(root)
			if err != nil {
				t.Fatal(err)
			}
			open := b.open
			b.open = func(name string) (fs.File, error) {
				if err := os.Rename(victim, victim+".old"); err != nil {
					t.Fatal(err)
				}
				var err error
				switch kind {
				case "file-link":
					err = os.Symlink("other", victim)
				case "file-replaced":
					err = os.WriteFile(victim, []byte("replacement"), 0600)
				default:
					err = syscall.Mkfifo(victim, 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
				return open(name)
			}
			if kind == "directory-fifo" {
				if err := b.Enter("entry"); err == nil {
					t.Fatal("substituted FIFO accepted as directory")
				}
			} else if got, err := b.ReadFile("entry", 64); err == nil || got != nil {
				t.Fatalf("substituted entry accepted: %q (%v)", got, err)
			}
			if b.Path() != "." {
				t.Fatal("failed operation changed directory")
			}
		})
	}
}
