package xerj

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const (
	legacyPrefix = "migrationlegacy"
	freshPrefix  = "migrationfresh"
	legacyIndex  = legacyPrefix + "-docs"
	freshIndex   = freshPrefix + "-docs"
	legacyLong   = "migrationlonglegacy"
	freshLong    = "migrationlongfresh"
)

// TestRetrievalMigrationLive is an offline snapshot/restore rehearsal, not an
// application migrator. Only generated test data is ever copied or reindexed.
func TestRetrievalMigrationLive(t *testing.T) {
	if os.Getenv("MYGO_XERJ_QUALITY") != "1" {
		t.Skip("requires the two explicitly supplied, pinned XERJ release binaries")
	}
	oldBinary, newBinary := os.Getenv("MYGO_XERJ_RC103"), os.Getenv("MYGO_XERJ_RC105")
	oldRoot, candidateRoot, rollbackRoot := t.TempDir(), t.TempDir(), t.TempDir()
	corpus := writeQualityCorpus(t, t.TempDir())
	corpusSHA := migrationTreeSHA(t, corpus)
	oldData := filepath.Join(oldRoot, "data")
	candidateData := filepath.Join(candidateRoot, "data")
	rollbackData := filepath.Join(rollbackRoot, "data")

	old := startQualityNode(t, "103", oldBinary, qualityRC103SHA, oldRoot)
	var catalog []struct {
		Index string `json:"index"`
	}
	old.request("GET", "/_cat/indices?format=json&h=index", nil, &catalog)
	if len(catalog) != 0 {
		t.Fatal("migration baseline requires an empty node")
	}
	old.autoindex(corpus, legacyPrefix, "autoindex", false)
	populateQualityLongIndex(t, old, legacyLong)
	baseline := observeMigration(t, old, "baseline", legacyPrefix, legacyIndex, legacyLong)
	if baseline.bigram || baseline.metrics.Hit1 != 0 || baseline.metrics.Empty != 1 || baseline.longRank != 2 {
		t.Fatalf("unexpected pinned migration baseline: %+v", baseline.metrics)
	}
	old.stop()

	// Copy only after clean process exit, never use a live data-dir copy and
	// never point the newer binary at the retained rc.103 directory.
	snapshotSHA := migrationTreeSHA(t, oldData)
	copyMigrationSnapshot(t, oldData, candidateData, snapshotSHA)
	t.Logf("offline snapshot sha256=%s", snapshotSHA)
	candidate := startQualityNode(t, "105", newBinary, qualityRC105SHA, candidateRoot)
	opened := observeMigration(t, candidate, "rc105-opened-clone", legacyPrefix, legacyIndex, legacyLong)
	if err := migrationCandidateGate(opened); !errors.Is(err, errLegacyMigrationAnalyzer) {
		t.Fatalf("legacy index unexpectedly eligible after opening clone: %v", err)
	}
	if !reflect.DeepEqual(baseline, opened) {
		t.Fatal("opening legacy clone changed baseline observations")
	}

	// A successful --fresh ingestion is not a successful analyzer migration.
	// Use a new autoindex journal as well, so cached client state cannot
	// explain the inherited analyzer. The original snapshot is untouched.
	candidate.autoindex(corpus, legacyPrefix, "reingest-state", true)
	reingested := observeMigration(t, candidate, "rc105-same-prefix-fresh", legacyPrefix, legacyIndex, legacyLong)
	if err := migrationCandidateGate(reingested); !errors.Is(err, errLegacyMigrationAnalyzer) {
		t.Fatalf("same-prefix --fresh must be rejected: %v", err)
	}
	if !reflect.DeepEqual(baseline, reingested) {
		t.Fatal("same-prefix reingest changed legacy observations")
	}

	// Exercise failure rollback before retry, rather than merely asserting
	// a verifier error while the old search service stays untested.
	candidate.stop()
	failureRollback := t.TempDir()
	copyMigrationSnapshot(t, oldData, filepath.Join(failureRollback, "data"), snapshotSHA)
	failedRestore := startQualityNode(t, "103", oldBinary, qualityRC103SHA, failureRollback)
	if got := observeMigration(t, failedRestore, "rc103-restored-after-rejection", legacyPrefix, legacyIndex, legacyLong); !reflect.DeepEqual(baseline, got) {
		t.Fatal("rollback after rejected migration changed baseline search")
	}
	failedRestore.stop()
	candidate = startQualityNode(t, "105", newBinary, qualityRC105SHA, candidateRoot)
	if got := observeMigration(t, candidate, "rc105-retry-legacy", legacyPrefix, legacyIndex, legacyLong); !reflect.DeepEqual(reingested, got) {
		t.Fatal("retry changed rejected legacy state")
	}

	// Allocate new exact indices, leaving old names available for inspection.
	candidate.autoindex(corpus, freshPrefix, "new-generation-state", false)
	populateQualityLongIndex(t, candidate, freshLong)
	fresh := observeMigration(t, candidate, "rc105-new-prefix", freshPrefix, freshIndex, freshLong)
	if err := migrationCandidateGate(fresh); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(baseline.sources, fresh.sources) {
		t.Fatal("fresh generation changed source identity/content")
	}
	if again := observeMigration(t, candidate, "rc105-legacy-after-rebuild", legacyPrefix, legacyIndex, legacyLong); !reflect.DeepEqual(reingested, again) {
		t.Fatal("new generation changed legacy query results")
	}
	candidate.stop()

	// Check the new generation is actually durable after a graceful restart.
	reopened := startQualityNode(t, "105", newBinary, qualityRC105SHA, candidateRoot)
	if got := observeMigration(t, reopened, "rc105-reopened-new-prefix", freshPrefix, freshIndex, freshLong); !reflect.DeepEqual(fresh, got) {
		t.Fatal("candidate restart changed accepted observations")
	}
	reopened.stop()
	if got := migrationTreeSHA(t, oldData); got != snapshotSHA {
		t.Fatal("retained rc.103 snapshot was modified by candidate")
	}
	if got := migrationTreeSHA(t, corpus); got != corpusSHA {
		t.Fatal("source corpus modified by migration")
	}

	// Roll back by restoring a separate copy of the retained old snapshot,
	// not by starting the older executable against rc.105-written data.
	copyMigrationSnapshot(t, oldData, rollbackData, snapshotSHA)
	rollback := startQualityNode(t, "103", oldBinary, qualityRC103SHA, rollbackRoot)
	restored := observeMigration(t, rollback, "rc103-restored-snapshot", legacyPrefix, legacyIndex, legacyLong)
	if !reflect.DeepEqual(baseline, restored) {
		t.Fatal("restored snapshot did not reproduce baseline search results")
	}
	rollback.stop()
	if got := migrationTreeSHA(t, oldData); got != snapshotSHA {
		t.Fatal("rollback modified retained rc.103 snapshot")
	}
	t.Log("migration gates: legacy rejected; new generation accepted and persisted; snapshot and corpus unchanged; baseline restored")
}

// The fixture has one metadata and one byte-exact section per source. This
// specialized test oracle does not broaden TextIndexVerifier's production
// contract for arbitrary Markdown or multi-section files.
type migrationRecord struct {
	Index  string `json:"_index"`
	Source struct {
		Path      string   `json:"path"`
		AXPath    string   `json:"ax_path"`
		Aliases   []string `json:"ax_paths"`
		Body      *string  `json:"body"`
		File      string   `json:"ax_file"`
		Run       string   `json:"ax_run"`
		Format    string   `json:"ax_format"`
		Locator   string   `json:"ax_locator"`
		StartLine int      `json:"start_line"`
		EndLine   int      `json:"end_line"`
	} `json:"_source"`
}

type migrationSourceIdentity struct {
	File    string
	BodySHA string
}

func migrationInventory(records []migrationRecord, index string, expected map[string]string) (map[string]migrationSourceIdentity, error) {
	if len(records) != 2*len(expected) {
		return nil, errors.New("unexpected record count")
	}
	type pair struct {
		file, run       string
		header, section bool
	}
	pairs := make(map[string]pair, len(expected))
	owners := make(map[string]string, len(expected))
	identities := make(map[string]migrationSourceIdentity, len(expected))
	for _, record := range records {
		s := record.Source
		want, ok := expected[s.Path]
		if record.Index != index || !ok || s.AXPath != s.Path || len(s.Aliases) != 1 || s.Aliases[0] != s.Path || s.File == "" || s.Run == "" || s.Format != "txt-prose" {
			return nil, errors.New("unexpected index, source, alias or file identity")
		}
		if owner, ok := owners[s.File]; ok && owner != s.Path {
			return nil, errors.New("shared file identity")
		}
		owners[s.File] = s.Path
		p := pairs[s.Path]
		if p.file != "" && (p.file != s.File || p.run != s.Run) {
			return nil, errors.New("metadata/section identity mismatch")
		}
		p.file, p.run = s.File, s.Run
		switch s.Locator {
		case "file":
			if p.header || s.Body != nil {
				return nil, errors.New("duplicate or invalid file metadata")
			}
			p.header = true
		case "s0":
			if p.section || s.Body == nil || *s.Body != want || s.StartLine != 1 || s.EndLine != 3 {
				return nil, errors.New("duplicate or changed section bytes/lines")
			}
			p.section = true
			identities[s.Path] = migrationSourceIdentity{s.File, fmt.Sprintf("%x", sha256.Sum256([]byte(*s.Body)))}
		default:
			return nil, errors.New("unexpected section locator")
		}
		pairs[s.Path] = p
	}
	for path := range expected {
		if p := pairs[path]; !p.header || !p.section {
			return nil, errors.New("incomplete source pair")
		}
	}
	return identities, nil
}

func TestMigrationInventoryRejectsDrift(t *testing.T) {
	body := "one\n\nthree"
	f := migrationRecord{Index: "expected"}
	f.Source.Path, f.Source.AXPath, f.Source.Aliases = "file.md", "file.md", []string{"file.md"}
	f.Source.File, f.Source.Run, f.Source.Format, f.Source.Locator = "identity", "run", "txt-prose", "file"
	s := f
	s.Source.Locator, s.Source.Body, s.Source.StartLine, s.Source.EndLine = "s0", &body, 1, 3
	expected := map[string]string{"file.md": body}
	if _, err := migrationInventory([]migrationRecord{f, s}, "expected", expected); err != nil {
		t.Fatal(err)
	}
	changed := "other\n\ncontent"
	for _, tc := range []struct {
		name string
		edit func(*migrationRecord)
	}{
		{"body", func(r *migrationRecord) { r.Source.Body = &changed }},
		{"wrong-index", func(r *migrationRecord) { r.Index = "foreign" }},
		{"alias", func(r *migrationRecord) { r.Source.Aliases = []string{"file.md", "foreign.md"} }},
		{"file", func(r *migrationRecord) { r.Source.File = "foreign" }},
		{"run", func(r *migrationRecord) { r.Source.Run = "wrong" }},
		{"locator", func(r *migrationRecord) { r.Source.Locator = "file" }},
		{"line", func(r *migrationRecord) { r.Source.EndLine = 2 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := s
			tc.edit(&bad)
			if _, err := migrationInventory([]migrationRecord{f, bad}, "expected", expected); err == nil {
				t.Fatal("accepted changed immutable source")
			}
		})
	}
	if _, err := migrationInventory([]migrationRecord{s}, "expected", expected); err == nil {
		t.Fatal("accepted incomplete record pair")
	}
}

func verifyMigrationInventory(t *testing.T, node *qualityNode, index string) map[string]migrationSourceIdentity {
	t.Helper()
	expected := qualityCorpus()
	var response struct {
		TimedOut bool `json:"timed_out"`
		Shards   struct {
			Failed int `json:"failed"`
		} `json:"_shards"`
		Hits struct {
			Total struct {
				Value    int    `json:"value"`
				Relation string `json:"relation"`
			} `json:"total"`
			Hits []migrationRecord `json:"hits"`
		} `json:"hits"`
	}
	node.request("POST", "/"+index+"/_search", map[string]any{
		"size": 2 * len(expected), "track_total_hits": true,
		"query":   map[string]any{"match_all": map[string]any{}},
		"_source": []string{"path", "ax_path", "ax_paths", "body", "ax_file", "ax_run", "ax_format", "ax_locator", "start_line", "end_line"},
	}, &response)
	if response.TimedOut || response.Shards.Failed != 0 || response.Hits.Total.Relation != "eq" || response.Hits.Total.Value != 2*len(expected) || len(response.Hits.Hits) != response.Hits.Total.Value {
		t.Fatal("incomplete fixture inventory")
	}
	identities, err := migrationInventory(response.Hits.Hits, index, expected)
	if err != nil {
		t.Fatal(err)
	}
	return identities
}

type migrationObservation struct {
	bigram  bool
	metrics qualityMetrics
	// Comparing actual ordered hit lists across engine restart and rollback
	// also verifies passage content and citations, not merely hit counters.
	chineseHits map[string][]Hit
	longHits    []Hit
	longRank    int
	sources     map[string]migrationSourceIdentity
}

var errLegacyMigrationAnalyzer = errors.New("candidate retained legacy analyzer")

func migrationCandidateGate(o migrationObservation) error {
	if !o.bigram {
		return errLegacyMigrationAnalyzer
	}
	if o.metrics.Answerable != 5 || o.metrics.Hit1 != 5 || o.metrics.NoAnswer != 1 || o.metrics.Empty != 1 || o.longRank != 1 || len(o.sources) != len(qualityCorpus()) {
		return errors.New("candidate retrieval quality or source identity gate failed")
	}
	return nil
}

func TestMigrationCandidateGateRejectsQuality(t *testing.T) {
	valid := migrationObservation{
		bigram: true, longRank: 1,
		metrics: qualityMetrics{Answerable: 5, Hit1: 5, NoAnswer: 1, Empty: 1},
		sources: map[string]migrationSourceIdentity{"quota.md": {}, "network.md": {}, "retention.md": {}},
	}
	if err := migrationCandidateGate(valid); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit func(*migrationObservation)
	}{
		{"legacy-analyzer", func(o *migrationObservation) { o.bigram = false }},
		{"missing-answer", func(o *migrationObservation) { o.metrics.Hit1 = 4 }},
		{"false-hit", func(o *migrationObservation) { o.metrics.Empty = 0 }},
		{"long-ranking", func(o *migrationObservation) { o.longRank = 2 }},
		{"missing-source", func(o *migrationObservation) { o.sources = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := valid
			tc.edit(&changed)
			if err := migrationCandidateGate(changed); err == nil {
				t.Fatal("accepted degraded candidate")
			}
		})
	}
}

func observeMigration(t *testing.T, node *qualityNode, phase, prefix, index, longIndex string) migrationObservation {
	t.Helper()
	node.requireIndex(prefix, index)
	o := migrationObservation{bigram: node.hasBigram(index), sources: verifyMigrationInventory(t, node, index), chineseHits: make(map[string][]Hit)}
	cases := qualityChineseCases(index)
	observations := make(map[string]qualityObservation, len(cases))
	search := func(idx, query string) []Hit {
		c, err := New(node.endpoint, idx)
		if err != nil {
			t.Fatal(err)
		}
		defer c.CloseIdleConnections()
		hits, err := c.Search(node.ctx, query, 10)
		if err != nil {
			t.Fatalf("%s search failed: %v", phase, err)
		}
		return hits
	}
	for _, q := range cases {
		hits := search(q.index, q.query)
		rank := 0
		if q.source != "" {
			rank = qualityRank(hits, q.source, q.evidence)
		}
		o.chineseHits[q.id] = hits
		observations[q.id] = qualityObservation{ID: q.id, Rank: rank, Hits: len(hits)}
	}
	o.metrics = qualitySummary(cases, observations)
	o.longHits = search(longIndex, "quartzneedle")
	if len(o.longHits) != 2 {
		t.Fatalf("%s missing positive control documents", phase)
	}
	o.longRank = qualityRank(o.longHits, "gold.md", "answerkey")
	if o.longRank == 0 {
		t.Fatalf("%s missing positive control answer", phase)
	}
	summary, _ := json.Marshal(o.metrics)
	t.Logf("migration phase=%s cjk_bigram=%t long_rank=%d sources=%d metrics=%s", phase, o.bigram, o.longRank, len(o.sources), summary)
	return o
}

// Digest a quiescent synthetic tree using sorted relative paths and content
// hashes. Refuse symlinks or special files before an offline snapshot copy.
func migrationTreeSHA(t *testing.T, root string) string {
	t.Helper()
	hash := sha256.New()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			fmt.Fprintf(hash, "dir %q\n", filepath.ToSlash(rel))
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("non-regular snapshot entry %q", rel)
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		content := sha256.New()
		_, copyErr := io.Copy(content, f)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		fmt.Fprintf(hash, "file %q %x\n", filepath.ToSlash(rel), content.Sum(nil))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func copyMigrationSnapshot(t *testing.T, source, destination, expectedSHA string) {
	t.Helper()
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatal("snapshot destination must not exist")
	}
	if migrationTreeSHA(t, source) != expectedSHA {
		t.Fatal("snapshot changed before copy")
	}
	if err := os.CopyFS(destination, os.DirFS(source)); err != nil {
		t.Fatal(err)
	}
	if migrationTreeSHA(t, destination) != expectedSHA {
		t.Fatal("snapshot copy content mismatch")
	}
}
