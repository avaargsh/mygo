package xerj

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// MigrationRuntimeChoice is an explicit offline target choice, never an
// instruction to launch an engine. No automatic fallback is provided.
type MigrationRuntimeChoice string

const (
	MigrationRuntimeCandidate MigrationRuntimeChoice = "CANDIDATE"
	MigrationRuntimeRollback  MigrationRuntimeChoice = "ROLLBACK"
)

// MigrationRuntimeTarget is a read-only, point-in-time descriptor of expected
// launch inputs. BinarySHA256 is the plan pin, not a fresh binary measurement.
// Prefix is not an exact search index or a verified running endpoint.
type MigrationRuntimeTarget struct {
	Choice                                              MigrationRuntimeChoice
	Identity                                            MigrationIdentity
	SelectionSHA256                                     string
	Version, BinarySHA256, DataRoot, Prefix, TreeSHA256 string
}

// PrepareMigrationRuntimeTarget compares the exact historical selection and
// plan, rehashes retained baseline, corpus and the explicitly chosen stopped
// data tree, then checks the journal again. Rollback uses only the independent
// rc.103 restore, never the rc.105-written candidate or retained original.
// The caller must independently prove shutdown and authorize any future effect,
// verify actual executable bytes and exact engine/index/endpoint identity, and
// exclusively control stable roots and journal. Reopened history is descriptive
// only, not reusable approval. This does not execute, persist a new binding,
// establish an atomic snapshot, or select a default engine.
func (j *MigrationJournal) PrepareMigrationRuntimeTarget(ctx context.Context, id MigrationIdentity, p OfflineMigrationPlan, expectedSelectionSHA string, choice MigrationRuntimeChoice) (MigrationRuntimeTarget, error) {
	if ctx == nil {
		return MigrationRuntimeTarget{}, errors.New("context required")
	}
	if err := ctx.Err(); err != nil {
		return MigrationRuntimeTarget{}, err
	}
	if choice != MigrationRuntimeCandidate && choice != MigrationRuntimeRollback {
		return MigrationRuntimeTarget{}, errors.New("explicit runtime target required")
	}
	if err := checkMigrationPlanPins(p); err != nil {
		return MigrationRuntimeTarget{}, err
	}
	h, err := MigrationPlanSHA256(p)
	if err != nil {
		return MigrationRuntimeTarget{}, err
	}
	if h != id.PlanSHA256 {
		return MigrationRuntimeTarget{}, errors.New("migration plan identity mismatch")
	}
	selected, err := j.readRuntimeSelection(id, expectedSelectionSHA)
	if err != nil {
		return MigrationRuntimeTarget{}, err
	}
	if err = checkMigrationReviewRoots(p); err != nil {
		return MigrationRuntimeTarget{}, err
	}
	if err = verifyMigrationTrees(ctx, p, id.BaselineSHA256, id.CorpusSHA256); err != nil {
		return MigrationRuntimeTarget{}, err
	}
	target := MigrationRuntimeTarget{Choice: choice, Identity: id, SelectionSHA256: expectedSelectionSHA, Version: p.ToVersion, BinarySHA256: p.ToSHA256, DataRoot: p.CandidateData, Prefix: p.FreshPrefix, TreeSHA256: selected.Review.CandidateSHA256}
	if choice == MigrationRuntimeRollback {
		target.Version, target.BinarySHA256, target.DataRoot, target.Prefix, target.TreeSHA256 = p.FromVersion, p.FromSHA256, p.RollbackData, p.LegacyPrefix, id.BaselineSHA256
	}
	got, err := FingerprintOfflineMigrationTree(ctx, target.DataRoot)
	if err != nil {
		return MigrationRuntimeTarget{}, err
	}
	if got != target.TreeSHA256 {
		return MigrationRuntimeTarget{}, errors.New("runtime target tree identity mismatch")
	}
	after, err := j.readRuntimeSelection(id, expectedSelectionSHA)
	if err != nil {
		return MigrationRuntimeTarget{}, err
	}
	if after != selected {
		return MigrationRuntimeTarget{}, errors.New("runtime selection changed during verification")
	}
	if err = ctx.Err(); err != nil {
		return MigrationRuntimeTarget{}, err
	}
	return target, nil
}

func (j *MigrationJournal) readRuntimeSelection(id MigrationIdentity, expectedSHA string) (MigrationSelection, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.fault || j.path == "" || len(j.record.History) == 0 {
		return MigrationSelection{}, ErrMigrationJournalUnavailable
	}
	if !validMigrationSHA(expectedSHA) || j.record.Identity != id || len(j.record.History) != 7 || j.record.History[6].Phase != MigrationSelectionRecorded || j.record.History[6].EvidenceSHA256 != expectedSHA || j.record.Selection == nil {
		return MigrationSelection{}, errors.New("historical selection identity mismatch")
	}
	if err := validateMigrationRecord(j.record, id); err != nil {
		return MigrationSelection{}, err
	}
	want, err := json.Marshal(j.record)
	if err != nil {
		return MigrationSelection{}, err
	}
	raw, err := readMigrationJournalFile(j.path)
	if err != nil || !bytes.Equal(raw, want) {
		j.fault = true
		return MigrationSelection{}, fmt.Errorf("%w: disk history differs from acknowledged record", ErrMigrationJournalUnavailable)
	}
	return *j.record.Selection, nil
}
