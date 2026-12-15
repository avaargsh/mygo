#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
repo="$tmp/repo"
mkdir -p "$repo"
git -C "$repo" init -q
git -C "$repo" config user.name "MyGo CI Test"
git -C "$repo" config user.email "mygo-ci-test@example.invalid"
printf 'candidate fixture\n' > "$repo/candidate.txt"
git -C "$repo" add candidate.txt
git -C "$repo" commit -qm "test fixture"
(
  cd "$repo"
  guard="$root/verify-real-model-candidate.sh"
  base=$(git rev-parse HEAD)
  zero=0000000000000000000000000000000000000000
  export GITHUB_REPOSITORY=fixture/mygo
  export GITHUB_BASE_REF=ci/mygo-real-model-diagnostics-20261204
  export GITHUB_HEAD_REF=feat/workspace-provider-inference-check-stacked-20261204
  export EXPECTED_HEAD_REPOSITORY="$GITHUB_REPOSITORY"
  export EXPECTED_BASE="$base"
  export GITHUB_EVENT_NAME=workflow_dispatch
  for ref in \
    refs/heads/fix/workspace-model-endpoint-port \
    refs/heads/ci/mygo-real-model-diagnostics-20261204 \
    refs/heads/feat/xerj-offline-migration-preflight-20261207 \
    refs/heads/fix/go-evidence-lifecycle-20261207; do
    EXPECTED_SHA="$base" GITHUB_REF="$ref" bash "$guard" >/dev/null
  done
  EXPECTED_SHA="$base" GITHUB_REF=refs/heads/ci/mygo-real-model-diagnostics-20261204 \
    GITHUB_EVENT_NAME=push bash "$guard" >/dev/null

  reject() {
    local description=$1; shift
    if env "$@" bash "$guard" >/dev/null 2>&1; then
      echo "FAIL: $description was accepted" >&2
      exit 1
    fi
  }
  export EXPECTED_SHA="$base" GITHUB_REF=refs/heads/ci/mygo-real-model-diagnostics-20261204
  reject 'untrusted ref' GITHUB_REF=refs/heads/untrusted-branch
  reject 'mismatched candidate SHA' EXPECTED_SHA="$zero"
  reject 'unsupported event' GITHUB_EVENT_NAME=pull_request_target
  reject 'push on manual-only branch' GITHUB_EVENT_NAME=push GITHUB_REF=refs/heads/fix/workspace-model-endpoint-port
  reject 'evidence push not authorized' GITHUB_EVENT_NAME=push GITHUB_REF=refs/heads/fix/go-evidence-lifecycle-20261207
  reject 'evidence manual wrong SHA' GITHUB_REF=refs/heads/fix/go-evidence-lifecycle-20261207 EXPECTED_SHA="$zero"
  reject 'similar evidence ref not authorized' GITHUB_REF=refs/heads/fix/go-evidence-lifecycle-20261207-other

  # Create an actual two-parent merge commit, as GitHub does for the stacked PR.
  git switch -qc feature
  printf 'stacked changes\n' > feature.txt
  git add feature.txt
  git commit -qm "stacked changes"
  export EXPECTED_HEAD=$(git rev-parse HEAD)
  git switch -q --detach "$base"
  git merge -q --no-ff -m "test synthetic merge" "$EXPECTED_HEAD"
  export EXPECTED_SHA=$(git rev-parse HEAD)
  export GITHUB_EVENT_NAME=pull_request GITHUB_REF=refs/pull/36/merge
  bash "$guard" >/dev/null
  reject 'fork PR' EXPECTED_HEAD_REPOSITORY=untrusted/mygo
  reject 'missing source repo' EXPECTED_HEAD_REPOSITORY=
  reject 'wrong PR base branch' GITHUB_BASE_REF=main
  reject 'wrong PR head branch' GITHUB_HEAD_REF=untrusted
  reject 'wrong PR ref' GITHUB_REF=refs/pull/36/head
  reject 'wrong base parent' EXPECTED_BASE="$zero"
  reject 'wrong head parent' EXPECTED_HEAD="$zero"
  reject 'swapped parents' EXPECTED_BASE="$EXPECTED_HEAD" EXPECTED_HEAD="$base"
  reject 'wrong synthetic merge SHA' EXPECTED_SHA="$zero"
  # The retrieval-quality candidate is a second exact pair, not a wildcard.
  export GITHUB_BASE_REF=feat/workspace-provider-inference-check-stacked-20261204
  export GITHUB_HEAD_REF=test/xerj-retrieval-quality-20261205 GITHUB_REF=refs/pull/37/merge
  bash "$guard" >/dev/null
  reject 'retrieval PR on diagnostics base' GITHUB_BASE_REF=ci/mygo-real-model-diagnostics-20261204
  reject 'provider PR on retrieval base' GITHUB_HEAD_REF=feat/workspace-provider-inference-check-stacked-20261204
  reject 'retrieval fork PR' EXPECTED_HEAD_REPOSITORY=untrusted/mygo
  reject 'retrieval wrong parent' EXPECTED_HEAD="$zero"
  reject 'retrieval direct ref' GITHUB_REF=refs/pull/37/head
  # Preserve the exact Preview PR pair after integrating upstream.
  GITHUB_BASE_REF=main GITHUB_HEAD_REF=ci/mygo-real-model-diagnostics-20261204 \
    GITHUB_REF=refs/pull/34/merge bash "$guard" >/dev/null
  reject 'Preview fork PR' GITHUB_BASE_REF=main GITHUB_HEAD_REF=ci/mygo-real-model-diagnostics-20261204 EXPECTED_HEAD_REPOSITORY=untrusted/mygo
  reject 'Preview wrong base' GITHUB_BASE_REF=other GITHUB_HEAD_REF=ci/mygo-real-model-diagnostics-20261204
  reject 'Preview wrong parent' GITHUB_BASE_REF=main GITHUB_HEAD_REF=ci/mygo-real-model-diagnostics-20261204 EXPECTED_HEAD="$zero"
  # Migration acceptance is restricted to its exact same-repository pair.
  export GITHUB_BASE_REF=feat/preview-artifact-offline-verifier-20261207
  export GITHUB_HEAD_REF=feat/xerj-offline-migration-preflight-20261207 GITHUB_REF=refs/pull/39/merge
  bash "$guard" >/dev/null
  reject 'migration wrong base' GITHUB_BASE_REF=test/xerj-retrieval-quality-20261205
  reject 'evidence PR not authorized' GITHUB_BASE_REF=feat/xerj-offline-migration-preflight-20261207 GITHUB_HEAD_REF=fix/go-evidence-lifecycle-20261207 GITHUB_REF=refs/pull/40/merge
  reject 'evidence main PR not authorized' GITHUB_BASE_REF=main GITHUB_HEAD_REF=fix/go-evidence-lifecycle-20261207 GITHUB_REF=refs/pull/40/merge
  reject 'migration wrong head' GITHUB_HEAD_REF=feat/preview-artifact-offline-verifier-20261207
  reject 'migration fork' EXPECTED_HEAD_REPOSITORY=untrusted/mygo
  reject 'migration wrong parent' EXPECTED_BASE="$zero"
  reject 'migration direct head ref' GITHUB_REF=refs/pull/39/head
  reject 'migration push not authorized' GITHUB_EVENT_NAME=push GITHUB_REF=refs/heads/feat/xerj-offline-migration-preflight-20261207
  reject 'artifact verifier manual not authorized' GITHUB_EVENT_NAME=workflow_dispatch GITHUB_REF=refs/heads/feat/preview-artifact-offline-verifier-20261207
  git switch -q --detach "$EXPECTED_HEAD"
  reject 'direct head instead of synthetic merge' EXPECTED_SHA="$EXPECTED_HEAD"
)
printf 'PASS: trusted branch and stacked PR merge candidates accepted; invalid ref, event, repo, SHA and parent combinations rejected\n'
