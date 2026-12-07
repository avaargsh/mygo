#!/usr/bin/env bash
set -euo pipefail
expected_sha=${EXPECTED_SHA:?EXPECTED_SHA must be set}
ref=${GITHUB_REF:?GITHUB_REF must be set}
event=${GITHUB_EVENT_NAME:?GITHUB_EVENT_NAME must be set}
diagnostics=ci/mygo-real-model-diagnostics-20261204
stacked=feat/workspace-provider-inference-check-stacked-20261204
retrieval=test/xerj-retrieval-quality-20261205
artifact=feat/preview-artifact-offline-verifier-20261207
migration=feat/xerj-offline-migration-preflight-20261207
evidence=fix/go-evidence-lifecycle-20261207

reject() {
  echo "$*" >&2
  exit 1
}
case "$event" in
  workflow_dispatch)
    case "$ref" in
      refs/heads/fix/workspace-model-endpoint-port|"refs/heads/$diagnostics"|"refs/heads/$migration"|"refs/heads/$evidence") ;;
      *) reject "unexpected manual real-model candidate ref: $ref" ;;
    esac
    ;;
  push)
    [[ "$ref" == "refs/heads/$diagnostics" ]] || reject "unexpected real-model push ref: $ref"
    ;;
  pull_request)
    [[ "$ref" =~ ^refs/pull/[1-9][0-9]*/merge$ ]] || reject "expected synthetic PR merge ref"
    [[ ( "${GITHUB_BASE_REF:-}" == "$diagnostics" && "${GITHUB_HEAD_REF:-}" == "$stacked" ) ||
       ( "${GITHUB_BASE_REF:-}" == "$stacked" && "${GITHUB_HEAD_REF:-}" == "$retrieval" ) ||
       ( "${GITHUB_BASE_REF:-}" == "$artifact" && "${GITHUB_HEAD_REF:-}" == "$migration" ) ||
       ( "${GITHUB_BASE_REF:-}" == main && "${GITHUB_HEAD_REF:-}" == "$diagnostics" ) ]] ||
      reject "unexpected stacked real-model PR branches"
    [[ -n "${GITHUB_REPOSITORY:-}" && "${EXPECTED_HEAD_REPOSITORY:-}" == "$GITHUB_REPOSITORY" ]] ||
      reject "real-model PR must originate from the same repository"
    ;;
  *) reject "unexpected real-model event: $event" ;;
esac

actual_sha=$(git rev-parse HEAD)
[[ "$actual_sha" == "$expected_sha" ]] || reject "candidate SHA mismatch: expected $expected_sha, got $actual_sha"
if [[ "$event" == pull_request ]]; then
  base=${EXPECTED_BASE:?EXPECTED_BASE must be set for pull_request}
  head=${EXPECTED_HEAD:?EXPECTED_HEAD must be set for pull_request}
  [[ "$(git show -s --format=%P HEAD)" == "$base $head" ]] ||
    reject "synthetic merge parents do not match the event base and head"
  printf 'base=%s\nhead=%s\n' "$base" "$head"
fi
printf 'commit=%s\ntree=%s\n' "$actual_sha" "$(git rev-parse 'HEAD^{tree}')"
