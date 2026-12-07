package main

import (
	"errors"
	"slices"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/apps/workspace/core"
)

// Only detached named chats are releasable. TabReferences includes inactive
// tabs in every pane, unlike SessionOwner which selects the mounted view.
func (s *shell) chatReleaseBlock(snapshot core.WorkspaceSnapshot, session *core.ContentSession) string {
	if session == nil || session.ProviderID != "chat" || !validChatInstanceID(session.ID) ||
		s.content.Session(session.ID) != session {
		return "Chat session is unavailable"
	}
	ch, ok := session.Value.(*chatViewSession)
	if !ok || ch == nil {
		return "Chat session is unavailable"
	}
	if core.ResolveContentViews(snapshot, session.ID).TabReferences != 0 {
		return "Close all Chat tabs first."
	}
	state := ch.chat.Snapshot()
	if state.Active || ch.connectionTest.Active() || ch.providerPicker.discovery.Active() {
		return "Wait for model requests to finish."
	}
	if ch.draft != "" || ch.searchExcerpt != nil || ch.searchExcerptOpen {
		return "Reopen Chat to review the draft or excerpt."
	}
	if ch.archiveConfirm || len(state.Turns) > ch.archivedTurns {
		return "Reopen Chat and explicitly save its archive."
	}
	return ""
}

// Release never writes or deletes an archive. Revalidate the exact saved
// conversation immediately before dropping the only live copy; a previously
// successful save is not proof that the file is still available or unchanged.
func (s *shell) verifyReleaseArchive(ch *chatViewSession) error {
	state := ch.chat.Snapshot()
	if len(state.Turns) == 0 {
		return nil
	}
	if _, err := s.chatArchiveDirectory(); err != nil {
		return err
	}
	saved, endpoint, modelName, err := model.LoadChatArchive(s.chatArchivePath(ch))
	if err != nil {
		return err
	}
	if endpoint != ch.boundEndpoint || modelName != ch.boundModel || !slices.Equal(saved.Snapshot().Turns, state.Turns) {
		return errors.New("saved Chat archive does not match the live conversation")
	}
	return nil
}

func (s *shell) releaseNamedChat(session *core.ContentSession) {
	// The click may refer to an earlier frame; always recheck identity,
	// references and busy/dirty state before changing anything.
	if reason := s.chatReleaseBlock(s.workspace.Snapshot(), session); reason != "" {
		s.status = reason
		return
	}
	ch := session.Value.(*chatViewSession)
	if err := s.verifyReleaseArchive(ch); err != nil {
		s.status = "Cannot release Chat: " + err.Error() + ". Reopen and save the archive."
		return
	}
	if err := ch.chat.Clear(); err != nil {
		s.status = "Cannot release Chat: " + err.Error()
		return
	}
	// Run History may retain settled ChatRun handles pointing to ch.chat. Clear
	// transcript and UI-owned private state without erasing run-local evidence.
	ch.connectionTest.Invalidate()
	ch.providerPicker = providerPicker{}
	ch.credentialBinding = model.CredentialBinding{}
	ch.endpoint, ch.modelName, ch.boundEndpoint, ch.boundModel = "", "", "", ""
	ch.apiKey, ch.draft = "", ""
	ch.searchExcerpt, ch.searchExcerptOpen = nil, false
	ch.archivedTurns, ch.archiveConfirm, ch.confirmConnection = 0, false, false
	s.content.ReleaseInstance(session)
	s.status = "Chat released; saved archives are unchanged."
}
