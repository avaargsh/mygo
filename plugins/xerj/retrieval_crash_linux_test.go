package xerj

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

type liveMigrationCrashConfig struct {
	Journal         string
	Identity        MigrationIdentity
	Plan            OfflineMigrationPlan
	Receipt, Engine string
}
type liveMigrationCrashReady struct {
	PID   int
	Start string
}

func crashFixtureExpected() map[string]string {
	digests := make(map[string]string)
	for name, body := range qualityCorpus() {
		digests[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	}
	return digests
}

// Only the explicitly spawned disposable test owner enters here.
func TestMigrationCrashOwnerHelper(t *testing.T) {
	path := os.Getenv("MYGO_XERJ_CRASH_OWNER_CONFIG")
	if path == "" {
		t.Skip("subprocess fixture only")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg liveMigrationCrashConfig
	if err = json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	j, err := OpenSelectedMigrationJournal(cfg.Journal, cfg.Identity, cfg.Receipt)
	if err != nil {
		t.Fatal(err)
	}
	a, err := j.PrepareMigrationSearchActivation(ctx, cfg.Identity, cfg.Plan, cfg.Receipt, MigrationRuntimeCandidate, "fixture-workspace", map[string]TextIndexVerifier{freshIndex: {Expected: crashFixtureExpected()}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := StartMigrationSearchRuntime(ctx, a, cfg.Engine)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got := r.Service().Search(ctx, "GPU 配额", 10); got.State != SearchMatches || len(got.Hits) == 0 {
		t.Fatalf("crash owner was not ready: %+v", got)
	}
	if err = json.NewEncoder(os.Stdout).Encode(liveMigrationCrashReady{r.cmd.Process.Pid, r.startTime}); err != nil {
		t.Fatal(err)
	}
	// Parent retains this pipe until it has killed and reaped the owner.
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// Exercise the production main entrypoint, rather than a test-only command
// implementation. All configs and Workspace state belong to this fixture.
type migrationRecoveryCommandFixture struct {
	binary, configHome, dir             string
	id                                  MigrationIdentity
	plan                                OfflineMigrationPlan
	journal, receipt, engine, oldEngine string
}

func (f migrationRecoveryCommandFixture) run(t *testing.T, ctx context.Context, label, workspace string, choice MigrationRuntimeChoice, receipt string, want string, success bool) {
	t.Helper()
	engine, index := f.engine, freshIndex
	if choice == MigrationRuntimeRollback {
		engine, index = f.oldEngine, legacyIndex
	}
	cfg, err := json.Marshal(map[string]any{
		"version": 1, "workspace": workspace, "journal": f.journal,
		"identity": f.id, "plan": f.plan, "selection_sha256": receipt,
		"choice": choice, "binary": engine,
		"expected": map[string]TextIndexVerifier{index: {Expected: crashFixtureExpected()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.dir, label+".json")
	if err = os.WriteFile(path, cfg, 0600); err != nil {
		t.Fatal(err)
	}
	life, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(life, f.binary, "--recover-migration-search-config", path)
	// The command must run headlessly, even on a runner with a display.
	cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+f.configHome, "DISPLAY=", "WAYLAND_DISPLAY=")
	out, err := cmd.CombinedOutput()
	if life.Err() != nil {
		t.Fatalf("recovery command %s timed out: %s", label, out)
	}
	const completed = "Recovered cold runtime fence. Nothing launched; fresh explicit authorization is required."
	if success {
		if err != nil || strings.TrimSpace(string(out)) != completed {
			t.Fatalf("recovery command %s: %v: %s", label, err, out)
		}
	} else {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() == 0 || !strings.Contains(string(out), "Managed migration recovery rejected:") || !strings.Contains(string(out), want) || strings.Contains(string(out), completed) {
			t.Fatalf("recovery command %s did not fail closed: %v: %s", label, err, out)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, cfg) {
		t.Fatalf("recovery modified input config %s: %v", label, err)
	}
	t.Logf("Workspace recovery command %s: expected exit verified", label)
}

func exerciseLiveMigrationCrash(t *testing.T, ctx context.Context, j *MigrationJournal, id MigrationIdentity, p OfflineMigrationPlan, receipt, engine, oldEngine string, target MigrationRuntimeTarget) {
	t.Helper()
	backup := filepath.Join(t.TempDir(), "candidate-backup")
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	copyMigrationSnapshot(t, p.CandidateData, backup, target.TreeSHA256)
	cfg := filepath.Join(t.TempDir(), "owner.json")
	raw, err := json.Marshal(liveMigrationCrashConfig{j.path, id, p, receipt, engine})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(cfg, raw, 0600); err != nil {
		t.Fatal(err)
	}
	// Adopt the killed owner's direct child in this test process, so its
	// actual wait status is observable rather than inferred from a PID's
	// disappearance or a failed HTTP request. No production subreaper.
	var previous int32
	if _, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, 37, uintptr(unsafe.Pointer(&previous)), 0, 0, 0, 0); errno != 0 {
		t.Fatal(errno)
	}
	if _, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, 36, 1, 0, 0, 0, 0); errno != 0 {
		t.Fatal(errno)
	}
	defer func() {
		if _, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, 36, uintptr(previous), 0, 0, 0, 0); errno != 0 {
			t.Error(errno)
		}
	}()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	life, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(life, self, "-test.run=^TestMigrationCrashOwnerHelper$", "-test.timeout=90s")
	cmd.Env = append(os.Environ(), "MYGO_XERJ_CRASH_OWNER_CONFIG="+cfg)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	defer func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		_ = in.Close()
	}()
	var ready liveMigrationCrashReady
	if err = json.NewDecoder(out).Decode(&ready); err != nil {
		t.Fatalf("crash owner handshake: %v", err)
	}
	if start, err := migrationProcessStart(ready.PID); ready.PID <= 1 || err != nil || start != ready.Start {
		t.Fatalf("crash child handshake: %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	waited = true
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("owner not SIGKILLed: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		var status syscall.WaitStatus
		pid, err := syscall.Wait4(ready.PID, &status, syscall.WNOHANG, nil)
		if err != nil {
			t.Fatalf("reap adopted XERJ: %v", err)
		}
		if pid == ready.PID {
			if !status.Signaled() || status.Signal() != syscall.SIGKILL {
				t.Fatalf("XERJ did not receive parent-death SIGKILL: %v", status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("parent-death child still alive")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err = j.CheckMigrationRuntimeFence(id, p, receipt); !errors.Is(err, ErrMigrationRuntimeRecoveryRequired) {
		t.Fatalf("missing crash fence: %v", err)
	}
	rollback, err := j.PrepareMigrationSearchActivation(ctx, id, p, receipt, MigrationRuntimeRollback, "fixture-workspace", map[string]TextIndexVerifier{legacyIndex: {Expected: crashFixtureExpected()}})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := StartMigrationSearchRuntime(ctx, rollback, oldEngine); r != nil || !errors.Is(err, ErrMigrationRuntimeRecoveryRequired) {
		if r != nil {
			r.Close()
		}
		t.Fatalf("opposite launch bypassed crash fence: %v", err)
	}
	// Record the same marker before negative CLI cases. A rejection must
	// neither remove it nor rewrite its contents or directory identity.
	var command *migrationRecoveryCommandFixture
	var marker *migrationCrashFence
	if binary := os.Getenv("MYGO_XERJ_WORKSPACE_BINARY"); binary != "" {
		if !filepath.IsAbs(binary) {
			t.Fatal("Workspace recovery binary must be absolute")
		}
		d := t.TempDir()
		command = &migrationRecoveryCommandFixture{binary: binary, dir: d, configHome: filepath.Join(d, "xdg"), id: id, plan: p, journal: j.path, receipt: receipt, engine: engine, oldEngine: oldEngine}
		markerPath, e := migrationFencePath(p, j.path)
		if e != nil {
			t.Fatal(e)
		}
		marker, e = loadMigrationCrashFence(markerPath)
		if e != nil {
			t.Fatal(e)
		}
		command.run(t, ctx, "wrong-workspace", "wrong-profile", MigrationRuntimeCandidate, receipt, "workspace must match", false)
		command.run(t, ctx, "wrong-choice", "default", MigrationRuntimeRollback, receipt, "runtime fence selection mismatch", false)
		command.run(t, ctx, "wrong-receipt", "default", MigrationRuntimeCandidate, strings.Repeat("0", 64), "selection", false)
		held, e := lockMigrationRoot(p.BaselineData)
		if e != nil {
			t.Fatal(e)
		}
		func() {
			defer held.Close()
			command.run(t, ctx, "busy", "default", MigrationRuntimeCandidate, receipt, "migration root lock", false)
		}()
		if e = marker.verify(); e != nil {
			t.Fatal(e)
		}
	}
	if err = j.RecoverMigrationRuntimeFence(ctx, id, p, receipt, MigrationRuntimeRollback); !errors.Is(err, ErrMigrationRuntimeRecoveryRequired) {
		t.Fatalf("opposite recovery: %v", err)
	}
	if err = os.WriteFile(filepath.Join(p.CandidateData, "fixture-crash-drift"), []byte("drift"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = j.RecoverMigrationRuntimeFence(ctx, id, p, receipt, MigrationRuntimeCandidate); !errors.Is(err, ErrMigrationRuntimeRecoveryRequired) {
		t.Fatalf("dirty recovery: %v", err)
	}
	if command != nil {
		command.run(t, ctx, "dirty", "default", MigrationRuntimeCandidate, receipt, "runtime target tree identity mismatch", false)
		if err = marker.verify(); err != nil {
			t.Fatal(err)
		}
	}
	// Restore only the disposable fixture's entries, preserving its root
	// inode; the operator-facing recovery API itself never restores data.
	entries, err := os.ReadDir(p.CandidateData)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if err = os.RemoveAll(filepath.Join(p.CandidateData, entry.Name())); err != nil {
			t.Fatal(err)
		}
	}
	if err = copyMigrationTree(ctx, backup, p.CandidateData); err != nil {
		t.Fatal(err)
	}
	if migrationTreeSHA(t, p.CandidateData) != target.TreeSHA256 {
		t.Fatal("cold fixture restore mismatch")
	}
	if command != nil {
		command.run(t, ctx, "exact", "default", MigrationRuntimeCandidate, receipt, "", true)
		command.run(t, ctx, "repeat", "default", MigrationRuntimeCandidate, receipt, "migration runtime recovery required", false)
		// Success is only marker reconciliation: cold bytes still match
		// and locks are free; the original live harness starts anew later.
		for _, root := range []string{p.BaselineData, p.CandidateData} {
			lock, e := lockMigrationRoot(root)
			if e != nil {
				t.Fatal(e)
			}
			if e = lock.Close(); e != nil {
				t.Fatal(e)
			}
		}
		if migrationTreeSHA(t, p.CandidateData) != target.TreeSHA256 {
			t.Fatal("recovery command rewrote restored cold data")
		}
		t.Log("migration Workspace recovery CLI: 6 refusals, exact cold reconciliation, no launch verified")
	} else if err = j.RecoverMigrationRuntimeFence(ctx, id, p, receipt, MigrationRuntimeCandidate); err != nil {
		t.Fatal(err)
	}
	if err = j.CheckMigrationRuntimeFence(id, p, receipt); err != nil {
		t.Fatal(err)
	}
	t.Log("migration crash fence: SIGKILL owner and child, opposite blocked, exact cold recovery verified")
}
