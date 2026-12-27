#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")" && pwd)
manifest() { bash "$root/xerj-snapshot-manifest-linux.sh" "$1"; }
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir -p "$tmp/source/empty" "$tmp/copy" "$tmp/empty"
printf 'baseline' > "$tmp/source/data"
printf 'unicode and newline' > "$tmp/source/"$'冷却\nfile'
manifest "$tmp/source" > "$tmp/approved"
cp -a "$tmp/source/." "$tmp/copy/"
manifest "$tmp/copy" > "$tmp/observed"
cmp "$tmp/approved" "$tmp/observed"
changed() {
  manifest "$tmp/copy" > "$tmp/observed"
  if cmp -s "$tmp/approved" "$tmp/observed"; then
    echo "FAIL: $1 did not change snapshot manifest" >&2
    exit 1
  fi
  printf 'PASS: %s changes manifest\n' "$1"
}
rejected() {
  if manifest "$1" > "$tmp/observed"; then
    echo "FAIL: $2 accepted" >&2
    exit 1
  fi
  test ! -s "$tmp/observed"
  printf 'PASS: %s rejected\n' "$2"
}
printf 'changed' > "$tmp/copy/data"
changed 'file bytes'
printf 'baseline' > "$tmp/copy/data"
mv "$tmp/copy/data" "$tmp/copy/renamed"
changed 'file name'
mv "$tmp/copy/renamed" "$tmp/copy/data"
mkdir "$tmp/copy/new-empty"
changed 'added empty directory'
rmdir "$tmp/copy/new-empty" "$tmp/copy/empty"
changed 'removed empty directory'
mkdir "$tmp/copy/empty"
manifest "$tmp/copy" > "$tmp/observed"
cmp "$tmp/approved" "$tmp/observed"
ln -s "$tmp/source/data" "$tmp/copy/link"
rejected "$tmp/copy" 'external file symlink'
rm "$tmp/copy/link"
ln -s "$tmp/source" "$tmp/copy/link"
rejected "$tmp/copy" 'directory symlink'
rm "$tmp/copy/link"
ln -s "$tmp/missing" "$tmp/copy/link"
rejected "$tmp/copy" 'dangling symlink'
rm "$tmp/copy/link"
mkfifo "$tmp/copy/fifo"
rejected "$tmp/copy" 'FIFO'
rm "$tmp/copy/fifo"
ln "$tmp/source/data" "$tmp/copy/hardlink"
rejected "$tmp/copy" 'cross-root hardlink'
rm "$tmp/copy/hardlink"
ln -s "$tmp/source" "$tmp/root-link"
rejected "$tmp/root-link" 'symlink root'
rejected "$tmp/root-link/" 'symlink root with trailing slash'
rejected "$tmp/root-link/." 'symlink root with dot component'
mkdir -p "$tmp/alias-parent/realchild" "$tmp/alias-parent/payload" "$tmp/alias-parent/empty"
printf 'payload' > "$tmp/alias-parent/payload/data"
ln -s "$tmp/alias-parent/realchild" "$tmp/alias-parent/link"
rejected "$tmp/alias-parent/link/../payload" 'symlink hidden by parent traversal'
rejected "$tmp/source/." 'noncanonical root'
rejected "$tmp/empty" 'empty tree'
manifest "$tmp/source" > "$tmp/observed"
cmp "$tmp/approved" "$tmp/observed"
mv "$tmp/copy" "$tmp/"$'root\n'
manifest "$tmp/"$'root\n' > "$tmp/observed"
cmp "$tmp/approved" "$tmp/observed"
echo 'PASS: exact copies match, unusual names are supported, original bytes unchanged'

copy_snapshot() { bash "$root/copy-xerj-snapshot-linux.sh" "$1" "$2" "$3"; }
copy_rejected() {
  local source="$1" destination="$2" approval="$3" label="$4"
  if copy_snapshot "$source" "$destination" "$approval"; then
    echo "FAIL: $label accepted" >&2
    exit 1
  fi
  printf 'PASS: %s rejected\n' "$label"
}
mkdir "$tmp/verified" "$tmp/changed" "$tmp/dirty" "$tmp/empty-target"
copy_snapshot "$tmp/source" "$tmp/verified" "$tmp/approved"
manifest "$tmp/verified" > "$tmp/observed"
cmp "$tmp/approved" "$tmp/observed"
cp -a "$tmp/source/." "$tmp/changed/"
printf 'stale' >> "$tmp/changed/data"
copy_rejected "$tmp/changed" "$tmp/empty-target" "$tmp/approved" 'stale source before copying'
test -z "$(find "$tmp/empty-target" -mindepth 1 -print -quit)"
printf 'do not overwrite' > "$tmp/dirty/sentinel"
copy_rejected "$tmp/source" "$tmp/dirty" "$tmp/approved" 'nonempty destination'
test "$(cat "$tmp/dirty/sentinel")" = 'do not overwrite'
ln -s "$tmp/empty-target" "$tmp/destination-link"
copy_rejected "$tmp/source" "$tmp/destination-link/" "$tmp/approved" 'linked destination'
test -z "$(find "$tmp/empty-target" -mindepth 1 -print -quit)"
copy_rejected "$tmp/source" "$tmp/alias-parent/link/../empty" "$tmp/approved" 'linked destination hidden by parent traversal'
test -z "$(find "$tmp/alias-parent/empty" -mindepth 1 -print -quit)"
copy_rejected "$tmp/source" "$tmp/source/empty" "$tmp/approved" 'overlapping destination'
test -z "$(find "$tmp/source/empty" -mindepth 1 -print -quit)"

# Test-only fault injection delegates to the real cp, then mutates the
# disposable source or target before the post-copy checks run.
mkdir "$tmp/fault-bin"
real_cp=$(command -v cp)
cat > "$tmp/fault-bin/cp" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
"$REAL_CP" "$@"
case "$COPY_FAULT" in
  source) printf 'fault' >> "$3/data" ;;
  target) printf 'fault' >> "$4/data" ;;
  *) exit 99 ;;
esac
SH
chmod 700 "$tmp/fault-bin/cp"
for fault in source target; do
  mkdir "$tmp/fault-$fault-source" "$tmp/fault-$fault-target"
  cp -a "$tmp/source/." "$tmp/fault-$fault-source/"
  PATH="$tmp/fault-bin:$PATH" REAL_CP="$real_cp" COPY_FAULT="$fault" \
    copy_rejected "$tmp/fault-$fault-source" "$tmp/fault-$fault-target" "$tmp/approved" "post-copy $fault mutation"
  test -s "$tmp/fault-$fault-target/data"
done
manifest "$tmp/source" > "$tmp/observed"
cmp "$tmp/approved" "$tmp/observed"
echo 'PASS: verified cold copies are fail-closed before launch; original approved fixture unchanged'
