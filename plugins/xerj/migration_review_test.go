package xerj

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func reviewFixture(t *testing.T) (*MigrationJournal, string, []MigrationPhaseEvidence) {
	t.Helper()
	j, path := journalFixture(t)
	phases := []MigrationPhase{MigrationInputsVerified, MigrationSnapshotCopied, MigrationReindexing, MigrationQualityVerified, MigrationReadyForApproval}
	receipts := make([]MigrationPhaseEvidence, len(phases))
	for i, phase := range phases {
		receipts[i] = MigrationPhaseEvidence{Phase: phase, Payload: []byte("fixture-" + string(phase))}
		if phase == MigrationReadyForApproval {
			receipts[i].CandidateSHA256 = strings.Repeat("e", 64)
		}
		hash, err := MigrationPhaseEvidenceSHA256(journalIdentity(), uint64(i+1), receipts[i])
		if err != nil {
			t.Fatal(err)
		}
		if err = j.Advance(uint64(i+1), phase, hash); err != nil {
			t.Fatal(err)
		}
	}
	return j, path, receipts
}
func TestMigrationReviewBindsCompleteEvidence(t *testing.T) {
	j, _, receipts := reviewFixture(t)
	r, err := j.PrepareMigrationReview(journalIdentity(), 6, receipts)
	if err != nil || r.Identity != journalIdentity() || r.Revision != 6 || r.CandidateSHA256 != receipts[4].CandidateSHA256 || !validMigrationSHA(r.ReviewSHA256) || !validMigrationSHA(r.JournalSHA256) {
		t.Fatalf("review %+v %v", r, err)
	}
	again, err := j.PrepareMigrationReview(journalIdentity(), 6, receipts)
	if err != nil || again != r {
		t.Fatalf("unstable review %+v %v", again, err)
	}
	approval := MigrationApproval{AttemptID: r.Identity.ID, Revision: r.Revision, ReviewSHA256: r.ReviewSHA256, Decision: "APPROVE_RC105"}
	if err = j.CheckMigrationApproval(journalIdentity(), receipts, approval); err != nil {
		t.Fatal(err)
	}
}
func TestMigrationReviewRejectsInvalidEvidence(t *testing.T) {
	for _, name := range []string{"missing", "extra", "reordered", "changed-payload", "changed-candidate", "wrong-phase", "empty-payload", "oversized-payload", "wrong-identity", "stale-revision"} {
		t.Run(name, func(t *testing.T) {
			j, _, receipts := reviewFixture(t)
			id, rev := journalIdentity(), uint64(6)
			switch name {
			case "missing":
				receipts = receipts[:4]
			case "extra":
				receipts = append(receipts, receipts[0])
			case "reordered":
				receipts[0], receipts[1] = receipts[1], receipts[0]
			case "changed-payload":
				receipts[1].Payload = []byte("changed")
			case "changed-candidate":
				receipts[4].CandidateSHA256 = strings.Repeat("f", 64)
			case "wrong-phase":
				receipts[2].Phase = MigrationInputsVerified
			case "empty-payload":
				receipts[0].Payload = nil
			case "oversized-payload":
				receipts[0].Payload = make([]byte, maxMigrationPhaseEvidenceBytes+1)
			case "wrong-identity":
				id.ID = "other"
			case "stale-revision":
				rev = 5
			}
			if r, err := j.PrepareMigrationReview(id, rev, receipts); err == nil || r != (MigrationReview{}) {
				t.Fatalf("invalid review %+v %v", r, err)
			}
		})
	}
}
func TestMigrationReviewRejectsNonreadyAndDiskDrift(t *testing.T) {
	for _, name := range []string{"planned", "failed", "reopened", "corrupt", "deleted"} {
		t.Run(name, func(t *testing.T) {
			j, path, receipts := reviewFixture(t)
			switch name {
			case "planned":
				j, _ = journalFixture(t)
			case "failed":
				if err := j.Advance(6, MigrationFailed, journalProof()); err != nil {
					t.Fatal(err)
				}
			case "reopened":
				if _, err := OpenMigrationJournal(path, journalIdentity()); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
					t.Fatal(err)
				}
			case "deleted":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if r, err := j.PrepareMigrationReview(journalIdentity(), 6, receipts); err == nil || r != (MigrationReview{}) {
				t.Fatalf("invalid review %+v %v", r, err)
			}
			if name == "reopened" || name == "corrupt" || name == "deleted" {
				if _, err := j.Snapshot(); !errors.Is(err, ErrMigrationJournalUnavailable) {
					t.Fatalf("owner not frozen: %v", err)
				}
			}
		})
	}
}
func TestMigrationApprovalRejectsMismatchedBinding(t *testing.T) {
	for _, name := range []string{"attempt", "revision", "review", "decision", "changed-disk"} {
		t.Run(name, func(t *testing.T) {
			j, path, receipts := reviewFixture(t)
			r, err := j.PrepareMigrationReview(journalIdentity(), 6, receipts)
			if err != nil {
				t.Fatal(err)
			}
			a := MigrationApproval{AttemptID: r.Identity.ID, Revision: r.Revision, ReviewSHA256: r.ReviewSHA256, Decision: "APPROVE_RC105"}
			switch name {
			case "attempt":
				a.AttemptID = "other"
			case "revision":
				a.Revision = 5
			case "review":
				a.ReviewSHA256 = strings.Repeat("0", 64)
			case "decision":
				a.Decision = "DENY"
			case "changed-disk":
				if _, err = OpenMigrationJournal(path, journalIdentity()); err != nil {
					t.Fatal(err)
				}
			}
			if err = j.CheckMigrationApproval(journalIdentity(), receipts, a); err == nil {
				t.Fatal("mismatched approval accepted")
			}
		})
	}
}
func TestMigrationPhaseEvidenceIdentityAndScope(t *testing.T) {
	id := journalIdentity()
	e := MigrationPhaseEvidence{Phase: MigrationInputsVerified, Payload: []byte("same")}
	h, err := MigrationPhaseEvidenceSHA256(id, 1, e)
	if err != nil {
		t.Fatal(err)
	}
	id.ID = "other"
	h2, err := MigrationPhaseEvidenceSHA256(id, 1, e)
	if err != nil || h == h2 {
		t.Fatal("attempt identity not bound")
	}
	for _, name := range []string{"wrong-revision", "invalid-id", "candidate-on-input", "missing-candidate", "wrong-phase"} {
		t.Run(name, func(t *testing.T) {
			id := journalIdentity()
			r := uint64(1)
			v := e
			switch name {
			case "wrong-revision":
				r = 2
			case "invalid-id":
				id.ID = ""
			case "candidate-on-input":
				v.CandidateSHA256 = strings.Repeat("e", 64)
			case "missing-candidate":
				r = 5
				v.Phase = MigrationReadyForApproval
			case "wrong-phase":
				v.Phase = MigrationFailed
			}
			if h, err := MigrationPhaseEvidenceSHA256(id, r, v); err == nil || h != "" {
				t.Fatalf("invalid evidence %q %v", h, err)
			}
		})
	}
}
