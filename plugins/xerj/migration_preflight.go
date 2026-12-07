package xerj

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// OfflineMigrationPlan describes the narrow Linux amd64 rc.103 to rc.105
// rehearsal. Digests are expected binary identities, not measured evidence.
// The caller must independently verify binaries, stop the old engine, retain
// an immutable snapshot, and exclusively own all directories and the node.
type OfflineMigrationPlan struct {
	FromVersion, FromSHA256                           string
	ToVersion, ToSHA256                               string
	BaselineData, CandidateData, RollbackData, Corpus string
	LegacyPrefix, FreshPrefix                         string
}

var migrationPrefix = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

// CheckOfflineMigrationPlan is a read-only preflight. It returns canonical
// disjoint existing roots, with empty candidate and rollback targets. It never
// copies or opens engine data, runs binaries, reserves prefixes or publishes a
// generation. A successful check is not a migration receipt. The caller must
// prevent concurrent changes, mount aliases and cross-root links; this is not
// a filesystem sandbox or an atomic check-and-use protocol.
func CheckOfflineMigrationPlan(p OfflineMigrationPlan) (OfflineMigrationPlan, error) {
	if err := checkMigrationPlanPins(p); err != nil {
		return OfflineMigrationPlan{}, err
	}
	roots := []*string{&p.BaselineData, &p.CandidateData, &p.RollbackData, &p.Corpus}
	labels := []string{"baseline", "candidate", "rollback", "corpus"}
	infos := make([]os.FileInfo, len(roots))
	for i, root := range roots {
		if !filepath.IsAbs(*root) {
			return OfflineMigrationPlan{}, fmt.Errorf("%s root must be absolute", labels[i])
		}
		resolved, err := filepath.EvalSymlinks(*root)
		if err != nil {
			return OfflineMigrationPlan{}, fmt.Errorf("%s root: %w", labels[i], err)
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return OfflineMigrationPlan{}, fmt.Errorf("%s root: %w", labels[i], err)
		}
		if !info.IsDir() {
			return OfflineMigrationPlan{}, fmt.Errorf("%s root must be a directory", labels[i])
		}
		*root, infos[i] = resolved, info
		for j := 0; j < i; j++ {
			if os.SameFile(info, infos[j]) || migrationContains(*roots[j], resolved) || migrationContains(resolved, *roots[j]) {
				return OfflineMigrationPlan{}, fmt.Errorf("%s and %s roots must be disjoint", labels[j], labels[i])
			}
		}
	}
	for i, root := range roots {
		f, err := os.Open(*root)
		if err != nil {
			return OfflineMigrationPlan{}, fmt.Errorf("%s root: %w", labels[i], err)
		}
		_, readErr := f.Readdirnames(1)
		closeErr := f.Close()
		if readErr != nil && readErr != io.EOF {
			return OfflineMigrationPlan{}, fmt.Errorf("%s root: %w", labels[i], readErr)
		}
		if closeErr != nil {
			return OfflineMigrationPlan{}, fmt.Errorf("%s root: %w", labels[i], closeErr)
		}
		wantEmpty := i == 1 || i == 2
		if (readErr == io.EOF) != wantEmpty {
			return OfflineMigrationPlan{}, fmt.Errorf("unexpected directory contents in %s root", labels[i])
		}
	}
	return p, nil
}

func migrationContains(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkMigrationPlanPins is shared by preflight and later review stages.
func checkMigrationPlanPins(p OfflineMigrationPlan) error {
	if p.FromVersion != "v1.0.0-rc.103" || p.FromSHA256 != "925eb8ea41c37e26a69b60e862c1cb20476de730015a1defef0795e2da9b80e2" ||
		p.ToVersion != "v1.0.0-rc.105" || p.ToSHA256 != "78175bbee92c44be38634b3ec86da6fcb4efb532cdf00d96a5f8fcdd3c9f0921" {
		return errors.New("unsupported migration direction or expected binary identity")
	}
	if !migrationPrefix.MatchString(p.LegacyPrefix) || !migrationPrefix.MatchString(p.FreshPrefix) || p.LegacyPrefix == p.FreshPrefix {
		return errors.New("distinct valid legacy and fresh prefixes required")
	}
	return nil
}
