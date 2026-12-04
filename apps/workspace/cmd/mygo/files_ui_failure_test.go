package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/ui"
)

func newFilesUITest(t *testing.T, dir string) (*shell, *filesSession, *ui.Tester) {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	browser, err := core.NewFileBrowser(root.FS())
	if err != nil {
		_ = root.Close()
		t.Fatal(err)
	}
	w, err := core.NewWorkspace("root")
	if err != nil {
		_ = root.Close()
		t.Fatal(err)
	}
	content, err := builtInContent(t.TempDir())
	if err != nil {
		_ = root.Close()
		t.Fatal(err)
	}
	s := &shell{workspace: w, content: content}
	s.open("files")
	f := s.filesSession()
	if f == nil {
		_ = root.Close()
		t.Fatal("Files session was not opened")
	}
	f.root, f.browser, f.label = root, browser, dir
	t.Cleanup(func() {
		if f.root != nil {
			if err := f.close(); err != nil {
				t.Errorf("close Files test root: %v", err)
			}
		}
	})
	return s, f, ui.NewTester(s.view, 1200, 800)
}

func assertFilesErrorVisible(t *testing.T, tt *ui.Tester, message string) {
	t.Helper()
	if !strings.HasPrefix(message, "Files: ") {
		t.Fatalf("unexpected Files status: %q", message)
	}
	tt.Frame()
	if _, ok := tt.Access(message); !ok {
		t.Fatalf("Files error %q is not exposed by the rendered UI", message)
	}
}

func TestFilesUIEnterFailurePreservesSnapshotAndCanRetry(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "readme.md"), []byte("docs"), 0600); err != nil {
		t.Fatal(err)
	}
	s, f, tt := newFilesUITest(t, dir)

	moved := filepath.Join(dir, "docs-away")
	if err := os.Rename(filepath.Join(dir, "docs"), moved); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Folder: docs"); err != nil {
		t.Fatalf("click Folder: docs: %v", err)
	}
	if f.browser.Path() != "." || len(f.browser.Entries()) != 1 || f.browser.Entries()[0].Name != "docs" {
		t.Fatalf("failed navigation changed the parent snapshot: path=%q entries=%v", f.browser.Path(), f.browser.Entries())
	}
	assertFilesErrorVisible(t, tt, s.status)

	if err := os.Rename(moved, filepath.Join(dir, "docs")); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Folder: docs"); err != nil {
		t.Fatalf("retry Folder: docs: %v", err)
	}
	if f.browser.Path() != "docs" || len(f.browser.Entries()) != 1 || f.browser.Entries()[0].Name != "readme.md" || s.status != "" {
		t.Fatalf("navigation retry failed: path=%q entries=%v status=%q", f.browser.Path(), f.browser.Entries(), s.status)
	}
}

func TestFilesUIParentFailurePreservesSnapshotAndCanRetry(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "docs", "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "sub", "readme.md"), []byte("sub"), 0600); err != nil {
		t.Fatal(err)
	}
	s, f, tt := newFilesUITest(t, dir)
	if err := f.browser.Enter("docs"); err != nil {
		t.Fatal(err)
	}
	if err := f.browser.Enter("sub"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	before := f.browser.Entries()

	moved := filepath.Join(dir, "docs-away")
	if err := os.Rename(filepath.Join(dir, "docs"), moved); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Parent folder"); err != nil {
		t.Fatalf("click Parent folder: %v", err)
	}
	if f.browser.Path() != "docs/sub" || len(f.browser.Entries()) != len(before) || f.browser.Entries()[0] != before[0] {
		t.Fatalf("failed parent navigation changed the child snapshot: path=%q entries=%v", f.browser.Path(), f.browser.Entries())
	}
	assertFilesErrorVisible(t, tt, s.status)

	if err := os.Rename(moved, filepath.Join(dir, "docs")); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Parent folder"); err != nil {
		t.Fatalf("retry Parent folder: %v", err)
	}
	if f.browser.Path() != "docs" || len(f.browser.Entries()) != 1 || f.browser.Entries()[0].Name != "sub" || s.status != "" {
		t.Fatalf("parent navigation retry failed: path=%q entries=%v status=%q", f.browser.Path(), f.browser.Entries(), s.status)
	}
}

func TestFilesUIPreviewFailureIsVisibleAndDismissible(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "README.md")
	if err := os.WriteFile(name, []byte("# MyGo"), 0600); err != nil {
		t.Fatal(err)
	}
	_, f, tt := newFilesUITest(t, dir)
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Preview: README.md"); err != nil {
		t.Fatalf("click Preview: README.md: %v", err)
	}
	if f.previewName != "README.md" || f.preview != "" || f.previewErr == "" {
		t.Fatalf("preview failure was not retained: %+v", f)
	}
	tt.Frame()
	if _, ok := tt.Access(f.previewErr); !ok {
		t.Fatalf("preview error %q is not visible in the content pane", f.previewErr)
	}
	if err := tt.Click("Back to files"); err != nil {
		t.Fatalf("click Back to files: %v", err)
	}
	if f.previewName != "" || f.preview != "" || f.previewErr != "" {
		t.Fatalf("Back to files did not clear preview state: %+v", f)
	}
}

func TestFilesHiddenSessionCanBeRevokedFromSessionManager(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# MyGo"), 0600); err != nil {
		t.Fatal(err)
	}
	s, f, tt := newFilesUITest(t, dir)
	browser := f.browser
	s.open("home")
	snapshot := s.workspace.Snapshot()
	closed := false
	for _, tab := range snapshot.Panes["root"].Tabs {
		if tab.SessionID == "files" {
			if err := s.workspace.Close("root", tab.ID); err != nil {
				t.Fatal(err)
			}
			closed = true
		}
	}
	if !closed {
		t.Fatal("Files tab was not present to close")
	}
	tt.Frame()
	if err := tt.Click("Sessions"); err != nil {
		t.Fatalf("open Session Manager: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Revoke hidden folder access"); err != nil {
		t.Fatalf("revoke hidden Files session: %v", err)
	}
	if f.root != nil || f.browser != nil || f.label != "" || f.previewName != "" || f.preview != "" || f.previewErr != "" {
		t.Fatalf("hidden Files grant retained state after revoke: %+v", f)
	}
	if err := browser.Refresh(); err == nil {
		t.Fatal("hidden Files browser remained usable after revoke")
	}
}
