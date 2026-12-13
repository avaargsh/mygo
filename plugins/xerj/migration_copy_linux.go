package xerj

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// CopyOfflineMigrationSnapshot copies a retained, stopped snapshot into an
// existing empty directory on Linux. The caller owns stable canonical roots
// and their parents exclusively, prohibits cross-root links/mount aliases, and
// supplies an independently approved tree digest. No engine is started.
// Stage beside the destination and verify both trees before promotion. Remove
// only the checked empty target; restore it on rename failure if possible.
// Cleanup and restoration errors are reported; there is a brief absent-target
// window, not an atomic replacement of the existing directory.
// This is byte/path consistency, not metadata preservation, a filesystem
// sandbox, a concurrent-writer protocol or a power-loss durability guarantee.
func CopyOfflineMigrationSnapshot(ctx context.Context, source, destination, expectedSHA string) (digest string, err error) {
	if ctx == nil {
		return "", errors.New("context required")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(expectedSHA) != 64 || strings.ToLower(expectedSHA) != expectedSHA {
		return "", errors.New("expected lowercase SHA-256 required")
	}
	if _, err := hex.DecodeString(expectedSHA); err != nil {
		return "", errors.New("invalid expected SHA-256")
	}
	source, si, err := migrationCopyRoot(source)
	if err != nil {
		return "", err
	}
	destination, di, err := migrationCopyRoot(destination)
	if err != nil {
		return "", err
	}
	if os.SameFile(si, di) || migrationContains(source, destination) || migrationContains(destination, source) {
		return "", errors.New("source and destination must be disjoint")
	}
	if err := migrationEmptyTarget(destination, di); err != nil {
		return "", err
	}
	got, err := FingerprintOfflineMigrationTree(ctx, source)
	if err != nil {
		return "", err
	}
	if got != expectedSHA {
		return "", errors.New("source snapshot identity mismatch before copy")
	}
	stage, err := os.MkdirTemp(filepath.Dir(destination), ".xerj-copy-*")
	if err != nil {
		return "", err
	}
	defer func() {
		if stage != "" {
			if cleanupErr := os.RemoveAll(stage); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("staging cleanup: %w", cleanupErr))
				digest = ""
			}
		}
	}()
	if err = copyMigrationTree(ctx, source, stage); err != nil {
		return "", err
	}
	got, err = FingerprintOfflineMigrationTree(ctx, stage)
	if err != nil {
		return "", err
	}
	if got != expectedSHA {
		return "", errors.New("staged snapshot identity mismatch")
	}
	got, err = FingerprintOfflineMigrationTree(ctx, source)
	if err != nil {
		return "", err
	}
	if got != expectedSHA {
		return "", errors.New("source snapshot identity mismatch after copy")
	}
	if err = migrationEmptyTarget(destination, di); err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	// Some Linux filesystems reject rename over an empty directory. Only
	// remove the validated empty root; never recursively remove a target.
	if err = os.Remove(destination); err != nil {
		return "", err
	}
	if err = os.Rename(stage, destination); err != nil {
		if restoreErr := os.Mkdir(destination, di.Mode().Perm()); restoreErr != nil {
			err = errors.Join(err, fmt.Errorf("restore empty destination: %w", restoreErr))
		}
		return "", err
	}
	stage = ""
	return expectedSHA, nil
}

func migrationCopyRoot(path string) (string, os.FileInfo, error) {
	if !filepath.IsAbs(path) {
		return "", nil, errors.New("absolute root required")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", nil, err
	}
	if !info.IsDir() {
		return "", nil, errors.New("expected real directory")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", nil, err
	}
	return resolved, info, nil
}

func migrationEmptyTarget(path string, original os.FileInfo) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || !os.SameFile(info, original) {
		return errors.New("destination identity changed")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	_, readErr := f.Readdirnames(1)
	closeErr := f.Close()
	if readErr == nil {
		return errors.New("destination must be empty")
	}
	if readErr != io.EOF {
		return readErr
	}
	return closeErr
}

func copyMigrationTree(ctx context.Context, source, stage string) error {
	return filepath.WalkDir(source, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		dest := filepath.Join(stage, rel)
		if d.IsDir() {
			return os.Mkdir(dest, 0700)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("nonregular snapshot entry")
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		opened, err := in.Stat()
		if err != nil {
			return err
		}
		if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
			return errors.New("source entry identity changed")
		}
		out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		n, copyErr := io.Copy(out, migrationContextReader{ctx: ctx, reader: in})
		closeErr := out.Close()
		if copyErr != nil || closeErr != nil {
			return errors.Join(copyErr, closeErr)
		}
		after, err := in.Stat()
		if err != nil {
			return err
		}
		if n != info.Size() || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
			return errors.New("source entry changed during copy")
		}
		return nil
	})
}
