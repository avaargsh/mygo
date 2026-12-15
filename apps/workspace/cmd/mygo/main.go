// MyGo Workspace is a desktop application layered over the MyGo framework.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/ui"
)

type shell struct {
	host            *workspaceHost
	profile         core.WorkspaceProfile
	workspace       *core.Workspace
	window          *mygo.Window
	content         *core.ContentManager
	sequence        int
	status          string
	statePath       string
	theme           string
	dirty           bool
	commands        *core.CommandRegistry
	paletteOpen     bool
	paletteQuery    string
	closePromptOpen bool
	sessionEnding   bool
	sidebar         shellPanel
	chatHistory     chatHistory
	chatRuns        []chatRunEntry
	nextChatRunID   uint64
	modelRequests   model.RequestBudget
}

func (s *shell) nextID(prefix string) string {
	snapshot := s.workspace.Snapshot()
	for {
		s.sequence++
		id := fmt.Sprintf("%s-%d", prefix, s.sequence)
		if layoutHasID(snapshot.Layout, id) {
			continue
		}
		used := false
		for _, pane := range snapshot.Panes {
			for _, tab := range pane.Tabs {
				if tab.ID == id {
					used = true
				}
			}
		}
		if !used {
			return id
		}
	}
}

func layoutHasID(n core.LayoutNode, id string) bool {
	if n.ID == id {
		return true
	}
	for _, child := range n.Children {
		if layoutHasID(child, id) {
			return true
		}
	}
	return false
}

func (s *shell) save() {
	if err := core.SaveState(s.statePath, s.workspace, s.theme); err != nil {
		s.status = "Save failed: " + err.Error()
		log.Print(s.status)
		return
	}
	s.dirty = false
	s.status = "Workspace saved"
}

func (s *shell) setTheme(mode string) {
	s.theme = mode
	applyTheme(mode)
	s.dirty = true
	s.status = ""
}

func (s *shell) apply(err error) {
	s.status = ""
	if err != nil {
		s.status = err.Error()
		log.Print(err)
		return
	}
	s.dirty = true
}

func (s *shell) open(sessionID string) {
	session, err := s.content.Open(sessionID)
	if err != nil {
		s.apply(err)
		return
	}
	snapshot := s.workspace.Snapshot()
	paneID := snapshot.ActivePane
	for _, tab := range snapshot.Panes[paneID].Tabs {
		if tab.SessionID == sessionID {
			s.apply(s.workspace.Activate(paneID, tab.ID))
			return
		}
	}
	s.apply(s.workspace.Open(paneID, core.Tab{ID: s.nextID("tab"), SessionID: session.ID, Title: session.Title}))
}

func (s *shell) split(direction core.Direction) {
	paneID := s.workspace.Snapshot().ActivePane
	s.apply(s.workspace.Split(paneID, s.nextID("split"), s.nextID("pane"), direction, .5))
}

func paneIDs(n core.LayoutNode, ids *[]string) {
	if len(n.Children) == 0 {
		*ids = append(*ids, n.ID)
		return
	}
	for _, child := range n.Children {
		paneIDs(child, ids)
	}
}

func (s *shell) moveNext() {
	snapshot := s.workspace.Snapshot()
	var ids []string
	paneIDs(snapshot.Layout, &ids)
	if len(ids) < 2 {
		return
	}
	for i, id := range ids {
		if id == snapshot.ActivePane {
			s.apply(s.workspace.Move(id, ids[(i+1)%len(ids)], snapshot.Panes[id].ActiveTab))
			return
		}
	}
}

func (s *shell) renderNode(c *ui.Context, snapshot core.WorkspaceSnapshot, n core.LayoutNode) {
	ui.Column(c.Key(n.ID)).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		if len(n.Children) == 0 {
			s.renderPane(c, snapshot, n.ID)
			return
		}
		percent := float32(n.Ratio * 100)
		first := func() { s.renderNode(c, snapshot, n.Children[0]) }
		second := func() { s.renderNode(c, snapshot, n.Children[1]) }
		var splitter ui.Element
		if n.Direction == core.Horizontal {
			splitter = ui.SplitPercent(c, &percent, first, second)
		} else {
			splitter = ui.SplitVerticalPercent(c, &percent, first, second)
		}
		splitter.Fill().MinWidth(0).MinHeight(0).SplitGap(spaceControl).SplitReset(50)
		if splitter.Changed() {
			// A small window can drive the widget to 0 or 100; the domain
			// always requires a strict interior ratio.
			s.apply(s.workspace.Resize(n.ID, float64(min(99, max(1, percent)))/100))
		}
	})
}

func (s *shell) renderPane(c *ui.Context, snapshot core.WorkspaceSnapshot, id string) {
	pane := snapshot.Panes[id]
	border := c.Theme().Border
	if id == snapshot.ActivePane {
		border = c.Theme().Accent
	}
	ui.Column(c).Grow(1).MinHeight(0).MinWidth(0).Padding(spaceControl).Gap(spaceControl).
		Background(c.Theme().Surface).Border(1, border).Radius(radiusPane).Clip().Children(func() {
		label := id
		if id == snapshot.ActivePane {
			label += " (focused)"
		}
		ui.Button(c.Key("focus"), label).OnClick(func() { s.apply(s.workspace.Focus(id)) })
		s.renderTabBar(c, id, pane)
		ui.Divider(c)
		for _, tab := range pane.Tabs {
			if tab.ID == pane.ActiveTab {
				s.renderContent(c, snapshot, id, tab.SessionID)
				return
			}
		}
		ui.Text(c, "Empty pane. Focus it and open a content view.")
	})
}

func (s *shell) renderContent(c *ui.Context, snapshot core.WorkspaceSnapshot, paneID, sessionID string) {
	session := s.content.Session(sessionID)
	if session == nil {
		ui.Text(c, "Content session unavailable: "+sessionID)
		ui.Button(c.Key("retry-content"), "Retry content").OnClick(func() { s.retryContent(sessionID) })
		return
	}
	switch session.ProviderID {
	case "home":
		s.renderHome(c, paneID)
	case "system":
		if system, ok := session.Value.(*systemSession); ok && system != nil {
			s.renderSystem(c, system)
		} else {
			ui.Text(c, "System metrics session unavailable")
		}
	case "runtime":
		ui.Text(c, "Runtime info").FontSize(20).Bold()
		ui.Text(c, fmt.Sprintf("Platform: %s/%s", runtime.GOOS, runtime.GOARCH))
		ui.Text(c, fmt.Sprintf("Logical CPUs available at startup: %d", runtime.NumCPU()))
		ui.Text(c, "Go runtime: "+runtime.Version())
	case "browser":
		if browser, ok := session.Value.(*browserSession); ok && browser != nil {
			s.renderBrowser(c, snapshot, paneID, browser)
		} else {
			ui.Text(c, "Browser session unavailable")
		}
	case "terminal":
		if t, ok := session.Value.(*core.TerminalSession); ok && t != nil {
			s.renderTerminal(c, snapshot, paneID, t)
		} else {
			ui.Text(c, "Terminal session unavailable")
		}
	case "search":
		if f, ok := session.Value.(*searchSession); ok && f != nil {
			s.renderSearch(c, snapshot, paneID, f)
		} else {
			ui.Text(c, "Search session unavailable")
		}
	case "files":
		if files, ok := session.Value.(*filesSession); ok && files != nil {
			s.renderFiles(c, files)
		} else {
			ui.Text(c, "Files session unavailable")
		}
	case "chat":
		if ch, ok := session.Value.(*chatViewSession); ok && ch != nil {
			s.renderChat(c, snapshot, paneID, ch)
		} else {
			ui.Text(c, "Chat session unavailable")
		}
	case "runs":
		s.renderRunHistory(c)
	case "notes":
		n, ok := session.Value.(*core.Note)
		if !ok || n == nil {
			ui.Text(c, "Notes session unavailable")
			return
		}
		ui.Text(c, "Markdown note").FontSize(fontTitle).Bold()
		ui.TextArea(c, &n.Text).Label("Markdown source").Placeholder("Write Markdown…").Grow(1).MaxLength(1 << 18)
		ui.Button(c, "Save note").OnClick(s.saveNote)
	default:
		ui.Text(c, "Content provider unavailable: "+sessionID)
	}
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--webview-smoke" {
		runWebViewSmoke()
		return
	}
	config, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	dir := filepath.Join(config, "MyGoWorkspace")
	if err := os.MkdirAll(dir, 0700); err != nil {
		log.Fatal(err)
	}
	h, err := newWorkspaceHost(dir)
	if err != nil {
		log.Fatalf("Cannot open Workspace (existing files preserved): %v", err)
	}
	if len(os.Args) > 1 && os.Args[1] == "--recover-migration-search-config" {
		if len(os.Args) != 3 {
			log.Fatal("Usage: mygo --recover-migration-search-config /absolute/private/config.json")
		}
		if err := recoverMigrationSearchConfig(h, os.Args[2]); err != nil {
			log.Fatalf("Managed migration recovery rejected: %v", err)
		}
		fmt.Println("Recovered cold runtime fence. Nothing launched; fresh explicit authorization is required.")
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "--migration-search-config" {
		if err := configureMigrationSearch(h, os.Args[2]); err != nil {
			log.Fatalf("Managed migration config rejected: %v", err)
		}
	} else if len(os.Args) > 1 && os.Args[1] == "--migration-search-config" {
		log.Fatal("Usage: mygo --migration-search-config /absolute/private/config.json")
	}
	// OnQuit also covers the framework's forced loop stop. No managed
	// worker calls synchronous native APIs, so final cleanup cannot need
	// the UI loop. Normal close/switch only request cancellation.
	mygo.App.OnQuit(h.drainManagedSearch)
	applyTheme(h.current.theme)
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if e.SessionEnding {
			for _, s := range h.loaded {
				s.sessionEnding = true
			}
		}
	})
	mygo.App.WhenReady(func() {
		h.window = mygo.NewWindow(mygo.WindowOptions{
			Title:   "MyGo Workspace",
			Width:   1000,
			Height:  680,
			Content: ui.View(h.view),
		})
		h.current.window = h.window
		h.window.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{Role: mygo.RoleAppMenu},
			{Label: "File", Submenu: []*mygo.MenuItem{
				{Label: "Save workspace", Accelerator: "CmdOrCtrl+S", Click: func(*mygo.MenuItem, *mygo.Window) {
					h.current.runCommand("workspace.save")
					h.window.Invalidate()
				}},
				mygo.Separator(),
				{Label: "Close window", Accelerator: "CmdOrCtrl+W", Click: func(*mygo.MenuItem, *mygo.Window) {
					h.window.Close()
				}},
			}},
			{Role: mygo.RoleEditMenu},
			{Label: "View", Submenu: []*mygo.MenuItem{
				{Label: "Split right", Accelerator: "CmdOrCtrl+Shift+E", Click: func(*mygo.MenuItem, *mygo.Window) {
					h.current.runCommand("layout.split-right")
					h.window.Invalidate()
				}},
			}},
			{Label: "Window", Submenu: []*mygo.MenuItem{{Role: mygo.RoleMinimize}}},
		}))
		h.window.OnClose(func(e *mygo.CloseEvent) {
			if !h.confirmClose(mygo.Dialog.Message) {
				e.PreventDefault()
				h.window.Invalidate()
			}
		})
		h.window.OnClosed(func() {
			for _, s := range h.loaded {
				s.closeContent()
			}
		})
	})
	err = mygo.App.Run()
	h.drainManagedSearch()
	if err != nil {
		log.Fatal(err)
	}
}
