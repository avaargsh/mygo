#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir -p "$tmp/source" "$tmp/destination"
printf 'xerj diagnostic auth=do-not-copy-secret\n' > "$tmp/source/xerj.log"
printf 'llama diagnostic key=do-not-copy-secret\n' > "$tmp/source/llama.log"
printf 'do-not-copy-secret\n' > "$tmp/source/key"
printf 'synthetic corpus\n' > "$tmp/source/corpus.md"
bash "$root/preserve-smoke-service-logs.sh" "$tmp/source" "$tmp/destination"
printf 'xerj diagnostic auth=[REDACTED]\n' > "$tmp/expected-xerj.log"
printf 'llama diagnostic key=[REDACTED]\n' > "$tmp/expected-llama.log"
cmp "$tmp/expected-xerj.log" "$tmp/destination/xerj.log"
cmp "$tmp/expected-llama.log" "$tmp/destination/llama.log"
if grep -Fq 'do-not-copy-secret' "$tmp/destination/xerj.log" "$tmp/destination/llama.log"; then
  echo 'FAIL: generated key leaked into preserved logs' >&2
  exit 1
fi
test ! -e "$tmp/destination/key"
test ! -e "$tmp/destination/corpus.md"
test "$(stat -c '%a' "$tmp/destination")" = 700
test "$(stat -c '%a' "$tmp/destination/xerj.log")" = 600
test "$(stat -c '%a' "$tmp/destination/llama.log")" = 600
mkdir -p "$tmp/source-symlink" "$tmp/destination-symlink"
ln -s "$tmp/source/key" "$tmp/source-symlink/xerj.log"
bash "$root/preserve-smoke-service-logs.sh" "$tmp/source-symlink" "$tmp/destination-symlink"
test ! -e "$tmp/destination-symlink/xerj.log"
# If the fixture key cannot be read as a regular non-symlink file, fail closed.
mkdir -p "$tmp/source-keylink" "$tmp/destination-keylink"
printf 'service echoed secret=do-not-copy-secret\n' > "$tmp/source-keylink/xerj.log"
ln -s "$tmp/source/key" "$tmp/source-keylink/key"
if bash "$root/preserve-smoke-service-logs.sh" "$tmp/source-keylink" "$tmp/destination-keylink"; then
  echo 'FAIL: logs were preserved without a trustworthy fixture key' >&2
  exit 1
fi
test ! -e "$tmp/destination-keylink/xerj.log"
# Destination hardlinks must not truncate or overwrite files outside the private evidence directory.
mkdir -p "$tmp/source-hardlink" "$tmp/destination-hardlink"
printf 'hardlink source log\n' > "$tmp/source-hardlink/xerj.log"
printf 'do-not-copy-secret\n' > "$tmp/source-hardlink/key"
printf 'DO NOT MUTATE THIS FILE\n' > "$tmp/victim"
ln "$tmp/victim" "$tmp/destination-hardlink/xerj.log"
if bash "$root/preserve-smoke-service-logs.sh" "$tmp/source-hardlink" "$tmp/destination-hardlink"; then
  echo 'FAIL: existing destination hardlink was silently overwritten' >&2
  exit 1
fi
test "$(cat "$tmp/victim")" = 'DO NOT MUTATE THIS FILE'
# A destination directory symlink must not redirect diagnostics or chmod its target.
mkdir -p "$tmp/source-dirlink" "$tmp/outside"
printf 'outside must remain private\n' > "$tmp/outside/marker"
chmod 755 "$tmp/outside"
ln -s "$tmp/outside" "$tmp/destination-dirlink"
if bash "$root/preserve-smoke-service-logs.sh" "$tmp/source-dirlink" "$tmp/destination-dirlink"; then
  echo 'FAIL: destination directory symlink was accepted' >&2
  exit 1
fi
test "$(stat -c '%a' "$tmp/outside")" = 755
test ! -e "$tmp/outside/xerj.log"
# A symlink in an existing parent component must not redirect mkdir -p.
mkdir -p "$tmp/source-parentlink" "$tmp/outside-parent"
chmod 755 "$tmp/outside-parent"
ln -s "$tmp/outside-parent" "$tmp/parent-link"
if bash "$root/preserve-smoke-service-logs.sh" "$tmp/source-parentlink" "$tmp/parent-link/evidence"; then
  echo 'FAIL: symlinked destination parent was accepted' >&2
  exit 1
fi
test "$(stat -c '%a' "$tmp/outside-parent")" = 755
test ! -e "$tmp/outside-parent/evidence"
# Missing non-symlink parents are still created with private permissions.
mkdir -p "$tmp/source-nested"
printf 'nested diagnostic key=do-not-copy-secret\n' > "$tmp/source-nested/xerj.log"
printf 'do-not-copy-secret\n' > "$tmp/source-nested/key"
bash "$root/preserve-smoke-service-logs.sh" "$tmp/source-nested" "$tmp/new-parent/evidence"
test "$(stat -c '%a' "$tmp/new-parent/evidence")" = 700
grep -Fq 'key=[REDACTED]' "$tmp/new-parent/evidence/xerj.log"
printf 'PASS: allowlisted logs preserved; key redacted; corpus and symlink logs excluded; permissions restricted; destination links rejected\n'
