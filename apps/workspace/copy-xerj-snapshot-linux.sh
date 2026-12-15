#!/usr/bin/env bash
# Fixture-only cold copy. Call only with stopped, exclusively owned roots.
# A failed copy may leave bytes in the disposable target; never launch it.
set -euo pipefail
if [[ $# != 3 || ! -d "$1" || ! -d "$2" || ! -f "$3" || -L "$3" || ! -s "$3" ]]; then
  echo 'Usage: copy-xerj-snapshot-linux.sh SOURCE EMPTY_DESTINATION APPROVED_MANIFEST' >&2
  exit 2
fi
helper=$(cd "$(dirname "$0")" && pwd -P)/xerj-snapshot-manifest-linux.sh
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
manifest() { bash "$helper" "$1"; }

IFS= read -r -d '' source < <(realpath -ez -- "$1")
IFS= read -r -d '' destination < <(realpath -ez -- "$2")
if [[ "$source" == / || "$destination" == / ||
      "$destination" != "$2" || "$source" == "$destination" ||
      "$source" == "$destination/"* || "$destination" == "$source/"* ]]; then
  echo 'snapshot copy requires disjoint canonical absolute roots' >&2
  exit 1
fi
nonempty=$(find "$destination" -mindepth 1 -print -quit)
if [[ -n "$nonempty" ]]; then
  echo 'snapshot copy target must be empty' >&2
  exit 1
fi
# Verify the original spelling too: canonicalization must not hide a link.
manifest "$1" > "$work/source-before"
cmp -- "$3" "$work/source-before"
cp -a -- "$source/." "$destination/"
manifest "$destination" > "$work/destination-after"
cmp -- "$3" "$work/destination-after"
manifest "$source" > "$work/source-after"
cmp -- "$3" "$work/source-after"
echo 'PASS: cold copy matches approved manifest; source unchanged before and after copy'
