package xerj

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func journalIdentity() MigrationIdentity {
	return MigrationIdentity{ID: "attempt-1", PlanSHA256: strings.Repeat("a", 64), BaselineSHA256: strings.Repeat("b", 64), CorpusSHA256: strings.Repeat("c", 64)}
}
func journalFixture(t *testing.T) (*MigrationJournal, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "migration.json")
	j, err := CreateMigrationJournal(path, journalIdentity())
	if err != nil {
		t.Fatal(err)
	}
	return j, path
}
func journalProof() string { return strings.Repeat("d", 64) }
func journalAdvance(t *testing.T, j *MigrationJournal, rev uint64, next MigrationPhase) {
	t.Helper()
	if err := j.Advance(rev, next, journalProof()); err != nil {
		t.Fatal(err)
	}
}
func TestMigrationJournalPersistsAndFencesRestart(t *testing.T) {
	for _, stop := range []int{0, 1, 2, 3, 4, 5} {
		t.Run(string(rune('0'+stop)), func(t *testing.T) {
			j, path := journalFixture(t)
			stages := []MigrationPhase{MigrationInputsVerified, MigrationSnapshotCopied, MigrationReindexing, MigrationQualityVerified, MigrationReadyForApproval}
			for i := 0; i < stop; i++ {
				journalAdvance(t, j, uint64(i+1), stages[i])
			}
			s, err := j.Snapshot()
			if err != nil || len(s.History) != stop+1 {
				t.Fatalf("state %+v %v", s, err)
			}
			reopened, err := OpenMigrationJournal(path, journalIdentity())
			if err != nil {
				t.Fatal(err)
			}
			r, err := reopened.Snapshot()
			if err != nil || len(r.History) != stop+2 || r.History[len(r.History)-1].Phase != MigrationInterrupted {
				t.Fatalf("recovery %+v %v", r, err)
			}
			if err := reopened.Advance(uint64(len(r.History)), MigrationInputsVerified, journalProof()); err == nil {
				t.Fatal("interrupted replay accepted")
			}
			again, err := OpenMigrationJournal(path, journalIdentity())
			if err != nil {
				t.Fatal(err)
			}
			a, _ := again.Snapshot()
			if len(a.History) != len(r.History) {
				t.Fatal("repeated reopen changed terminal history")
			}
		})
	}
}
func TestMigrationJournalRejectsInvalidTransitions(t *testing.T) {
	j, _ := journalFixture(t)
	for _, tc := range []struct {
		name  string
		rev   uint64
		phase MigrationPhase
		proof string
	}{
		{"stale", 0, MigrationInputsVerified, journalProof()},
		{"skip", 1, MigrationSnapshotCopied, journalProof()},
		{"invalid-proof", 1, MigrationInputsVerified, "bad"},
		{"manual-interrupt", 1, MigrationInterrupted, journalProof()},
		{"unknown-phase", 1, MigrationPhase("ACTIVE"), journalProof()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := j.Advance(tc.rev, tc.phase, tc.proof); err == nil {
				t.Fatal("invalid transition accepted")
			}
		})
	}
	journalAdvance(t, j, 1, MigrationInputsVerified)
	journalAdvance(t, j, 2, MigrationFailed)
	if err := j.Advance(3, MigrationSnapshotCopied, journalProof()); err == nil {
		t.Fatal("failed attempt resumed")
	}
	s, _ := j.Snapshot()
	s.History[0].Phase = MigrationFailed
	got, _ := j.Snapshot()
	if got.History[0].Phase != MigrationPlanned {
		t.Fatal("snapshot exposed mutable history")
	}
}
func TestMigrationJournalRejectsInvalidDiskIdentity(t *testing.T) {
	for _, name := range []string{"existing", "wrong-identity", "corrupt", "trailing", "unknown", "duplicate", "symlink", "missing"} {
		t.Run(name, func(t *testing.T) {
			_, path := journalFixture(t)
			id := journalIdentity()
			switch name {
			case "existing":
				if _, err := CreateMigrationJournal(path, id); err == nil {
					t.Fatal("overwrote journal")
				}
				return
			case "wrong-identity":
				id.ID = "other"
			case "corrupt":
				if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			case "trailing", "unknown", "duplicate":
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				v := string(b)
				if name == "trailing" {
					v += "{}"
				} else if name == "unknown" {
					v = strings.Replace(v, "{", "{\"extra\":1,", 1)
				} else {
					v = strings.Replace(v, "{", "{\"version\":1,", 1)
				}
				if err = os.WriteFile(path, []byte(v), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				alias := filepath.Join(filepath.Dir(path), "alias")
				if err := os.Symlink(path, alias); err != nil {
					t.Fatal(err)
				}
				path = alias
			case "missing":
				path = filepath.Join(filepath.Dir(path), "missing")
			}
			if _, err := OpenMigrationJournal(path, id); err == nil {
				t.Fatal("invalid journal accepted")
			}
		})
	}
}
func TestMigrationJournalWriteFailureFreezesOwner(t *testing.T) {
	j, path := journalFixture(t)
	dir := filepath.Dir(path)
	moved := dir + "-moved"
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := os.Stat(moved); err == nil {
			_ = os.Rename(moved, dir)
		}
	}()
	if err := j.Advance(1, MigrationInputsVerified, journalProof()); !errors.Is(err, ErrMigrationJournalUnavailable) {
		t.Fatalf("write error %v", err)
	}
	if err := os.Rename(moved, dir); err != nil {
		t.Fatal(err)
	}
	if err := j.Advance(1, MigrationInputsVerified, journalProof()); !errors.Is(err, ErrMigrationJournalUnavailable) {
		t.Fatalf("fault did not freeze %v", err)
	}
	r, err := j.Snapshot()
	if !errors.Is(err, ErrMigrationJournalUnavailable) || len(r.History) != 1 {
		t.Fatalf("uncommitted advance exposed %+v %v", r, err)
	}
	reopened, err := OpenMigrationJournal(path, journalIdentity())
	if err != nil {
		t.Fatal(err)
	}
	s, err := reopened.Snapshot()
	if err != nil || len(s.History) != 2 || s.History[1].Phase != MigrationInterrupted {
		t.Fatalf("reopen %+v %v", s, err)
	}
}
func TestMigrationJournalConcurrentRevision(t *testing.T) {
	j, _ := journalFixture(t)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- j.Advance(1, MigrationInputsVerified, journalProof()) }()
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	s, err := j.Snapshot()
	if err != nil || successes != 1 || len(s.History) != 2 {
		t.Fatalf("concurrent transition %+v %d %v", s, successes, err)
	}
}

func TestMigrationJournalRejectsInvalidHistory(t *testing.T) {
	for _, name := range []string{"skipped-phase", "after-terminal", "bad-proof", "bad-reason", "oversize"} {
		t.Run(name, func(t *testing.T) {
			j, path := journalFixture(t)
			r, err := j.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			var raw []byte
			switch name {
			case "skipped-phase":
				r.History = append(r.History, MigrationEntry{Phase: MigrationSnapshotCopied, EvidenceSHA256: journalProof()})
			case "after-terminal":
				r.History = append(r.History, MigrationEntry{Phase: MigrationFailed, EvidenceSHA256: journalProof(), Reason: "OPERATION_FAILED"}, MigrationEntry{Phase: MigrationInterrupted, Reason: "OWNER_RESTARTED"})
			case "bad-proof":
				r.History = append(r.History, MigrationEntry{Phase: MigrationInputsVerified, EvidenceSHA256: "bad"})
			case "bad-reason":
				r.History = append(r.History, MigrationEntry{Phase: MigrationInterrupted, Reason: "other"})
			case "oversize":
				raw = []byte(strings.Repeat(" ", maxMigrationJournalBytes+1))
			}
			if raw == nil {
				raw, err = json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err = os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = OpenMigrationJournal(path, journalIdentity()); err == nil {
				t.Fatal("invalid history accepted")
			}
		})
	}
}
func TestMigrationJournalFailedReopenPreservesHistory(t *testing.T) {
	j, path := journalFixture(t)
	journalAdvance(t, j, 1, MigrationFailed)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenMigrationJournal(path, journalIdentity())
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("terminal history rewritten")
	}
	r, err := reopened.Snapshot()
	if err != nil || len(r.History) != 2 || r.History[1].Reason != "OPERATION_FAILED" {
		t.Fatalf("failed record %+v %v", r, err)
	}
	if err = reopened.Advance(2, MigrationInputsVerified, journalProof()); err == nil {
		t.Fatal("terminal record resumed")
	}
}

// A stale in-memory owner must not recreate an absent journal or overwrite
// another acknowledged history, even though interprocess exclusion is external.
func TestMigrationJournalRejectsDiskDrift(t *testing.T) {
	for _, name := range []string{"deleted", "corrupt", "reopened", "symlink", "oversize"} {
		t.Run(name, func(t *testing.T) {
			j, path := journalFixture(t)
			var aliasTarget string
			switch name {
			case "deleted":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
					t.Fatal(err)
				}
			case "reopened":
				if _, err := OpenMigrationJournal(path, journalIdentity()); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				aliasTarget = filepath.Join(filepath.Dir(path), "retained.json")
				if err := os.Rename(path, aliasTarget); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(aliasTarget, path); err != nil {
					t.Fatal(err)
				}
			case "oversize":
				if err := os.WriteFile(path, []byte(strings.Repeat("x", maxMigrationJournalBytes+1)), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before, beforeErr := os.ReadFile(path)
			if name != "deleted" && beforeErr != nil {
				t.Fatal(beforeErr)
			}
			if err := j.Advance(1, MigrationInputsVerified, journalProof()); !errors.Is(err, ErrMigrationJournalUnavailable) {
				t.Fatalf("disk drift must freeze old owner: %v", err)
			}
			after, afterErr := os.ReadFile(path)
			if name == "deleted" {
				if !os.IsNotExist(afterErr) {
					t.Fatalf("deleted record recreated: %v", afterErr)
				}
			} else if afterErr != nil || string(before) != string(after) {
				t.Fatalf("disk record changed: %v", afterErr)
			}
			if name == "symlink" {
				if target, err := os.Readlink(path); err != nil || target != aliasTarget {
					t.Fatalf("alias replaced: %q %v", target, err)
				}
			}
			r, err := j.Snapshot()
			if !errors.Is(err, ErrMigrationJournalUnavailable) || len(r.History) != 1 {
				t.Fatalf("fault state %v %v", r, err)
			}
			if err := j.Advance(1, MigrationFailed, journalProof()); !errors.Is(err, ErrMigrationJournalUnavailable) {
				t.Fatalf("owner not frozen: %v", err)
			}
		})
	}
}
