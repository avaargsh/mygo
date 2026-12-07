package xerj

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func recheckFixture(t *testing.T) (*MigrationJournal, MigrationIdentity, OfflineMigrationPlan, []MigrationPhaseEvidence) {
	t.Helper()
	p, base := copyFixture(t)
	ctx := context.Background()
	if _, err := CopyOfflineMigrationSnapshot(ctx, p.BaselineData, p.CandidateData, base); err != nil {
		t.Fatal(err)
	}
	// The candidate has its own distinct post-rebuild bytes.
	if err := os.WriteFile(filepath.Join(p.CandidateData, "new-index"), []byte("rebuilt fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	corpus, err := FingerprintOfflineMigrationTree(ctx, p.Corpus)
	if err != nil {
		t.Fatal(err)
	}
	cand, err := FingerprintOfflineMigrationTree(ctx, p.CandidateData)
	if err != nil {
		t.Fatal(err)
	}
	planSHA, err := MigrationPlanSHA256(p)
	if err != nil {
		t.Fatal(err)
	}
	id := MigrationIdentity{ID: "recheck-1", PlanSHA256: planSHA, BaselineSHA256: base, CorpusSHA256: corpus}
	j, err := CreateMigrationJournal(filepath.Join(t.TempDir(), "attempt.json"), id)
	if err != nil {
		t.Fatal(err)
	}
	phases := []MigrationPhase{MigrationInputsVerified, MigrationSnapshotCopied, MigrationReindexing, MigrationQualityVerified, MigrationReadyForApproval}
	reports := make([]MigrationPhaseEvidence, len(phases))
	for i, phase := range phases {
		reports[i] = MigrationPhaseEvidence{Phase: phase, Payload: []byte("synthetic " + string(phase))}
		if i == 4 {
			reports[i].CandidateSHA256 = cand
		}
		h, err := MigrationPhaseEvidenceSHA256(id, uint64(i+1), reports[i])
		if err != nil {
			t.Fatal(err)
		}
		if err = j.Advance(uint64(i+1), phase, h); err != nil {
			t.Fatal(err)
		}
	}
	return j, id, p, reports
}

func TestRevalidatedMigrationReviewActualTrees(t *testing.T) {
	j, id, p, reports := recheckFixture(t)
	got, err := j.PrepareRevalidatedMigrationReview(context.Background(), id, 6, p, reports)
	if err != nil || got.CandidateSHA256 != reports[4].CandidateSHA256 {
		t.Fatalf("review %+v %v", got, err)
	}
	want, err := j.PrepareMigrationReview(id, 6, reports)
	if err != nil || got != want {
		t.Fatalf("review changed %+v %v", got, err)
	}
}
func TestRevalidatedMigrationReviewRejectsDrift(t *testing.T) {
	for _, name := range []string{"candidate-bytes", "baseline-bytes", "corpus-bytes", "candidate-rename", "candidate-symlink", "different-plan", "stale-revision", "canceled", "nil-context", "reopened"} {
		t.Run(name, func(t *testing.T) {
			j, id, p, reports := recheckFixture(t)
			ctx := context.Background()
			rev := uint64(6)
			switch name {
			case "candidate-bytes", "baseline-bytes", "corpus-bytes":
				root := map[string]string{"candidate-bytes": p.CandidateData, "baseline-bytes": p.BaselineData, "corpus-bytes": p.Corpus}[name]
				if err := os.WriteFile(filepath.Join(root, "drift"), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "candidate-rename":
				if err := os.Rename(filepath.Join(p.CandidateData, "new-index"), filepath.Join(p.CandidateData, "renamed")); err != nil {
					t.Fatal(err)
				}
			case "candidate-symlink":
				if err := os.Symlink(filepath.Join(p.BaselineData, "fixture"), filepath.Join(p.CandidateData, "link")); err != nil {
					t.Fatal(err)
				}
			case "different-plan":
				p.FreshPrefix = "other"
			case "stale-revision":
				rev = 5
			case "canceled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "nil-context":
				ctx = nil
			case "reopened":
				if _, err := OpenMigrationJournal(j.path, id); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := j.PrepareRevalidatedMigrationReview(ctx, id, rev, p, reports); err == nil || got != (MigrationReview{}) {
				t.Fatalf("invalid review %+v %v", got, err)
			}
		})
	}
}
func TestMigrationPlanDigestBindsPaths(t *testing.T) {
	p := migrationPlanFixture(t)
	a, err := MigrationPlanSHA256(p)
	if err != nil {
		t.Fatal(err)
	}
	p.CandidateData = filepath.Join(filepath.Dir(p.CandidateData), "different")
	b, err := MigrationPlanSHA256(p)
	if err != nil || a == b {
		t.Fatalf("plan not bound %v", err)
	}
}
