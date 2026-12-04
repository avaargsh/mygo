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
printf 'PASS: allowlisted logs preserved; key redacted; corpus and symlink logs excluded; permissions restricted\n'
