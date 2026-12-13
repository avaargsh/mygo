package xerj

import (
	"errors"
	"strings"
	"testing"
)

func pinnedMigrationQualityFixture() (migrationQualityEvidence, map[string]migrationSourceIdentity) {
	baseline := map[string]migrationSourceIdentity{
		"quota.md":     {File: "quota", BodySHA: strings.Repeat("a", 64)},
		"network.md":   {File: "network", BodySHA: strings.Repeat("b", 64)},
		"retention.md": {File: "retention", BodySHA: strings.Repeat("c", 64)},
	}
	sources := make(map[string]migrationSourceIdentity)
	for path, identity := range baseline {
		sources[path] = identity
	}
	return migrationQualityEvidence{
		Bigram: true, LongRank: 1, LongHits: 2, Sources: sources,
		Queries: []migrationQueryResult{
			{ID: "hans-quota", Rank: 1, Hits: 1}, {ID: "hant-quota", Rank: 1, Hits: 2},
			{ID: "hans-retention", Rank: 1, Hits: 1}, {ID: "hant-network", Rank: 1, Hits: 1},
			{ID: "mixed-quota", Rank: 1, Hits: 3}, {ID: "no-answer", Rank: 0, Hits: 0},
		},
	}, baseline
}

func TestPinnedMigrationQualityAcceptsCompleteEvidence(t *testing.T) {
	e, baseline := pinnedMigrationQualityFixture()
	if err := checkPinnedMigrationQuality(e, baseline); err != nil {
		t.Fatal(err)
	}
	// Query order is immaterial; query identity is not.
	e.Queries[0], e.Queries[5] = e.Queries[5], e.Queries[0]
	if err := checkPinnedMigrationQuality(e, baseline); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationCandidateGateRejectsQuality(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*migrationQualityEvidence, map[string]migrationSourceIdentity)
	}{
		{"missing-no-answer", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) { e.Queries = e.Queries[:5] }},
		{"duplicate-query", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) { e.Queries[5] = e.Queries[0] }},
		{"unknown-query", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) { e.Queries[5].ID = "unknown" }},
		{"missing-answer", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) { e.Queries[0].Rank = 0 }},
		{"rank-two", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) { e.Queries[0].Rank = 2 }},
		{"zero-hits-with-rank", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) { e.Queries[0].Hits = 0 }},
		{"too-many-hits", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) { e.Queries[0].Hits = 11 }},
		{"no-answer-false-hit", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) { e.Queries[5].Hits = 1 }},
		{"no-answer-invalid-rank", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) { e.Queries[5].Rank = 1 }},
		{"long-rank-regression", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) { e.LongRank = 2 }},
		{"long-positive-control-missing", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) { e.LongHits = 1 }},
		{"missing-source", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) { delete(e.Sources, "quota.md") }},
		{"same-count-wrong-path", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) {
			e.Sources["foreign.md"] = e.Sources["quota.md"]
			delete(e.Sources, "quota.md")
		}},
		{"changed-file-id", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) {
			s := e.Sources["quota.md"]
			s.File = "foreign"
			e.Sources["quota.md"] = s
		}},
		{"changed-body", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) {
			s := e.Sources["quota.md"]
			s.BodySHA = strings.Repeat("d", 64)
			e.Sources["quota.md"] = s
		}},
		{"empty-baseline", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) { clear(b) }},
		{"invalid-baseline-digest", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) {
			s := b["quota.md"]
			s.BodySHA = "bad"
			b["quota.md"], e.Sources["quota.md"] = s, s
		}},
		{"duplicate-baseline-file-id", func(e *migrationQualityEvidence, b map[string]migrationSourceIdentity) {
			s := b["quota.md"]
			s.File = b["network.md"].File
			b["quota.md"], e.Sources["quota.md"] = s, s
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, b := pinnedMigrationQualityFixture()
			tc.edit(&e, b)
			if err := checkPinnedMigrationQuality(e, b); err == nil {
				t.Fatal("invalid evidence accepted")
			}
		})
	}
}

func TestPinnedMigrationQualityRejectsLegacyAnalyzer(t *testing.T) {
	e, baseline := pinnedMigrationQualityFixture()
	e.Bigram = false
	if err := checkPinnedMigrationQuality(e, baseline); !errors.Is(err, errLegacyMigrationAnalyzer) {
		t.Fatalf("legacy analyzer not rejected: %v", err)
	}
}
