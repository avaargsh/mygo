package xerj

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
)

const maxMigrationPhaseEvidenceBytes = 1 << 20

// MigrationPhaseEvidence carries the trusted owner's actual report bytes.
// CandidateSHA256 is required only for READY_FOR_APPROVAL and identifies the
// stopped candidate tree. The caller must independently verify the reports,
// candidate bytes and engine state. No signatures or authorization are implied.
type MigrationPhaseEvidence struct {
	Phase           MigrationPhase `json:"phase"`
	Payload         []byte         `json:"payload"`
	CandidateSHA256 string         `json:"candidate_sha256,omitempty"`
}

// MigrationPhaseEvidenceSHA256 binds one report to its attempt and exact
// previous revision. Use the returned digest with Advance. This checks scope
// and bytes, not whether the underlying reported operations actually happened.
func MigrationPhaseEvidenceSHA256(id MigrationIdentity, previousRevision uint64, e MigrationPhaseEvidence) (string, error) {
	phases := [...]MigrationPhase{MigrationInputsVerified, MigrationSnapshotCopied, MigrationReindexing, MigrationQualityVerified, MigrationReadyForApproval}
	if !validMigrationIdentity(id) || previousRevision < 1 || previousRevision > uint64(len(phases)) || e.Phase != phases[previousRevision-1] || len(e.Payload) == 0 || len(e.Payload) > maxMigrationPhaseEvidenceBytes {
		return "", errors.New("invalid migration evidence scope or size")
	}
	if e.Phase == MigrationReadyForApproval {
		if !validMigrationSHA(e.CandidateSHA256) {
			return "", errors.New("candidate tree digest required")
		}
	} else if e.CandidateSHA256 != "" {
		return "", errors.New("unexpected candidate tree digest")
	}
	return migrationReviewHash(struct {
		Kind             string                 `json:"kind"`
		Identity         MigrationIdentity      `json:"identity"`
		PreviousRevision uint64                 `json:"previous_revision"`
		Evidence         MigrationPhaseEvidence `json:"evidence"`
	}{"mygo-migration-phase-v1", id, previousRevision, e})
}

// MigrationReview binds a current READY_FOR_APPROVAL journal to all five
// report bytes and the final candidate digest. It is a review descriptor only.
type MigrationReview struct {
	Identity        MigrationIdentity `json:"identity"`
	Revision        uint64            `json:"revision"`
	JournalSHA256   string            `json:"journal_sha256"`
	CandidateSHA256 string            `json:"candidate_sha256"`
	ReviewSHA256    string            `json:"review_sha256"`
}

// PrepareMigrationReview requires an independently expected identity and exact
// revision, and compares the disk history to the owner's acknowledged record.
// The owner must control the journal and reports exclusively. No new phase,
// engine operation or index publication occurs.
func (j *MigrationJournal) PrepareMigrationReview(id MigrationIdentity, revision uint64, evidence []MigrationPhaseEvidence) (MigrationReview, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.fault || j.path == "" || len(j.record.History) == 0 {
		return MigrationReview{}, ErrMigrationJournalUnavailable
	}
	if j.record.Identity != id || revision != uint64(len(j.record.History)) || revision != 6 || len(evidence) != 5 || j.record.History[5].Phase != MigrationReadyForApproval {
		return MigrationReview{}, errors.New("migration not ready for this review")
	}
	if err := validateMigrationRecord(j.record, id); err != nil {
		return MigrationReview{}, err
	}
	want, err := json.Marshal(j.record)
	if err != nil {
		return MigrationReview{}, err
	}
	raw, err := readMigrationJournalFile(j.path)
	if err != nil || !bytes.Equal(raw, want) {
		j.fault = true
		return MigrationReview{}, fmt.Errorf("%w: disk history differs from acknowledged record", ErrMigrationJournalUnavailable)
	}
	return migrationReviewFromRecord(id, j.record, raw, evidence)
}

// migrationReviewFromRecord is shared by the live journal and the offline
// artifact verifier. Callers must validate the record and canonical bytes.
func migrationReviewFromRecord(id MigrationIdentity, record MigrationRecord, raw []byte, evidence []MigrationPhaseEvidence) (MigrationReview, error) {
	if len(record.History) != 6 || record.History[5].Phase != MigrationReadyForApproval || len(evidence) != 5 {
		return MigrationReview{}, errors.New("migration not ready for this review")
	}
	for i, e := range evidence {
		hash, err := MigrationPhaseEvidenceSHA256(id, uint64(i+1), e)
		if err != nil {
			return MigrationReview{}, err
		}
		if hash != record.History[i+1].EvidenceSHA256 {
			return MigrationReview{}, errors.New("migration phase report digest mismatch")
		}
	}
	r := MigrationReview{Identity: id, Revision: uint64(len(record.History)), JournalSHA256: fmt.Sprintf("%x", sha256.Sum256(raw)), CandidateSHA256: evidence[4].CandidateSHA256}
	var err error
	r.ReviewSHA256, err = migrationReviewHash(struct {
		Kind   string          `json:"kind"`
		Review MigrationReview `json:"review"`
	}{"mygo-migration-review-v1", r})
	if err != nil {
		return MigrationReview{}, err
	}
	return r, nil
}

// MigrationApproval is supplied by an independently authenticated trusted
// reviewer. This type does not authenticate that reviewer or record approval.
type MigrationApproval struct {
	AttemptID    string `json:"attempt_id"`
	Revision     uint64 `json:"revision"`
	ReviewSHA256 string `json:"review_sha256"`
	Decision     string `json:"decision"`
}

// CheckMigrationApproval only checks binding to the current review. It is not
// a consuming, persistent approval, a permission check, or a cutover command.
// A successful return must not be used alone to authorize external effects.
func (j *MigrationJournal) CheckMigrationApproval(id MigrationIdentity, evidence []MigrationPhaseEvidence, approval MigrationApproval) error {
	if approval.AttemptID != id.ID || approval.Decision != "APPROVE_RC105" || !validMigrationSHA(approval.ReviewSHA256) {
		return errors.New("invalid migration approval binding")
	}
	review, err := j.PrepareMigrationReview(id, approval.Revision, evidence)
	if err != nil {
		return err
	}
	if review.ReviewSHA256 != approval.ReviewSHA256 {
		return errors.New("migration approval review mismatch")
	}
	return nil
}

func migrationReviewHash(value any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}
