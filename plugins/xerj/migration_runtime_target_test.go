package xerj

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runtimeTargetFixture(t *testing.T) (*MigrationJournal, MigrationIdentity, OfflineMigrationPlan, string) {
	t.Helper()
	j, id, p, reports, a := selectionFixture(t)
	if _, err := j.RecordMigrationSelection(context.Background(), id, p, reports, a, "operator-1"); err != nil {
		t.Fatal(err)
	}
	r, err := j.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	writeMigrationSnapshotFixture(t, p.RollbackData)
	if copied, err := FingerprintOfflineMigrationTree(context.Background(), p.RollbackData); err != nil || copied != id.BaselineSHA256 {
		t.Fatalf("rollback fixture differs from baseline: %q %v", copied, err)
	}
	return j, id, p, r.History[6].EvidenceSHA256
}

func TestMigrationRuntimeTargetExplicitCandidateAndRollback(t *testing.T) {
	j, id, p, receipt := runtimeTargetFixture(t)
	ctx := context.Background()
	candidate, err := j.PrepareMigrationRuntimeTarget(ctx, id, p, receipt, MigrationRuntimeCandidate)
	if err != nil || candidate.Version != p.ToVersion || candidate.BinarySHA256 != p.ToSHA256 || candidate.DataRoot != p.CandidateData || candidate.Prefix != p.FreshPrefix || candidate.SelectionSHA256 != receipt {
		t.Fatalf("candidate %+v %v", candidate, err)
	}
	rollback, err := j.PrepareMigrationRuntimeTarget(ctx, id, p, receipt, MigrationRuntimeRollback)
	if err != nil || rollback.Version != p.FromVersion || rollback.BinarySHA256 != p.FromSHA256 || rollback.DataRoot != p.RollbackData || rollback.Prefix != p.LegacyPrefix || rollback.TreeSHA256 != id.BaselineSHA256 {
		t.Fatalf("rollback %+v %v", rollback, err)
	}
	if candidate.TreeSHA256 == rollback.TreeSHA256 {
		t.Fatal("fixture lacks distinct rebuilt bytes")
	}
	// Historical target descriptors do not mutate the record or consume a new approval.
	r, err := j.Snapshot()
	if err != nil || len(r.History) != 7 || r.History[6].Phase != MigrationSelectionRecorded {
		t.Fatalf("history %+v %v", r, err)
	}
	// A selected candidate must never be used as the rollback data root.
	if err = os.WriteFile(filepath.Join(p.CandidateData, "drift"), []byte("drift"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := j.PrepareMigrationRuntimeTarget(ctx, id, p, receipt, MigrationRuntimeCandidate); err == nil || got != (MigrationRuntimeTarget{}) {
		t.Fatalf("changed candidate %+v %v", got, err)
	}
	if got, err := j.PrepareMigrationRuntimeTarget(ctx, id, p, receipt, MigrationRuntimeRollback); err != nil || got != rollback {
		t.Fatalf("independent rollback %+v %v", got, err)
	}
}

func TestMigrationRuntimeTargetRejectsInvalidState(t *testing.T) {
	for _, name := range []string{"unknown-target", "wrong-receipt", "wrong-identity", "different-plan", "baseline-drift", "corpus-drift", "rollback-drift", "rollback-alias", "missing-rollback", "deleted-journal", "changed-journal", "canceled", "nil-context", "unselected"} {
		t.Run(name, func(t *testing.T) {
			j, id, p, receipt := runtimeTargetFixture(t)
			ctx, target := context.Background(), MigrationRuntimeRollback
			switch name {
			case "unknown-target":
				target = MigrationRuntimeChoice("AUTO")
			case "wrong-receipt":
				receipt = strings.Repeat("0", 64)
			case "wrong-identity":
				id.ID = "other"
			case "different-plan":
				p.FreshPrefix = "other"
			case "baseline-drift", "corpus-drift", "rollback-drift":
				root := map[string]string{"baseline-drift": p.BaselineData, "corpus-drift": p.Corpus, "rollback-drift": p.RollbackData}[name]
				if err := os.WriteFile(filepath.Join(root, "drift"), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "rollback-alias":
				if err := os.RemoveAll(p.RollbackData); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(p.BaselineData, p.RollbackData); err != nil {
					t.Fatal(err)
				}
			case "missing-rollback":
				if err := os.RemoveAll(p.RollbackData); err != nil {
					t.Fatal(err)
				}
			case "deleted-journal":
				if err := os.Remove(j.path); err != nil {
					t.Fatal(err)
				}
			case "changed-journal":
				if err := os.WriteFile(j.path, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "canceled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "nil-context":
				ctx = nil
			case "unselected":
				j, id, p, _ = recheckFixture(t)
			}
			got, err := j.PrepareMigrationRuntimeTarget(ctx, id, p, receipt, target)
			if err == nil || got != (MigrationRuntimeTarget{}) {
				t.Fatalf("unsafe target %+v %v", got, err)
			}
			if name == "deleted-journal" || name == "changed-journal" {
				if _, err = j.Snapshot(); !errors.Is(err, ErrMigrationJournalUnavailable) {
					t.Fatalf("owner not frozen %v", err)
				}
			}
		})
	}
}

func TestMigrationRuntimeTargetReopenedHistoryIsReadOnly(t *testing.T) {
	j, id, p, receipt := runtimeTargetFixture(t)
	before, err := os.ReadFile(j.path)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenMigrationJournal(j.path, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.PrepareMigrationRuntimeTarget(context.Background(), id, p, receipt, MigrationRuntimeCandidate); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(j.path)
	if err != nil || string(before) != string(after) {
		t.Fatal("historical record rewritten")
	}
}

// Matching plan and report hashes alone must not expand the approved release
// pair or make the legacy and fresh prefix identical.
func TestMigrationReviewRejectsSelfConsistentUnsupportedPlan(t *testing.T) {
	for _, name := range []string{"version", "binary-pin", "same-prefix"} {
		t.Run(name, func(t *testing.T) {
			_, id, p, reports := recheckFixture(t)
			switch name {
			case "version":
				p.ToVersion = "v1.0.0-rc.106"
			case "binary-pin":
				p.ToSHA256 = p.FromSHA256
			case "same-prefix":
				p.FreshPrefix = p.LegacyPrefix
			}
			var err error
			id.PlanSHA256, err = MigrationPlanSHA256(p)
			if err != nil {
				t.Fatal(err)
			}
			j, err := CreateMigrationJournal(filepath.Join(t.TempDir(), "other.json"), id)
			if err != nil {
				t.Fatal(err)
			}
			for i, e := range reports {
				h, err := MigrationPhaseEvidenceSHA256(id, uint64(i+1), e)
				if err != nil {
					t.Fatal(err)
				}
				if err = j.Advance(uint64(i+1), e.Phase, h); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = j.PrepareRevalidatedMigrationReview(context.Background(), id, 6, p, reports); err == nil {
				t.Fatal("unsupported self-consistent plan accepted")
			}
		})
	}
}

func TestOpenSelectedMigrationJournalReadOnly(t *testing.T) {
	j, id, _, receipt := runtimeTargetFixture(t)
	raw, err := os.ReadFile(j.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSelectedMigrationJournal(j.path, id, receipt); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSelectedMigrationJournal(j.path, id, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong receipt accepted")
	}
	after, err := os.ReadFile(j.path)
	if err != nil || string(after) != string(raw) {
		t.Fatal("terminal journal changed")
	}
	pending, err := CreateMigrationJournal(filepath.Join(t.TempDir(), "pending.json"), id)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(pending.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSelectedMigrationJournal(pending.path, id, receipt); err == nil {
		t.Fatal("pending journal accepted")
	}
	after, err = os.ReadFile(pending.path)
	if err != nil || string(after) != string(before) {
		t.Fatal("read-only open interrupted pending journal")
	}
}
