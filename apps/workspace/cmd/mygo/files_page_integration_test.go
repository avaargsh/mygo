package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

func newPaginationFixture(t *testing.T) (string, *filesSession, *ui.Tester) {
	t.Helper()
	dir := t.TempDir()
	for i := 0; i < 205; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file-%03d.txt", i)), []byte("preview text"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "zz-docs"), 0700); err != nil {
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
	s.open("home")
	s.open("files")
	f := s.filesSession()
	t.Cleanup(func() { _ = f.close() })
	f.choose(dir, nil)
	waitFiles(t, f, nil)
	if f.browser == nil {
		t.Fatal(f.err)
	}
	return dir, f, ui.NewTester(s.view, 1200, 800)
}

func TestFilesAsyncPaginationUI(t *testing.T) {
	dir, f, tt := newPaginationFixture(t)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	assertPage := func(page int, label string) {
		t.Helper()
		if f.page != page || !tt.HasText(label) {
			t.Fatalf("page=%d, want %d and %q", f.page, page, label)
		}
	}
	assertPage(0, "Files 1–100 of 206")
	if _, ok := tt.Access("Preview: file-100.txt"); ok {
		t.Fatal("rendered item from next page")
	}
	click("Next files page")
	assertPage(1, "Files 101–200 of 206")
	if _, ok := tt.Access("Preview: file-000.txt"); ok {
		t.Fatal("rendered item from previous page")
	}
	click("Preview: file-100.txt")
	waitFiles(t, f, tt)
	if f.preview != "preview text" {
		t.Fatalf("preview failed: %s", f.previewErr)
	}
	click("Back to files")
	assertPage(1, "Files 101–200 of 206")
	click("Refresh files")
	waitFiles(t, f, tt)
	assertPage(1, "Files 101–200 of 206")
	click("Next files page")
	assertPage(2, "Files 201–206 of 206")
	if next, ok := tt.Access("Next files page"); !ok || !next.Disabled {
		t.Fatal("next page must be disabled on final page")
	}
	docs := filepath.Join(dir, "zz-docs")
	if err := os.Remove(docs); err != nil {
		t.Fatal(err)
	}
	click("Folder: zz-docs")
	waitFiles(t, f, tt)
	if f.err == "" || f.browser.Path() != "." {
		t.Fatal("failed navigation changed path or hid error")
	}
	assertPage(2, "Files 201–206 of 206")
	if !tt.HasText(f.err) {
		t.Fatalf("failed navigation error %q is not visible", f.err)
	}
	if err := os.Mkdir(docs, 0700); err != nil {
		t.Fatal(err)
	}
	click("Folder: zz-docs")
	waitFiles(t, f, tt)
	assertPage(0, "Files 0 of 0")
	if f.err != "" {
		t.Fatalf("successful navigation retained stale error: %q", f.err)
	}
	click("Parent folder")
	waitFiles(t, f, tt)
	assertPage(0, "Files 1–100 of 206")
	click("Next files page")
	click("Next files page")
	for i := 100; i < 205; i++ {
		if err := os.Remove(filepath.Join(dir, fmt.Sprintf("file-%03d.txt", i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(docs); err != nil {
		t.Fatal(err)
	}
	click("Refresh files")
	waitFiles(t, f, tt)
	assertPage(0, "Files 1–100 of 100")
}

func TestFilesPaginationCanceledNavigationAndRevoke(t *testing.T) {
	dir, f, tt := newPaginationFixture(t)
	for i := 0; i < 2; i++ {
		if err := tt.Click("Next files page"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if f.page != 2 {
		t.Fatal("fixture did not reach final page")
	}
	started, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	f.navigate(nil, func(b *core.FileBrowser) error {
		err := b.Enter("zz-docs")
		close(started)
		<-release
		return err
	})
	wait.For(t, "blocked navigation", started)
	tt.Frame()
	if err := tt.Click("Cancel file operation"); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitFiles(t, f, tt)
	if f.page != 2 || f.browser.Path() != "." || !tt.HasText("Files 201–206 of 206") {
		t.Fatal("canceled navigation changed page or path")
	}
	queued := make(chan struct{})
	if !f.start("Reading file…", nil, func(context.Context) filesResult {
		close(queued)
		return filesResult{previewName: "file-200.txt", preview: "discard me"}
	}) {
		t.Fatal("could not start preview")
	}
	wait.For(t, "preview worker", queued)
	// Revoke before collecting the result, whether or not it is already queued.
	if err := f.close(); err != nil {
		t.Fatal(err)
	}
	waitFiles(t, f, nil)
	if f.page != 0 || f.browser != nil || f.previewName != "" {
		t.Fatal("revocation retained page, browser or late preview")
	}
	f.choose(dir, nil)
	waitFiles(t, f, nil)
	tt.Frame()
	if f.page != 0 || !tt.HasText("Files 1–100 of 206") {
		t.Fatal("new grant did not start on first page")
	}
}
