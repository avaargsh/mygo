package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

func TestProviderPickerAtDefaultWindow(t *testing.T) {
	var requests atomic.Int32
	const key = "fixture-only-key"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer "+key {
			http.Error(w, "unexpected fixture request", http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"object":"list","data":[{"id":"synthetic-local-model"}]}`)
	}))
	defer srv.Close()
	root := t.TempDir()
	h, err := newWorkspaceHost(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, s := range h.loaded {
			s.closeContent()
		}
	}()
	s := h.current
	s.open("chat")
	ch := s.chatSession()
	initialEndpoint, initialModel := ch.endpoint, ch.modelName
	tt := ui.NewTester(h.view, 1000, 680)
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(label); err != nil {
			for _, a := range tt.AccessAll() {
				if a.Name == label {
					t.Logf("control %q visible bounds=%+v disabled=%v offscreen=%v", label, a.Bounds, a.Disabled, a.Offscreen)
				}
			}
			t.Fatalf("click %q: %v", label, err)
		}
	}
	typeField := func(label, value string) { t.Helper(); click(label); tt.Type(value); tt.Frame() }
	click("Model providers")
	typeField("Profile ID", "local")
	typeField("Display name", "Local synthetic")
	typeField("Chat completions endpoint", srv.URL+"/v1/chat/completions")
	typeField("Catalog API key (optional; cleared on discover)", key)
	if requests.Load() != 0 {
		t.Fatal("unexpected automatic network request")
	}
	click("Discover models")
	wait.Until(t, "catalog completion", func() bool { tt.Frame(); return !ch.providerPicker.discovery.Active() })
	if err := ch.providerPicker.discovery.Err(); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 || ch.providerPicker.discoveryKey != "" {
		t.Fatal("wrong request count or retained discovery credential")
	}
	click("synthetic-local-model")
	if ch.providerPicker.draft.Model != "synthetic-local-model" {
		t.Fatal("model not selected")
	}
	// The first profile requires an explicit default. Failed saves keep the
	// catalog and draft so the user can correct the form without rediscovering.
	click("Save or replace profile")
	if ch.providerPicker.status == "" || len(ch.providerPicker.discovery.Models(ch.providerPicker.draft.Endpoint)) != 1 || ch.providerPicker.draft.Model != "synthetic-local-model" {
		t.Fatal("failed save discarded the catalog, draft, or error")
	}
	if _, err := os.Stat(filepath.Join(root, "providers.json")); !os.IsNotExist(err) {
		t.Fatalf("failed save wrote provider registry: %v", err)
	}
	click("Save as default")
	reg, err := (model.WorkspaceProviderStore{Directory: root}).Load()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := reg.Default()
	if !ok || p.Model != "synthetic-local-model" {
		t.Fatalf("profile not saved: %+v", p)
	}
	raw, err := os.ReadFile(filepath.Join(root, "providers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), key) {
		t.Fatal("credential persisted")
	}
	if ch.endpoint != initialEndpoint || ch.modelName != initialModel {
		t.Fatal("saving a profile applied it without explicit selection")
	}
	// Do not scroll or invoke a handler directly: the first profile's action
	// must be clickable at the default window size after saving.
	click("Use profile")
	if ch.endpoint != srv.URL+"/v1/chat/completions" || ch.modelName != p.Model || ch.apiKey != "" {
		t.Fatal("profile not applied or credential retained")
	}
	if requests.Load() != 1 {
		t.Fatal("save or use sent automatic model traffic")
	}
	t.Log("PASS default 1000x680: discovery, failed-save recovery, save and explicit use; loopback HTTP fixture")
}
