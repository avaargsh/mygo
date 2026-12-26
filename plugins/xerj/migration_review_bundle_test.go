package xerj

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func bundleFixture(t *testing.T) (migrationReviewBundle, MigrationReview, string) {
	t.Helper()
	j, path, reports := reviewFixture(t)
	review, err := j.PrepareMigrationReview(journalIdentity(), 6, reports)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return migrationReviewBundle{Version: 1, Journal: raw, Reports: reports}, review, path
}

func bundleJSON(t *testing.T, b migrationReviewBundle) []byte {
	t.Helper()
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestMigrationReviewBundleRoundTrip(t *testing.T) {
	b, want, path := bundleFixture(t)
	raw, err := MarshalMigrationReviewBundle(b.Journal, b.Reports, want.ReviewSHA256)
	if err != nil || !bytes.Equal(raw, bundleJSON(t, b)) {
		t.Fatalf("bundle creation failed: %v", err)
	}
	// Verification still works when the original journal no longer exists.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	got, err := VerifyMigrationReviewBundle(raw, want.ReviewSHA256)
	if err != nil || got != want {
		t.Fatalf("review %+v, error %v", got, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("offline verification recreated original journal")
	}
}

func TestMigrationReviewBundleRejectsTampering(t *testing.T) {
	for _, name := range []string{"wrong-anchor", "empty-anchor", "version", "payload", "candidate", "reordered", "missing", "extra", "phase", "oversized-report", "journal-drift", "journal-noncanonical", "journal-oversized", "interrupted", "fully-rehashed", "unknown", "duplicate", "noncanonical", "truncated", "oversized"} {
		t.Run(name, func(t *testing.T) {
			b, review, _ := bundleFixture(t)
			anchor := review.ReviewSHA256
			var record MigrationRecord
			if err := json.Unmarshal(b.Journal, &record); err != nil {
				t.Fatal(err)
			}
			replaceJournal := func() {
				t.Helper()
				raw, err := json.Marshal(record)
				if err != nil {
					t.Fatal(err)
				}
				b.Journal = raw
			}
			switch name {
			case "wrong-anchor":
				anchor = strings.Repeat("0", 64)
			case "empty-anchor":
				anchor = ""
			case "version":
				b.Version++
			case "payload":
				b.Reports[1].Payload = []byte("different")
			case "candidate":
				b.Reports[4].CandidateSHA256 = strings.Repeat("f", 64)
			case "reordered":
				b.Reports[0], b.Reports[1] = b.Reports[1], b.Reports[0]
			case "missing":
				b.Reports = b.Reports[:4]
			case "extra":
				b.Reports = append(b.Reports, b.Reports[0])
			case "phase":
				b.Reports[2].Phase = MigrationFailed
			case "oversized-report":
				b.Reports[0].Payload = make([]byte, maxMigrationPhaseEvidenceBytes+1)
			case "journal-drift":
				record.History[1].EvidenceSHA256 = strings.Repeat("0", 64)
				replaceJournal()
			case "journal-noncanonical":
				b.Journal = append(b.Journal, '\n')
			case "journal-oversized":
				b.Journal = make([]byte, maxMigrationJournalBytes+1)
			case "interrupted":
				record.History = append(record.History, MigrationEntry{Phase: MigrationInterrupted, Reason: "OWNER_RESTARTED"})
				replaceJournal()
			case "fully-rehashed":
				// A forged, internally consistent bundle is still not the
				// independently retained review, even after rehashing every
				// phase using the different attempt identity.
				record.Identity.ID = "other"
				for i, e := range b.Reports {
					h, err := MigrationPhaseEvidenceSHA256(record.Identity, uint64(i+1), e)
					if err != nil {
						t.Fatal(err)
					}
					record.History[i+1].EvidenceSHA256 = h
				}
				replaceJournal()
			}
			raw := bundleJSON(t, b)
			switch name {
			case "unknown":
				raw = append([]byte(`{"unknown":true,`), raw[1:]...)
			case "duplicate":
				raw = append([]byte(`{"version":1,`), raw[1:]...)
			case "noncanonical":
				raw = append(raw, '\n')
			case "truncated":
				raw = raw[:len(raw)-1]
			case "oversized":
				raw = make([]byte, maxMigrationReviewBundleBytes+1)
			}
			if got, err := VerifyMigrationReviewBundle(raw, anchor); err == nil || got != (MigrationReview{}) {
				t.Fatalf("invalid bundle accepted: %+v %v", got, err)
			}
		})
	}
}
