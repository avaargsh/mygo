package main

import (
	"fmt"
	"os"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/ui"
)

const filesPageSize = 100

// filesSession retains an explicitly selected root only in memory.
type filesSession struct {
	root        *os.Root
	browser     *core.FileBrowser
	label       string
	previewName string
	preview     string
	previewErr  string
	page        int
}

func (f *filesSession) clampPage(entryCount int) {
	if f.page < 0 {
		f.page = 0
	}
	last := 0
	if entryCount > 0 {
		last = (entryCount - 1) / filesPageSize
	}
	if f.page > last {
		f.page = last
	}
}

func (f *filesSession) close() error {
	if f.root != nil {
		if err := f.root.Close(); err != nil {
			return err
		}
	}
	f.root, f.browser, f.label = nil, nil, ""
	f.previewName, f.preview, f.previewErr = "", "", ""
	f.page = 0
	return nil
}

func (s *shell) previewFile(f *filesSession, name string) {
	f.previewName, f.preview, f.previewErr = name, "", ""
	if f.browser == nil {
		f.previewErr = "folder access has been revoked"
		return
	}
	data, err := f.browser.ReadFile(name, 256<<10)
	if err != nil {
		f.previewErr = err.Error()
		return
	}
	if !utf8.Valid(data) {
		f.previewErr = "preview supports UTF-8 text files only"
		return
	}
	f.preview = string(data)
}

func (s *shell) selectFilesRoot(f *filesSession) {
	if s.window == nil {
		s.status = "desktop window not ready"
		return
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: s.window, Title: "Choose a directory to browse", Directory: true,
	})
	if err != nil {
		s.status = "Directory selection failed: " + err.Error()
		return
	}
	if len(paths) == 0 {
		return
	}
	root, err := os.OpenRoot(paths[0])
	if err != nil {
		s.status = "Directory open failed: " + err.Error()
		return
	}
	browser, err := core.NewFileBrowser(root.FS())
	if err != nil {
		root.Close()
		s.status = "Directory listing failed: " + err.Error()
		return
	}
	if err := f.close(); err != nil {
		root.Close()
		s.status = "Previous folder access could not be revoked: " + err.Error()
		return
	}
	f.root, f.browser, f.label = root, browser, paths[0]
	s.fileResult(nil)
}

func (s *shell) fileResult(err error) {
	s.status = ""
	if err != nil {
		s.status = "Files: " + err.Error()
	}
}

func (s *shell) navigateFiles(f *filesSession, navigate func() error) {
	err := navigate()
	if err == nil {
		f.page = 0
	}
	s.fileResult(err)
}

func (s *shell) filesSession() *filesSession {
	if v := s.content.Session("files"); v != nil {
		f, _ := v.Value.(*filesSession)
		return f
	}
	return nil
}

func (s *shell) renderFiles(c *ui.Context, f *filesSession) {
	ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
		ui.Button(c, "Choose folder").OnClick(func() { s.selectFilesRoot(f) })
		ui.Button(c, "Revoke folder access").Disabled(f.browser == nil).OnClick(func() { s.fileResult(f.close()) })
	})
	if f.browser == nil {
		ui.Text(c, "Choose a folder to browse. No folder is accessed automatically.")
		return
	}
	b := f.browser
	ui.Text(c, f.label)
	ui.Text(c, b.Path())
	if f.previewName != "" {
		ui.Row(c).Gap(spaceControl).Children(func() {
			ui.Text(c, "Preview: "+f.previewName)
			ui.Button(c, "Back to files").OnClick(func() {
				f.previewName, f.preview, f.previewErr = "", "", ""
			})
		})
		if f.previewErr != "" {
			ui.Text(c, f.previewErr)
		} else {
			ui.Scroll(c).Grow(1).Children(func() { ui.Text(c, f.preview) })
		}
		return
	}
	ui.Row(c).Gap(spaceControl).Children(func() {
		ui.Button(c, "Parent folder").Disabled(b.Path() == ".").OnClick(func() { s.navigateFiles(f, b.Up) })
		ui.Button(c, "Refresh files").OnClick(func() { s.fileResult(b.Refresh()) })
	})
	entries := b.Entries()
	f.clampPage(len(entries))
	start := f.page * filesPageSize
	end := min(start+filesPageSize, len(entries))
	rangeLabel := "Files 0 of 0"
	if len(entries) > 0 {
		rangeLabel = fmt.Sprintf("Files %d–%d of %d", start+1, end, len(entries))
	}
	ui.Row(c).Gap(spaceControl).Children(func() {
		ui.Button(c, "Previous files page").Disabled(f.page == 0).OnClick(func() {
			if f.page > 0 {
				f.page--
			}
		})
		ui.Text(c, rangeLabel)
		ui.Button(c, "Next files page").Disabled(end >= len(entries)).OnClick(func() {
			if end < len(entries) {
				f.page++
			}
		})
	})
	ui.Scroll(c).Grow(1).Children(func() {
		ui.Column(c).Gap(4).Children(func() {
			for _, entry := range entries[start:end] {
				ui.Row(c.Key(entry.Name)).Children(func() {
					if entry.Directory {
						ui.Button(c, "Folder: "+entry.Name).OnClick(func() { s.navigateFiles(f, func() error { return b.Enter(entry.Name) }) })
					} else if entry.Regular && !entry.Symlink {
						ui.Button(c, "Preview: "+entry.Name).OnClick(func() { s.previewFile(f, entry.Name) })
					} else {
						ui.Text(c, "Unsupported: "+entry.Name)
					}
				})
			}
		})
	})
}
