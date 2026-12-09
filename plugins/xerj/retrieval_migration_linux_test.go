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
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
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
	for _, target := range []string{candidateData, rollbackData} {
		if err := os.Mkdir(target, 0700); err != nil {
			t.Fatal(err)
		}
	}
	plan := OfflineMigrationPlan{
		FromVersion: "v1.0.0-rc.103", FromSHA256: qualityRC103SHA,
		ToVersion: "v1.0.0-rc.105", ToSHA256: qualityRC105SHA,
		BaselineData: oldData, CandidateData: candidateData,
		RollbackData: rollbackData, Corpus: corpus,
		LegacyPrefix: legacyPrefix, FreshPrefix: freshPrefix,
	}
	inputs, err := VerifyOfflineMigrationInputs(context.Background(), plan, oldBinary, newBinary, snapshotSHA, corpusSHA)
	if err != nil {
		t.Fatal(err)
	}
	planSHA, err := MigrationPlanSHA256(inputs.Plan)
	if err != nil {
		t.Fatal(err)
	}
	id := MigrationIdentity{ID: "pinned-rehearsal", PlanSHA256: planSHA, BaselineSHA256: snapshotSHA, CorpusSHA256: corpusSHA}
	journal, err := CreateMigrationJournal(filepath.Join(t.TempDir(), "attempt.json"), id)
	if err != nil {
		t.Fatal(err)
	}
	var reports []MigrationPhaseEvidence
	record := func(phase MigrationPhase, payload any, candidateSHA string) {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		e := MigrationPhaseEvidence{Phase: phase, Payload: raw, CandidateSHA256: candidateSHA}
		rev := uint64(len(reports) + 1)
		digest, err := MigrationPhaseEvidenceSHA256(id, rev, e)
		if err != nil {
			t.Fatal(err)
		}
		if err = journal.Advance(rev, phase, digest); err != nil {
			t.Fatal(err)
		}
		reports = append(reports, e)
	}
	record(MigrationInputsVerified, inputs, "")
	copyMigrationSnapshot(t, inputs.Plan.BaselineData, inputs.Plan.CandidateData, inputs.BaselineSHA256)
	record(MigrationSnapshotCopied, struct{ SourceSHA256, CopySHA256 string }{snapshotSHA, migrationTreeSHA(t, candidateData)}, "")
	t.Logf("offline snapshot sha256=%s", snapshotSHA)
	candidate := startQualityNode(t, "105", newBinary, qualityRC105SHA, candidateRoot)
	opened := observeMigration(t, candidate, "rc105-opened-clone", legacyPrefix, legacyIndex, legacyLong)
	if err := migrationCandidateGate(opened, baseline.sources); !errors.Is(err, errLegacyMigrationAnalyzer) {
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
	if err := migrationCandidateGate(reingested, baseline.sources); !errors.Is(err, errLegacyMigrationAnalyzer) {
		t.Fatalf("same-prefix --fresh must be rejected: %v", err)
	}
	if !reflect.DeepEqual(baseline, reingested) {
		t.Fatal("same-prefix reingest changed legacy observations")
	}

	// Exercise failure rollback before retry, rather than merely asserting
	// a verifier error while the old search service stays untested.
	candidate.stop()
	failureRollback := t.TempDir()
	failureData := filepath.Join(failureRollback, "data")
	if err := os.Mkdir(failureData, 0700); err != nil {
		t.Fatal(err)
	}
	copyMigrationSnapshot(t, oldData, failureData, snapshotSHA)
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
	record(MigrationReindexing, struct{ Prefix, Index, LongIndex string }{freshPrefix, freshIndex, freshLong}, "")
	candidate.autoindex(corpus, freshPrefix, "new-generation-state", false)
	populateQualityLongIndex(t, candidate, freshLong)
	fresh := observeMigration(t, candidate, "rc105-new-prefix", freshPrefix, freshIndex, freshLong)
	if err := migrationCandidateGate(fresh, baseline.sources); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(baseline.sources, fresh.sources) {
		t.Fatal("fresh generation changed source identity/content")
	}
	record(MigrationQualityVerified, struct {
		Candidate migrationQualityEvidence
		Baseline  map[string]migrationSourceIdentity
	}{migrationQualityEvidence{Bigram: fresh.bigram, Queries: fresh.queries, LongRank: fresh.longRank, LongHits: len(fresh.longHits), Sources: fresh.sources}, baseline.sources}, "")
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
	// Exercise restoration in a separate disposable clone. Running an
	// engine can mutate its data; keep the plan's rollback root cold.
	restoreRoot := t.TempDir()
	restoreData := filepath.Join(restoreRoot, "data")
	if err := os.Mkdir(restoreData, 0700); err != nil {
		t.Fatal(err)
	}
	copyMigrationSnapshot(t, oldData, restoreData, snapshotSHA)
	rollback := startQualityNode(t, "103", oldBinary, qualityRC103SHA, restoreRoot)
	restored := observeMigration(t, rollback, "rc103-restored-snapshot", legacyPrefix, legacyIndex, legacyLong)
	if !reflect.DeepEqual(baseline, restored) {
		t.Fatal("restored snapshot did not reproduce baseline search results")
	}
	rollback.stop()
	if got := migrationTreeSHA(t, oldData); got != snapshotSHA {
		t.Fatal("rollback modified retained rc.103 snapshot")
	}
	copyMigrationSnapshot(t, oldData, rollbackData, snapshotSHA)
	candidateSHA := migrationTreeSHA(t, candidateData)
	record(MigrationReadyForApproval, struct {
		RestartMatched, RollbackMatched              bool
		BaselineSHA256, CorpusSHA256, RollbackSHA256 string
	}{true, true, migrationTreeSHA(t, oldData), migrationTreeSHA(t, corpus), migrationTreeSHA(t, rollbackData)}, candidateSHA)
	review, err := journal.PrepareRevalidatedMigrationReview(context.Background(), id, 6, inputs.Plan, reports)
	if err != nil {
		t.Fatal(err)
	}
	if review.CandidateSHA256 != candidateSHA {
		t.Fatal("review candidate identity mismatch")
	}
	// Preserve the exact revision-6 bytes before consuming a synthetic
	// approval in this rehearsal. The archive is never an approval token.
	journalRaw, err := readMigrationJournalFile(journal.path)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := MarshalMigrationReviewBundle(journalRaw, reports, review.ReviewSHA256)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := VerifyMigrationReviewBundle(bundle, review.ReviewSHA256); err != nil || got != review {
		t.Fatalf("archived review mismatch: %+v %v", got, err)
	}
	selectionRaw, receipt := exerciseLiveMigrationSelection(t, journal, inputs, id, reports, review, baseline, fresh)
	writeMigrationFixtureArtifact(t, "MYGO_XERJ_REVIEW_OUTPUT", bundle)
	writeMigrationFixtureArtifact(t, "MYGO_XERJ_SELECTION_OUTPUT", selectionRaw)
	t.Logf("migration review sha256=%s candidate_sha256=%s revision=%d (not approval)", review.ReviewSHA256, review.CandidateSHA256, review.Revision)
	t.Logf("migration selection sha256=%s review_sha256=%s revision=7 (synthetic fixture only)", receipt, review.ReviewSHA256)
	t.Log("migration gates: legacy rejected; new generation accepted and persisted; snapshot and corpus unchanged; baseline restored")
}

// All approvals below are synthetic test inputs. Runtime descriptors are
// freshly verified, explicit choices and used only by this disposable fixture.
func exerciseLiveMigrationSelection(t *testing.T, j *MigrationJournal, inputs OfflineMigrationEvidence, id MigrationIdentity, reports []MigrationPhaseEvidence, review MigrationReview, baseline, fresh migrationObservation) ([]byte, string) {
	t.Helper()
	ctx := context.Background()
	p := inputs.Plan
	a := MigrationApproval{AttemptID: id.ID, Revision: 6, ReviewSHA256: review.ReviewSHA256, Decision: "APPROVE_RC105"}
	const reviewer = "synthetic-fixture-reviewer"
	readyRaw, err := readMigrationJournalFile(j.path)
	if err != nil {
		t.Fatal(err)
	}
	assertUnchanged := func(want []byte) {
		t.Helper()
		raw, err := readMigrationJournalFile(j.path)
		if err != nil || !bytes.Equal(raw, want) {
			t.Fatalf("selection journal changed unexpectedly: %v", err)
		}
	}
	rejectApproval := func(label string, approval MigrationApproval, owner *MigrationJournal, want []byte) {
		t.Helper()
		if got, err := owner.RecordMigrationSelection(ctx, id, p, reports, approval, reviewer); err == nil || got != (MigrationSelection{}) {
			t.Fatalf("%s: unsafe selection %+v %v", label, got, err)
		}
		assertUnchanged(want)
		t.Logf("migration selection rejected: %s", label)
	}
	stale := a
	stale.Revision--
	rejectApproval("stale revision", stale, j, readyRaw)
	wrong := a
	wrong.ReviewSHA256 = strings.Repeat("0", 64)
	rejectApproval("wrong review digest", wrong, j, readyRaw)
	denied := a
	denied.Decision = "DENY"
	rejectApproval("denied decision", denied, j, readyRaw)

	// Inject a real new entry into the stopped candidate and prove rejection
	// without advancing the journal. Removing only that marker restores bytes.
	drift := filepath.Join(p.CandidateData, "fixture-selection-drift")
	if err := os.WriteFile(drift, []byte("test-only drift"), 0600); err != nil {
		t.Fatal(err)
	}
	rejectApproval("candidate bytes drift before approval", a, j, readyRaw)
	if err := os.Remove(drift); err != nil {
		t.Fatal(err)
	}
	if got := migrationTreeSHA(t, p.CandidateData); got != review.CandidateSHA256 {
		t.Fatal("candidate drift fixture did not restore approved bytes")
	}

	selected, err := j.RecordMigrationSelection(ctx, id, p, reports, a, reviewer)
	if err != nil || selected.Review != review || selected.Approval != a || selected.Reviewer != reviewer {
		t.Fatalf("synthetic selection %+v %v", selected, err)
	}
	r, err := j.Snapshot()
	if err != nil || len(r.History) != 7 || r.History[6].Phase != MigrationSelectionRecorded {
		t.Fatalf("selection not recorded: %+v %v", r, err)
	}
	receipt := r.History[6].EvidenceSHA256
	terminal, err := readMigrationJournalFile(j.path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := VerifyMigrationSelectionRecord(terminal, receipt, review); err != nil || got != selected {
		t.Fatalf("terminal artifact %+v %v", got, err)
	}
	rejectApproval("repeated approval", a, j, terminal)
	reopened, err := OpenMigrationJournal(j.path, id)
	if err != nil {
		t.Fatal(err)
	}
	assertUnchanged(terminal)
	rejectApproval("approval replay after reopen", a, reopened, terminal)

	getTarget := func(choice MigrationRuntimeChoice) MigrationRuntimeTarget {
		t.Helper()
		target, err := reopened.PrepareMigrationRuntimeTarget(ctx, id, p, receipt, choice)
		if err != nil || target.Choice != choice || target.Identity != id || target.SelectionSHA256 != receipt {
			t.Fatalf("runtime target %+v %v", target, err)
		}
		return target
	}
	candidate, rollback := getTarget(MigrationRuntimeCandidate), getTarget(MigrationRuntimeRollback)
	if candidate.DataRoot != p.CandidateData || candidate.Prefix != p.FreshPrefix || candidate.TreeSHA256 != review.CandidateSHA256 ||
		candidate.Version != p.ToVersion || candidate.BinarySHA256 != p.ToSHA256 ||
		rollback.DataRoot != p.RollbackData || rollback.Prefix != p.LegacyPrefix || rollback.TreeSHA256 != id.BaselineSHA256 ||
		rollback.Version != p.FromVersion || rollback.BinarySHA256 != p.FromSHA256 || candidate.DataRoot == rollback.DataRoot {
		t.Fatalf("unsafe target pair: %+v %+v", candidate, rollback)
	}
	if got, err := reopened.PrepareMigrationRuntimeTarget(ctx, id, p, strings.Repeat("0", 64), MigrationRuntimeCandidate); err == nil || got != (MigrationRuntimeTarget{}) {
		t.Fatalf("wrong receipt accepted: %+v %v", got, err)
	}
	t.Log("migration runtime target rejected: wrong receipt")
	if err := os.WriteFile(drift, []byte("post-selection test drift"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.PrepareMigrationRuntimeTarget(ctx, id, p, receipt, MigrationRuntimeCandidate); err == nil || got != (MigrationRuntimeTarget{}) {
		t.Fatalf("changed candidate accepted: %+v %v", got, err)
	}
	if got := getTarget(MigrationRuntimeRollback); got != rollback {
		t.Fatal("candidate drift changed independent rollback target")
	}
	t.Log("migration runtime target rejected: candidate drift; explicit rollback remained valid")
	if err := os.Remove(drift); err != nil {
		t.Fatal(err)
	}
	if got := getTarget(MigrationRuntimeCandidate); got != candidate {
		t.Fatal("restored candidate target differs")
	}

	// Optional application-level acceptance uses a separately built Workspace
	// test binary. Keep the candidate cold bytes in another disposable clone
	// before the UI test launches it, then restore for independent runtime
	// acceptance. No real user data or running node is involved.
	if binary := os.Getenv("MYGO_XERJ_WORKSPACE_TEST_BINARY"); binary != "" {
		exerciseLiveWorkspaceMigration(t, ctx, binary, reopened, id, p, receipt, inputs.ToBinary, candidate, fresh)
		if got := getTarget(MigrationRuntimeCandidate); got != candidate {
			t.Fatal("Workspace fixture restore changed approved candidate")
		}
	}
	exerciseLiveMigrationCrash(t, ctx, reopened, id, p, receipt, inputs.ToBinary, inputs.FromBinary, candidate)
	// Exercise the real owned-process runtime, not a test-supplied guard.
	prepareSearch := func(choice MigrationRuntimeChoice, index string, target MigrationRuntimeTarget) *MigrationSearchActivation {
		t.Helper()
		digests := make(map[string]string)
		for name, body := range qualityCorpus() {
			digests[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
		}
		a, err := reopened.PrepareMigrationSearchActivation(ctx, id, p, receipt, choice, "fixture-workspace", map[string]TextIndexVerifier{index: {Expected: digests}})
		if err != nil || a.Target() != target {
			t.Fatalf("migration search preparation %v", err)
		}
		return a
	}
	candidateSearch := prepareSearch(MigrationRuntimeCandidate, freshIndex, candidate)
	life, cancel := context.WithCancel(ctx)
	defer cancel()
	owned, err := StartMigrationSearchRuntime(life, candidateSearch, inputs.ToBinary)
	if err != nil {
		t.Fatal(err)
	}
	defer owned.Close()
	exerciseMigrationSearchRuntime(t, owned, freshIndex, fresh, "candidate")
	// Both choices share the retained baseline lock, even if their data
	// directories differ. The independently prepared rollback cannot launch
	// while the candidate owns the runtime.
	blocked := prepareSearch(MigrationRuntimeRollback, legacyIndex, rollback)
	if r, err := StartMigrationSearchRuntime(ctx, blocked, inputs.FromBinary); r != nil || err == nil || !strings.Contains(err.Error(), "migration root lock") {
		t.Fatalf("parallel rollback admitted: %v", err)
	}
	service := owned.Service()
	cancel()
	<-owned.Done()
	if err := owned.Close(); err != nil {
		t.Fatalf("candidate cancellation shutdown: %v", err)
	}
	assertMigrationRuntimeStopped(t, owned, service, "candidate")
	assertMigrationRuntimeFenceAbsent(t, reopened, id, p, receipt)
	if got := getTarget(MigrationRuntimeRollback); got != rollback {
		t.Fatal("candidate run changed independent cold rollback target")
	}
	// A real child may start successfully yet fail catalog activation. No
	// runtime may escape, and all locks/private config must be released.
	bad := prepareSearch(MigrationRuntimeRollback, legacyPrefix+"-missing", rollback)
	if r, err := StartMigrationSearchRuntime(ctx, bad, inputs.FromBinary); r != nil || err == nil || !strings.Contains(err.Error(), "migration catalog") {
		t.Fatalf("invalid catalog activation: %v", err)
	}
	assertMigrationRuntimeFenceAbsent(t, reopened, id, p, receipt)
	// Only this disposable rollback clone may have been written by the
	// rejected launch. Restore it again from the retained cold baseline.
	if err := os.RemoveAll(p.RollbackData); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p.RollbackData, 0700); err != nil {
		t.Fatal(err)
	}
	copyMigrationSnapshot(t, p.BaselineData, p.RollbackData, id.BaselineSHA256)
	t.Log("migration supervisor: real activation failure reaped child, released locks; rollback clone restored")
	rollbackSearch := prepareSearch(MigrationRuntimeRollback, legacyIndex, rollback)
	ownedRollback, err := StartMigrationSearchRuntime(ctx, rollbackSearch, inputs.FromBinary)
	if err != nil {
		t.Fatal(err)
	}
	defer ownedRollback.Close()
	exerciseMigrationSearchRuntime(t, ownedRollback, legacyIndex, baseline, "rollback")
	rollbackService := ownedRollback.Service()
	// An unexpected exit fences even if nobody has issued another query.
	if err := ownedRollback.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	<-ownedRollback.Done()
	if err := ownedRollback.Close(); !errors.Is(err, ErrMigrationRuntimeRecoveryRequired) {
		t.Fatal("unexpected child exit acknowledged as clean owner shutdown")
	}
	assertMigrationRuntimeStopped(t, ownedRollback, rollbackService, "rollback")
	if err := reopened.CheckMigrationRuntimeFence(id, p, receipt); !errors.Is(err, ErrMigrationRuntimeRecoveryRequired) {
		t.Fatalf("abnormal child exit did not retain fence: %v", err)
	}
	if migrationTreeSHA(t, p.BaselineData) != id.BaselineSHA256 || migrationTreeSHA(t, p.Corpus) != id.CorpusSHA256 {
		t.Fatal("selected fixture launches modified the retained baseline or corpus")
	}
	assertUnchanged(terminal)
	t.Log("migration selection gates: terminal receipt persisted; explicit candidate and rollback launches matched; historical journal unchanged")
	return terminal, receipt
}

func exerciseLiveWorkspaceMigration(t *testing.T, ctx context.Context, testBinary string, j *MigrationJournal, id MigrationIdentity, p OfflineMigrationPlan, receipt, engine string, target MigrationRuntimeTarget, want migrationObservation) {
	t.Helper()
	if !filepath.IsAbs(testBinary) {
		t.Fatal("Workspace fixture test binary must be absolute")
	}
	backup := filepath.Join(t.TempDir(), "candidate-backup")
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	copyMigrationSnapshot(t, p.CandidateData, backup, target.TreeSHA256)
	expected := make(map[string]string)
	for name, body := range qualityCorpus() {
		expected[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	}
	cfg := map[string]any{
		"version": 1, "workspace": "default", "journal": j.path, "identity": id, "plan": p,
		"selection_sha256": receipt, "choice": MigrationRuntimeCandidate, "binary": engine,
		"expected": map[string]TextIndexVerifier{freshIndex: {Expected: expected}},
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "authorized-disposable-test.json")
	if err = os.WriteFile(config, raw, 0600); err != nil {
		t.Fatal(err)
	}
	hits, err := json.Marshal(want.chineseHits["mixed-quota"])
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, testBinary, "-test.run=^TestWorkspaceManagedMigrationLive$", "-test.v", "-test.timeout=2m")
	cmd.Env = append(os.Environ(), "MYGO_XERJ_WORKSPACE_MIGRATION_CONFIG="+config, "MYGO_XERJ_WORKSPACE_EXPECTED_HITS="+string(hits))
	out, err := cmd.CombinedOutput()
	t.Logf("Workspace managed fixture test output:\n%s", out)
	if err != nil || !strings.Contains(string(out), "--- PASS: TestWorkspaceManagedMigrationLive") || !strings.Contains(string(out), "workspace managed live: explicit start, exact passage, final host drain verified") {
		t.Fatalf("Workspace managed fixture: %v", err)
	}
	assertMigrationRuntimeFenceAbsent(t, j, id, p, receipt)
	for _, root := range []string{p.BaselineData, p.CandidateData} {
		lock, err := lockMigrationRoot(root)
		if err != nil {
			t.Fatal(err)
		}
		lock.Close()
	}
	// Restore only the generated fixture; baseline and corpus remain untouched.
	if err := os.RemoveAll(p.CandidateData); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p.CandidateData, 0700); err != nil {
		t.Fatal(err)
	}
	copyMigrationSnapshot(t, backup, p.CandidateData, target.TreeSHA256)
	t.Log("migration Workspace: owned candidate UI, exact ordered hits, host drain and cold fixture restore verified")
}

func exerciseMigrationSearchRuntime(t *testing.T, owned *MigrationSearchRuntime, index string, want migrationObservation, label string) {
	t.Helper()
	service := owned.Service()
	for _, q := range qualityChineseCases(index) {
		got := service.Search(context.Background(), q.query, 10)
		hits := want.chineseHits[q.id]
		state := SearchMatches
		if len(hits) == 0 {
			state = SearchEmpty
		}
		if got.State != state || !reflect.DeepEqual(got.Hits, hits) {
			t.Fatalf("%s manager query %s: state=%s got=%+v want=%+v", label, q.id, got.State, got.Hits, hits)
		}
		for _, hit := range got.Hits {
			if hit.Index != index {
				t.Fatal("manager routed outside the selected exact index")
			}
		}
	}
	t.Logf("migration manager %s: all 6 queries matched prior exact ordered results", label)
}

func assertMigrationRuntimeStopped(t *testing.T, owned *MigrationSearchRuntime, service *WorkspaceSearchService, label string) {
	t.Helper()
	for i := 0; i < 2; i++ {
		if got := service.Search(context.Background(), "GPU 配额", 10); got.State != SearchNotReady || len(got.Hits) != 0 {
			t.Fatalf("%s revoked runtime result %+v", label, got)
		}
	}
	select {
	case <-owned.childDone:
	default:
		t.Fatal("child was not reaped")
	}
	for _, path := range []string{owned.target.DataRoot} {
		lock, err := lockMigrationRoot(path)
		if err != nil {
			t.Fatal(err)
		}
		lock.Close()
	}
	t.Logf("migration supervisor %s: child reaped; retained service permanently fenced; no fallback", label)
}

func assertMigrationRuntimeFenceAbsent(t *testing.T, j *MigrationJournal, id MigrationIdentity, p OfflineMigrationPlan, receipt string) {
	t.Helper()
	if err := j.CheckMigrationRuntimeFence(id, p, receipt); err != nil {
		t.Fatalf("runtime fence leaked: %v", err)
	}
}

// Export only fixture evidence to nonexistent, caller-owned paths.
func writeMigrationFixtureArtifact(t *testing.T, env string, raw []byte) {
	t.Helper()
	path := os.Getenv(env)
	if path == "" {
		return
	}
	if !filepath.IsAbs(path) {
		t.Fatal("absolute fixture evidence output path required")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	n, writeErr := f.Write(raw)
	closeErr := f.Close()
	if n != len(raw) || writeErr != nil || closeErr != nil {
		t.Fatalf("incomplete evidence export: %d/%d %v %v", n, len(raw), writeErr, closeErr)
	}
}

func readMigrationFixtureArtifact(t *testing.T, env string, limit int) []byte {
	t.Helper()
	path := os.Getenv(env)
	if !filepath.IsAbs(path) {
		t.Fatal("absolute fixture evidence input path required")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatal("fixture evidence must be a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		t.Fatal("fixture evidence identity changed")
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// These tests run in a separate go test process after the rehearsal roots
// have been removed; expected digests come from the prior live test log.
func TestMigrationReviewBundleArtifactLive(t *testing.T) {
	anchor := os.Getenv("MYGO_XERJ_EXPECTED_REVIEW_SHA256")
	if anchor == "" {
		t.Skip("requires exported fixture evidence and independent review digest")
	}
	raw := readMigrationFixtureArtifact(t, "MYGO_XERJ_REVIEW_OUTPUT", maxMigrationReviewBundleBytes)
	review, err := VerifyMigrationReviewBundle(raw, anchor)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("offline migration artifact verified: review_sha256=%s journal_sha256=%s candidate_sha256=%s revision=%d (historical review only)", review.ReviewSHA256, review.JournalSHA256, review.CandidateSHA256, review.Revision)
}

func TestMigrationSelectionArtifactLive(t *testing.T) {
	anchor := os.Getenv("MYGO_XERJ_EXPECTED_SELECTION_SHA256")
	if anchor == "" {
		t.Skip("requires exported fixture selection and independent selection digest")
	}
	bundle := readMigrationFixtureArtifact(t, "MYGO_XERJ_REVIEW_OUTPUT", maxMigrationReviewBundleBytes)
	review, err := VerifyMigrationReviewBundle(bundle, os.Getenv("MYGO_XERJ_EXPECTED_REVIEW_SHA256"))
	if err != nil {
		t.Fatal(err)
	}
	raw := readMigrationFixtureArtifact(t, "MYGO_XERJ_SELECTION_OUTPUT", maxMigrationJournalBytes)
	selected, err := VerifyMigrationSelectionRecord(raw, anchor, review)
	if err != nil {
		t.Fatal(err)
	}
	if selected.Reviewer != "synthetic-fixture-reviewer" {
		t.Fatal("expected synthetic fixture reviewer")
	}
	t.Logf("offline selection artifact verified: selection_sha256=%s review_sha256=%s revision=7 (historical fixture only)", anchor, review.ReviewSHA256)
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
	queries []migrationQueryResult
	// Comparing actual ordered hit lists across engine restart and rollback
	// also verifies passage content and citations, not merely hit counters.
	chineseHits map[string][]Hit
	longHits    []Hit
	longRank    int
	sources     map[string]migrationSourceIdentity
}

func migrationCandidateGate(o migrationObservation, baseline map[string]migrationSourceIdentity) error {
	return checkPinnedMigrationQuality(migrationQualityEvidence{
		Bigram: o.bigram, Queries: o.queries, LongRank: o.longRank,
		LongHits: len(o.longHits), Sources: o.sources,
	}, baseline)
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
		o.queries = append(o.queries, migrationQueryResult{ID: q.id, Rank: rank, Hits: len(hits)})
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
	digest, err := FingerprintOfflineMigrationTree(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	return digest
}

func copyMigrationSnapshot(t *testing.T, source, destination, expectedSHA string) {
	t.Helper()
	got, err := CopyOfflineMigrationSnapshot(context.Background(), source, destination, expectedSHA)
	if err != nil {
		t.Fatal(err)
	}
	if got != expectedSHA || migrationTreeSHA(t, destination) != expectedSHA {
		t.Fatal("snapshot copy content mismatch")
	}
}
