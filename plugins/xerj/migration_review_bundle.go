package xerj

import (
	"bytes"
	"encoding/json"
	"errors"
)

// The largest valid v1 artifact is five base64-encoded 1 MiB reports plus a
// 64 KiB journal and small framing overhead. Bound input before decoding.
const maxMigrationReviewBundleBytes = 8 << 20

type migrationReviewBundle struct {
	Version int                      `json:"version"`
	Journal []byte                   `json:"journal"`
	Reports []MigrationPhaseEvidence `json:"reports"`
}

// MarshalMigrationReviewBundle packages the exact canonical journal and all
// five report byte strings, after matching an independently retained review
// digest. It has no filesystem side effects. Use a revalidated live review
// digest from a trusted owner, not a value derived from the proposed bundle.
func MarshalMigrationReviewBundle(journal []byte, reports []MigrationPhaseEvidence, expectedReviewSHA256 string) ([]byte, error) {
	b := migrationReviewBundle{Version: 1, Journal: journal, Reports: reports}
	if _, err := verifyMigrationReviewBundle(b, expectedReviewSHA256); err != nil {
		return nil, err
	}
	return json.Marshal(b)
}

// VerifyMigrationReviewBundle reconstructs a historical READY_FOR_APPROVAL
// descriptor from exact archived bytes without opening or changing a journal.
// A digest independently retained by the trusted owner is mandatory. This
// proves byte/identity binding only: not report truth, current tree identity,
// continued readiness, reviewer authentication, approval or cutover.
func VerifyMigrationReviewBundle(raw []byte, expectedReviewSHA256 string) (MigrationReview, error) {
	if len(raw) == 0 || len(raw) > maxMigrationReviewBundleBytes || !validMigrationSHA(expectedReviewSHA256) {
		return MigrationReview{}, errors.New("invalid migration bundle size or expected review digest")
	}
	var b migrationReviewBundle
	if err := json.Unmarshal(raw, &b); err != nil {
		return MigrationReview{}, err
	}
	canonical, err := json.Marshal(b)
	if err != nil || !bytes.Equal(canonical, raw) {
		return MigrationReview{}, errors.New("noncanonical or unknown migration bundle data")
	}
	return verifyMigrationReviewBundle(b, expectedReviewSHA256)
}

func verifyMigrationReviewBundle(b migrationReviewBundle, expectedReviewSHA256 string) (MigrationReview, error) {
	if b.Version != 1 || len(b.Journal) == 0 || len(b.Journal) > maxMigrationJournalBytes || !validMigrationSHA(expectedReviewSHA256) {
		return MigrationReview{}, errors.New("invalid migration bundle version, journal size or expected review digest")
	}
	record, err := decodeMigrationRecord(b.Journal)
	if err != nil {
		return MigrationReview{}, err
	}
	if err := validateMigrationRecord(record, record.Identity); err != nil {
		return MigrationReview{}, err
	}
	review, err := migrationReviewFromRecord(record.Identity, record, b.Journal, b.Reports)
	if err != nil {
		return MigrationReview{}, err
	}
	if review.ReviewSHA256 != expectedReviewSHA256 {
		return MigrationReview{}, errors.New("migration bundle review digest mismatch")
	}
	return review, nil
}
