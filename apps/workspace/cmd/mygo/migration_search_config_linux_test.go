package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/plugins/xerj"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceManagedMigrationConfig(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("Linux amd64")
	}
	h, err := newWorkspaceHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := t.TempDir()
	cfg := migrationSearchConfig{Version: 1, Workspace: h.current.profile.ID, Journal: filepath.Join(d, "missing-journal"), Binary: "/missing-binary", Choice: xerj.MigrationRuntimeCandidate, Expected: map[string]xerj.TextIndexVerifier{"approved-docs": {Expected: map[string]string{"source": "digest"}}}}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(d, "config.json")
	put := func(b []byte) {
		t.Helper()
		if err := os.WriteFile(p, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(raw)
	if err := os.Chmod(p, 0644); err != nil {
		t.Fatal(err)
	}
	if err := configureMigrationSearch(h, p); err == nil {
		t.Fatal("accepted nonprivate config")
	}
	if err := recoverMigrationSearchConfig(h, p); err == nil {
		t.Fatal("recovery accepted nonprivate config")
	}
	if err := os.Chmod(p, 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(d, "alias")
	if err := os.Symlink(p, alias); err != nil {
		t.Fatal(err)
	}
	if err := configureMigrationSearch(h, alias); err == nil {
		t.Fatal("accepted alias")
	}
	put(append(raw, []byte(" {}")...))
	if err := configureMigrationSearch(h, p); err == nil {
		t.Fatal("accepted trailing data")
	}
	cfg.Workspace = "wrong-workspace"
	b, _ := json.Marshal(cfg)
	put(b)
	if err := configureMigrationSearch(h, p); err == nil {
		t.Fatal("accepted wrong workspace")
	}
	if err := recoverMigrationSearchConfig(h, p); err == nil {
		t.Fatal("recovery accepted wrong workspace")
	}
	if h.current.searchSession() != nil {
		t.Fatal("invalid config opened Search")
	}
	put(raw)
	if err := recoverMigrationSearchConfig(h, p); err == nil {
		t.Fatal("recovery accepted missing journal")
	}
	if h.current.searchSession() != nil {
		t.Fatal("offline recovery opened Search")
	}
	if err := configureMigrationSearch(h, p); err != nil {
		t.Fatal(err)
	}
	f := h.current.searchSession()
	if f.managed.phase != managedAvailable || f.managed.finished != nil {
		t.Fatal("config load launched a runtime")
	}
	if _, err := os.Stat(cfg.Journal); !os.IsNotExist(err) {
		t.Fatalf("config opened journal: %v", err)
	}
	f.startManaged(nil)
	wait.Until(t, "invalid journal rejected", func() bool { f.collect(); return f.managed.phase == managedFailed })
	if f.pending != nil || f.result != nil {
		t.Fatal("journal failure published search")
	}
	h.drainManagedSearch()
}

func TestWorkspaceManagedMigrationLive(t *testing.T) {
	path := os.Getenv("MYGO_XERJ_WORKSPACE_MIGRATION_CONFIG")
	if path == "" {
		t.Skip("requires disposable pinned migration config from live harness")
	}
	h, err := newWorkspaceHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = configureMigrationSearch(h, path); err != nil {
		t.Fatal(err)
	}
	f := h.current.searchSession()
	defer f.drainManaged()
	tt := ui.NewTester(h.view, 1000, 680)
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}
	click("Search")
	if !tt.HasText("Runtime: Awaiting explicit start") {
		t.Fatal("missing opt-in")
	}
	click("Start selected migration runtime")
	wait.Until(t, "real runtime ready", func() bool {
		tt.Frame()
		if f.managed.phase == managedFailed {
			t.Fatalf("activation: %v", f.managed.err)
		}
		return tt.HasText("Runtime: Ready")
	})
	f.query = "GPU 配额"
	click("Find passages")
	wait.Until(t, "real passage", func() bool { tt.Frame(); return f.result != nil })
	if f.result.err != nil || len(f.result.hits) == 0 {
		t.Fatalf("real result: %+v", f.result)
	}
	var expected []xerj.Hit
	if err := json.Unmarshal([]byte(os.Getenv("MYGO_XERJ_WORKSPACE_EXPECTED_HITS")), &expected); err != nil || len(expected) == 0 || !reflect.DeepEqual(f.result.hits, expected) {
		t.Fatalf("ordered managed results differ from prior live observation: got %+v want %+v (%v)", f.result.hits, expected, err)
	}
	if f.result.hits[0].Index != "migrationfresh-docs" || f.result.hits[0].Path != "quota.md" {
		t.Fatalf("wrong source: %+v", f.result.hits[0])
	}
	if !tt.HasText(searchSource(f.result.hits[0])) {
		t.Fatal("citation was not rendered")
	}
	// Exercise the actual host's close and final drain used by main.OnQuit.
	h.current.closeContent()
	h.drainManagedSearch()
	if f.managed.phase != managedStopped || f.result != nil || f.pending != nil || f.draining != nil {
		t.Fatalf("real cleanup: %s %v", f.managed.phase, f.managed.err)
	}
	tt.Frame()
	if !tt.HasText("Runtime: Stopped") || tt.HasText("Local XERJ endpoint") {
		t.Fatal("revocation UI fell back")
	}
	t.Log("workspace managed live: explicit start, exact passage, final host drain verified")
}
