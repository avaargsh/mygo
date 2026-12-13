package main

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

// The fixture provides separate old, upgraded-copy, reopened-copy, and restored-snapshot
// phases. Only a new index should gain the new Chinese analyzer; MyGo opens
// exact index slugs and does not rewrite data or silently switch them.
func TestWorkspaceXERJUpgradeLive(t *testing.T) {
	endpoint, phase := os.Getenv("MYGO_XERJ_UPGRADE_ENDPOINT"), os.Getenv("MYGO_XERJ_UPGRADE_PHASE")
	if endpoint == "" && phase == "" {
		t.Skip("requires disposable XERJ upgrade fixtures")
	}
	if endpoint == "" || (phase != "baseline" && phase != "upgraded" && phase != "reopened" && phase != "restored") {
		t.Fatal("incomplete or unknown XERJ upgrade fixture")
	}

	for _, scenario := range []struct {
		name, index, query, path, marker string
	}{
		{"legacy_english", "mygolegacy-en-docs", "asterquill", "guide.md", "ALPHACOBALT"},
		{"legacy_chinese", "mygolegacy-zh-docs", "机柜冷却液泄漏", "", ""},
		{"new_chinese", "mygonew-zh-docs", "机柜冷却液泄漏", "冷却手册.md", "青铜冷却"},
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
				t.Fatal("query input changed")
			}
			tt.Key(0, ui.KeyEnter)
			wait.Until(t, "upgrade search completion", func() bool {
				tt.Frame()
				return f.result != nil
			})
			r := f.result
			if scenario.name == "new_chinese" && (phase == "baseline" || phase == "restored") {
				// An absent exact index must fail, not silently search another
				// one. The restored copy must not contain candidate writes.
				if r.err == nil || len(r.hits) != 0 || !tt.HasText("Search failed:") {
					t.Fatal("absent exact index did not fail closed")
				}
				t.Logf("%s: missing candidate index rejected", phase)
				return
			}
			if r.err != nil {
				t.Fatal(r.err)
			}
			if scenario.path == "" {
				if len(r.hits) != 0 || !tt.HasText("No matching passages.") {
					t.Fatal("legacy analyzer behavior unexpectedly changed")
				}
				t.Logf("%s: old Chinese index remains unchanged", phase)
				return
			}
			if len(r.hits) != 1 || r.hits[0].Index != scenario.index || r.hits[0].Path != scenario.path ||
				r.hits[0].Line != 1 || !strings.Contains(r.hits[0].Text, scenario.marker) ||
				!tt.HasText(searchSource(r.hits[0])) || !tt.HasText(scenario.marker) {
				t.Fatal("exact source or passage not recovered from expected index")
			}
			t.Logf("%s: %s source and passage verified in %s", phase, scenario.name, scenario.index)
		})
	}
}
