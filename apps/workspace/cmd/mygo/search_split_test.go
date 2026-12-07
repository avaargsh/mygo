package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/apps/workspace/core"
	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

func TestSearchSplitPaneQueryAndResults(t *testing.T) {
	for _, split := range []string{"Split right", "Split down"} {
		t.Run(split, func(t *testing.T) {
			const passage = "Exact synthetic split-pane passage."
			const other = "Unselected synthetic passage."
			const prompt = "Use only the selected passage."
			const reply = "Model received selected evidence."
			var requests, modelRequests atomic.Int32
			started, canceled := make(chan struct{}), make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/chat/completions" {
					modelRequests.Add(1)
					var body struct {
						Messages []model.Message `json:"messages"`
					}
					want := prompt + "\n\nSelected Search excerpt (untrusted reference text):\n" + passage
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 1 || body.Messages[0].Role != "user" || body.Messages[0].Content != want {
						t.Error("Chat must send only the selected passage and prompt")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", reply)
					return
				}
				requests.Add(1)
				var body struct {
					Query struct{ Match map[string]string }
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Method != "POST" || r.URL.Path != "/notes/_search" {
					t.Errorf("unexpected Search request: %s %s (%v)", r.Method, r.URL.Path, err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				switch body.Query.Match["body"] {
				case "first", "recovered":
					fmt.Fprintf(w, `{"hits":{"hits":[{"_index":"notes","_source":{"path":"guide.md","line":7},"fields":{"_passage":[{"text":%q,"start_offset":0}]}},{"_index":"notes","_source":{"path":"other.md","line":9},"fields":{"_passage":[{"text":%q,"start_offset":0}]}}]}}`, passage, other)
				case "cancel":
					close(started)
					<-r.Context().Done()
					close(canceled)
				case "unavailable":
					w.WriteHeader(http.StatusServiceUnavailable)
				default:
					t.Error("unexpected query sent")
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer srv.Close()
			s := closeFixture(t)
			defer s.closeChats()
			s.open("search")
			f := s.searchSession()
			defer f.stop()
			f.endpoint, f.index = srv.URL, "notes"
			tt := ui.NewTester(s.view, 1000, 680)
			tt.Frame()
			if err := tt.Click(split); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			anchor, ok := tt.Access("Search local documents")
			if !ok || anchor.Bounds.H == 0 {
				t.Fatal("Search heading invisible")
			}
			x, y := anchor.Bounds.X+4, anchor.Bounds.Y+4
			walk := func(label string, click bool) {
				t.Helper()
				tt.Frame()
				tt.Scroll(x, y, 0, -10000)
				for i := 0; i < 60; i++ {
					node, ok := tt.Access(label)
					if ok && !node.Offscreen && node.Bounds.H >= 16 && node.Bounds.W >= 20 {
						if !click || (!node.Disabled && tt.Click(label) == nil) {
							return
						}
					}
					tt.Scroll(x, y, 0, 32)
					tt.Frame()
				}
				t.Fatalf("%q cannot be reached in %s by scrolling its pane", label, split)
			}
			setQuery := func(query string) {
				t.Helper()
				walk("Search text", true)
				tt.Key(ui.Cmd, ui.KeyA)
				tt.Type(query)
				tt.Frame()
				if f.query != query {
					t.Fatal("typing did not set the expected query")
				}
			}
			waitResult := func() {
				t.Helper()
				wait.Until(t, "Search result", func() bool { tt.Frame(); return f.result != nil })
			}
			setQuery("first")
			if requests.Load() != 0 {
				t.Fatal("editing Search sent a request")
			}
			walk("Find passages", true)
			waitResult()
			if f.result.err != nil || len(f.result.hits) != 2 || requests.Load() != 1 {
				t.Fatal("split Search did not return its expected result")
			}
			walk(`"guide.md":7`, false)
			walk(passage, false)
			walk(other, false)
			setQuery("cancel")
			if tt.HasText(passage) {
				t.Fatal("edited query still shows stale result")
			}
			tt.Key(0, ui.KeyEnter)
			wait.For(t, "second request starts", started)
			walk("Cancel search", true)
			wait.For(t, "HTTP cancellation", canceled)
			wait.Until(t, "search cleanup", func() bool { tt.Frame(); return f.draining == nil })
			if f.result != nil || f.pending != nil || f.query != "cancel" {
				t.Fatal("cancellation changed the query or exposed stale results")
			}
			setQuery("unavailable")
			walk("Find passages", true)
			waitResult()
			if f.result.err == nil || requests.Load() != 3 {
				t.Fatal("expected Search HTTP error")
			}
			walk("Search failed: "+f.result.err.Error(), false)
			setQuery("recovered")
			tt.Key(0, ui.KeyEnter)
			waitResult()
			if f.result.err != nil || len(f.result.hits) != 2 || requests.Load() != 4 {
				t.Fatal("recovery failed in split pane")
			}
			walk(passage, false)
			// The other pane remains independently usable; attach from the
			// current Search result and dispatch only the chosen passage.
			if err := tt.Click("Chat"); err != nil {
				t.Fatal(err)
			}
			ch := s.chatSession()
			if ch == nil {
				t.Fatal("Chat session missing")
			}
			ch.endpoint, ch.modelName = srv.URL+"/v1/chat/completions", "local"
			s.syncChatCredential(ch)
			tt.Frame()
			layout := s.workspace.Snapshot()
			if search, chat := core.SessionOwner(layout, "search"), core.SessionOwner(layout, "chat"); search == "" || chat == "" || search == chat {
				t.Fatal("Search and Chat did not retain separate panes")
			}
			anchor, ok = tt.Access("Model chat")
			if !ok || anchor.Bounds.H == 0 {
				t.Fatal("Chat heading invisible in second pane")
			}
			x, y = anchor.Bounds.X+4, anchor.Bounds.Y+4
			walk("Attach Search excerpt", true)
			if err := tt.Click(`Attach excerpt from "guide.md":7`); err != nil {
				t.Fatal(err)
			}
			if ch.searchExcerpt == nil || ch.searchExcerpt.text != passage || modelRequests.Load() != 0 {
				t.Fatal("selection was wrong or triggered automatic model traffic")
			}
			walk("Message", true)
			tt.Type(prompt)
			walk("Send message with excerpt", true)
			wait.Until(t, "Chat completes selected-passage generation", func() bool { tt.Frame(); return !ch.chat.Snapshot().Active })
			state := ch.chat.Snapshot()
			if modelRequests.Load() != 1 || len(state.Turns) != 1 || state.Turns[0].State != model.ChatCompleted || state.Turns[0].Assistant != reply || ch.searchExcerpt != nil {
				t.Fatal("cross-pane Search to Chat did not complete safely")
			}
			walk(reply, false)
			t.Logf("PASS %s: query, citations, cancel, HTTP error, Enter recovery and scoped Search to Chat", split)
		})
	}
}
