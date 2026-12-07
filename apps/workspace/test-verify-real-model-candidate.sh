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
  export GITHUB_BASE_REF=main
  export GITHUB_HEAD_REF=ci/mygo-real-model-diagnostics-20261204
  export EXPECTED_HEAD_REPOSITORY="$GITHUB_REPOSITORY"
  export EXPECTED_BASE="$base"
  export GITHUB_EVENT_NAME=workflow_dispatch
  for ref in \
    refs/heads/fix/workspace-model-endpoint-port \
    refs/heads/ci/mygo-real-model-diagnostics-20261204; do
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
  git switch -qc feature
  printf 'candidate changes\n' > feature.txt
  git add feature.txt
  git commit -qm "candidate changes"
  export EXPECTED_HEAD=$(git rev-parse HEAD)
  git switch -q --detach "$base"
  git merge -q --no-ff -m "test synthetic merge" "$EXPECTED_HEAD"
  export EXPECTED_SHA=$(git rev-parse HEAD)
  export GITHUB_EVENT_NAME=pull_request GITHUB_REF=refs/pull/34/merge
  bash "$guard" >/dev/null
  reject 'fork PR' EXPECTED_HEAD_REPOSITORY=untrusted/mygo
  reject 'missing source repo' EXPECTED_HEAD_REPOSITORY=
  reject 'wrong PR base' GITHUB_BASE_REF=other
  reject 'wrong PR head' GITHUB_HEAD_REF=untrusted
  reject 'wrong PR ref' GITHUB_REF=refs/pull/34/head
  reject 'wrong base parent' EXPECTED_BASE="$zero"
  reject 'wrong head parent' EXPECTED_HEAD="$zero"
  reject 'swapped parents' EXPECTED_BASE="$EXPECTED_HEAD" EXPECTED_HEAD="$base"
  reject 'wrong candidate SHA' EXPECTED_SHA="$zero"
  reject 'unsupported event' GITHUB_EVENT_NAME=pull_request_target
  git switch -q --detach "$EXPECTED_HEAD"
  reject 'direct head instead of synthetic merge' EXPECTED_SHA="$EXPECTED_HEAD"
  export EXPECTED_SHA="$base" GITHUB_EVENT_NAME=workflow_dispatch GITHUB_REF=refs/heads/ci/mygo-real-model-diagnostics-20261204
  git switch -q --detach "$base"
  reject 'untrusted ref' GITHUB_REF=refs/heads/untrusted-branch
  reject 'mismatched candidate SHA' EXPECTED_SHA="$zero"
  reject 'push on manual-only branch' GITHUB_EVENT_NAME=push GITHUB_REF=refs/heads/fix/workspace-model-endpoint-port
)
printf 'PASS: trusted branch and Preview PR merge candidates accepted; invalid ref, event, repo, SHA and parent combinations rejected\n'
