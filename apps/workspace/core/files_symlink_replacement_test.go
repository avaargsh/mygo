package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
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

type replacePathAfterOpenFS struct {
	fs.ReadLinkFS
	rootDir string
	name    string
	target  string
}

func (f replacePathAfterOpenFS) Open(name string) (fs.File, error) {
	file, err := f.ReadLinkFS.Open(name)
	if err != nil || name != f.name {
		return file, err
	}
	path := filepath.Join(f.rootDir, f.name)
	if err := os.Remove(path); err != nil {
		_ = file.Close()
		return nil, err
	}
	if err := os.Symlink(f.target, path); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func TestFilesReadRejectsPathReplacedAfterOpen(t *testing.T) {
	rootDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(rootDir, "visible.txt"), []byte("visible"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootDir, "hidden.txt"), []byte("hidden"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	rootFS, ok := root.FS().(fs.ReadLinkFS)
	if !ok {
		t.Fatal("os.Root filesystem does not expose no-follow metadata")
	}
	fsys := replacePathAfterOpenFS{
		ReadLinkFS: rootFS,
		rootDir:    rootDir,
		name:       "visible.txt",
		target:     "hidden.txt",
	}
	b, err := NewFileBrowser(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := b.ReadFile("visible.txt", 64); err == nil {
		t.Fatalf("read returned %q after its path became a symlink", got)
	}
}

var errPreviewClose = errors.New("injected preview close failure")

type failingPreviewCloseFS struct {
	fs.ReadLinkFS
	name string
}

type failingPreviewCloseFile struct {
	fs.File
}

func (f failingPreviewCloseFile) Close() error {
	if err := f.File.Close(); err != nil {
		return err
	}
	return errPreviewClose
}

func (f failingPreviewCloseFS) Open(name string) (fs.File, error) {
	file, err := f.ReadLinkFS.Open(name)
	if err != nil || name != f.name {
		return file, err
	}
	return failingPreviewCloseFile{File: file}, nil
}

func TestFilesReadReturnsFileCloseFailure(t *testing.T) {
	root := fstest.MapFS{"file.txt": {Data: []byte("preview")}}
	fsys := failingPreviewCloseFS{ReadLinkFS: root, name: "file.txt"}
	b, err := NewFileBrowser(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := b.ReadFile("file.txt", 64); !errors.Is(err, errPreviewClose) {
		t.Fatalf("read returned %q, err = %v; want close failure", data, err)
	}
}
