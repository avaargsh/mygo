package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

func waitFiles(t *testing.T, f *filesSession, tt *ui.Tester) {
	t.Helper()
	wait.Until(t, "file operation collected or drained", func() bool {
		if tt != nil {
			tt.Frame()
		} else {
			f.collect()
		}
		return !f.busy()
	})
}

func TestFilesNavigationKeepsUIResponsiveAndDiscardsCanceledResult(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0700); err != nil {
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
	defer f.close()
	f.choose(dir, nil)
	waitFiles(t, f, nil)
	if f.browser == nil || f.browser.Path() != "." {
		t.Fatalf("missing root listing: %s", f.err)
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
		// Mutate the worker copy before withholding completion. The visible
		// snapshot must stay at the root until a successful collection.
		err := b.Enter("docs")
		close(started)
		<-release
		return err
	})
	wait.For(t, "navigation worker", started)
	tt := ui.NewTester(s.view, 1200, 800)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if f.browser.Path() != "." || !tt.HasText("Reading folder…") {
		t.Fatal("worker changed the displayed listing or busy indicator missing")
	}
	// Actual UI input while the filesystem job is deliberately blocked.
	click("Close Files")
	click("Files")
	if !tt.HasText("Reading folder…") || f.browser.Path() != "." {
		t.Fatal("tab detach canceled or prematurely published navigation")
	}
	click("Cancel file operation")
	if !tt.HasText("Canceled; waiting for filesystem operation to finish…") || f.pending != nil || f.draining == nil {
		t.Fatal("cancel did not isolate the unfinished result")
	}
	f.navigate(nil, (*core.FileBrowser).Refresh)
	if f.pending != nil {
		t.Fatal("replacement admitted while old operation was still blocked")
	}
	close(release)
	waitFiles(t, f, tt)
	if f.browser.Path() != "." || !tt.HasText("Folder: docs") {
		t.Fatal("canceled navigation changed the original listing")
	}
	click("Folder: docs")
	waitFiles(t, f, tt)
	if f.browser.Path() != "docs" || f.err != "" {
		t.Fatalf("retry failed: %s", f.err)
	}
	click("Parent folder")
	waitFiles(t, f, tt)
	if f.browser.Path() != "." {
		t.Fatal("parent navigation failed")
	}
}

func TestFilesHiddenPendingGrantCanBeRevoked(t *testing.T) {
	dir := t.TempDir()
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
	started := make(chan *os.Root, 1)
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	if !f.start("Opening folder…", nil, func(ctx context.Context) filesResult {
		root, err := os.OpenRoot(dir)
		if err != nil {
			started <- nil
			return filesResult{err: err}
		}
		b, err := core.NewFileBrowser(root)
		started <- root
		<-release
		return filesResult{root: root, browser: b, label: dir, err: err}
	}) {
		t.Fatal("grant was not started")
	}
	root := wait.For(t, "pending grant opened", started)
	if root == nil {
		t.Fatal("could not open fixture root")
	}
	defer root.Close()
	tt := ui.NewTester(s.view, 1200, 800)
	for _, label := range []string{"Close Files", "Sessions", "Revoke hidden folder access"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if f.root != nil || f.browser != nil || f.pending != nil || f.draining == nil {
		t.Fatal("hidden pending grant not revoked")
	}
	// Cleanup must happen without rendering the Files tab or collecting.
	drained := f.draining
	close(release)
	wait.For(t, "abandoned grant closed", drained)
	if _, err := root.Stat("."); err == nil {
		t.Fatal("late grant retained OS access")
	}
	waitFiles(t, f, tt)
	if f.root != nil || f.browser != nil {
		t.Fatal("late grant became visible")
	}
}

func TestFilesGrantFailurePreservesPreviousAndSuccessfulReplacementClosesIt(t *testing.T) {
	f := &filesSession{}
	defer f.close()
	dir := t.TempDir()
	f.choose(dir, nil)
	waitFiles(t, f, nil)
	old := f.root
	if old == nil {
		t.Fatal(f.err)
	}
	f.choose(filepath.Join(dir, "missing"), nil)
	waitFiles(t, f, nil)
	if f.err == "" || f.root != old || f.label != dir || f.browser == nil {
		t.Fatal("failed grant discarded active folder")
	}
	next := t.TempDir()
	f.choose(next, nil)
	waitFiles(t, f, nil)
	if f.err != "" || f.root == nil || f.root == old || f.label != next {
		t.Fatal("replacement grant failed")
	}
	if _, err := old.Stat("."); err == nil {
		t.Fatal("old grant retained OS access")
	}
}

func TestFilesCancelDiscardsQueuedGrantAndRetainsAdmissionUntilCleanup(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	result := make(chan filesResult, 1)
	result <- filesResult{root: root}
	ctx, cancel := context.WithCancel(context.Background())
	f := &filesSession{pending: &filesJob{done: result, cancel: cancel}}
	f.cancelOperation()
	f.cancelOperation()
	if f.pending != nil || f.draining == nil || ctx.Err() != context.Canceled {
		t.Fatal("queued completion not detached or repeated cancel lost drain")
	}
	wait.For(t, "queued grant cleanup", f.draining)
	if _, err := root.Stat("."); err == nil {
		t.Fatal("queued abandoned grant was not closed")
	}
	f.collect()
	if f.root != nil || f.browser != nil || f.busy() {
		t.Fatal("canceled completion escaped cleanup")
	}
}

func TestFilesRevocationWhilePreviewPending(t *testing.T) {
	f := &filesSession{}
	dir := t.TempDir()
	wake := make(chan struct{}, 4)
	notify := func() { wake <- struct{}{} }
	f.choose(dir, notify)
	wait.For(t, "folder completion wake", wake)
	f.collect()
	old := f.root
	if old == nil {
		t.Fatal(f.err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	if !f.start("Reading file…", notify, func(context.Context) filesResult {
		close(started)
		<-release
		return filesResult{previewName: "old.txt", preview: "old workspace content"}
	}) {
		t.Fatal("preview did not start")
	}
	wait.For(t, "preview started", started)
	if err := f.close(); err != nil {
		t.Fatal(err)
	}
	if f.root != nil || f.browser != nil || f.preview != "" || f.pending != nil || f.draining == nil {
		t.Fatal("revoke did not clear displayed grant and preview")
	}
	if _, err := old.Stat("."); err == nil {
		t.Fatal("revoked OS root remains open")
	}
	f.choose(dir, notify)
	if f.pending != nil {
		t.Fatal("new grant admitted before abandoned operation drained")
	}
	close(release)
	wait.For(t, "preview worker completed", wake)
	wait.For(t, "discard completed", wake)
	f.collect()
	if f.root != nil || f.previewName != "" || f.preview != "" || f.busy() {
		t.Fatal("old preview was published after revoke")
	}
	f.choose(dir, notify)
	wait.For(t, "replacement folder completion wake", wake)
	f.collect()
	defer f.close()
	if f.root == nil || f.err != "" {
		t.Fatal("new grant did not recover after drain")
	}
}
