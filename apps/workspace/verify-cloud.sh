#!/usr/bin/env bash
# Run from a checked-out MyGo repository on the authorized cloud development host.
set -euo pipefail
repo=$(git rev-parse --show-toplevel)
cd "$repo"
if [[ ! -f apps/workspace/core/workspace.go || ! -f go.mod ]]; then
  echo 'Not a MyGo Workspace checkout' >&2
  exit 2
fi
out=$(mktemp -d "${TMPDIR:-/tmp}/mygo-verify.XXXXXXXX")
echo "Evidence directory: $out"
# Wait for the evidence writer and propagate failure from either side.
(
  set -euo pipefail
  trap 'rc=$?; echo "Check commands exit=$rc; evidence=$out"' EXIT
  export GOTOOLCHAIN=local
  printf 'Commit: '; git rev-parse HEAD
  printf 'Toolchain: '; go version
  required=$(awk '$1=="go" {print $2; exit}' go.mod)
  printf 'Required toolchain: go%s\n' "$required"
  if [[ -z $required || $(go env GOVERSION) != "go$required" ]]; then
    echo 'FAIL: release verification requires the exact module Go version.' >&2
    exit 2
  fi
  status=$(git status --porcelain --untracked-files=all)
  if [[ -n $status ]]; then
    echo 'FAIL: use a clean checkout; evidence must be attributable to HEAD.' >&2
    exit 2
  fi
  go mod download
  go mod verify
  go test -count=1 ./apps/workspace/...
  go test -race -count=1 ./apps/workspace/core ./apps/workspace/adapters/system ./apps/workspace/adapters/model
  go vet ./apps/workspace/...
  go build ./...
  CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./apps/workspace/adapters/system
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./apps/workspace/adapters/system
  go build -o "$out/mygo-workspace" ./apps/workspace/cmd/mygo
  if [[ ${MYGO_FULL_TEST:-0} == 1 ]]; then
    go test -count=1 ./...
  fi
  printf 'Built binary: %s\n' "$out/mygo-workspace"
  echo 'Build and selected automated checks completed. Native desktop/WebView/PTY smoke tests are NOT included.'
) 2>&1 | tee "$out/verify.log"
echo 'PASS: checks completed and evidence log written.'
