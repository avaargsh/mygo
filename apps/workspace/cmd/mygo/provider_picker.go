package main

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/ui"
)

type providerPicker struct {
	open     bool
	registry *model.ProviderRegistry
	draft    model.ProviderProfile
	status   string

	discovery         model.DiscoverySession
	discoveryEndpoint string
	discoveryKey      string
	discoveryFilter   string
}

func (p *providerPicker) resetDiscovery() {
	p.discovery.Cancel()
	p.discoveryEndpoint, p.discoveryKey, p.discoveryFilter = "", "", ""
}

func (p *providerPicker) close() {
	p.open = false
	p.resetDiscovery()
}

func (p *providerPicker) edit(profile model.ProviderProfile) {
	p.resetDiscovery()
	p.draft = profile
}

func (p *providerPicker) result(r *model.ProviderRegistry, err error) {
	if err != nil {
		p.status = err.Error()
		return
	}
	p.registry, p.status = r, ""
}

func (p *providerPicker) save(store model.WorkspaceProviderStore, makeDefault bool) {
	r, err := store.Put(p.draft, makeDefault)
	p.result(r, err)
	if err == nil {
		// The selected model is now saved. Clear the discovery UI to make
		// room for profile actions, without implicitly applying the profile.
		p.resetDiscovery()
	}
}

func (p *providerPicker) renderDiscovery(c *ui.Context) {
	// Invalidate prior catalog and unsent credentials on endpoint edits.
	if p.discoveryEndpoint != p.draft.Endpoint {
		p.resetDiscovery()
		p.discoveryEndpoint = p.draft.Endpoint
	}
	ui.TextInput(c.Key("provider-discovery-key"), &p.discoveryKey).Password().MaxLength(8192).Label("Catalog API key (optional; cleared on discover)")
	ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
		ui.Button(c, "Discover models").Disabled(p.discovery.Active() || strings.TrimSpace(p.draft.Endpoint) == "").OnClick(func() {
			if p.discoveryEndpoint != p.draft.Endpoint {
				p.resetDiscovery()
				p.status = "Endpoint changed; review it before discovery"
				return
			}
			key := p.discoveryKey
			p.discoveryKey, p.discoveryFilter, p.status = "", "", ""
			if err := p.discovery.Start(context.Background(), p.draft.Endpoint, key); err != nil {
				p.status = err.Error()
			}
		})
		if p.discovery.Active() {
			ui.Button(c, "Cancel discovery").OnClick(func() { p.resetDiscovery() })
			ui.Text(c, "Catalog request pending")
		}
	})
	if err := p.discovery.Err(); err != nil {
		ui.Text(c, "Catalog discovery failed: "+err.Error())
	}
	ids := p.discovery.Models(p.draft.Endpoint)
	if ids == nil {
		return
	}
	ui.Text(c, "Catalog visibility only; inference has not been tested.").FontSize(fontSmall)
	if len(ids) == 0 {
		ui.Text(c, "No models returned")
		return
	}
	ui.TextInput(c.Key("provider-discovery-filter"), &p.discoveryFilter).Label("Filter discovered models").MaxLength(256)
	filter := strings.ToLower(p.discoveryFilter)
	width, _ := c.Size()
	ui.Scroll(c.Key("provider-discovery-list")).Width(max(1, min(480, width-80))).Height(100).Children(func() {
		ui.Column(c).Gap(spaceControl).Children(func() {
			shown := 0
			for i, id := range ids {
				if !strings.Contains(strings.ToLower(id), filter) {
					continue
				}
				if shown == 50 {
					ui.Text(c, "Filter to see more matches")
					break
				}
				shown++
				ui.Button(c.Key("catalog-model-"+strconv.Itoa(i)), id).OnClick(func() {
					if p.open && p.discoveryEndpoint == p.draft.Endpoint {
						for _, current := range p.discovery.Models(p.draft.Endpoint) {
							if current == id {
								p.draft.Model = id
								break
							}
						}
					}
				})
			}
			if shown == 0 {
				ui.Text(c, "No matching models")
			}
		})
	})
}

func (s *shell) renderProviderPicker(c *ui.Context, ch *chatViewSession) {
	if s.statePath == "" {
		return
	}
	store := model.WorkspaceProviderStore{Directory: filepath.Dir(s.statePath)}
	p := &ch.providerPicker
	if !p.open {
		p.resetDiscovery()
	}
	p.discovery.Poll()
	if p.discovery.Active() {
		c.After(100 * time.Millisecond)
	}
	ui.Button(c.Key("provider-picker-open"), "Model providers").OnClick(func() {
		p.edit(model.ProviderProfile{})
		p.open, p.registry, p.status = true, nil, ""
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
								p.close()
								s.status = "Model selected; enter its credential before sending if required"
							})
							ui.Button(c, "Edit profile").OnClick(func() { p.edit(profile) })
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
		p.renderDiscovery(c)
		ui.Row(c).Gap(spaceControl).Wrap().Children(func() {
			ui.Button(c, "Save or replace profile").OnClick(func() { p.save(store, false) })
			ui.Button(c, "Save as default").OnClick(func() { p.save(store, true) })
			ui.Button(c, "New profile").OnClick(func() { p.edit(model.ProviderProfile{}) })
			ui.Button(c, "Refresh").OnClick(func() { p.result(store.Load()) })
			ui.Button(c, "Done").OnClick(func() { p.close() })
		})
		if p.status != "" {
			ui.Text(c, p.status)
		}
	})
	if !p.open {
		p.resetDiscovery()
	}
}
