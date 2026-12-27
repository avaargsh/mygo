package xerj

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func selectedArchiveFixture(t *testing.T) ([]byte, MigrationSelection, string) {
	t.Helper()
	j, id, p, reports, a := selectionFixture(t)
	ready, err := readMigrationJournalFile(j.path)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := MarshalMigrationReviewBundle(ready, reports, a.ReviewSHA256)
	if err != nil {
		t.Fatal(err)
	}
	review, err := VerifyMigrationReviewBundle(bundle, a.ReviewSHA256)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := j.RecordMigrationSelection(context.Background(), id, p, reports, a, "operator-1")
	if err != nil || selection.Review != review {
		t.Fatalf("selection %+v %v", selection, err)
	}
	raw, err := readMigrationJournalFile(j.path)
	if err != nil {
		t.Fatal(err)
	}
	record, err := j.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	receipt := record.History[6].EvidenceSHA256
	if err := os.Remove(j.path); err != nil {
		t.Fatal(err)
	}
	got, err := VerifyMigrationSelectionRecord(raw, receipt, review)
	if err != nil || got != selection {
		t.Fatalf("offline selection %+v %v", got, err)
	}
	if _, err := os.Stat(j.path); !os.IsNotExist(err) {
		t.Fatal("archive verifier recreated removed journal")
	}
	return raw, selection, receipt
}

func TestMigrationSelectionArchiveRoundTrip(t *testing.T) {
	selectedArchiveFixture(t)
}

func TestMigrationSelectionArchiveRejectsTampering(t *testing.T) {
	for _, name := range []string{"empty-anchor", "wrong-anchor", "wrong-review", "wrong-attempt", "stale-review", "ready-only", "missing-selection", "interrupted", "changed-phase", "changed-receipt", "changed-reviewer", "fully-rehashed-reviewer", "noncanonical", "unknown-field", "duplicate-field", "oversized", "truncated"} {
		t.Run(name, func(t *testing.T) {
			raw, selected, anchor := selectedArchiveFixture(t)
			review := selected.Review
			var record MigrationRecord
			if err := json.Unmarshal(raw, &record); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "empty-anchor":
				anchor = ""
			case "wrong-anchor":
				anchor = strings.Repeat("0", 64)
			case "wrong-review":
				review.CandidateSHA256 = strings.Repeat("0", 64)
			case "wrong-attempt":
				review.Identity.ID = "other"
			case "stale-review":
				review.Revision = 5
			case "ready-only":
				record.History = record.History[:6]
				record.Selection = nil
			case "missing-selection":
				record.Selection = nil
			case "interrupted":
				record.History[6] = MigrationEntry{Phase: MigrationInterrupted, Reason: "OWNER_RESTARTED"}
				record.Selection = nil
			case "changed-phase":
				record.History[2].EvidenceSHA256 = strings.Repeat("0", 64)
			case "changed-receipt":
				record.History[6].EvidenceSHA256 = strings.Repeat("0", 64)
			case "changed-reviewer", "fully-rehashed-reviewer":
				record.Selection.Reviewer = "operator-2"
				if name == "fully-rehashed-reviewer" {
					digest, err := migrationSelectionSHA256(*record.Selection)
					if err != nil {
						t.Fatal(err)
					}
					record.History[6].EvidenceSHA256 = digest
					// This is internally consistent, but does not match the
					// externally retained selection receipt.
					if err := validateMigrationRecord(record, review.Identity); err != nil {
						t.Fatal(err)
					}
				}
			}
			var err error
			raw, err = json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			switch name {
			case "noncanonical":
				raw = append(raw, '\n')
			case "unknown-field":
				raw = append([]byte(`{"unknown":true,`), raw[1:]...)
			case "duplicate-field":
				raw = append([]byte(`{"version":1,`), raw[1:]...)
			case "oversized":
				raw = make([]byte, maxMigrationJournalBytes+1)
			case "truncated":
				raw = raw[:len(raw)-1]
			}
			if got, err := VerifyMigrationSelectionRecord(raw, anchor, review); err == nil || got != (MigrationSelection{}) {
				t.Fatalf("unsafe archive %+v %v", got, err)
			}
		})
	}
}
