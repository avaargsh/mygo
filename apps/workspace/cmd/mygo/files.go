package main

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/ui"
)

func (s *shell) filesWake() func() {
	if s.window != nil {
		return s.window.Invalidate
	}
	return nil
}

func (s *shell) selectFilesRoot(f *filesSession) {
	if f.busy() {
		return
	}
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
	f.choose(paths[0], s.filesWake())
}

func (s *shell) fileResult(err error) {
	s.status = ""
	if err != nil {
		s.status = "Files: " + err.Error()
	}
}

func (s *shell) filesSession() *filesSession {
	if s.content == nil {
		return nil
	}
	if v := s.content.Session("files"); v != nil {
		f, _ := v.Value.(*filesSession)
		return f
	}
	return nil
}

func (s *shell) renderFiles(c *ui.Context, f *filesSession) {
	// A short pane must not spend its entire height on folder and
	// pagination controls. Keep the grant controls, listing and preview
	// in one scroll viewport so navigation and revocation stay reachable.
	ui.Scroll(c.Key("files-content")).Label("Files content").Grow(1).MinHeight(0).MinWidth(0).Children(func() {
		ui.Column(c).Gap(spaceControl).MinWidth(0).Children(func() {
			s.renderFilesContent(c, f)
		})
	})
}

func (s *shell) renderFilesContent(c *ui.Context, f *filesSession) {
	ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
		ui.Button(c, "Choose folder").Disabled(f.busy()).OnClick(func() { s.selectFilesRoot(f) })
		ui.Button(c, "Revoke folder access").Disabled(f.browser == nil && f.pending == nil).OnClick(func() { s.fileResult(f.close()) })
	})
	if f.err != "" {
		ui.Text(c, f.err)
	}
	if f.browser != nil {
		ui.Text(c, f.label)
		ui.Text(c, f.browser.Path())
	}
	if f.pending != nil {
		ui.Text(c, f.pending.label)
		ui.Button(c, "Cancel file operation").OnClick(f.cancelOperation)
		return
	}
	if f.draining != nil {
		ui.Text(c, "Canceled; waiting for filesystem operation to finish…")
		return
	}
	if f.browser == nil {
		ui.Text(c, "Choose a folder to browse. No folder is accessed automatically.")
		return
	}
	b := f.browser
	if f.previewName != "" {
		ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
			ui.Text(c, "Preview: "+f.previewName)
			ui.Button(c, "Back to files").OnClick(func() {
				f.clearPreview()
			})
		})
		if f.previewErr != "" {
			ui.Text(c, f.previewErr)
		} else {
			ui.Text(c, f.preview)
		}
		return
	}
	ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
		ui.Button(c, "Parent folder").Disabled(b.Path() == ".").OnClick(func() { f.navigate(s.filesWake(), (*core.FileBrowser).Up) })
		ui.Button(c, "Refresh files").OnClick(func() { f.navigate(s.filesWake(), (*core.FileBrowser).Refresh) })
	})
	entries := b.Entries()
	page, start, end := filesPageBounds(f.page, len(entries))
	rangeLabel := "Files 0 of 0"
	if len(entries) > 0 {
		rangeLabel = fmt.Sprintf("Files %d–%d of %d", start+1, end, len(entries))
	}
	ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
		ui.Button(c, "Previous files page").Disabled(page == 0).OnClick(func() {
			if !f.busy() && f.browser == b && page > 0 {
				f.page = page - 1
			}
		})
		ui.Text(c, rangeLabel)
		ui.Button(c, "Next files page").Disabled(end >= len(entries)).OnClick(func() {
			if !f.busy() && f.browser == b && end < len(entries) {
				f.page = page + 1
			}
		})
	})
	ui.Column(c).Gap(4).Children(func() {
		for _, entry := range entries[start:end] {
			ui.Row(c.Key(entry.Name)).Children(func() {
				if entry.Directory {
					ui.Button(c, "Folder: "+entry.Name).OnClick(func() { f.navigate(s.filesWake(), func(b *core.FileBrowser) error { return b.Enter(entry.Name) }) })
				} else if entry.Regular && !entry.Symlink {
					ui.Button(c, "Preview: "+entry.Name).OnClick(func() { f.previewFile(entry.Name, s.filesWake()) })
				} else {
					ui.Text(c, "Unsupported: "+entry.Name)
				}
			})
		}
	})
}
