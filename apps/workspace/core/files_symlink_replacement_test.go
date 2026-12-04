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

type symlinkAfterOpenFS struct {
	fs.ReadLinkFS
	name    string
	swapped bool
}

func (f *symlinkAfterOpenFS) Open(name string) (fs.File, error) {
	file, err := f.ReadLinkFS.Open(name)
	if err == nil && name == f.name {
		f.swapped = true
	}
	return file, err
}

func (f *symlinkAfterOpenFS) Lstat(name string) (fs.FileInfo, error) {
	if f.swapped && name == f.name {
		link := fstest.MapFS{f.name: {Mode: fs.ModeSymlink, Data: []byte("hidden.txt")}}
		return link.Lstat(name)
	}
	return f.ReadLinkFS.Lstat(name)
}

func (f *symlinkAfterOpenFS) ReadLink(name string) (string, error) {
	if f.swapped && name == f.name {
		return "hidden.txt", nil
	}
	return f.ReadLinkFS.ReadLink(name)
}

func TestFilesReadRejectsPathReplacedAfterOpen(t *testing.T) {
	rootDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(rootDir, "visible.txt"), []byte("visible"), 0600); err != nil {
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
	fsys := &symlinkAfterOpenFS{ReadLinkFS: rootFS, name: "visible.txt"}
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
