package main

import (
	"encoding/json"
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
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			if r.Header.Get("Authorization") != "Bearer "+key {
				http.Error(w, "unexpected catalog credential", http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"object":"list","data":[{"id":"synthetic-local-model"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			const inferenceKey = "explicit-inference-fixture-key"
			if r.Header.Get("Authorization") != "Bearer "+inferenceKey {
				http.Error(w, "unexpected inference credential", http.StatusUnauthorized)
				return
			}
			var body struct {
				Model     string          `json:"model"`
				Messages  []model.Message `json:"messages"`
				Stream    bool            `json:"stream"`
				MaxTokens int             `json:"max_tokens"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			if body.Model != "synthetic-local-model" || !body.Stream || body.MaxTokens != 8 || len(body.Messages) != 1 ||
				body.Messages[0].Role != "user" || body.Messages[0].Content != "Reply with exactly OK." {
				http.Error(w, "unexpected inference payload", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"OK\"}}]}\n\n")
			fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		default:
			http.Error(w, "unexpected fixture request", http.StatusNotFound)
		}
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
	const malformedKey = "private fixture key"
	const catalogLabel = "Catalog API key (optional; cleared on discover)"
	typeField(catalogLabel, malformedKey)
	click("Discover models")
	if ch.providerPicker.discovery.Active() || ch.providerPicker.discoveryKey != malformedKey ||
		!strings.Contains(ch.providerPicker.status, "invalid model credential") || strings.Contains(ch.providerPicker.status, malformedKey) || requests.Load() != 0 {
		t.Fatal("invalid catalog credential was not rejected with its input intact")
	}
	click(catalogLabel)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(key)
	tt.Frame()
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
	const inferenceKey = "explicit-inference-fixture-key"
	const unsentDraft = "keep this unsent message"
	typeField("Message", unsentDraft)
	typeField("API key (optional; cleared on send or test)", inferenceKey)
	click("Test model inference")
	wait.Until(t, "explicit model inference test", func() bool {
		tt.Frame()
		return !ch.connectionTest.Active()
	})
	result := ch.connectionTest.Snapshot()
	if result.State != model.ConnectionTestSucceeded || result.Message != "Last model inference succeeded." {
		t.Fatalf("explicit inference check failed: %+v", result)
	}
	if requests.Load() != 2 || ch.apiKey != "" {
		t.Fatal("inference test did not send exactly one request or retained its credential")
	}
	if len(ch.chat.Snapshot().Turns) != 0 || ch.boundEndpoint != "" || ch.draft != unsentDraft {
		t.Fatal("inference test changed the conversation, bound it, or lost the unsent draft")
	}
	typeField("API key (optional; cleared on send or test)", malformedKey)
	click("Test model inference")
	if ch.connectionTest.Active() || ch.connectionTest.Snapshot() != result || ch.apiKey != malformedKey ||
		ch.draft != unsentDraft || !strings.Contains(s.status, "invalid model credential") || strings.Contains(s.status, malformedKey) || requests.Load() != 2 {
		t.Fatal("invalid probe credential discarded draft, credential, or prior readiness")
	}
	click("Send message")
	if ch.chat.Snapshot().Active || len(ch.chat.Snapshot().Turns) != 0 || ch.boundEndpoint != "" || ch.apiKey != malformedKey ||
		ch.draft != unsentDraft || len(s.chatRuns) != 0 || !strings.Contains(s.status, "invalid model credential") || requests.Load() != 2 {
		t.Fatal("invalid Chat credential consumed input or recorded a run")
	}
	if control, ok := tt.Access("Clear conversation"); !ok || !control.Disabled {
		t.Fatal("inference test enabled Clear conversation without a Chat turn")
	}
	raw, err = os.ReadFile(filepath.Join(root, "providers.json"))
	if err != nil || strings.Contains(string(raw), inferenceKey) {
		t.Fatal("inference credential was persisted")
	}
	// Reselecting the same saved profile must forget earlier readiness evidence.
	click("Model providers")
	click("Use profile")
	tt.Frame()
	if ch.connectionTest.Snapshot().State != model.ConnectionTestIdle || ch.apiKey != "" {
		t.Fatal("same-profile re-selection retained readiness or credential")
	}
	typeField("API key (optional; cleared on send or test)", "stale-fixture-key")
	oldModel := ch.modelName
	typeField("Model name", "-changed")
	if ch.modelName == oldModel || ch.apiKey != "" {
		t.Fatal("manual model edit failed to clear the unsent credential")
	}
	if requests.Load() != 2 {
		t.Fatal("profile re-selection or model edit issued a network request")
	}
	t.Log("PASS default 1000x680: discovery, failed-save recovery, explicit use and explicit inference check; loopback HTTP fixture")
}
