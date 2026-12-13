package xerj

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// OfflineMigrationEvidence is an observation of input identity, not an
// authorization, signed receipt, proof of shutdown or successful migration.
type OfflineMigrationEvidence struct {
	Plan                         OfflineMigrationPlan
	FromBinary, ToBinary         string
	BaselineSHA256, CorpusSHA256 string
}

// VerifyOfflineMigrationInputs checks the isolated plan, actual pinned binary
// bytes, and independently approved baseline/corpus tree digests. All roots
// and binaries must remain exclusively controlled and immutable throughout
// subsequent use. No executable is launched and no data is copied or changed.
// The caller must prove shutdown and validate live engine behavior separately.
func VerifyOfflineMigrationInputs(ctx context.Context, p OfflineMigrationPlan, fromBinary, toBinary, baselineSHA, corpusSHA string) (OfflineMigrationEvidence, error) {
	if ctx == nil {
		return OfflineMigrationEvidence{}, errors.New("context required")
	}
	if err := ctx.Err(); err != nil {
		return OfflineMigrationEvidence{}, err
	}
	p, err := CheckOfflineMigrationPlan(p)
	if err != nil {
		return OfflineMigrationEvidence{}, err
	}
	from, err := verifyExecutable(fromBinary, p.FromSHA256)
	if err != nil {
		return OfflineMigrationEvidence{}, fmt.Errorf("baseline binary: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return OfflineMigrationEvidence{}, err
	}
	to, err := verifyExecutable(toBinary, p.ToSHA256)
	if err != nil {
		return OfflineMigrationEvidence{}, fmt.Errorf("candidate binary: %w", err)
	}
	if err := verifyMigrationTrees(ctx, p, baselineSHA, corpusSHA); err != nil {
		return OfflineMigrationEvidence{}, err
	}
	return OfflineMigrationEvidence{Plan: p, FromBinary: from, ToBinary: to, BaselineSHA256: baselineSHA, CorpusSHA256: corpusSHA}, nil
}

func verifyMigrationTrees(ctx context.Context, p OfflineMigrationPlan, baselineSHA, corpusSHA string) error {
	for _, entry := range []struct{ root, want, label string }{{p.BaselineData, baselineSHA, "baseline"}, {p.Corpus, corpusSHA, "corpus"}} {
		if len(entry.want) != 64 || strings.ToLower(entry.want) != entry.want {
			return errors.New("expected lowercase SHA-256 required")
		}
		if _, err := hex.DecodeString(entry.want); err != nil {
			return errors.New("invalid expected SHA-256")
		}
		got, err := FingerprintOfflineMigrationTree(ctx, entry.root)
		if err != nil {
			return fmt.Errorf("%s tree: %w", entry.label, err)
		}
		if got != entry.want {
			return fmt.Errorf("%s tree identity mismatch", entry.label)
		}
	}
	return nil
}

// FingerprintOfflineMigrationTree hashes sorted relative paths, directories and
// regular-file content using the existing offline rehearsal format. It rejects
// symlinks and special entries. This is not a metadata/permissions backup, an
// atomic snapshot, a resource quota or a filesystem sandbox. The caller must
// control the canonical root, prevent changes and cross-root links/mounts, and
// provide a cancellation/deadline appropriate to the data size.
func FingerprintOfflineMigrationTree(ctx context.Context, root string) (string, error) {
	if ctx == nil || !filepath.IsAbs(root) {
		return "", errors.New("context and absolute directory required")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("expected real directory")
	}
	h := sha256.New()
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			fmt.Fprintf(h, "dir %q\n", filepath.ToSlash(rel))
			return nil
		}
		before, err := d.Info()
		if err != nil {
			return err
		}
		if !before.Mode().IsRegular() {
			return errors.New("nonregular snapshot entry")
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		opened, err := f.Stat()
		if err != nil {
			f.Close()
			return err
		}
		if !os.SameFile(before, opened) || !opened.Mode().IsRegular() {
			f.Close()
			return errors.New("snapshot entry changed before read")
		}
		content := sha256.New()
		n, readErr := io.Copy(content, migrationContextReader{ctx: ctx, reader: f})
		after, statErr := f.Stat()
		closeErr := f.Close()
		if readErr != nil {
			return readErr
		}
		if statErr != nil {
			return statErr
		}
		if closeErr != nil {
			return closeErr
		}
		if n != before.Size() || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
			return errors.New("snapshot entry changed during read")
		}
		fmt.Fprintf(h, "file %q %x\n", filepath.ToSlash(rel), content.Sum(nil))
		return nil
	})
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

type migrationContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r migrationContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
