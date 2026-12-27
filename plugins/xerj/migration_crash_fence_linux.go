package xerj

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

type migrationInode struct{ Device, Inode uint64 }
type migrationFenceRecord struct {
	Version                  int
	Target                   MigrationRuntimeTarget
	Baseline, Selected, Work migrationInode
}
type migrationCrashFence struct {
	dir    string
	info   os.FileInfo
	record migrationFenceRecord
}

func migrationFileInode(info os.FileInfo) (migrationInode, error) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Ino == 0 {
		return migrationInode{}, errors.New("missing Linux inode identity")
	}
	return migrationInode{uint64(st.Dev), uint64(st.Ino)}, nil
}

func migrationFencePath(p OfflineMigrationPlan, journal string) (string, error) {
	// Both explicit choices share one fence next to the retained baseline.
	// A stable, exclusive parent and all four canonical roots are obligations
	// of the trusted owner. Never put runtime state inside fingerprinted trees.
	sum := sha256.Sum256([]byte(p.BaselineData))
	path := filepath.Join(filepath.Dir(p.BaselineData), fmt.Sprintf(".mygo-xerj-fence-%x", sum[:16]))
	for _, root := range []string{p.BaselineData, p.CandidateData, p.RollbackData, p.Corpus, journal} {
		if migrationContains(root, path) || migrationContains(path, root) {
			return "", errors.New("runtime fence overlaps migration input")
		}
	}
	return path, nil
}

func migrationFenceAbsent(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return ErrMigrationRuntimeRecoveryRequired
	} else if !errors.Is(err, os.ErrNotExist) {
		return errors.Join(ErrMigrationRuntimeRecoveryRequired, err)
	}
	return nil
}

func syncMigrationDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// The exclusive directory is itself a fail-closed sentinel, even when a
// crash interrupts record creation. It is durable before any exec. A failed
// create deliberately leaves any partial fence for offline investigation.
func createMigrationCrashFence(path string, target MigrationRuntimeTarget, baseline, selected os.FileInfo) (*migrationCrashFence, error) {
	b, err := migrationFileInode(baseline)
	if err != nil {
		return nil, err
	}
	s, err := migrationFileInode(selected)
	if err != nil {
		return nil, err
	}
	if err = os.Mkdir(path, 0700); err != nil {
		return nil, errors.Join(ErrMigrationRuntimeRecoveryRequired, err)
	}
	fail := func(err error) (*migrationCrashFence, error) {
		return nil, errors.Join(ErrMigrationRuntimeRecoveryRequired, err)
	}
	if err = syncMigrationDir(filepath.Dir(path)); err != nil {
		return fail(err)
	}
	work := filepath.Join(path, "work")
	if err = os.Mkdir(work, 0700); err != nil {
		return fail(err)
	}
	info, err := os.Lstat(work)
	if err != nil {
		return fail(err)
	}
	w, err := migrationFileInode(info)
	if err != nil {
		return fail(err)
	}
	rec := migrationFenceRecord{Version: 1, Target: target, Baseline: b, Selected: s, Work: w}
	raw, err := json.Marshal(rec)
	if err != nil {
		return fail(err)
	}
	f, err := os.OpenFile(filepath.Join(path, "record.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fail(err)
	}
	_, writeErr := f.Write(raw)
	if err = errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return fail(err)
	}
	if err = syncMigrationDir(path); err != nil {
		return fail(err)
	}
	fence, err := loadMigrationCrashFence(path)
	if err != nil {
		return fail(err)
	}
	if fence.record != rec {
		return fail(errors.New("runtime fence record changed"))
	}
	return fence, nil
}

func privateMigrationPath(info os.FileInfo, dir bool) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && info.Mode().Perm()&0077 == 0 && (dir && info.IsDir() || !dir && info.Mode().IsRegular())
}

func loadMigrationCrashFence(path string) (*migrationCrashFence, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !privateMigrationPath(info, true) {
		return nil, errors.New("runtime fence must be an owned private directory")
	}
	file := filepath.Join(path, "record.json")
	fi, err := os.Lstat(file)
	if err != nil {
		return nil, err
	}
	if !privateMigrationPath(fi, false) {
		return nil, errors.New("runtime fence record must be an owned private file")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(fi, opened) {
		f.Close()
		return nil, errors.New("runtime fence record identity changed")
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if err = errors.Join(readErr, f.Close()); err != nil {
		return nil, err
	}
	var rec migrationFenceRecord
	if len(raw) > 64<<10 || json.Unmarshal(raw, &rec) != nil || rec.Version != 1 || rec.Baseline.Inode == 0 || rec.Selected.Inode == 0 || rec.Work.Inode == 0 {
		return nil, errors.New("invalid runtime fence record")
	}
	canonical, err := json.Marshal(rec)
	if err != nil || !bytes.Equal(raw, canonical) {
		return nil, errors.New("noncanonical runtime fence record")
	}
	if err = sameMigrationRoot(path, info); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Name() != "record.json" && entry.Name() != "work" {
			return nil, errors.New("unexpected runtime fence entry")
		}
	}
	// Missing work is acceptable only after partial cleanup; a substituted
	// directory or symlink is never deleted through this recovery API.
	work, err := os.Lstat(filepath.Join(path, "work"))
	if err == nil {
		w, e := migrationFileInode(work)
		if e != nil || !privateMigrationPath(work, true) || w != rec.Work {
			return nil, errors.New("runtime fence work identity changed")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return &migrationCrashFence{dir: path, info: info, record: rec}, nil
}

func (f *migrationCrashFence) verify() error {
	got, err := loadMigrationCrashFence(f.dir)
	if err != nil {
		return errors.Join(ErrMigrationRuntimeRecoveryRequired, err)
	}
	if !os.SameFile(f.info, got.info) || f.record != got.record {
		return errors.Join(ErrMigrationRuntimeRecoveryRequired, errors.New("runtime fence changed"))
	}
	return nil
}

func (f *migrationCrashFence) clear() error {
	if err := f.verify(); err != nil {
		return err
	}
	// Only the generated private fence/work directory may be deleted. No
	// baseline, selected data, corpus or journal is edited here.
	if err := os.RemoveAll(f.dir); err != nil {
		return errors.Join(ErrMigrationRuntimeRecoveryRequired, err)
	}
	return syncMigrationDir(filepath.Dir(f.dir))
}

// RecoverMigrationRuntimeFence is an explicit offline reconciliation, NOT
// adoption or launch permission. The trusted owner must independently prove
// every former engine is stopped, retain stable roots and restore exact cold
// bytes in the original directory inodes. Inherited advisory locks prevent
// recovery while a cooperating child still holds them. No PID-based signaling,
// directory replacement, snapshot restoration, journal write or activation.
func (j *MigrationJournal) RecoverMigrationRuntimeFence(ctx context.Context, id MigrationIdentity, p OfflineMigrationPlan, receipt string, choice MigrationRuntimeChoice) error {
	if ctx == nil || runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return errors.New("offline runtime recovery requires Linux amd64 and context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if choice != MigrationRuntimeCandidate && choice != MigrationRuntimeRollback {
		return errors.New("explicit prior choice required")
	}
	if err := checkMigrationPlanPins(p); err != nil {
		return err
	}
	hash, err := MigrationPlanSHA256(p)
	if err != nil || hash != id.PlanSHA256 {
		return errors.New("recovery plan identity mismatch")
	}
	if err = checkMigrationReviewRoots(p); err != nil {
		return err
	}
	targetRoot := p.CandidateData
	if choice == MigrationRuntimeRollback {
		targetRoot = p.RollbackData
	}
	path, err := migrationFencePath(p, j.path)
	if err != nil {
		return err
	}
	baseline, err := lockMigrationRoot(p.BaselineData)
	if err != nil {
		return err
	}
	defer baseline.Close()
	root, err := lockMigrationRoot(targetRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	fence, err := loadMigrationCrashFence(path)
	if err != nil {
		return errors.Join(ErrMigrationRuntimeRecoveryRequired, err)
	}
	if fence.record.Target.Choice != choice || fence.record.Target.DataRoot != targetRoot || fence.record.Target.Identity != id || fence.record.Target.SelectionSHA256 != receipt {
		return errors.Join(ErrMigrationRuntimeRecoveryRequired, errors.New("runtime fence selection mismatch"))
	}
	bi, err := baseline.Stat()
	if err != nil {
		return err
	}
	ri, err := root.Stat()
	if err != nil {
		return err
	}
	b, err := migrationFileInode(bi)
	if err != nil {
		return err
	}
	r, err := migrationFileInode(ri)
	if err != nil {
		return err
	}
	if b != fence.record.Baseline || r != fence.record.Selected {
		return errors.Join(ErrMigrationRuntimeRecoveryRequired, errors.New("runtime fence root inode mismatch"))
	}
	got, err := j.PrepareMigrationRuntimeTarget(ctx, id, p, receipt, choice)
	if err != nil {
		return errors.Join(ErrMigrationRuntimeRecoveryRequired, err)
	}
	if got != fence.record.Target {
		return errors.Join(ErrMigrationRuntimeRecoveryRequired, errors.New("runtime fence target mismatch"))
	}
	if err = sameMigrationRoot(p.BaselineData, bi); err != nil {
		return err
	}
	if err = sameMigrationRoot(targetRoot, ri); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return fence.clear()
}

// CheckMigrationRuntimeFence is a read-only early indication for UI owners.
// It is not an admission lease: StartMigrationSearchRuntime repeats the
// absence check under both directory locks before creating the fence.
func (j *MigrationJournal) CheckMigrationRuntimeFence(id MigrationIdentity, p OfflineMigrationPlan, receipt string) error {
	if err := checkMigrationPlanPins(p); err != nil {
		return err
	}
	hash, err := MigrationPlanSHA256(p)
	if err != nil || hash != id.PlanSHA256 {
		return errors.New("runtime fence plan identity mismatch")
	}
	if _, err = j.readRuntimeSelection(id, receipt); err != nil {
		return err
	}
	if err = checkMigrationReviewRoots(p); err != nil {
		return err
	}
	path, err := migrationFencePath(p, j.path)
	if err != nil {
		return err
	}
	return migrationFenceAbsent(path)
}
