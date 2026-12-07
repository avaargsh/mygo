package xerj

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func selectionFixture(t *testing.T) (*MigrationJournal, MigrationIdentity, OfflineMigrationPlan, []MigrationPhaseEvidence, MigrationApproval) {
	t.Helper()
	j, id, p, reports := recheckFixture(t)
	r, err := j.PrepareRevalidatedMigrationReview(context.Background(), id, 6, p, reports)
	if err != nil {
		t.Fatal(err)
	}
	return j, id, p, reports, MigrationApproval{AttemptID: id.ID, Revision: r.Revision, ReviewSHA256: r.ReviewSHA256, Decision: "APPROVE_RC105"}
}

func TestMigrationSelectionConsumesOnceAndSurvivesReopen(t *testing.T) {
	j, id, p, reports, a := selectionFixture(t)
	got, err := j.RecordMigrationSelection(context.Background(), id, p, reports, a, "operator-1")
	if err != nil || got.Approval != a || got.Reviewer != "operator-1" || got.Review.CandidateSHA256 != reports[4].CandidateSHA256 {
		t.Fatalf("selection %+v %v", got, err)
	}
	r, err := j.Snapshot()
	if err != nil || len(r.History) != 7 || r.History[6].Phase != MigrationSelectionRecorded || r.Selection == nil || *r.Selection != got {
		t.Fatalf("record %+v %v", r, err)
	}
	r.Selection.Reviewer = "changed"
	again, err := j.Snapshot()
	if err != nil || *again.Selection != got {
		t.Fatal("mutable snapshot")
	}
	if _, err = j.RecordMigrationSelection(context.Background(), id, p, reports, a, "operator-1"); err == nil {
		t.Fatal("replayed selection")
	}
	before, err := os.ReadFile(j.path)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenMigrationJournal(j.path, id)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(j.path)
	if err != nil || string(after) != string(before) {
		t.Fatal("terminal history changed")
	}
	if _, err = reopened.RecordMigrationSelection(context.Background(), id, p, reports, a, "operator-1"); err == nil {
		t.Fatal("replayed after restart")
	}
	if err = reopened.Advance(7, MigrationFailed, journalProof()); err == nil {
		t.Fatal("terminal selection advanced")
	}
}

func TestMigrationSelectionRejectsInvalidInputs(t *testing.T) {
	for _, name := range []string{"candidate-drift", "baseline-drift", "corpus-drift", "wrong-attempt", "wrong-review", "wrong-revision", "deny", "reviewer", "reopened", "canceled", "direct-advance"} {
		t.Run(name, func(t *testing.T) {
			j, id, p, reports, a := selectionFixture(t)
			ctx, reviewer := context.Background(), "operator-1"
			switch name {
			case "candidate-drift", "baseline-drift", "corpus-drift":
				root := map[string]string{"candidate-drift": p.CandidateData, "baseline-drift": p.BaselineData, "corpus-drift": p.Corpus}[name]
				if err := os.WriteFile(filepath.Join(root, "drift"), []byte("drift"), 0600); err != nil {
					t.Fatal(err)
				}
			case "wrong-attempt":
				a.AttemptID = "other"
			case "wrong-review":
				a.ReviewSHA256 = strings.Repeat("0", 64)
			case "wrong-revision":
				a.Revision = 5
			case "deny":
				a.Decision = "DENY"
			case "reviewer":
				reviewer = ""
			case "reopened":
				if _, err := OpenMigrationJournal(j.path, id); err != nil {
					t.Fatal(err)
				}
			case "canceled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "direct-advance":
				if err := j.Advance(6, MigrationSelectionRecorded, journalProof()); err == nil {
					t.Fatal("bypassed selection")
				}
				return
			}
			if got, err := j.RecordMigrationSelection(ctx, id, p, reports, a, reviewer); err == nil || got != (MigrationSelection{}) {
				t.Fatalf("accepted %+v %v", got, err)
			}
			r, _ := j.Snapshot()
			if r.Selection != nil {
				t.Fatal("invalid selection persisted")
			}
		})
	}
}

func TestMigrationSelectionConcurrentConsumption(t *testing.T) {
	j, id, p, reports, a := selectionFixture(t)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := j.RecordMigrationSelection(context.Background(), id, p, reports, a, "operator-1")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("successes=%d", success)
	}
}

func TestMigrationSelectionRejectsCorruptHistory(t *testing.T) {
	for _, name := range []string{"missing-selection", "changed-review", "changed-reviewer", "changed-approval", "changed-phase-digest", "selection-without-terminal"} {
		t.Run(name, func(t *testing.T) {
			j, id, p, reports, a := selectionFixture(t)
			if _, err := j.RecordMigrationSelection(context.Background(), id, p, reports, a, "operator-1"); err != nil {
				t.Fatal(err)
			}
			r, err := j.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			switch name {
			case "missing-selection":
				r.Selection = nil
			case "changed-review":
				r.Selection.Review.CandidateSHA256 = strings.Repeat("1", 64)
			case "changed-reviewer":
				r.Selection.Reviewer = "operator-2"
			case "changed-approval":
				r.Selection.Approval.ReviewSHA256 = strings.Repeat("0", 64)
			case "changed-phase-digest":
				r.History[1].EvidenceSHA256 = strings.Repeat("0", 64)
			case "selection-without-terminal":
				r.History = r.History[:6]
			}
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(j.path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = OpenMigrationJournal(j.path, id); err == nil {
				t.Fatal("corrupt selection accepted")
			}
		})
	}
}
