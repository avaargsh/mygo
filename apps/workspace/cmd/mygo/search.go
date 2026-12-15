package main

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/plugins/xerj"
	"github.com/egoist/mygo/ui"
)

func (s *shell) searchSession() *searchSession {
	if c := s.content.Session("search"); c != nil {
		f, _ := c.Value.(*searchSession)
		return f
	}
	return nil
}

func searchSource(hit xerj.Hit) string {
	path := strconv.QuoteToGraphic(hit.Path)
	if hit.Line > 0 {
		return fmt.Sprintf("%s:%d", path, hit.Line)
	}
	return path + " (line unavailable)"
}

func (s *shell) renderSearch(c *ui.Context, snap core.WorkspaceSnapshot, paneID string, f *searchSession) {
	if core.SessionOwner(snap, "search") != paneID {
		ui.Text(c, "Search is displayed in another pane.")
		ui.Button(c, "Show search here").OnClick(func() { s.apply(s.workspace.Focus(paneID)) })
		return
	}
	f.collect()
	// Keep the editable form and results in the same bounded viewport.
	// A short split pane can otherwise clip the query and Find button
	// before the results-only scroll container has any available height.
	ui.Scroll(c.Key("search-content")).Label("Search content").Grow(1).MinHeight(0).MinWidth(0).Children(func() {
		ui.Column(c).Gap(spaceControl).MinWidth(0).Children(func() {
			s.renderSearchContent(c, f)
		})
	})
}

func (s *shell) renderSearchContent(c *ui.Context, f *searchSession) {
	ui.Text(c, "Search local documents").FontSize(fontTitle).Bold()
	if f.managed != nil {
		s.renderManagedSearch(c, f)
		if f.managed.phase != managedReady {
			return
		}
	} else {
		ui.Text(c, "Use an existing XERJ index on this computer. Only the search text is sent to the selected local node.")
	}
	if f.draining != nil {
		ui.Text(c, "Canceling search…")
		return
	}
	if f.pending != nil {
		ui.Text(c, "Searching…")
		ui.Button(c, "Cancel search").OnClick(f.stop)
		return
	}
	if f.managed == nil {
		ui.TextInput(c.Key("search-endpoint"), &f.endpoint).Label("Local XERJ endpoint").MaxLength(256)
		ui.TextInput(c.Key("search-index"), &f.index).Label("Exact index name").Placeholder("Enter the index slug").MaxLength(128)
	}
	ui.Row(c).Gap(spaceControl).Children(func() {
		query := ui.TextInput(c.Key("search-query"), &f.query).Label("Search text").Placeholder("Enter keywords").MaxLength(4096).Grow(1)
		req := f.request()
		disabled := req.query == "" || (!req.managed && req.index == "")
		clicked := ui.Button(c, "Find passages").Disabled(disabled).Clicked()
		if disabled || !(query.Submitted() || clicked) {
			return
		}
		var wake func()
		if window := s.window; window != nil {
			wake = window.Invalidate
		}
		f.start(wake)
	})
	r := f.result
	if r == nil || r.request != f.request() {
		return
	}
	if r.err != nil {
		ui.Text(c, "Search failed: "+r.err.Error())
		return
	}
	if len(r.hits) == 0 {
		ui.Text(c, "No matching passages.")
		return
	}
	label := r.request.index
	if r.request.managed {
		label = "managed selection"
	}
	ui.Text(c, fmt.Sprintf("%d passages · %s", len(r.hits), label)).FontSize(fontSmall)
	ui.Column(c).Gap(spaceControl).Children(func() {
		for i, hit := range r.hits {
			ui.Column(c.Key(strconv.Itoa(i))).Gap(4).Children(func() {
				ui.Text(c, searchSource(hit)).Bold()
				ui.Text(c, hit.Text)
			})
		}
	})
}
