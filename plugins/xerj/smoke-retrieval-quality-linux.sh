#!/usr/bin/env bash
# Disposable, offline A/B and migration acceptance using two already downloaded releases.
# Do not pass a user corpus or connect to an existing XERJ service.
set -euo pipefail
if [[ $# != 2 ]]; then
  echo 'Usage: bash plugins/xerj/smoke-retrieval-quality-linux.sh RC103_TAR_GZ RC105_TAR_GZ' >&2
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
# Go test independently verifies the extracted binary digests and versions.
MYGO_XERJ_QUALITY=1 MYGO_XERJ_RC103="$tmp/xerj103" MYGO_XERJ_RC105="$tmp/xerj105" \
  go test -json -race -count=1 -timeout=8m -run '^Test(QualityRank|QualitySummary|QualityProcessIdentity|QualityListenerInodeRejectsAmbiguity|RetrievalQualityLive|MigrationInventoryRejectsDrift|MigrationCandidateGateRejectsQuality|PinnedMigrationQualityAcceptsCompleteEvidence|PinnedMigrationQualityRejectsLegacyAnalyzer|RetrievalMigrationLive)$' ./plugins/xerj | tee "$tmp/quality.jsonl"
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
  github.com/egoist/mygo/plugins/xerj::TestRetrievalMigrationLive
