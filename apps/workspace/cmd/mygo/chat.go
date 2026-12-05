package main

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/ui"
)

// chatViewSession owns UI drafts; ChatSession and ConnectionTestSession own their background work.
// Connection details are archived only explicitly; credentials and drafts never are.
type chatViewSession struct {
	sessionID         string
	chat              model.ChatSession
	endpoint          string
	modelName         string
	apiKey            string
	draft             string
	boundEndpoint     string
	boundModel        string
	archiveConfirm    bool
	archivedTurns     int // turn count of the last successful explicit save or load; reset on Clear
	confirmConnection bool
	searchExcerpt     *chatSearchExcerpt
	searchExcerptOpen bool
	providerPicker    providerPicker
	connectionTest    model.ConnectionTestSession
	credentialBinding model.CredentialBinding
}

func (s *shell) chatSession() *chatViewSession {
	if v := s.content.Session("chat"); v != nil {
		chat, _ := v.Value.(*chatViewSession)
		return chat
	}
	return nil
}

func (s *shell) syncChatCredential(ch *chatViewSession) bool {
	if ch.credentialBinding.Observe(ch.endpoint, ch.modelName, &ch.apiKey) {
		s.status = "Model connection changed; re-enter its API key if required"
		return true
	}
	return false
}

func (s *shell) sendChat(ch *chatViewSession) {
	if s.syncChatCredential(ch) {
		return
	}
	if ch.connectionTest.Active() {
		s.status = "Wait for the model inference test to finish or cancel it"
		return
	}
	if ch.confirmConnection {
		s.status = "Confirm the restored model before sending"
		return
	}
	if ch.boundEndpoint != "" && (ch.endpoint != ch.boundEndpoint || ch.modelName != ch.boundModel) {
		s.status = "Clear conversation before changing its model connection"
		return
	}
	client, err := model.NewClient(ch.endpoint, ch.modelName)
	if err != nil {
		s.status = err.Error()
		return
	}
	stream := func(ctx context.Context, key string, messages []model.Message, emit func(string) error) (model.Completion, error) {
		defer client.Close()
		return client.Stream(ctx, key, messages, emit)
	}
	var excerpt string
	if ch.searchExcerpt != nil {
		excerpt = ch.searchExcerpt.text
	}
	run, err := ch.chat.StartRunWithBudget(&s.modelRequests, context.Background(), stream, ch.apiKey, ch.draft, excerpt, nil)
	if err != nil {
		client.Close()
		s.status = err.Error()
		return
	}
	ch.archiveConfirm = false
	ch.connectionTest.TrackChatRun(run, ch.endpoint, ch.modelName)
	s.recordChatRun(chatIdentity(ch), run)
	ch.boundEndpoint, ch.boundModel = ch.endpoint, ch.modelName
	ch.apiKey, ch.draft = "", ""
	ch.searchExcerpt, ch.searchExcerptOpen = nil, false
	s.status = ""
}

// Keep the user's credential when admission or validation rejects the probe.
func (s *shell) startModelInferenceTest(ch *chatViewSession) {
	if s.syncChatCredential(ch) || ch.confirmConnection || ch.chat.Snapshot().Active {
		return
	}
	if err := ch.connectionTest.StartWithBudget(&s.modelRequests, context.Background(), ch.endpoint, ch.modelName, ch.apiKey); err != nil {
		s.status = "Could not start model inference test: " + err.Error()
		return
	}
	ch.apiKey = ""
	s.status = ""
}

// renderModelInferenceTest exposes a separate, explicit readiness check. It
// sends a fixed non-sensitive prompt and never adds the result to chat history.
func (s *shell) renderModelInferenceTest(c *ui.Context, ch *chatViewSession) {
	// Chat can finish between the frame's initial poll and its chat snapshot.
	// Consume the terminal outcome before showing readiness in the idle UI.
	ch.connectionTest.Poll(ch.endpoint, ch.modelName)
	result := ch.connectionTest.Snapshot()
	ui.Text(c, "Test sends one separate short prompt with an 8-token output cap; it does not enter chat history and may consume provider quota or incur charges.").FontSize(fontSmall)
	if ch.connectionTest.Active() {
		ui.Text(c, result.Message).FontSize(fontSmall)
		ui.Button(c, "Cancel model inference test").OnClick(func() { ch.connectionTest.Cancel() })
		return
	}
	ui.Button(c, "Test model inference").
		Disabled(ch.confirmConnection || strings.TrimSpace(ch.endpoint) == "" || strings.TrimSpace(ch.modelName) == "").
		OnClick(func() { s.startModelInferenceTest(ch) })
	if result.Message != "" {
		ui.Text(c, result.Message).FontSize(fontSmall)
	}
	if !result.CheckedAt.IsZero() {
		ui.Text(c, "Last test: "+result.CheckedAt.Local().Format("2006-01-02 15:04:05")+" · "+result.Duration.Round(time.Millisecond).String()).FontSize(fontSmall)
	}
	if result.State == model.ConnectionTestSucceeded {
		// Schedule only a local repaint at evidence expiry, never another probe.
		if remaining := time.Until(result.CheckedAt.Add(model.ConnectionTestFreshness)); remaining > 0 {
			c.After(remaining)
		} else {
			c.After(time.Millisecond)
		}
	}
}

// retryDraftForChat protects unsent user work and the exact conversation
// binding. Preparing a draft never sends a request.
func retryDraftForChat(ch *chatViewSession) (string, bool) {
	if ch.draft != "" || ch.searchExcerpt != nil || ch.searchExcerptOpen ||
		ch.archiveConfirm || ch.confirmConnection || ch.connectionTest.Active() ||
		ch.boundEndpoint == "" || ch.endpoint != ch.boundEndpoint || ch.modelName != ch.boundModel {
		return "", false
	}
	return ch.chat.RetryDraft()
}

func (s *shell) prepareChatRetry(ch *chatViewSession) {
	prompt, ok := retryDraftForChat(ch)
	if !ok {
		s.status = "Retry draft unavailable; keep your current draft and connection unchanged"
		return
	}
	ch.draft = prompt
	s.status = "Review the failed message, enter an API key if required, and explicitly send. Previous Search excerpts are not attached."
}

func (s *shell) clearChat(ch *chatViewSession) {
	if err := ch.chat.Clear(); err != nil {
		s.status = err.Error()
		return
	}
	ch.boundEndpoint, ch.boundModel, ch.apiKey = "", "", ""
	ch.archivedTurns = 0
	ch.connectionTest.Invalidate()
	ch.draft = ""
	ch.searchExcerpt, ch.searchExcerptOpen = nil, false
	ch.archiveConfirm, ch.confirmConnection = false, false
	s.status = ""
}

func (s *shell) renderChat(c *ui.Context, snapshot core.WorkspaceSnapshot, paneID string, ch *chatViewSession) {
	s.syncChatCredential(ch)
	ch.connectionTest.Poll(ch.endpoint, ch.modelName)
	if ch.connectionTest.Active() {
		c.After(100 * time.Millisecond)
	}
	if core.SessionOwner(snapshot, chatIdentity(ch)) != paneID {
		ui.Text(c, "Chat is displayed in another pane.")
		ui.Button(c, "Show chat here").OnClick(func() { s.apply(s.workspace.Focus(paneID)) })
		return
	}
	state := ch.chat.Snapshot()
	// A split pane can be shorter than the connection and composer controls.
	// Give the whole Chat view one vertical scroll viewport, not just the
	// transcript: otherwise fixed controls exhaust the pane and leave the
	// transcript (or even Send) clipped with no way to reach it.
	ui.Scroll(c.Key("chat-content")).Label("Chat content").Grow(1).MinHeight(0).MinWidth(0).Children(func() {
		ui.Column(c).Gap(spaceControl).MinWidth(0).Children(func() {
			s.renderChatContent(c, ch, state)
		})
	})
}

func (s *shell) renderChatContent(c *ui.Context, ch *chatViewSession, state model.ChatSnapshot) {
	ui.Text(c, "Model chat").Bold()
	if ch.boundEndpoint == "" {
		ui.TextInput(c.Key("chat-endpoint"), &ch.endpoint).Label("Chat completions endpoint").Placeholder("https://host/v1/chat/completions")
		ui.TextInput(c.Key("chat-model"), &ch.modelName).Label("Model name")
		s.syncChatCredential(ch)
		ch.connectionTest.Poll(ch.endpoint, ch.modelName)
		if !state.Active && !ch.confirmConnection {
			s.renderProviderPicker(c, ch)
		}
	} else {
		ui.Text(c, "Endpoint: "+ch.boundEndpoint)
		ui.Text(c, "Model: "+ch.boundModel)
	}
	// Keep input and send controls ahead of the transcript in scroll order.
	if state.Active {
		c.After(100 * time.Millisecond)
		ui.Text(c, "Generation active")
		ui.Button(c, "Stop generation").OnClick(func() { ch.chat.Cancel() })
	} else {
		if ch.confirmConnection {
			ui.Text(c, "Review the restored endpoint and model. Confirm before allowing future sends.")
			ui.Button(c, "Confirm restored model").OnClick(func() { ch.confirmConnection = false; s.status = "" })
		}
		ui.TextArea(c.Key("chat-message"), &ch.draft).Label("Message").Placeholder("Write a message…").Height(64).MinHeight(48).MaxLength(8192)
		ui.TextInput(c.Key("chat-credential"), &ch.apiKey).Password().MaxLength(8192).Label("API key (optional; cleared on send or test)")
		s.renderModelInferenceTest(c, ch)
		sendLabel := "Send message"
		if ch.searchExcerpt != nil {
			sendLabel = "Send message with excerpt"
		}
		ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
			ui.Button(c, sendLabel).Disabled(ch.confirmConnection || ch.connectionTest.Active() || strings.TrimSpace(ch.draft) == "").OnClick(func() { s.sendChat(ch) })
			ui.Button(c, "Clear conversation").Disabled(len(state.Turns) == 0).OnClick(func() { s.clearChat(ch) })
			if _, ok := ch.chat.RetryDraft(); ok {
				_, allowed := retryDraftForChat(ch)
				ui.Button(c, "Prepare retry draft").Disabled(!allowed).OnClick(func() { s.prepareChatRetry(ch) })
			}
		})
		ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
			if ch.archiveConfirm {
				ui.Button(c, "Confirm archive save").OnClick(func() { s.saveChatArchive(ch) })
				ui.Button(c, "Cancel archive save").OnClick(func() { ch.archiveConfirm = false })
			} else {
				ui.Button(c, "Save chat archive").Disabled(len(state.Turns) == 0 || s.statePath == "").OnClick(func() {
					ch.archiveConfirm = true
					s.status = "Save this chat locally in plaintext? This replaces this session’s previous archive."
				})
			}
			ui.Button(c, "Load chat archive").Disabled(!canLoadChatArchive(ch) || s.statePath == "").OnClick(func() { s.loadChatArchive(ch) })
		})
		s.renderChatSearchExcerpt(c, ch)
	}
	ui.Text(c, "Send includes your prompt, completed chat history, and any attached excerpt. Chat archives are explicit local plaintext and exclude credentials and unsent drafts.").FontSize(fontSmall)
	ui.Column(c).Gap(spaceSection).Children(func() {
		for i, turn := range state.Turns {
			ui.Column(c.Key("turn-" + strconv.Itoa(i))).Gap(4).Children(func() {
				ui.Text(c, "You").Bold()
				ui.Text(c, turn.User)
				ui.Text(c, "Assistant · "+string(turn.State)).Bold()
				if turn.Assistant != "" {
					ui.Text(c, turn.Assistant)
				}
				if turn.FinishReason != "" {
					ui.Text(c, "Finish: "+turn.FinishReason).FontSize(fontSmall)
				}
				if i == len(state.Turns)-1 && state.FailureHint != "" {
					ui.Text(c, state.FailureHint).FontSize(fontSmall)
				}
				if turn.State == model.ChatFailed || turn.State == model.ChatCanceled {
					ui.Text(c, "Incomplete reply; this turn is excluded from future requests.").FontSize(fontSmall)
				}
				ui.Divider(c)
			})
		}
	})
}

// Poll only while the worker is active. The UI owns its drafts and never
// receives synchronous UI calls from the network worker.
func (s *shell) renderChatActivity(c *ui.Context, snapshot core.WorkspaceSnapshot) {
	s.renderHiddenChats(c, snapshot)
}

func canLoadChatArchive(ch *chatViewSession) bool {
	snapshot := ch.chat.Snapshot()
	return !snapshot.Active && !ch.connectionTest.Active() && len(snapshot.Turns) == 0 && ch.draft == "" && ch.apiKey == "" && ch.searchExcerpt == nil
}

func (s *shell) saveChatArchive(ch *chatViewSession) {
	if !ch.archiveConfirm || s.statePath == "" {
		return
	}
	ch.archiveConfirm = false
	if _, err := s.chatArchiveDirectory(); err != nil {
		s.status = "Chat archive save failed: " + err.Error()
		return
	}
	path := s.chatArchivePath(ch)
	if err := model.SaveChatArchive(path, ch.boundEndpoint, ch.boundModel, &ch.chat); err != nil {
		s.status = "Chat archive save failed: " + err.Error()
		return
	}
	ch.archivedTurns = len(ch.chat.Snapshot().Turns)
	s.status = "Chat archive saved locally"
}

func (s *shell) loadChatArchive(ch *chatViewSession) {
	session := s.content.Session(chatIdentity(ch))
	if session == nil || session.Value != ch || !canLoadChatArchive(ch) || s.statePath == "" {
		s.status = "Clear the conversation, draft, credential and excerpt before loading"
		return
	}
	if _, err := s.chatArchiveDirectory(); err != nil {
		s.status = "Chat archive load failed: " + err.Error()
		return
	}
	endpoint, modelName, err := ch.chat.RestoreArchive(s.chatArchivePath(ch))
	if err != nil {
		s.status = "Chat archive load failed: " + err.Error()
		return
	}
	ch.connectionTest.Invalidate()
	ch.endpoint, ch.modelName = endpoint, modelName
	ch.credentialBinding.Observe(ch.endpoint, ch.modelName, &ch.apiKey)
	ch.boundEndpoint, ch.boundModel = endpoint, modelName
	ch.archiveConfirm, ch.confirmConnection = false, true
	ch.archivedTurns = len(ch.chat.Snapshot().Turns)
	s.status = "Chat archive loaded; confirm the model connection before sending"
}

// The default chat retains its original archive path; named sessions never share it.
func (s *shell) chatArchivePath(ch *chatViewSession) string {
	id := chatIdentity(ch)
	if id == "chat" {
		return filepath.Join(filepath.Dir(s.statePath), "chat.json")
	}
	return filepath.Join(filepath.Dir(s.statePath), id+".json")
}
