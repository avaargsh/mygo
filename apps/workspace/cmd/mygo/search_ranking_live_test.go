package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

// The two pinned engines receive the same generated fixtures. Test through
// the workspace UI and its actual XERJ client, not a raw HTTP scoring probe.
func TestWorkspaceXERJRankingLive(t *testing.T) {
	endpoint, version := os.Getenv("MYGO_XERJ_RANKING_ENDPOINT"), os.Getenv("MYGO_XERJ_RANKING_VERSION")
	if endpoint == "" && version == "" {
		t.Skip("requires the disposable paired XERJ ranking fixture")
	}
	if endpoint == "" || (version != "rc.103" && version != "rc.105") {
		t.Fatal("incomplete or unknown XERJ ranking fixture")
	}
	for _, scenario := range []struct {
		name, index, query, answerPath, marker string
	}{
		{"long_field", "mygorank-long", "asterquill diagnostic reset procedure", "answer.md", "ALPHACOBALT"},
		{"chinese_cooling", "mygorank-zh-docs", "机柜冷却液泄漏", "冷却手册.md", "青铜冷却"},
		{"chinese_network", "mygorank-zh-docs", "交换机链路故障", "网络手册.md", "蓝色网络"},
		{"chinese_storage", "mygorank-zh-docs", "磁盘容量不足", "存储手册.md", "白色存储"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			h, err := newWorkspaceHost(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			s := h.current
			tt := ui.NewTester(h.view, 1000, 680)
			click := func(label string) {
				t.Helper()
				tt.Frame()
				if err := tt.Click(label); err != nil {
					t.Fatalf("click %q: %v", label, err)
				}
			}
			click("Search")
			f := s.searchSession()
			defer f.stop()
			f.endpoint, f.index = endpoint, scenario.index
			click("Search text")
			tt.Type(scenario.query)
			if f.query != scenario.query {
				t.Fatal("search input did not preserve query")
			}
			tt.Key(0, ui.KeyEnter)
			wait.Until(t, "real ranking search completion", func() bool {
				tt.Frame()
				return f.result != nil
			})
			if f.result.err != nil {
				t.Fatal(f.result.err)
			}
			hits := f.result.hits
			if version == "rc.103" && scenario.name != "long_field" {
				if len(hits) != 0 || !tt.HasText("No matching passages.") {
					t.Fatal("pinned baseline no longer matches Chinese fixture")
				}
				t.Logf("%s: %s: no matches", version, scenario.name)
				return
			}
			if scenario.name == "long_field" {
				if len(hits) != 2 {
					t.Fatalf("expected two whole-field results, got %d", len(hits))
				}
				// Assert displayed source order matches the engine's order, not
				// an independent client-side sort or score calculation.
				labels := tt.Texts()
				firstLabel, secondLabel := slices.Index(labels, searchSource(hits[0])), slices.Index(labels, searchSource(hits[1]))
				if firstLabel < 0 || secondLabel <= firstLabel {
					t.Fatal("displayed source order differs from engine response")
				}
				if version == "rc.103" {
					if hits[0].Path != "long.md" || hits[1].Path != scenario.answerPath {
						t.Fatal("pinned baseline no longer reproduces long-field ordering")
					}
					t.Logf("%s: %s: first=%s second=%s", version, scenario.name, hits[0].Path, hits[1].Path)
					return
				}
			} else if len(hits) != 1 {
				t.Fatalf("expected one exact Chinese fixture match, got %d", len(hits))
			}
			first := hits[0]
			if first.Index != scenario.index || first.Path != scenario.answerPath || first.Line != 1 ||
				!strings.Contains(first.Text, scenario.marker) ||
				!tt.HasText(searchSource(first)) || !tt.HasText(scenario.marker) {
				t.Fatalf("first ranked source/passage mismatch: index=%s path=%s line=%d", first.Index, first.Path, first.Line)
			}

			// The user must select a passage explicitly. Its local source is
			// preserved and no model binding, generation or run is created.
			click("Chat")
			ch := s.chatSession()
			scrollClick := func(viewport, label string) {
				t.Helper()
				tt.Frame()
				anchor, ok := tt.Access(viewport)
				if !ok {
					t.Fatalf("missing viewport %q", viewport)
				}
				x, y := anchor.Bounds.X+10, anchor.Bounds.Y+20
				tt.Scroll(x, y, 0, -10000)
				for i := 0; i < 100; i++ {
					tt.Frame()
					if control, ok := tt.Access(label); ok && !control.Offscreen && control.Bounds.H >= 16 && tt.Click(label) == nil {
						return
					}
					tt.Scroll(x, y, 0, 32)
				}
				t.Fatalf("unreachable control %q", label)
			}
			scrollClick("Chat content", "Attach Search excerpt")
			scrollClick("Search excerpts", "Attach excerpt from "+searchSource(first))
			if ch.searchExcerpt == nil || ch.searchExcerpt.source != searchSource(first) || ch.searchExcerpt.text != first.Text ||
				ch.chat.Snapshot().Active || len(ch.chat.Snapshot().Turns) != 0 || len(s.chatRuns) != 0 || s.modelRequests.InUse() != 0 {
				t.Fatal("selection was not a passive, exact first-passage attachment")
			}
			t.Logf("%s: %s: first=%s; source, passage and explicit attachment verified", version, scenario.name, first.Path)
		})
	}
}
