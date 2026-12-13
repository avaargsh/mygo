package xerj

import (
	"encoding/hex"
	"errors"
	"strings"
)

type migrationSourceIdentity struct {
	File    string
	BodySHA string
}

type migrationQueryResult struct {
	ID         string
	Rank, Hits int
}

type migrationQualityEvidence struct {
	Bigram             bool
	Queries            []migrationQueryResult
	LongRank, LongHits int
	Sources            map[string]migrationSourceIdentity
}

var errLegacyMigrationAnalyzer = errors.New("candidate retained legacy analyzer")

// checkPinnedMigrationQuality evaluates the existing small rc.105 rehearsal
// only. The trusted caller must independently observe the analyzer, exact
// query/passage ranks, inventory and baseline. This is not a general corpus
// quality metric, authenticated receipt or permission to publish a binding.
func checkPinnedMigrationQuality(e migrationQualityEvidence, baseline map[string]migrationSourceIdentity) error {
	if !e.Bigram {
		return errLegacyMigrationAnalyzer
	}
	if e.LongRank != 1 || e.LongHits != 2 {
		return errors.New("long-field positive control failed")
	}
	paths := []string{"quota.md", "network.md", "retention.md"}
	if len(baseline) != len(paths) || len(e.Sources) != len(paths) {
		return errors.New("incomplete source inventory")
	}
	owners := make(map[string]bool, len(paths))
	for _, path := range paths {
		want, ok := baseline[path]
		got, observed := e.Sources[path]
		if !ok || !observed || strings.TrimSpace(want.File) == "" || owners[want.File] || len(want.BodySHA) != 64 || strings.ToLower(want.BodySHA) != want.BodySHA {
			return errors.New("invalid baseline source identity")
		}
		if _, err := hex.DecodeString(want.BodySHA); err != nil {
			return errors.New("invalid baseline body digest")
		}
		if got != want {
			return errors.New("candidate source identity mismatch")
		}
		owners[want.File] = true
	}
	expected := map[string]bool{"hans-quota": true, "hant-quota": true, "hans-retention": true, "hant-network": true, "mixed-quota": true, "no-answer": false}
	if len(e.Queries) != len(expected) {
		return errors.New("incomplete query observations")
	}
	for _, q := range e.Queries {
		answerable, ok := expected[q.ID]
		if !ok {
			return errors.New("unexpected or duplicate query observation")
		}
		delete(expected, q.ID)
		if answerable {
			if q.Rank != 1 || q.Hits < 1 || q.Hits > 10 {
				return errors.New("answer-bearing passage quality gate failed")
			}
		} else if q.Rank != 0 || q.Hits != 0 {
			return errors.New("no-answer query returned a hit or rank")
		}
	}
	return nil
}
