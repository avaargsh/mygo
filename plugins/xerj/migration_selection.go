package xerj

import (
	"context"
	"errors"
)

// MigrationSelection is a terminal historical selection record for one
// attempt, not an active engine binding or a reusable permission. Reviewer is
// an externally authenticated/authorized identity asserted by the caller.
// No authentication, engine launch, or runtime cutover is performed here.
type MigrationSelection struct {
	Review   MigrationReview   `json:"review"`
	Approval MigrationApproval `json:"approval"`
	Reviewer string            `json:"reviewer"`
}

// RecordMigrationSelection revalidates stopped data and consumes the exact
// ready review once, recording the selection in the same journal replacement.
// The owner must independently authorize the reviewer and prove shutdown,
// keep all inputs stable, and exclusively own the journal and its parent.
// Recovery preserves the terminal record, never replaying external effects.
// This is not a global approval registry, atomic filesystem CAS, authenticated
// receipt, power-loss guarantee, or authorization to activate the engine.
func (j *MigrationJournal) RecordMigrationSelection(ctx context.Context, id MigrationIdentity, p OfflineMigrationPlan, reports []MigrationPhaseEvidence, approval MigrationApproval, reviewer string) (MigrationSelection, error) {
	if !migrationAttemptID.MatchString(reviewer) || approval.AttemptID != id.ID || approval.Decision != "APPROVE_RC105" || !validMigrationSHA(approval.ReviewSHA256) {
		return MigrationSelection{}, errors.New("invalid approval or reviewer binding")
	}
	review, err := j.PrepareRevalidatedMigrationReview(ctx, id, approval.Revision, p, reports)
	if err != nil {
		return MigrationSelection{}, err
	}
	if review.ReviewSHA256 != approval.ReviewSHA256 {
		return MigrationSelection{}, errors.New("approval review mismatch")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.fault || j.path == "" || len(j.record.History) == 0 {
		return MigrationSelection{}, ErrMigrationJournalUnavailable
	}
	if j.record.Identity != id || len(j.record.History) != 6 || j.record.History[5].Phase != MigrationReadyForApproval || j.record.Selection != nil {
		return MigrationSelection{}, errors.New("migration no longer ready for selection")
	}
	if err = ctx.Err(); err != nil {
		return MigrationSelection{}, err
	}
	selection := MigrationSelection{Review: review, Approval: approval, Reviewer: reviewer}
	digest, err := migrationSelectionSHA256(selection)
	if err != nil {
		return MigrationSelection{}, err
	}
	r := j.record
	r.History = append(append([]MigrationEntry(nil), r.History...), MigrationEntry{Phase: MigrationSelectionRecorded, EvidenceSHA256: digest, Reason: "APPROVAL_CONSUMED"})
	r.Selection = &selection
	if err = j.commit(r); err != nil {
		return MigrationSelection{}, err
	}
	return selection, nil
}

func migrationSelectionSHA256(s MigrationSelection) (string, error) {
	return migrationReviewHash(struct {
		Kind      string             `json:"kind"`
		Selection MigrationSelection `json:"selection"`
	}{"mygo-migration-selection-v1", s})
}

// Validate the persisted receipt against the exact previous ready record.
// This detects inconsistent data, not a malicious full rewrite of the journal.
func validateMigrationSelection(r MigrationRecord) error {
	if r.Selection == nil || len(r.History) != 7 {
		return errors.New("missing migration selection")
	}
	s := *r.Selection
	v, a := s.Review, s.Approval
	if !migrationAttemptID.MatchString(s.Reviewer) || v.Identity != r.Identity || v.Revision != 6 || !validMigrationSHA(v.CandidateSHA256) || !validMigrationSHA(v.ReviewSHA256) || a.AttemptID != r.Identity.ID || a.Revision != v.Revision || a.Decision != "APPROVE_RC105" || a.ReviewSHA256 != v.ReviewSHA256 {
		return errors.New("invalid persisted selection binding")
	}
	previous := r
	previous.History = previous.History[:6]
	previous.Selection = nil
	h, err := migrationReviewHash(previous)
	if err != nil || h != v.JournalSHA256 {
		return errors.New("selection does not match prior journal")
	}
	v.ReviewSHA256 = ""
	h, err = migrationReviewHash(struct {
		Kind   string          `json:"kind"`
		Review MigrationReview `json:"review"`
	}{"mygo-migration-review-v1", v})
	if err != nil || h != a.ReviewSHA256 {
		return errors.New("invalid persisted review digest")
	}
	h, err = migrationSelectionSHA256(s)
	if err != nil || h != r.History[6].EvidenceSHA256 {
		return errors.New("invalid selection receipt digest")
	}
	return nil
}

// VerifyMigrationSelectionRecord verifies an archived terminal journal against
// the externally retained selection digest and previously verified ready
// review (for example, from VerifyMigrationReviewBundle). It never opens or
// recovers a journal. This is historical evidence only, not a permission to
// launch, proof of reviewer identity, freshness, or a new approval.
func VerifyMigrationSelectionRecord(raw []byte, expectedSelectionSHA256 string, review MigrationReview) (MigrationSelection, error) {
	if !validMigrationSHA(expectedSelectionSHA256) || !validMigrationIdentity(review.Identity) || review.Revision != 6 || !validMigrationSHA(review.ReviewSHA256) {
		return MigrationSelection{}, errors.New("expected selection digest and verified ready review required")
	}
	r, err := decodeMigrationRecord(raw)
	if err != nil {
		return MigrationSelection{}, err
	}
	if err := validateMigrationRecord(r, review.Identity); err != nil {
		return MigrationSelection{}, err
	}
	if len(r.History) != 7 || r.Selection == nil || r.History[6].Phase != MigrationSelectionRecorded ||
		r.History[6].EvidenceSHA256 != expectedSelectionSHA256 || r.Selection.Review != review {
		return MigrationSelection{}, errors.New("archived selection does not match expected review and receipt")
	}
	return *r.Selection, nil
}
