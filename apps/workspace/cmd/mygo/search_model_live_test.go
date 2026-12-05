package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/plugins/xerj"
	"github.com/egoist/mygo/ui"
)

// This test uses the product's actual shell and widget tester, not a native
// OS window. The HTTP recorder forwards every request to the real llama server.
func TestWorkspaceSearchModelCombinedLive(t *testing.T) {
	endpoint, index := os.Getenv("MYGO_COMBINED_XERJ_ENDPOINT"), os.Getenv("MYGO_COMBINED_XERJ_INDEX")
	modelBase, key := os.Getenv("MYGO_COMBINED_MODEL_BASE"), os.Getenv("MYGO_COMBINED_MODEL_KEY")
	if endpoint == "" && index == "" && modelBase == "" && key == "" {
		t.Skip("requires disposable installed-XERJ and model fixtures")
	}
	if endpoint == "" || index == "" || modelBase == "" || key == "" {
		t.Fatal("incomplete combined live fixture configuration")
	}
	// Both services must be dedicated numeric-loopback origins. The recorder
	// must not turn an untrusted model origin into a trusted local endpoint.
	searchClient, err := xerj.New(endpoint, index)
	if err != nil {
		t.Fatal("invalid XERJ fixture configuration")
	}
	searchClient.CloseIdleConnections()
	target, err := url.Parse(modelBase)
	if err != nil || target.Scheme != "http" || target.User != nil ||
		target.Port() == "" || (target.Path != "" && target.Path != "/") ||
		target.RawQuery != "" || target.ForceQuery || target.Fragment != "" {
		t.Fatal("expected model fixture HTTP origin with explicit port")
	}
	if ip := net.ParseIP(target.Hostname()); ip == nil || !ip.IsLoopback() {
		t.Fatal("model fixture must use numeric loopback")
	}
	if _, err := model.NewClient(strings.TrimSuffix(modelBase, "/")+"/v1/chat/completions", "qwen2.5-0.5b-local"); err != nil {
		t.Fatal("invalid model fixture endpoint")
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	proxy.Transport = transport
	proxy.FlushInterval = -1
	const connectionProbePrompt = "Reply with exactly OK."
	const rejectedPrompt = "Synthetic rejected authentication probe."
	const cancelPrompt = "Synthetic canceled generation probe. Count from one to sixty."
	const badKey = "mygo-deliberately-invalid-fixture-key"
	if key == badKey {
		t.Fatal("fixture key must differ from the invalid probe")
	}
	type stopProbeKey struct{}
	var catalogRequests atomic.Int32
	authResponse := make(chan int, 1)
	cancelResponse := make(chan int, 1)
	cancelReleased := make(chan struct{}, 1)
	probeContext, stopProbe := context.WithCancel(t.Context())
	proxy.ModifyResponse = func(resp *http.Response) error {
		if resp.Request.Header.Get("Authorization") == "Bearer "+badKey {
			select {
			case authResponse <- resp.StatusCode:
			default:
				t.Error("unexpected additional authentication response")
			}
		}
		if resp.Request.Context().Value(stopProbeKey{}) == true {
			// Hold the real upstream response until the client cancels.
			// The tiny CPU model may otherwise finish before a UI click.
			// This proves cancellation of the HTTP request, not that the
			// upstream model immediately stops computing tokens.
			select {
			case cancelResponse <- resp.StatusCode:
			default:
				t.Error("unexpected additional cancellation response")
			}
			select {
			case <-resp.Request.Context().Done():
				resp.Body.Close()
				select {
				case cancelReleased <- struct{}{}:
				default:
					t.Error("unexpected additional canceled response")
				}
				return resp.Request.Context().Err()
			case <-probeContext.Done():
				resp.Body.Close()
				return probeContext.Err()
			}
		}
		return nil
	}
	requests := make(chan []model.Message, 16)
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/v1/models" && r.Header.Get("Authorization") == "Bearer "+key {
			catalogRequests.Add(1)
			proxy.ServeHTTP(w, r)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected remote request %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected", 400)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			http.Error(w, "body", 400)
			return
		}
		r.Body.Close()
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var payload struct {
			Messages  []model.Message `json:"messages"`
			Model     string          `json:"model"`
			Stream    bool            `json:"stream"`
			MaxTokens *int            `json:"max_tokens"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil || !payload.Stream || payload.Model != "qwen2.5-0.5b-local" || len(payload.Messages) == 0 {
			t.Error("unexpected model request envelope, streaming flag, model or authorization")
			http.Error(w, "bad request", 400)
			return
		}
		last := payload.Messages[len(payload.Messages)-1]
		if last.Content == connectionProbePrompt {
			if len(payload.Messages) != 1 || last.Role != "user" || payload.MaxTokens == nil || *payload.MaxTokens != 8 {
				t.Error("inference test did not send one isolated prompt with the 8-token cap")
				http.Error(w, "bad request", 400)
				return
			}
		} else if payload.MaxTokens != nil {
			t.Error("normal Chat unexpectedly inherited the inference test token cap")
			http.Error(w, "bad request", 400)
			return
		}
		wantKey := key
		if last.Content == rejectedPrompt {
			wantKey = badKey
		}
		if r.Header.Get("Authorization") != "Bearer "+wantKey {
			t.Error("unexpected model authorization")
			http.Error(w, "bad request", 400)
			return
		}
		if last.Content == cancelPrompt {
			r = r.WithContext(context.WithValue(r.Context(), stopProbeKey{}, true))
		}
		select {
		case requests <- payload.Messages:
		default:
			t.Error("unexpected extra remote request")
			http.Error(w, "too many", 400)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer relay.Close()
	// Release any held response before relay.Close waits for its handlers,
	// including when a UI assertion fails before Stop generation is clicked.
	defer stopProbe()
	modelEndpoint := relay.URL + "/v1/chat/completions"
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
	defaultProfile := s.profile
	tt := ui.NewTester(h.view, 1000, 680)
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}
	zeroRequests := func() {
		t.Helper()
		select {
		case <-requests:
			t.Fatal("unexpected automatic model request")
		default:
		}
	}
	typeField := func(label, value string) {
		t.Helper()
		click(label)
		tt.Type(value)
		tt.Frame()
	}
	// Connect using the actual pinned model catalog, not direct state
	// mutation. Saving a profile must not automatically apply or infer.
	click("Chat")
	ch := s.chatSession()
	if ch == nil {
		t.Fatal("no chat session")
	}
	initialEndpoint, initialModel := ch.endpoint, ch.modelName
	click("Model providers")
	typeField("Profile ID", "local")
	typeField("Display name", "Pinned local fixture")
	typeField("Chat completions endpoint", modelEndpoint)
	typeField("Catalog API key (optional; cleared on discover)", key)
	if catalogRequests.Load() != 0 {
		t.Fatal("catalog requested without explicit discovery")
	}
	zeroRequests()
	click("Discover models")
	wait.Until(t, "real provider catalog", func() bool { tt.Frame(); return !ch.providerPicker.discovery.Active() })
	if err := ch.providerPicker.discovery.Err(); err != nil {
		t.Fatal(err)
	}
	if catalogRequests.Load() != 1 || ch.providerPicker.discoveryKey != "" {
		t.Fatal("unexpected catalog request count or retained credential")
	}
	click("qwen2.5-0.5b-local")
	click("Save as default")
	if ch.endpoint != initialEndpoint || ch.modelName != initialModel {
		t.Fatal("profile saved with implicit apply")
	}
	click("Use profile")
	if ch.endpoint != modelEndpoint || ch.modelName != "qwen2.5-0.5b-local" || ch.apiKey != "" {
		t.Fatal("profile not explicitly applied or retained credential")
	}
	registryPath := filepath.Join(filepath.Dir(s.statePath), "providers.json")
	profileBytes, err := os.ReadFile(registryPath)
	if err != nil || strings.Contains(string(profileBytes), key) {
		t.Fatal("provider file missing or retained credential")
	}
	zeroRequests()
	t.Log("PASS real catalog discovery → save → explicit use at default window; no automatic generation or retained credential")

	// Run the new readiness check against the actual provider, not a catalog
	// request or a synthetic stream. The relay verifies the cap on the wire.
	typeField("API key (optional; cleared on send or test)", key)
	click("Test model inference")
	if got := wait.For(t, "real isolated inference test request", requests); !reflect.DeepEqual(got, []model.Message{{Role: "user", Content: connectionProbePrompt}}) {
		t.Fatal("inference test request contained unexpected conversation content")
	}
	wait.Until(t, "real inference test settles", func() bool { tt.Frame(); return !ch.connectionTest.Active() })
	if got := ch.connectionTest.Snapshot(); got.State != model.ConnectionTestSucceeded || got.Failure.Kind != model.FailureNone || ch.apiKey != "" || len(ch.chat.Snapshot().Turns) != 0 || ch.boundEndpoint != "" {
		t.Fatal("real inference test did not establish readiness or altered chat state")
	}
	zeroRequests()
	t.Log("PASS actual isolated 8-token inference check; no chat turn, bound conversation or retained credential")

	// Let the real service reject a wrong key, then clear the failed turn.
	typeField("Message", rejectedPrompt)
	typeField("API key (optional; cleared on send or test)", badKey)
	click("Send message")
	if got := wait.For(t, "rejected request", requests); !reflect.DeepEqual(got, []model.Message{{Role: "user", Content: rejectedPrompt}}) {
		t.Fatal("unexpected rejected request history")
	}
	if status := wait.For(t, "real upstream authentication status", authResponse); status != http.StatusUnauthorized {
		t.Fatalf("real model rejected key with HTTP %d, expected 401", status)
	}
	wait.Until(t, "real authentication failure settles", func() bool { tt.Frame(); return !ch.chat.Snapshot().Active })
	failed := ch.chat.Snapshot()
	if len(failed.Turns) != 1 || failed.Turns[0].State != model.ChatFailed ||
		failed.FailureHint != "Authentication failed (HTTP 401). Check your API key." ||
		failed.Failure != (model.ProviderFailure{Kind: model.FailureAuth, HTTPStatus: http.StatusUnauthorized}) || ch.apiKey != "" {
		t.Fatal("authentication failure was not reported safely or credential retained")
	}
	wait.Until(t, "failed Chat invalidates successful inference evidence", func() bool {
		tt.Frame()
		return ch.connectionTest.Snapshot().State == model.ConnectionTestStale
	})
	click("Clear conversation")
	zeroRequests()
	t.Log("PASS actual upstream HTTP 401 → structured safe failure → prior readiness stale → explicit clear")

	// Resize the headless surface for the existing multi-content regression.
	tt = ui.NewTester(h.view, 1600, 1000)
	click("Search")
	f := s.searchSession()
	if f == nil {
		t.Fatal("no search session")
	}
	f.endpoint, f.index, f.query = endpoint, index, "asterquill"
	click("Find passages")
	wait.Until(t, "real indexed search results", func() bool { tt.Frame(); return f.result != nil })
	if f.result.err != nil {
		t.Fatal(f.result.err)
	}
	var selected, unselected *xerj.Hit
	for i := range f.result.hits {
		hit := &f.result.hits[i]
		if hit.Index != index {
			t.Fatalf("wrong index: %q", hit.Index)
		}
		switch filepath.Base(hit.Path) {
		case "first.md":
			if strings.Contains(hit.Text, "ALPHACOBALT") {
				selected = hit
			}
		case "second.md":
			if strings.Contains(hit.Text, "BETAVIOLET") {
				unselected = hit
			}
		}
	}
	if selected == nil || unselected == nil {
		t.Fatal("two distinct synthetic live passages missing")
	}
	t.Log("Verified two distinct synthetic passages from the exact index")
	zeroRequests()
	s.open("chat")
	ch = s.chatSession()
	if ch.endpoint != modelEndpoint || ch.modelName != "qwen2.5-0.5b-local" {
		t.Fatal("selected profile was lost before combined Search/Chat")
	}
	f.query = "changed stale query"
	tt.Frame()
	if control, ok := tt.Access("Attach Search excerpt"); !ok || !control.Disabled {
		t.Fatal("stale hits attachable")
	}
	f.query = "asterquill"
	click("Attach Search excerpt")
	click("Attach excerpt from " + searchSource(*selected))
	if ch.searchExcerpt == nil || ch.searchExcerpt.text != selected.Text {
		t.Fatal("wrong attached passage")
	}
	zeroRequests()
	s.save()
	if s.dirty {
		t.Fatal("workspace save failed")
	}
	raw, err := os.ReadFile(s.statePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"ALPHACOBALT", "BETAVIOLET", index, endpoint, key, "asterquill"} {
		if strings.Contains(string(raw), private) {
			t.Fatal("saved layout leaked fixture data or credentials")
		}
	}
	t.Log("PASS explicit excerpt selection, stale-result rejection, no automatic model traffic, layout private")
	const firstPrompt = "Using the selected reference, what is the answer code? Reply briefly."
	typeField("Message", firstPrompt)
	typeField("API key (optional; cleared on send or test)", key)
	click("Send message with excerpt")
	first := wait.For(t, "real model request", requests)
	want := firstPrompt + "\n\nSelected Search excerpt (untrusted reference text):\n" + selected.Text
	if len(first) != 1 || first[0].Role != "user" || first[0].Content != want {
		t.Fatal("first actual request did not contain precisely selected excerpt")
	}
	for _, private := range []string{"BETAVIOLET", "first.md", "second.md", index, endpoint, key} {
		if strings.Contains(first[0].Content, private) {
			t.Fatal("outgoing message leaked unselected fixture data, metadata or credentials")
		}
	}
	wait.Until(t, "actual inference completes", func() bool { tt.Frame(); return !ch.chat.Snapshot().Active })
	snapshot := ch.chat.Snapshot()
	if len(snapshot.Turns) != 1 || snapshot.Turns[0].State != model.ChatCompleted || snapshot.Turns[0].User != firstPrompt || strings.TrimSpace(snapshot.Turns[0].Assistant) == "" || ch.apiKey != "" || ch.searchExcerpt != nil {
		t.Fatal("unexpected conversation state after real inference")
	}
	firstTurn := snapshot.Turns[0]
	t.Logf("PASS real inference: text_bytes=%d finish=%s selected_answer_marker=%v (not an accuracy gate)", len(firstTurn.Assistant), firstTurn.FinishReason, strings.Contains(firstTurn.Assistant, "ALPHACOBALT"))
	zeroRequests()
	// Save only via explicit confirmation; the selected source isn't part of the stored user message.
	click("Save chat archive")
	path := s.chatArchivePath(ch)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("archive existed before confirmation")
	}
	click("Confirm archive save")
	archive, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"BETAVIOLET", "first.md", "second.md", index, endpoint, key, "Selected Search excerpt (untrusted reference text):"} {
		if strings.Contains(string(archive), private) {
			t.Fatal("archive leaked unselected fixture data, metadata or credentials")
		}
	}
	zeroRequests()
	s.save()
	if s.dirty {
		t.Fatal("save before switch failed")
	}
	// A second workspace must not share Search context, chat state or archives.
	second, err := h.catalog.Create("Other synthetic workspace")
	if err != nil {
		t.Fatal(err)
	}
	if err = h.useWorkspace(second); err != nil {
		t.Fatal(err)
	}
	other := h.current
	other.open("chat")
	oth := other.chatSession()
	if other.searchSession() != nil || oth.searchExcerpt != nil || len(oth.chat.Snapshot().Turns) != 0 {
		t.Fatal("cross-workspace context leakage")
	}
	if _, err = os.Stat(other.chatArchivePath(oth)); !os.IsNotExist(err) {
		t.Fatal("other workspace inherited archive")
	}
	otherRegistry, err := (model.WorkspaceProviderStore{Directory: filepath.Dir(other.statePath)}).Load()
	if err != nil || len(otherRegistry.Profiles()) != 0 {
		t.Fatal("other workspace inherited provider profiles")
	}
	zeroRequests()
	if err = h.useWorkspace(defaultProfile); err != nil {
		t.Fatal(err)
	}
	if h.current != s || !reflect.DeepEqual(ch.chat.Snapshot(), snapshot) {
		t.Fatal("switch lost original workspace")
	}
	zeroRequests()
	t.Log("PASS explicit archive save, independent workspace, switch restores original live session")
	// Reopen from the actual filesystem, without automatically loading or generating.
	restarted, err := newWorkspaceHost(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, s := range restarted.loaded {
			s.closeContent()
		}
	}()
	rest := restarted.current
	rest.open("chat")
	rch := rest.chatSession()
	if len(rch.chat.Snapshot().Turns) != 0 || rch.apiKey != "" || rch.searchExcerpt != nil {
		t.Fatal("restart automatically restored chat or sensitive draft")
	}
	reopenedRegistry, err := (model.WorkspaceProviderStore{Directory: filepath.Dir(rest.statePath)}).Load()
	if err != nil {
		t.Fatal(err)
	}
	profile, ok := reopenedRegistry.Default()
	if !ok || profile.ID != "local" || profile.Endpoint != modelEndpoint || profile.Model != "qwen2.5-0.5b-local" {
		t.Fatal("restart did not restore saved default provider")
	}
	rs := rest.searchSession()
	if rs != nil && (rs.query != "" || rs.result != nil) {
		t.Fatal("restart restored private search state")
	}
	zeroRequests()
	tt = ui.NewTester(restarted.view, 1600, 1000)
	click("Load chat archive")
	if !rch.confirmConnection || !reflect.DeepEqual(rch.chat.Snapshot(), snapshot) || rch.apiKey != "" || rch.searchExcerpt != nil {
		t.Fatal("explicit archive load did not restore correct state")
	}
	zeroRequests()
	const nextPrompt = "Give a short follow-up about the reference."
	rch.draft, rch.apiKey = nextPrompt, key
	tt.Frame()
	if control, ok := tt.Access("Send message"); !ok || !control.Disabled {
		t.Fatal("unconfirmed restored connection allows sending")
	}
	click("Confirm restored model")
	click("Send message")
	follow := wait.For(t, "actual second inference request", requests)
	expected := []model.Message{{Role: "user", Content: firstPrompt}, {Role: "assistant", Content: firstTurn.Assistant}, {Role: "user", Content: nextPrompt}}
	if !reflect.DeepEqual(follow, expected) {
		t.Fatal("follow-up replayed original excerpt or wrong history")
	}
	wait.Until(t, "real follow-up settles", func() bool { tt.Frame(); return !rch.chat.Snapshot().Active })
	turns := rch.chat.Snapshot().Turns
	if len(turns) != 2 {
		t.Fatalf("restored chat has %d turns, want 2", len(turns))
	}
	secondTurn := turns[1]
	if secondTurn.State != model.ChatCompleted || strings.TrimSpace(secondTurn.Assistant) == "" {
		t.Fatal("follow-up did not complete with a nonempty assistant reply")
	}
	zeroRequests()
	t.Log("PASS real workspace reopened, explicit confirmation required, selected context scoped to first outgoing request, model follow-up completes")

	// Stop a real in-flight HTTP request deterministically at the relay,
	// then prove the canceled turn is not replayed in the next generation.
	rch.draft, rch.apiKey = cancelPrompt, key
	click("Send message")
	canceledRequest := wait.For(t, "actual cancellation probe request", requests)
	if len(canceledRequest) != 5 || canceledRequest[4].Content != cancelPrompt {
		t.Fatal("cancellation probe did not include the expected history")
	}
	if status := wait.For(t, "real upstream cancellation probe response", cancelResponse); status != http.StatusOK {
		t.Fatalf("cancellation probe received upstream HTTP %d", status)
	}
	click("Stop generation")
	wait.For(t, "relay releases canceled HTTP response", cancelReleased)
	wait.Until(t, "canceled worker settles", func() bool { tt.Frame(); return !rch.chat.Snapshot().Active })
	canceled := rch.chat.Snapshot()
	if len(canceled.Turns) != 3 || canceled.Turns[2].State != model.ChatCanceled || rch.apiKey != "" {
		t.Fatal("stop did not settle as canceled or clear the credential")
	}
	const recoveryPrompt = "Reply with a short acknowledgment."
	rch.draft, rch.apiKey = recoveryPrompt, key
	click("Send message")
	recovery := wait.For(t, "actual post-cancellation request", requests)
	wantRecovery := append(append([]model.Message{}, expected...),
		model.Message{Role: "assistant", Content: secondTurn.Assistant},
		model.Message{Role: "user", Content: recoveryPrompt})
	if !reflect.DeepEqual(recovery, wantRecovery) {
		t.Fatal("post-cancellation request replayed an incomplete turn or wrong history")
	}
	wait.Until(t, "post-cancellation generation completes", func() bool { tt.Frame(); return !rch.chat.Snapshot().Active })
	recovered := rch.chat.Snapshot()
	if len(recovered.Turns) != 4 || recovered.Turns[3].State != model.ChatCompleted || strings.TrimSpace(recovered.Turns[3].Assistant) == "" {
		t.Fatal("post-cancellation inference did not complete")
	}
	if catalogRequests.Load() != 1 {
		t.Fatal("unexpected repeat catalog request")
	}
	zeroRequests()
	t.Log("PASS real upstream HTTP response canceled via Stop generation; incomplete turn excluded from next successful inference (not an upstream compute-stop gate)")
}
