package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFilesReadRejectsEntryReplacedWithSymlink(t *testing.T) {
	for _, target := range []string{"inside-root", "outside-root"} {
		t.Run(target, func(t *testing.T) {
			rootDir := t.TempDir()
			outsideDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(rootDir, "visible.txt"), []byte("visible"), 0600); err != nil {
				t.Fatal(err)
			}
			insideTarget := filepath.Join(rootDir, "hidden.txt")
			if err := os.WriteFile(insideTarget, []byte("hidden inside root"), 0600); err != nil {
				t.Fatal(err)
			}
			outsideTarget := filepath.Join(outsideDir, "secret.txt")
			if err := os.WriteFile(outsideTarget, []byte("outside secret"), 0600); err != nil {
				t.Fatal(err)
			}

			root, err := os.OpenRoot(rootDir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			b, err := NewFileBrowser(root.FS())
			if err != nil {
				t.Fatal(err)
			}

			if err := os.Remove(filepath.Join(rootDir, "visible.txt")); err != nil {
				t.Fatal(err)
			}
			linkTarget := insideTarget
			if target == "outside-root" {
				linkTarget = outsideTarget
			}
			if err := os.Symlink(linkTarget, filepath.Join(rootDir, "visible.txt")); err != nil {
				t.Skipf("symlink creation is unavailable: %v", err)
			}

			if got, err := b.ReadFile("visible.txt", 64); err == nil {
				t.Fatalf("read followed a symlink replacement and returned %q", got)
			}
		})
	}
}
