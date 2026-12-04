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
expected_sha=$(git -C "$repo" rev-parse HEAD)
(
  cd "$repo"
  for ref in \
    refs/heads/fix/workspace-model-endpoint-port \
    refs/heads/ci/mygo-real-model-diagnostics-20261204; do
    EXPECTED_SHA="$expected_sha" GITHUB_REF="$ref" \
      bash "$root/verify-real-model-candidate.sh" >/dev/null
  done
  if EXPECTED_SHA="$expected_sha" GITHUB_REF=refs/heads/untrusted-branch \
      bash "$root/verify-real-model-candidate.sh" >/dev/null 2>&1; then
    echo 'FAIL: untrusted ref was accepted' >&2
    exit 1
  fi
  if EXPECTED_SHA=0000000000000000000000000000000000000000 \
      GITHUB_REF=refs/heads/fix/workspace-model-endpoint-port \
      bash "$root/verify-real-model-candidate.sh" >/dev/null 2>&1; then
    echo 'FAIL: mismatched candidate SHA was accepted' >&2
    exit 1
  fi
)
printf 'PASS: both candidate refs accepted; untrusted ref and mismatched SHA rejected\n'
