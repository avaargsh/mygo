package xerj

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Independent headless command replay against a synthetic cold marker.
// This is useful when no pinned engine archives or native display exist.
// The live migration smoke separately exercises the same production CLI
// against a marker left by a real killed XERJ owner.
func TestWorkspaceRecoveryCommandColdFixture(t *testing.T) {
	binary := os.Getenv("MYGO_XERJ_WORKSPACE_BINARY")
	if binary == "" || runtime.GOARCH != "amd64" {
		t.Skip("requires explicit Linux amd64 Workspace binary")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("Workspace recovery binary must be absolute")
	}
	f := newMigrationSearchFixture(t)
	a := f.prepare(t)
	ctx := context.Background()
	baseline, err := os.Stat(f.p.BaselineData)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := os.Stat(f.p.CandidateData)
	if err != nil {
		t.Fatal(err)
	}
	path, err := migrationFencePath(f.p, f.j.path)
	if err != nil {
		t.Fatal(err)
	}
	marker, err := createMigrationCrashFence(path, a.target, baseline, selected)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(f.j.path)
	if err != nil {
		t.Fatal(err)
	}
	d := t.TempDir()
	// These deliberately nonexistent engine paths prove the recovery command
	// doesn't verify or execute a binary. It checks only historical cold state.
	command := migrationRecoveryCommandFixture{
		binary: binary, dir: d, configHome: filepath.Join(d, "xdg"), id: f.id, plan: f.p,
		journal: f.j.path, receipt: f.receipt, engine: filepath.Join(d, "missing-new"), oldEngine: filepath.Join(d, "missing-old"),
	}
	command.run(t, ctx, "wrong-workspace", "wrong-profile", MigrationRuntimeCandidate, f.receipt, "workspace must match", false)
	command.run(t, ctx, "wrong-choice", "default", MigrationRuntimeRollback, f.receipt, "runtime fence selection mismatch", false)
	command.run(t, ctx, "wrong-receipt", "default", MigrationRuntimeCandidate, strings.Repeat("0", 64), "selection", false)
	held, err := lockMigrationRoot(f.p.BaselineData)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer held.Close()
		command.run(t, ctx, "busy", "default", MigrationRuntimeCandidate, f.receipt, "migration root lock", false)
	}()
	if err = marker.verify(); err != nil {
		t.Fatal(err)
	}
	drift := filepath.Join(f.p.CandidateData, "command-fixture-drift")
	if err = os.WriteFile(drift, []byte("drift"), 0600); err != nil {
		t.Fatal(err)
	}
	command.run(t, ctx, "dirty", "default", MigrationRuntimeCandidate, f.receipt, "runtime target tree identity mismatch", false)
	if err = marker.verify(); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(drift); err != nil {
		t.Fatal(err)
	}
	command.run(t, ctx, "exact", "default", MigrationRuntimeCandidate, f.receipt, "", true)
	command.run(t, ctx, "repeat", "default", MigrationRuntimeCandidate, f.receipt, "migration runtime recovery required", false)
	if err = f.j.CheckMigrationRuntimeFence(f.id, f.p, f.receipt); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(f.j.path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("historical journal changed")
	}
	for _, root := range []string{f.p.BaselineData, f.p.CandidateData} {
		lock, e := lockMigrationRoot(root)
		if e != nil {
			t.Fatal(e)
		}
		if e = lock.Close(); e != nil {
			t.Fatal(e)
		}
	}
	if migrationTreeSHA(t, f.p.CandidateData) != a.target.TreeSHA256 || migrationTreeSHA(t, f.p.BaselineData) != f.id.BaselineSHA256 || migrationTreeSHA(t, f.p.Corpus) != f.id.CorpusSHA256 {
		t.Fatal("cold data changed")
	}
	t.Log("headless Workspace recovery cold fixture: 6 refusals, exact reconciliation, historical bytes and cold roots unchanged")
}
