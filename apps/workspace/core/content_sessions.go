package core

import "sort"

// SessionsForProvider returns a deterministic list of existing sessions.
// Like Session, the returned session values belong to the UI owner.
func (m *ContentManager) SessionsForProvider(providerID string) []*ContentSession {
	var sessions []*ContentSession
	for _, s := range m.sessions {
		if s.ProviderID == providerID {
			sessions = append(sessions, s)
		}
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].ID < sessions[j].ID })
	return sessions
}

// ReleaseInstance removes one exact named session from the manager. The UI
// owner must first ensure no tab references or active resources remain.
// Defaults and stale pointers (including instances from another manager) are
// rejected; a later explicit OpenInstance can reuse the ID with fresh state.
func (m *ContentManager) ReleaseInstance(session *ContentSession) bool {
	if session == nil || session.ID == session.ProviderID || m.sessions[session.ID] != session {
		return false
	}
	delete(m.sessions, session.ID)
	return true
}
