package main

import (
	"errors"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
)

// selectChatProvider applies an explicitly reviewed profile only to an idle,
// unbound conversation. Reload the store to reject stale displayed profiles.
// Selection never starts a request and always drops the previous credential.
func selectChatProvider(ch *chatViewSession, store model.WorkspaceProviderStore, displayed model.ProviderProfile) error {
	if ch == nil || ch.confirmConnection || ch.boundEndpoint != "" || ch.boundModel != "" {
		return errors.New("clear conversation before selecting a provider")
	}
	state := ch.chat.Snapshot()
	if state.Active || len(state.Turns) != 0 {
		return errors.New("clear conversation before selecting a provider")
	}
	r, err := store.Load()
	if err != nil {
		return err
	}
	p, ok := r.Profile(displayed.ID)
	if !ok || p != displayed {
		return errors.New("provider changed; reopen the model picker")
	}
	ch.connectionTest.Invalidate()
	ch.endpoint, ch.modelName, ch.apiKey = p.Endpoint, p.Model, ""
	ch.credentialBinding.Observe(ch.endpoint, ch.modelName, &ch.apiKey)
	return nil
}
