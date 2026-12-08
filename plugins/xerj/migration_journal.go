package xerj

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// MigrationPhase is recorded status, not authorization to run an engine or
// publish an index. READY_FOR_APPROVAL never implies an approved cutover.
type MigrationPhase string

const (
	MigrationPlanned           MigrationPhase = "PLANNED"
	MigrationInputsVerified    MigrationPhase = "INPUTS_VERIFIED"
	MigrationSnapshotCopied    MigrationPhase = "SNAPSHOT_COPIED"
	MigrationReindexing        MigrationPhase = "REINDEXING"
	MigrationQualityVerified   MigrationPhase = "QUALITY_VERIFIED"
	MigrationReadyForApproval  MigrationPhase = "READY_FOR_APPROVAL"
	MigrationSelectionRecorded MigrationPhase = "SELECTION_RECORDED"
	MigrationFailed            MigrationPhase = "FAILED"
	MigrationInterrupted       MigrationPhase = "INTERRUPTED"
)

var ErrMigrationJournalUnavailable = errors.New("migration journal unavailable")
var migrationAttemptID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

const maxMigrationJournalBytes = 64 << 10

// MigrationIdentity is supplied independently by the trusted owner. The plan
// digest identifies an approved external plan; this journal does not derive it
// or validate the underlying evidence. Use a new ID/path for each attempt.
type MigrationIdentity struct {
	ID             string `json:"id"`
	PlanSHA256     string `json:"plan_sha256"`
	BaselineSHA256 string `json:"baseline_sha256"`
	CorpusSHA256   string `json:"corpus_sha256"`
}
type MigrationEntry struct {
	Phase          MigrationPhase `json:"phase"`
	EvidenceSHA256 string         `json:"evidence_sha256,omitempty"`
	Reason         string         `json:"reason,omitempty"`
}
type MigrationRecord struct {
	Version   int                 `json:"version"`
	Identity  MigrationIdentity   `json:"identity"`
	History   []MigrationEntry    `json:"history"`
	Selection *MigrationSelection `json:"selection,omitempty"`
}

// MigrationJournal is a single-attempt status ledger. The owner must keep it
// in a private directory outside engine/corpus trees, exclusively owned by
// one stopped/reopened process at a time. No interprocess lock or replay is
// provided. A digest is a caller assertion, not an authenticated receipt.
// The revision is the number of persisted history entries. Do not copy.
type MigrationJournal struct {
	mu     sync.Mutex
	path   string
	record MigrationRecord
	fault  bool
}

func validMigrationSHA(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
func validMigrationIdentity(id MigrationIdentity) bool {
	return migrationAttemptID.MatchString(id.ID) && validMigrationSHA(id.PlanSHA256) && validMigrationSHA(id.BaselineSHA256) && validMigrationSHA(id.CorpusSHA256)
}
func migrationTerminal(p MigrationPhase) bool {
	return p == MigrationFailed || p == MigrationInterrupted || p == MigrationSelectionRecorded
}
func migrationNext(p MigrationPhase) MigrationPhase {
	switch p {
	case MigrationPlanned:
		return MigrationInputsVerified
	case MigrationInputsVerified:
		return MigrationSnapshotCopied
	case MigrationSnapshotCopied:
		return MigrationReindexing
	case MigrationReindexing:
		return MigrationQualityVerified
	case MigrationQualityVerified:
		return MigrationReadyForApproval
	default:
		return ""
	}
}
func validateMigrationRecord(r MigrationRecord, id MigrationIdentity) error {
	if r.Version != 1 || r.Identity != id || !validMigrationIdentity(id) || len(r.History) < 1 || len(r.History) > 7 || r.History[0] != (MigrationEntry{Phase: MigrationPlanned}) {
		return errors.New("invalid migration identity or history")
	}
	if (r.Selection != nil) != (r.History[len(r.History)-1].Phase == MigrationSelectionRecorded) {
		return errors.New("selection and terminal phase mismatch")
	}
	for i := 1; i < len(r.History); i++ {
		prev, entry := r.History[i-1].Phase, r.History[i]
		if migrationTerminal(prev) {
			return errors.New("history continues after terminal state")
		}
		if entry.Phase == MigrationSelectionRecorded {
			if prev != MigrationReadyForApproval || i != 6 || entry.Reason != "APPROVAL_CONSUMED" {
				return errors.New("invalid selection transition")
			}
			if err := validateMigrationSelection(r); err != nil {
				return err
			}
		} else if entry.Phase == MigrationInterrupted {
			if entry.Reason != "OWNER_RESTARTED" || entry.EvidenceSHA256 != "" {
				return errors.New("invalid interruption record")
			}
		} else {
			if !validMigrationSHA(entry.EvidenceSHA256) {
				return errors.New("invalid evidence digest")
			}
			if entry.Phase == MigrationFailed {
				if entry.Reason != "OPERATION_FAILED" {
					return errors.New("invalid failure record")
				}
			} else if entry.Phase == "" || entry.Phase != migrationNext(prev) || entry.Reason != "" {
				return errors.New("invalid migration transition")
			}
		}
	}
	return nil
}
func migrationJournalPath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("absolute journal path required")
	}
	path = filepath.Clean(path)
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

// CreateMigrationJournal exclusively creates a new attempt at the given path.
// The owner must never silently replace a missing/corrupt attempt or reuse
// an ID across paths; this ledger is not a global attempt registry.
func CreateMigrationJournal(path string, id MigrationIdentity) (*MigrationJournal, error) {
	if !validMigrationIdentity(id) {
		return nil, errors.New("invalid migration identity")
	}
	path, err := migrationJournalPath(path)
	if err != nil {
		return nil, err
	}
	r := MigrationRecord{Version: 1, Identity: id, History: []MigrationEntry{{Phase: MigrationPlanned}}}
	raw, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	if err = writeMigrationJournalFile(f, raw); err != nil {
		return nil, err
	}
	return &MigrationJournal{path: path, record: r}, nil
}

// OpenMigrationJournal requires independent expected identity. Every nonterminal
// prior phase, including READY_FOR_APPROVAL, becomes INTERRUPTED before return.
// Recovery is status-only; a new attempt and fresh verification are required.
func OpenMigrationJournal(path string, id MigrationIdentity) (*MigrationJournal, error) {
	j, err := loadMigrationJournal(path, id)
	if err != nil {
		return nil, err
	}
	r := j.record
	if !migrationTerminal(r.History[len(r.History)-1].Phase) {
		r.History = append(r.History, MigrationEntry{Phase: MigrationInterrupted, Reason: "OWNER_RESTARTED"})
		if err = j.commit(r); err != nil {
			return nil, err
		}
	}
	return j, nil
}

// OpenSelectedMigrationJournal reads an independently pinned terminal
// selection without recovering, interrupting, or writing any journal. It
// is historical reconciliation only, never reusable launch authorization.
func OpenSelectedMigrationJournal(path string, id MigrationIdentity, receipt string) (*MigrationJournal, error) {
	j, err := loadMigrationJournal(path, id)
	if err != nil {
		return nil, err
	}
	if _, err = j.readRuntimeSelection(id, receipt); err != nil {
		return nil, err
	}
	return j, nil
}

func loadMigrationJournal(path string, id MigrationIdentity) (*MigrationJournal, error) {
	if !validMigrationIdentity(id) {
		return nil, errors.New("invalid migration identity")
	}
	path, err := migrationJournalPath(path)
	if err != nil {
		return nil, err
	}
	raw, err := readMigrationJournalFile(path)
	if err != nil {
		return nil, err
	}
	r, err := decodeMigrationRecord(raw)
	if err != nil {
		return nil, err
	}
	if err = validateMigrationRecord(r, id); err != nil {
		return nil, err
	}
	return &MigrationJournal{path: path, record: r}, nil
}

// Decode the canonical, bounded journal without opening or recovering it.
// Callers must also validate the decoded record against their expected identity.
func decodeMigrationRecord(raw []byte) (MigrationRecord, error) {
	if len(raw) == 0 || len(raw) > maxMigrationJournalBytes {
		return MigrationRecord{}, errors.New("invalid migration journal size")
	}
	var r MigrationRecord
	if err := json.Unmarshal(raw, &r); err != nil {
		return MigrationRecord{}, err
	}
	canonical, err := json.Marshal(r)
	if err != nil || !bytes.Equal(canonical, raw) {
		return MigrationRecord{}, errors.New("noncanonical or unknown journal data")
	}
	return r, nil
}

// readMigrationJournalFile bounds reads and rejects nonregular or replaced paths.
// Exclusive ownership is still required: this is not an atomic filesystem CAS.
func readMigrationJournalFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("journal must be a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		f.Close()
		return nil, errors.New("journal identity changed")
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, maxMigrationJournalBytes+1))
	closeErr := f.Close()
	if readErr != nil || closeErr != nil {
		return nil, errors.Join(readErr, closeErr)
	}
	if len(raw) > maxMigrationJournalBytes {
		return nil, errors.New("journal too large")
	}
	return raw, nil
}

// Advance records only the next phase (or failure) against the exact current
// revision and supplied evidence digest. It does not execute or verify it.
func (j *MigrationJournal) Advance(expectedRevision uint64, next MigrationPhase, evidenceSHA string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.fault || j.path == "" || len(j.record.History) == 0 {
		return ErrMigrationJournalUnavailable
	}
	if expectedRevision != uint64(len(j.record.History)) {
		return errors.New("stale migration journal revision")
	}
	prev := j.record.History[len(j.record.History)-1].Phase
	if migrationTerminal(prev) || next == "" || (next != MigrationFailed && next != migrationNext(prev)) || !validMigrationSHA(evidenceSHA) {
		return errors.New("invalid migration transition or evidence digest")
	}
	entry := MigrationEntry{Phase: next, EvidenceSHA256: evidenceSHA}
	if next == MigrationFailed {
		entry.Reason = "OPERATION_FAILED"
	}
	r := j.record
	r.History = append(append([]MigrationEntry(nil), r.History...), entry)
	return j.commit(r)
}

// Snapshot returns a defensive copy of the last acknowledged state. On a
// persistence fault it also returns ErrMigrationJournalUnavailable; do not
// use that history to authorize further work.
func (j *MigrationJournal) Snapshot() (MigrationRecord, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	r := j.record
	r.History = append([]MigrationEntry(nil), r.History...)
	if r.Selection != nil {
		selection := *r.Selection
		r.Selection = &selection
	}
	if j.fault || j.path == "" {
		return r, ErrMigrationJournalUnavailable
	}
	return r, nil
}

func (j *MigrationJournal) commit(r MigrationRecord) error {
	if err := validateMigrationRecord(r, j.record.Identity); err != nil {
		return err
	}
	err := replaceMigrationJournal(j.path, j.record, r)
	if err != nil {
		j.fault = true
		return fmt.Errorf("%w: %v", ErrMigrationJournalUnavailable, err)
	}
	j.record = r
	return nil
}

// Sync the file before rename, matching existing manifest persistence. No
// directory fsync or power-loss guarantee; failures require reconciliation.
func replaceMigrationJournal(path string, previous, r MigrationRecord) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(raw) > maxMigrationJournalBytes {
		return errors.New("journal too large")
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".xerj-migration-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = writeMigrationJournalFile(f, raw); err != nil {
		return err
	}
	// Compare the last acknowledged canonical history immediately before
	// promotion. Never recreate a missing attempt or overwrite newer history.
	want, err := json.Marshal(previous)
	if err != nil {
		return err
	}
	current, err := readMigrationJournalFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, want) {
		return errors.New("migration journal changed since last acknowledgment")
	}
	return os.Rename(f.Name(), path)
}
func writeMigrationJournalFile(f *os.File, raw []byte) error {
	n, err := f.Write(raw)
	if err == nil && n != len(raw) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}
