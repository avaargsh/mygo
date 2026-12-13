package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

func TestFilesSplitPaneNavigationPreviewAndRevoke(t *testing.T) {
	for _, split := range []string{"Split right", "Split down"} {
		t.Run(split, func(t *testing.T) {
			dir := t.TempDir()
			docs := filepath.Join(dir, "zz-docs")
			if err := os.Mkdir(docs, 0700); err != nil {
				t.Fatal(err)
			}
			const preview = "A local file visible in a split pane."
			const readme = "README-a-long-filename-for-local-reference-and-review-in-a-narrow-pane.md"
			if err := os.WriteFile(filepath.Join(docs, readme), []byte(preview), 0600); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 105; i++ {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file-%03d.txt", i)), []byte(preview), 0600); err != nil {
					t.Fatal(err)
				}
			}
			s := closeFixture(t)
			s.open("files")
			f := s.filesSession()
			defer f.close()
			// Use a real temporary directory and the same grant worker the
			// native folder picker starts, without requiring a desktop dialog.
			f.choose(dir, nil)
			waitFiles(t, f, nil)
			if f.browser == nil {
				t.Fatal(f.err)
			}
			tt := ui.NewTester(s.view, 1000, 680)
			tt.Frame()
			if err := tt.Click(split); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			anchor, ok := tt.Access("Choose folder")
			if !ok || anchor.Bounds.H == 0 {
				t.Fatal("Files toolbar invisible")
			}
			x, y := anchor.Bounds.X+4, anchor.Bounds.Y+4
			walk := func(label string, click bool) {
				t.Helper()
				tt.Frame()
				tt.Scroll(x, y, 0, -10000)
				for i := 0; i < 160; i++ {
					node, ok := tt.Access(label)
					if ok && !node.Offscreen && node.Bounds.H >= 16 && node.Bounds.W >= 20 {
						if !click || (!node.Disabled && tt.Click(label) == nil) {
							return
						}
					}
					tt.Scroll(x, y, 0, 32)
					tt.Frame()
				}
				t.Fatalf("%q cannot be reached in %s by scrolling Files pane", label, split)
			}
			walk("Files 1–100 of 106", false)
			walk("Next files page", true)
			walk("Files 101–106 of 106", false)
			if f.page != 1 {
				t.Fatal("second file page missing")
			}
			walk("Preview: file-100.txt", true)
			waitFiles(t, f, tt)
			if f.preview != preview {
				t.Fatal("preview worker did not read fixture")
			}
			walk(preview, false)
			walk("Back to files", true)
			if f.preview != "" || f.page != 1 {
				t.Fatal("back lost page or retained preview")
			}
			walk("Folder: zz-docs", true)
			waitFiles(t, f, tt)
			if f.browser.Path() != "zz-docs" || f.page != 0 {
				t.Fatal("folder navigation did not reset page")
			}
			walk("Preview: "+readme, true)
			waitFiles(t, f, tt)
			walk(preview, false)
			walk("Back to files", true)
			walk("Parent folder", true)
			waitFiles(t, f, tt)
			if f.browser.Path() != "." || f.page != 0 {
				t.Fatal("parent navigation did not return to first page")
			}
			walk("Next files page", true)
			if err := os.Remove(filepath.Join(dir, "file-100.txt")); err != nil {
				t.Fatal(err)
			}
			walk("Preview: file-100.txt", true)
			waitFiles(t, f, tt)
			if f.previewErr == "" || f.preview != "" {
				t.Fatal("stale preview did not fail safely")
			}
			walk(f.previewErr, false)
			walk("Back to files", true)
			walk("Refresh files", true)
			waitFiles(t, f, tt)
			walk("Files 101–105 of 105", false)
			if f.page != 1 || f.err != "" {
				t.Fatal("refresh lost valid page or retained error")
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
			walk("Cancel file operation", true)
			close(release)
			waitFiles(t, f, tt)
			if f.browser.Path() != "." || f.page != 1 {
				t.Fatal("cancel replaced current folder or page")
			}
			walk("Files 101–105 of 105", false)
			walk("Preview: file-101.txt", true)
			waitFiles(t, f, tt)
			walk(preview, false)
			old := f.browser
			walk("Revoke folder access", true)
			waitFiles(t, f, tt)
			if f.root != nil || f.browser != nil || f.preview != "" || f.previewName != "" || f.page != 0 || old.Refresh() == nil {
				t.Fatal("revocation did not close the real folder grant and clear preview")
			}
			walk("Choose a folder to browse. No folder is accessed automatically.", false)
			if button, ok := tt.Access("Revoke folder access"); !ok || !button.Disabled {
				t.Fatal("revocation remained enabled without a grant")
			}
			t.Logf("PASS %s: pagination, folder navigation, local preview, stale preview recovery, cancellation and grant revocation", split)
		})
	}
}
