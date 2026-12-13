package xerj

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// MigrationPlanSHA256 identifies the exact plan. Supply the canonical plan
// returned by preflight, not a reconstructed or silently normalized plan.
// The digest does not attest that preflight or any operation was executed.
func MigrationPlanSHA256(p OfflineMigrationPlan) (string, error) {
	return migrationReviewHash(struct {
		Kind string               `json:"kind"`
		Plan OfflineMigrationPlan `json:"plan"`
	}{"mygo-migration-plan-v1", p})
}

// PrepareRevalidatedMigrationReview binds an independently expected plan to the
// ready journal and rehashes the retained baseline, corpus and stopped candidate.
// The trusted owner must prove shutdown and exclusive stable ownership; this is
// not an atomic snapshot, binary recheck, reviewer authorization or cutover.
// A candidate may not be mutated between this observation and subsequent use.
func (j *MigrationJournal) PrepareRevalidatedMigrationReview(ctx context.Context, id MigrationIdentity, revision uint64, p OfflineMigrationPlan, evidence []MigrationPhaseEvidence) (MigrationReview, error) {
	if ctx == nil {
		return MigrationReview{}, errors.New("context required")
	}
	if err := ctx.Err(); err != nil {
		return MigrationReview{}, err
	}
	if err := checkMigrationPlanPins(p); err != nil {
		return MigrationReview{}, err
	}
	digest, err := MigrationPlanSHA256(p)
	if err != nil {
		return MigrationReview{}, err
	}
	if digest != id.PlanSHA256 {
		return MigrationReview{}, errors.New("migration plan identity mismatch")
	}
	before, err := j.PrepareMigrationReview(id, revision, evidence)
	if err != nil {
		return MigrationReview{}, err
	}
	if err = checkMigrationReviewRoots(p); err != nil {
		return MigrationReview{}, err
	}
	if err = verifyMigrationTrees(ctx, p, id.BaselineSHA256, id.CorpusSHA256); err != nil {
		return MigrationReview{}, err
	}
	candidate, err := FingerprintOfflineMigrationTree(ctx, p.CandidateData)
	if err != nil {
		return MigrationReview{}, err
	}
	if candidate != before.CandidateSHA256 {
		return MigrationReview{}, errors.New("candidate tree identity mismatch")
	}
	after, err := j.PrepareMigrationReview(id, revision, evidence)
	if err != nil {
		return MigrationReview{}, err
	}
	if after != before {
		return MigrationReview{}, errors.New("migration review changed during verification")
	}
	if err = ctx.Err(); err != nil {
		return MigrationReview{}, err
	}
	return after, nil
}

func checkMigrationReviewRoots(p OfflineMigrationPlan) error {
	roots := []string{p.BaselineData, p.CandidateData, p.RollbackData, p.Corpus}
	infos := make([]os.FileInfo, len(roots))
	for i, root := range roots {
		if !filepath.IsAbs(root) || filepath.Clean(root) != root {
			return errors.New("canonical absolute review roots required")
		}
		resolved, err := filepath.EvalSymlinks(root)
		if err != nil {
			return err
		}
		if resolved != root {
			return errors.New("review root alias")
		}
		info, err := os.Lstat(root)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("review root must be a directory")
		}
		infos[i] = info
		for k := 0; k < i; k++ {
			if os.SameFile(info, infos[k]) || migrationContains(roots[k], root) || migrationContains(root, roots[k]) {
				return fmt.Errorf("review roots %d and %d overlap", k, i)
			}
		}
	}
	return nil
}
