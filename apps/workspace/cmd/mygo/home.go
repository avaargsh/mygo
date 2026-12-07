package main

import "github.com/egoist/mygo/ui"

// Home is a passive entry point. All actions use existing workspace commands;
// opening Home must not create sessions, read archives or contact a server.
func (s *shell) renderHome(c *ui.Context, paneID string) {
	ui.Scroll(c.Key("home-content")).Label("Home content").Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		ui.Column(c).Gap(spaceSection).MinWidth(0).Padding(spaceControl).Children(func() {
			ui.Text(c, "Your Personal AI Workspace").FontSize(fontTitle).Bold()
			ui.Text(c, "Choose a task to get started. Connections and file access are always explicit.")
			ui.Column(c.Key("model")).Gap(spaceControl).MinWidth(0).Children(func() {
				ui.Text(c, "1. Connect a model and chat").Bold()
				s.homeAction(c, paneID, "content.chat", "Open model chat")
				ui.Text(c, "Start your own OpenAI-compatible model server, then enter its endpoint and model in Chat. For saved settings, choose Model providers.")
				ui.Text(c, "Test model inference sends a separate short prompt. Send message starts a conversation. Either may use provider quota; the API key is cleared when the request starts.").FontSize(fontSmall)
			})
			ui.Divider(c)
			ui.Column(c.Key("archives")).Gap(spaceControl).MinWidth(0).Children(func() {
				ui.Text(c, "2. Save or resume a conversation").Bold()
				s.homeAction(c, paneID, "content.chat-history", "Browse saved chats")
				ui.Text(c, "In Chat, choose Save chat archive and confirm to store plaintext locally. Open a saved Chat, explicitly load its archive and confirm the restored model before sending.").FontSize(fontSmall)
			})
			ui.Divider(c)
			ui.Column(c.Key("local-data")).Gap(spaceControl).MinWidth(0).Children(func() {
				ui.Text(c, "3. Work with local information").Bold()
				ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
					s.homeAction(c, paneID, "content.files", "Browse local files")
					s.homeAction(c, paneID, "content.search", "Search indexed passages")
					s.homeAction(c, paneID, "content.notes", "Write a note")
				})
				ui.Text(c, "Files requires an explicit folder grant. Search uses an existing XERJ index; only an excerpt you explicitly attach is sent with a Chat message.").FontSize(fontSmall)
			})
			ui.Divider(c)
			ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
				s.homeAction(c, paneID, "content.runs", "Inspect chat runs")
				s.homeAction(c, paneID, "content.runtime", "Inspect runtime")
			})
		})
	})
}

// A Home view can be displayed in an unfocused split. Launch in the pane
// whose action was clicked rather than whichever pane was last focused.
func (s *shell) homeAction(c *ui.Context, paneID, commandID, label string) {
	ui.Button(c.Key(commandID), label).Disabled(!s.commandRegistry().Available(commandID)).OnClick(func() {
		if err := s.workspace.Focus(paneID); err != nil {
			s.apply(err)
			return
		}
		s.runCommand(commandID)
	})
}
