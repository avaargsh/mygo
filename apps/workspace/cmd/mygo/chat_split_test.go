package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/apps/workspace/adapters/model"
	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

func TestChatSplitPaneControlsAndTranscript(t *testing.T) {
	for _, split := range []string{"Split right", "Split down"} {
		t.Run(split, func(t *testing.T) {
			const key = "split-fixture-key"
			const prompt = "A follow-up draft"
			const reply = "A visible fixture reply"
			var requests atomic.Int32
			started, canceled := make(chan struct{}), make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := requests.Add(1)
				if r.Header.Get("Authorization") != "Bearer "+key {
					t.Error("missing explicit request credential")
				}
				var body struct {
					Messages  []model.Message `json:"messages"`
					MaxTokens int             `json:"max_tokens"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				text := reply
				switch n {
				case 1:
					if body.MaxTokens != 8 || len(body.Messages) != 1 || body.Messages[0].Content != "Reply with exactly OK." {
						t.Error("unexpected inference test payload")
					}
					text = "OK"
				case 2:
					if body.MaxTokens != 0 || len(body.Messages) != 1 || body.Messages[0].Content != prompt {
						t.Error("unexpected chat payload")
					}
				case 3:
					if body.MaxTokens != 0 || len(body.Messages) != 3 || body.Messages[2].Content != "Cancel this generation" {
						t.Error("unexpected follow-up payload")
					}
					close(started)
					<-r.Context().Done()
					close(canceled)
					return
				default:
					t.Error("unexpected model request")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", text)
			}))
			defer srv.Close()
			s := closeFixture(t)
			defer s.closeChats()
			s.open("chat")
			ch := s.chatSession()
			ch.endpoint, ch.modelName = srv.URL+"/v1/chat/completions", "local"
			ch.draft, ch.apiKey = prompt, key
			s.syncChatCredential(ch)
			tt := ui.NewTester(s.view, 1000, 680)
			tt.Frame()
			if err := tt.Click(split); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			anchor, ok := tt.Access("Model chat")
			if !ok || anchor.Bounds.H == 0 {
				t.Fatal("chat pane heading invisible")
			}
			// Exercise real pointer scrolls and clicks. Start from the same
			// location inside the pane; scroll in both directions to reach
			// controls that a short pane cannot display at once.
			x, y := anchor.Bounds.X+4, anchor.Bounds.Y+4
			walk := func(label string, click bool) {
				t.Helper()
				tt.Frame()
				tt.Scroll(x, y, 0, -10000)
				for i := 0; i < 100; i++ {
					node, ok := tt.Access(label)
					if ok && !node.Offscreen && node.Bounds.H >= 16 && node.Bounds.W >= 20 {
						if !click {
							return
						}
						if !node.Disabled && tt.Click(label) == nil {
							return
						}
					}
					tt.Scroll(x, y, 0, 32)
					tt.Frame()
				}
				t.Fatalf("%q cannot be reached in %s by scrolling the Chat pane", label, split)
			}
			walk("Test model inference", true)
			wait.Until(t, "explicit model probe", func() bool {
				tt.Frame()
				return !ch.connectionTest.Active()
			})
			if ch.connectionTest.Snapshot().State != model.ConnectionTestSucceeded || ch.draft != prompt || ch.apiKey != "" || requests.Load() != 1 {
				t.Fatal("split-pane probe did not complete or preserve draft")
			}
			walk("Last model inference succeeded.", false)
			walk("API key (optional; cleared on send or test)", true)
			tt.Type(key)
			walk("Send message", true)
			wait.Until(t, "explicit Chat generation", func() bool {
				tt.Frame()
				return !ch.chat.Snapshot().Active
			})
			state := ch.chat.Snapshot()
			if len(state.Turns) != 1 || state.Turns[0].State != model.ChatCompleted || state.Turns[0].Assistant != reply || ch.draft != "" || ch.apiKey != "" || requests.Load() != 2 {
				t.Fatal("split-pane Chat did not complete the expected turn")
			}
			walk(reply, false)
			walk("Save chat archive", true)
			walk("Confirm archive save", true)
			data, err := os.ReadFile(s.chatArchivePath(ch))
			if err != nil || !strings.Contains(string(data), reply) || strings.Contains(string(data), key) {
				t.Fatal("split-pane explicit archive did not save the reply safely")
			}
			walk("Message", true)
			tt.Type("Cancel this generation")
			walk("API key (optional; cleared on send or test)", true)
			tt.Type(key)
			walk("Send message", true)
			wait.For(t, "follow-up request", started)
			walk("Stop generation", true)
			wait.For(t, "server observed cancellation", canceled)
			wait.Until(t, "canceled worker settles", func() bool {
				tt.Frame()
				return !ch.chat.Snapshot().Active
			})
			if got := ch.chat.Snapshot(); len(got.Turns) != 2 || got.Turns[1].State != model.ChatCanceled || requests.Load() != 3 {
				t.Fatal("split pane did not stop the selected generation")
			}
			walk("Assistant · canceled", false)
			walk("Message", true)
			if ch.draft != "" {
				t.Fatal("scrolling changed the draft after cancellation")
			}
			t.Logf("PASS %s: probe, send, visible reply, archive, cancellation and composer recovery", split)
		})
	}
}
