package main

import (
	"bytes"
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
	requests := make(chan []model.Message, 16)
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			Messages []model.Message `json:"messages"`
			Model    string          `json:"model"`
			Stream   bool            `json:"stream"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil || !payload.Stream || payload.Model != "qwen2.5-0.5b-local" || r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("unexpected model request envelope, streaming flag, model or authorization")
			http.Error(w, "bad request", 400)
			return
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
	tt := ui.NewTester(h.view, 1600, 1000)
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
	ch := s.chatSession()
	ch.endpoint, ch.modelName, ch.apiKey = modelEndpoint, "qwen2.5-0.5b-local", key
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
	ch.draft = firstPrompt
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
}
