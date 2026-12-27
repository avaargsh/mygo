#!/usr/bin/env bash
# Disposable, offline A/B and migration acceptance using two already downloaded releases.
# Do not pass a user corpus or connect to an existing XERJ service.
set -euo pipefail
if [[ $# != 2 && $# != 3 && $# != 4 ]]; then
  echo 'Usage: bash plugins/xerj/smoke-retrieval-quality-linux.sh RC103_TAR_GZ RC105_TAR_GZ [ABSENT_REVIEW_OUTPUT [ABSENT_SELECTION_OUTPUT]]' >&2
  exit 2
fi
old=$(realpath "$1")
candidate=$(realpath "$2")
cd "$(dirname "$0")/../.."
test "$(uname -s)" = Linux
test "$(uname -m)" = x86_64
export GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=1
test "$(go env GOVERSION)" = go1.27.4
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
bundle=${3:-$tmp/migration-review.json}
selection=${4:-$tmp/migration-selection.json}
[[ "$bundle" = /* && ! -e "$bundle" && ! -L "$bundle" &&
   "$selection" = /* && ! -e "$selection" && ! -L "$selection" &&
   "$bundle" != "$selection" ]]
printf '%s  %s\n' \
  cfb2b680ef0f8528c873a5056d4e1e6842b0a53b30d3ee5282dc7cb6d9dbe78b "$old" \
  52917124e506d9d25eaa0d8386c094f18a599fdd29a17b8c7c0bb2dd9ba21144 "$candidate" | sha256sum -c -
extract() {
  local entry
  entry=$(tar -tzf "$1" | grep -Ex '(\./)?([^/]+/)?xerj')
  test "$(printf '%s\n' "$entry" | wc -l)" = 1
  tar -xOzf "$1" "$entry" > "$2"
  chmod 700 "$2"
}
extract "$old" "$tmp/xerj103"
extract "$candidate" "$tmp/xerj105"
# Build the Workspace fixture test from the same candidate source tree.
go test -race -c -o "$tmp/workspace-test" ./apps/workspace/cmd/mygo
# Build the actual Workspace main entrypoint for headless command acceptance.
CGO_ENABLED=0 go build -o "$tmp/workspace" ./apps/workspace/cmd/mygo
# Go test independently verifies the extracted binary digests and versions.
MYGO_XERJ_WORKSPACE_BINARY="$tmp/workspace" MYGO_XERJ_WORKSPACE_TEST_BINARY="$tmp/workspace-test" MYGO_XERJ_QUALITY=1 MYGO_XERJ_RC103="$tmp/xerj103" MYGO_XERJ_RC105="$tmp/xerj105" MYGO_XERJ_REVIEW_OUTPUT="$bundle" MYGO_XERJ_SELECTION_OUTPUT="$selection" \
  go test -json -race -count=1 -timeout=8m -run '^Test(QualityRank|QualitySummary|QualityProcessIdentity|QualityListenerInodeRejectsAmbiguity|RetrievalQualityLive|MigrationInventoryRejectsDrift|MigrationCandidateGateRejectsQuality|PinnedMigrationQualityAcceptsCompleteEvidence|PinnedMigrationQualityRejectsLegacyAnalyzer|RetrievalMigrationLive|OpenSelectedMigrationJournalReadOnly|MigrationSupervisorRejectsBeforeLaunch|MigrationLoopbackPortRejectsCompanionCollision|MigrationLoopbackPortExhausted|MigrationLoopbackPortCanceled|MigrationCrashFenceRecovery|MigrationProcessStartIdentity|MigrationSearchActivationAndGuardedQueries|MigrationSearchActivationRejectsUnsafeInputs|MigrationSearchRuntimeLossDiscardsAndFences|VerifierMigrationWholeSectionLineRange)$' ./plugins/xerj | tee "$tmp/quality.jsonl"
python3 apps/workspace/check-required-go-tests.py "$tmp/quality.jsonl" \
  github.com/egoist/mygo/plugins/xerj::TestQualityRank \
  github.com/egoist/mygo/plugins/xerj::TestQualitySummary \
  github.com/egoist/mygo/plugins/xerj::TestQualityProcessIdentity \
  github.com/egoist/mygo/plugins/xerj::TestQualityListenerInodeRejectsAmbiguity \
  github.com/egoist/mygo/plugins/xerj::TestRetrievalQualityLive \
  github.com/egoist/mygo/plugins/xerj::TestMigrationInventoryRejectsDrift \
  github.com/egoist/mygo/plugins/xerj::TestMigrationCandidateGateRejectsQuality \
  github.com/egoist/mygo/plugins/xerj::TestPinnedMigrationQualityAcceptsCompleteEvidence \
  github.com/egoist/mygo/plugins/xerj::TestPinnedMigrationQualityRejectsLegacyAnalyzer \
  github.com/egoist/mygo/plugins/xerj::TestRetrievalMigrationLive \
  github.com/egoist/mygo/plugins/xerj::TestOpenSelectedMigrationJournalReadOnly \
  github.com/egoist/mygo/plugins/xerj::TestMigrationSupervisorRejectsBeforeLaunch \
  github.com/egoist/mygo/plugins/xerj::TestMigrationLoopbackPortRejectsCompanionCollision \
  github.com/egoist/mygo/plugins/xerj::TestMigrationLoopbackPortRejectsCompanionCollision/occupied-plus-1 \
  github.com/egoist/mygo/plugins/xerj::TestMigrationLoopbackPortRejectsCompanionCollision/occupied-plus-2 \
  github.com/egoist/mygo/plugins/xerj::TestMigrationLoopbackPortExhausted \
  github.com/egoist/mygo/plugins/xerj::TestMigrationLoopbackPortCanceled \
  github.com/egoist/mygo/plugins/xerj::TestMigrationCrashFenceRecovery \
  github.com/egoist/mygo/plugins/xerj::TestMigrationProcessStartIdentity \
  github.com/egoist/mygo/plugins/xerj::TestMigrationSearchActivationAndGuardedQueries \
  github.com/egoist/mygo/plugins/xerj::TestMigrationSearchActivationRejectsUnsafeInputs \
  github.com/egoist/mygo/plugins/xerj::TestMigrationSearchRuntimeLossDiscardsAndFences \
  github.com/egoist/mygo/plugins/xerj::TestVerifierMigrationWholeSectionLineRange

# Independently retain the digest emitted by the successful live test. The
# artifact verifier must not derive its expected digest from the bundle.
grep -Fq 'migration Workspace: owned candidate UI, exact ordered hits, host drain and cold fixture restore verified' "$tmp/quality.jsonl"
grep -Fq 'migration crash fence: SIGKILL owner and child, opposite blocked, exact cold recovery verified' "$tmp/quality.jsonl"
grep -Fq 'migration Workspace recovery CLI: 6 refusals, exact cold reconciliation, no launch verified' "$tmp/quality.jsonl"
anchors=$(python3 - "$tmp/quality.jsonl" <<'PYCODE'
import json
import re
import sys

reviews = []
selections = []
with open(sys.argv[1], encoding="utf-8") as log:
    for line in log:
        event = json.loads(line)
        if (event.get("Action") == "output"
                and event.get("Package") == "github.com/egoist/mygo/plugins/xerj"
                and event.get("Test") == "TestRetrievalMigrationLive"):
            match = re.fullmatch(r"\s*retrieval_migration_linux_test\.go:\d+: migration review sha256=([0-9a-f]{64}) candidate_sha256=[0-9a-f]{64} revision=6 \(not approval\)\s*", event.get("Output", ""))
            if match:
                reviews.append(match.group(1))
            match = re.fullmatch(r"\s*retrieval_migration_linux_test\.go:\d+: migration selection sha256=([0-9a-f]{64}) review_sha256=([0-9a-f]{64}) revision=7 \(synthetic fixture only\)\s*", event.get("Output", ""))
            if match:
                selections.append(match.groups())
if len(reviews) != 1 or len(selections) != 1 or selections[0][1] != reviews[0]:
    raise SystemExit("expected one successful live review and matching selection digest")
print(reviews[0], selections[0][0])
PYCODE
)
read -r anchor selection_anchor <<< "$anchors"
MYGO_XERJ_REVIEW_OUTPUT="$bundle" MYGO_XERJ_EXPECTED_REVIEW_SHA256="$anchor" \
MYGO_XERJ_SELECTION_OUTPUT="$selection" MYGO_XERJ_EXPECTED_SELECTION_SHA256="$selection_anchor" \
  go test -json -race -count=1 -run '^Test(MigrationReviewBundleArtifactLive|MigrationSelectionArtifactLive)$' ./plugins/xerj | tee "$tmp/review.jsonl"
python3 apps/workspace/check-required-go-tests.py "$tmp/review.jsonl" \
  github.com/egoist/mygo/plugins/xerj::TestMigrationReviewBundleArtifactLive \
  github.com/egoist/mygo/plugins/xerj::TestMigrationSelectionArtifactLive
printf 'migration_review_sha256=%s\nmigration_selection_sha256=%s\n' "$anchor" "$selection_anchor"
sha256sum "$bundle" "$selection"
