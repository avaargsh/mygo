#!/usr/bin/env bash
set -euo pipefail
expected_sha=${EXPECTED_SHA:?EXPECTED_SHA must be set}
case "${GITHUB_REF:?GITHUB_REF must be set}" in
  refs/heads/fix/workspace-model-endpoint-port|refs/heads/ci/mygo-real-model-diagnostics-20261204)
    ;;
  *)
    echo "unexpected real-model candidate ref: $GITHUB_REF" >&2
    exit 1
    ;;
esac
actual_sha=$(git rev-parse HEAD)
if [[ "$actual_sha" != "$expected_sha" ]]; then
  echo "candidate SHA mismatch: expected $expected_sha, got $actual_sha" >&2
  exit 1
fi
printf 'commit=%s\ntree=%s\n' "$actual_sha" "$(git rev-parse 'HEAD^{tree}')"
