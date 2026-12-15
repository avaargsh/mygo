#!/usr/bin/env bash
# Disposable, stopped-node fixture only. The caller must own stable roots,
# prohibit concurrent writers/mount aliases and never use this on user data.
set -euo pipefail
if [[ $# != 1 || ! -d "$1" || -L "$1" ]]; then
  echo 'Usage: xerj-snapshot-manifest-linux.sh REAL_SNAPSHOT_DIRECTORY' >&2
  exit 2
fi
# Require an exact canonical absolute spelling; lexical normalization can
# cancel a symlink component followed by /.. and hide the traversal.
IFS= read -r -d '' physical < <(realpath -ez -- "$1")
if [[ "$physical" != "$1" ]]; then
  echo 'snapshot root must be a canonical absolute directory' >&2
  exit 1
fi
cd -- "$physical"
export LC_ALL=C
# Reject symlinks (including dangling links), special files and hardlinks.
# cp -a can retain a link into the original snapshot or an external inode.
invalid=$(find . \( ! -type d ! -type f -o -type f -links +1 \) -print -quit)
if [[ -n "$invalid" ]]; then
  echo 'snapshot contains a link or nonregular entry' >&2
  exit 1
fi
first=$(find . -type f -print -quit)
if [[ -z "$first" ]]; then
  echo 'snapshot has no regular payload' >&2
  exit 1
fi
# NUL-delimited path records include empty directories and unusual filenames.
# This is a path/content manifest, not a permissions or crash-durability proof.
printf 'directories\0'
find . -type d -print0 | sort -z
printf 'files\0'
find . -type f -print0 | sort -z | xargs -0 -r sha256sum --zero --
