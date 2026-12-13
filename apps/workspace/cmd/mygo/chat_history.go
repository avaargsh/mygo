package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	chatHistoryPageSize            = 10
	maxChatHistoryDirectoryEntries = 5000
)

type savedChat struct {
	id       string
	modified time.Time
}

type chatHistory struct {
	open    bool
	entries []savedChat
	page    int
	err     string
}

// archiveSessionID accepts only the existing default and generated-instance
// filenames. No file content or user-supplied path is interpreted by history.
func archiveSessionID(name string) (string, bool) {
	id, ok := strings.CutSuffix(name, ".json")
	return id, ok && (id == "chat" || validChatInstanceID(id))
}

func (s *shell) chatArchiveDirectory() (string, error) {
	if s.statePath == "" {
		return "", errors.New("workspace storage unavailable")
	}
	dir := filepath.Dir(s.statePath)
	if s.host != nil {
		registered, err := s.host.catalog.Directory(s.profile.ID)
		if err != nil {
			return "", err
		}
		if registered != dir {
			return "", errors.New("workspace storage changed")
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("workspace storage is not a directory")
	}
	return dir, nil
}

// listSavedChats enumerates bounded directory metadata only. In particular,
// it never reads the plaintext archive or creates a live Chat session.
func listSavedChats(dir string) ([]savedChat, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("workspace storage is not a directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, errors.New("workspace storage changed during open")
	}
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var entries []savedChat
	scanned := 0
	for {
		batch, err := f.ReadDir(min(128, maxChatHistoryDirectoryEntries+1-scanned))
		scanned += len(batch)
		if scanned > maxChatHistoryDirectoryEntries {
			return nil, errors.New("workspace exceeds 5000-entry history listing limit")
		}
		if err != nil && err != io.EOF {
			return nil, err
		}
		for _, e := range batch {
			id, ok := archiveSessionID(e.Name())
			if !ok {
				continue
			}
			info, err := root.Lstat(e.Name())
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if info.Mode().IsRegular() {
				entries = append(entries, savedChat{id: id, modified: info.ModTime()})
			}
		}
		if err == io.EOF {
			break
		}
		if len(batch) == 0 {
			return nil, errors.New("history listing made no progress")
		}
	}
	slices.SortFunc(entries, func(a, b savedChat) int {
		if cmp := b.modified.Compare(a.modified); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.id, b.id)
	})
	return entries, nil
}

func (s *shell) refreshChatHistory() {
	h := &s.chatHistory
	h.entries, h.page, h.err = nil, 0, ""
	dir, err := s.chatArchiveDirectory()
	if err == nil {
		h.entries, err = listSavedChats(dir)
	}
	if err != nil {
		h.err = "Chat history unavailable: " + err.Error()
	}
}

func (s *shell) showChatHistory() {
	s.refreshChatHistory()
	s.chatHistory.open = true
}

func (s *shell) openSavedChat(id string) {
	h := &s.chatHistory
	// An archive may have disappeared or changed type since the list opened.
	if id != "chat" && !validChatInstanceID(id) {
		h.err = "Invalid Chat archive identity"
		return
	}
	dir, err := s.chatArchiveDirectory()
	if err == nil {
		var info os.FileInfo
		info, err = os.Lstat(filepath.Join(dir, id+".json"))
		if err == nil && !info.Mode().IsRegular() {
			err = errors.New("chat archive is not a regular file")
		}
	}
	if err != nil {
		h.err = "Chat archive unavailable; refresh history: " + err.Error()
		return
	}
	if _, err := restoreContentSession(s.content, id); err != nil {
		h.err = "Could not open Chat: " + err.Error()
		return
	}
	// Reuse the tab if it already exists in any pane; never replace a live
	// conversation or load plaintext through this metadata-only action.
	snapshot := s.workspace.Snapshot()
	var panes []string
	paneIDs(snapshot.Layout, &panes)
	for _, paneID := range panes {
		for _, tab := range snapshot.Panes[paneID].Tabs {
			if tab.SessionID == id {
				s.apply(s.workspace.Activate(paneID, tab.ID))
				h.open = false
				return
			}
		}
	}
	s.open(id)
	h.open = false
}

func (s *shell) renderChatHistory(c *ui.Context) {
	h := &s.chatHistory
	ui.Modal(c.Key("chat-history"), &h.open, func() {
		ui.Text(c, "Saved Chat history").FontSize(fontTitle).Bold()
		ui.Text(c, "Open a saved Chat tab, then choose Load chat archive. Existing live Chat is kept unchanged.").FontSize(fontSmall).MaxWidth(440)
		width, _ := c.Size()
		if h.err != "" {
			ui.Text(c, h.err).FontSize(fontSmall).MaxWidth(440)
		}
		if len(h.entries) == 0 {
			if h.err == "" {
				ui.Text(c, "No saved Chat archives in this workspace.")
			}
		} else {
			start := h.page * chatHistoryPageSize
			end := min(start+chatHistoryPageSize, len(h.entries))
			ui.Text(c, fmt.Sprintf("Archives %d–%d of %d", start+1, end, len(h.entries))).FontSize(fontSmall)
			ui.Scroll(c.Key(h.page)).Width(max(1, min(480, width-80))).Height(230).Children(func() {
				ui.Column(c).Gap(spaceControl).Children(func() {
					for _, entry := range h.entries[start:end] {
						ui.Column(c.Key(entry.id)).Gap(2).Children(func() {
							label := "Open saved Chat"
							if entry.id != "chat" {
								label += " " + strings.TrimPrefix(entry.id, chatInstancePrefix)
							}
							ui.Button(c, label).OnClick(func() { s.openSavedChat(entry.id) })
							ui.Text(c, "Modified: "+entry.modified.Local().Format("2006-01-02 15:04:05")).FontSize(fontSmall)
						})
					}
				})
			})
			ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
				ui.Button(c, "Previous archive page").Disabled(start == 0).OnClick(func() { h.page-- })
				ui.Button(c, "Next archive page").Disabled(end == len(h.entries)).OnClick(func() { h.page++ })
			})
		}
		ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
			ui.Button(c, "Refresh chat history").OnClick(s.refreshChatHistory)
			ui.Button(c, "Close chat history").OnClick(func() { h.open = false })
		})
	})
}
