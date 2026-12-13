//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/ui"
)

func TestFilesViewRejectsStaleLinkAndRecovers(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "README.md")
	for path, data := range map[string]string{name: "original text", filepath.Join(dir, "other.txt"): "other text"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	b, err := core.NewFileBrowser(root)
	if err != nil {
		t.Fatal(err)
	}
	w, err := core.NewWorkspace("root")
	if err != nil {
		t.Fatal(err)
	}
	content, err := builtInContent(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &shell{workspace: w, content: content}
	s.open("files")
	f := s.filesSession()
	f.root, f.browser, f.label = root, b, dir
	tt := ui.NewTester(s.view, 1200, 800)
	if err := os.Rename(name, name+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other.txt", name); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Preview: README.md"); err != nil {
		t.Fatal(err)
	}
	waitFiles(t, f, tt)
	if f.preview != "" || f.previewErr == "" {
		t.Fatalf("stale preview exposed content or hid error: %+v", f)
	}
	if err := tt.Click("Back to files"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Refresh files"); err != nil {
		t.Fatal(err)
	}
	waitFiles(t, f, tt)
	if _, ok := tt.Find("Unsupported: README.md"); !ok {
		t.Fatal("refresh did not mark the link unsupported")
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name+".old", name); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Refresh files"); err != nil {
		t.Fatal(err)
	}
	waitFiles(t, f, tt)
	if err := tt.Click("Preview: README.md"); err != nil {
		t.Fatal(err)
	}
	waitFiles(t, f, tt)
	if f.preview != "original text" || f.previewErr != "" {
		t.Fatalf("preview did not recover: %+v", f)
	}
}
