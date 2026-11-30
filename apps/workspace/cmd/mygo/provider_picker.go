package main

import (
	"path/filepath"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/ui"
)

type providerPicker struct {
	open     bool
	registry *model.ProviderRegistry
	draft    model.ProviderProfile
	status   string
}

func (p *providerPicker) result(r *model.ProviderRegistry, err error) {
	if err != nil {
		p.status = err.Error()
		return
	}
	p.registry, p.status = r, ""
}

func (s *shell) renderProviderPicker(c *ui.Context, ch *chatViewSession) {
	if s.statePath == "" {
		return
	}
	store := model.WorkspaceProviderStore{Directory: filepath.Dir(s.statePath)}
	p := &ch.providerPicker
	ui.Button(c.Key("provider-picker-open"), "Model providers").OnClick(func() {
		*p = providerPicker{open: true}
		p.result(store.Load())
	})
	ui.Modal(c.Key("provider-picker"), &p.open, func() {
		ui.Text(c, "Workspace model providers").FontSize(fontTitle).Bold()
		ui.Text(c, "Settings are saved locally in plaintext. Do not enter secrets in profile fields.").FontSize(fontSmall)
		width, _ := c.Size()
		ui.Scroll(c).Width(max(1, min(480, width-80))).Height(220).Children(func() {
			ui.Column(c).Gap(spaceControl).Children(func() {
				if p.registry == nil {
					ui.Text(c, "Provider settings unavailable")
					return
				}
				def, _ := p.registry.Default()
				for _, profile := range p.registry.Profiles() {
					ui.Column(c.Key(profile.ID)).Gap(spaceControl).Children(func() {
						label := profile.Name + " (" + profile.ID + ")"
						if profile.ID == def.ID {
							label += " · Default"
						}
						ui.Text(c, label).Bold()
						ui.Text(c, profile.Endpoint)
						ui.Text(c, profile.Model)
						ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
							ui.Button(c, "Use profile").OnClick(func() {
								if err := selectChatProvider(ch, store, profile); err != nil {
									p.status = err.Error()
									return
								}
								p.open = false
								s.status = "Model selected; enter its credential before sending if required"
							})
							ui.Button(c, "Edit profile").OnClick(func() { p.draft = profile })
							ui.Button(c, "Set default").Disabled(profile.ID == def.ID).OnClick(func() { p.result(store.SetDefault(profile.ID)) })
							ui.Button(c, "Remove profile").OnClick(func() { p.result(store.Remove(profile.ID)) })
						})
						ui.Divider(c)
					})
				}
			})
		})
		ui.TextInput(c.Key("provider-id"), &p.draft.ID).Label("Profile ID").MaxLength(64)
		ui.TextInput(c.Key("provider-name"), &p.draft.Name).Label("Display name").MaxLength(128)
		ui.TextInput(c.Key("provider-endpoint"), &p.draft.Endpoint).Label("Chat completions endpoint").MaxLength(2048)
		ui.TextInput(c.Key("provider-model"), &p.draft.Model).Label("Model name").MaxLength(256)
		ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
			ui.Button(c, "Save or replace profile").OnClick(func() { p.result(store.Put(p.draft, false)) })
			ui.Button(c, "Save as default").OnClick(func() { p.result(store.Put(p.draft, true)) })
			ui.Button(c, "New profile").OnClick(func() { p.draft = model.ProviderProfile{} })
			ui.Button(c, "Refresh").OnClick(func() { p.result(store.Load()) })
			ui.Button(c, "Done").OnClick(func() { p.open = false })
		})
		if p.status != "" {
			ui.Text(c, p.status)
		}
	})
}
