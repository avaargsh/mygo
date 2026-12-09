#!/usr/bin/env bash
# Exercise verifier preflight and failure propagation without running real Go.
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/verify-cloud.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/bin" "$tmp/repo/apps/workspace/core" "$tmp/evidence"
cat > "$tmp/bin/go" <<'GO'
#!/usr/bin/env bash
case "$*" in
  version) echo "go version ${FAKE_GO_VERSION:-go1.27.4} linux/amd64" ;;
  'env GOVERSION') echo "${FAKE_GO_VERSION:-go1.27.4}" ;;
  *) printf '%s\n' "$*" >> "$CALLS"
     if [[ "$*" == "${FAKE_GO_FAIL:-}" ]]; then exit 19; fi ;;
esac
GO
chmod +x "$tmp/bin/go"
export PATH="$tmp/bin:$PATH" TMPDIR="$tmp/evidence" CALLS="$tmp/calls"
cd "$tmp/repo"
git init -q
touch apps/workspace/core/workspace.go
printf 'module example.test\n\ngo 1.27.4\n' > go.mod
git add .
git -c user.name=Test -c user.email=test@example.invalid commit -qm fixture
check() {
  local name=$1 expected=$2 rc=0
  : > "$CALLS"
  bash "$script" > "$tmp/output" 2>&1 || rc=$?
  if [[ $expected == reject ]]; then
    [[ $rc != 0 && ! -s $CALLS ]] || { echo "FAIL: $name (exit=$rc, expected preflight rejection)"; return 1; }
  else
    [[ $rc == 0 && -s $CALLS ]] || { echo "FAIL: $name (exit=$rc)"; return 1; }
  fi
  echo "PASS: $name"
}
failures=0
check clean accept || failures=$((failures+1))
printf '\n// changed\n' >> apps/workspace/core/workspace.go
check tracked-dirty reject || failures=$((failures+1))
git restore apps/workspace/core/workspace.go
touch apps/workspace/core/untracked.go
check untracked-dirty reject || failures=$((failures+1))
rm apps/workspace/core/untracked.go
export FAKE_GO_VERSION=go1.27.5
check wrong-toolchain reject || failures=$((failures+1))
unset FAKE_GO_VERSION
export FAKE_GO_FAIL='mod verify'
rc=0
: > "$CALLS"
bash "$script" > "$tmp/output" 2>&1 || rc=$?
if [[ $rc == 19 ]] && ! grep -q '^test ' "$CALLS"; then
  echo 'PASS: build-command failure stops verification'
else
  echo "FAIL: build-command failure (exit=$rc)"
  failures=$((failures+1))
fi
unset FAKE_GO_FAIL
cat > "$tmp/bin/tee" <<'TEE'
#!/usr/bin/env bash
cat >/dev/null
exit 23
TEE
chmod +x "$tmp/bin/tee"
rc=0
bash "$script" > "$tmp/output" 2>&1 || rc=$?
if [[ $rc == 23 ]] && ! grep -q "^PASS:" "$tmp/output"; then
  echo 'PASS: evidence log failure rejects verification'
else
  echo "FAIL: evidence log failure (exit=$rc)"
  failures=$((failures+1))
fi
[[ $failures == 0 ]]
