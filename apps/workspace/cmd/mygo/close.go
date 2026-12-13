package main

import (
	"fmt"

	"github.com/egoist/mygo"
)

const (
	closeSave = iota
	closeDiscard
	closeCancel
)

// countUnsavedChats checks live sessions, including those with no open tab.
func (s *shell) countUnsavedChats() int {
	count := 0
	for _, session := range s.content.SessionsForProvider("chat") {
		ch, ok := session.Value.(*chatViewSession)
		if !ok || ch == nil {
			continue
		}
		state := ch.chat.Snapshot()
		if ch.draft != "" || ch.searchExcerpt != nil || state.Active || len(state.Turns) > ch.archivedTurns {
			count++
		}
	}
	return count
}

// confirmClose also checks retained Notes and Chat sessions. Only layout and
// Notes can be saved here: writing plaintext Chat archives requires a separate,
// explicit confirmation in Chat. A canceled close does not discard live state.
func (s *shell) confirmClose(dialog func(mygo.MessageOptions) (mygo.MessageResult, error)) bool {
	if s.sessionEnding {
		return true
	}
	if s.closePromptOpen {
		return false
	}
	note := s.note()
	saveChanges := s.dirty || (note != nil && note.Dirty())
	unsavedChats := s.countUnsavedChats()
	if !saveChanges && unsavedChats == 0 {
		return true
	}
	s.closePromptOpen = true
	defer func() { s.closePromptOpen = false }()
	message := "Save your changes before closing?"
	if s.profile.Name != "" {
		message = fmt.Sprintf("Save changes to %q before closing?", s.profile.Name)
	}
	opts := mygo.MessageOptions{
		Parent:             s.window,
		Type:               mygo.MessageWarning,
		Title:              "MyGo Workspace",
		Message:            message,
		Buttons:            []string{"Save and Close", "Close Without Saving", "Cancel"},
		DefaultButton:      closeCancel,
		CancelButton:       closeCancel,
		DestructiveButtons: []int{closeDiscard},
	}
	if unsavedChats > 0 {
		name := "this workspace"
		if s.profile.Name != "" {
			name = fmt.Sprintf("%q", s.profile.Name)
		}
		opts.Message = fmt.Sprintf("Close %s with unsaved Chat content?", name)
		opts.Detail = fmt.Sprintf("%d Chat session(s) have unsent drafts, attached excerpts, unarchived conversation turns or active generation. Closing loses this content and requests cancellation of active generation. To retain a conversation, cancel and explicitly save its local plaintext archive in Chat. Unsent drafts and excerpts are never archived.", unsavedChats)
		if saveChanges {
			opts.Buttons = []string{"Save Layout/Notes, Discard Chat", "Discard All and Close", "Cancel"}
			opts.DestructiveButtons = []int{closeSave, closeDiscard}
		} else {
			opts.Buttons = []string{"Discard Chat and Close", "Cancel"}
			opts.DefaultButton, opts.CancelButton = 1, 1
			opts.DestructiveButtons = []int{0}
		}
	}
	result, err := dialog(opts)
	if err != nil {
		s.status = "Could not confirm close: " + err.Error()
		return false
	}
	if unsavedChats > 0 && !saveChanges {
		return result.Button == 0
	}
	switch result.Button {
	case closeDiscard:
		return true
	case closeSave:
		if note := s.note(); note != nil && note.Dirty() {
			s.saveNote()
			if note.Dirty() {
				return false
			}
		}
		if s.dirty {
			s.save()
		}
		return !s.dirty
	default:
		return false
	}
}
