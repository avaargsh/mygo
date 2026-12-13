#!/usr/bin/env bash
set -euo pipefail
if [[ $# != 2 ]]; then
  echo 'Usage: preserve-smoke-service-logs.sh SOURCE_DIR DESTINATION_DIR' >&2
  exit 2
fi
source_dir=$(realpath -- "$1")
python3 - "$source_dir" "$2" <<'PY'
from pathlib import Path
import errno
import os
import stat
import sys

source = Path(sys.argv[1])
destination = Path(os.path.abspath(sys.argv[2]))

# Do not follow a symlink at the output path or any existing parent. Missing
# parents are created from the outside in, preserving the original mkdir -p
# behavior without allowing an existing symlink to redirect the evidence.
missing_parents = []
for candidate in destination.parents:
    try:
        info = os.lstat(candidate)
    except FileNotFoundError:
        missing_parents.append(candidate)
        continue
    if stat.S_ISLNK(info.st_mode):
        raise SystemExit(f"refusing symlink in diagnostic destination path: {candidate}")
    if not stat.S_ISDIR(info.st_mode):
        raise SystemExit(f"diagnostic destination parent is not a directory: {candidate}")
for candidate in reversed(missing_parents):
    os.mkdir(candidate, 0o700)

try:
    info = os.lstat(destination)
except FileNotFoundError:
    os.mkdir(destination, 0o700)
else:
    if stat.S_ISLNK(info.st_mode) or not stat.S_ISDIR(info.st_mode):
        raise SystemExit("diagnostic destination must be a real directory")
    if next(destination.iterdir(), None) is not None:
        raise SystemExit("diagnostic destination must be empty")
os.chmod(destination, 0o700, follow_symlinks=False)


def read_regular_file(path: Path) -> bytes | None:
    flags = os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0) | getattr(os, "O_NONBLOCK", 0)
    try:
        fd = os.open(path, flags)
    except OSError as exc:
        if exc.errno in (errno.ENOENT, errno.ELOOP, errno.ENOTDIR):
            return None
        raise
    with os.fdopen(fd, "rb") as handle:
        if not stat.S_ISREG(os.fstat(handle.fileno()).st_mode):
            return None
        return handle.read()


secret = read_regular_file(source / "key")
if secret is not None:
    secret = secret.strip()

for name in ("xerj.log", "llama.log"):
    content = read_regular_file(source / name)
    if content is None:
        continue
    if not secret:
        raise SystemExit("refusing to preserve service logs without a readable fixture key")
    content = content.replace(secret, b"[REDACTED]")
    destination_file = destination / name
    flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_NOFOLLOW", 0)
    fd = os.open(destination_file, flags, 0o600)
    try:
        with os.fdopen(fd, "wb") as handle:
            handle.write(content)
            os.fchmod(handle.fileno(), 0o600)
    except BaseException:
        try:
            destination_file.unlink()
        except FileNotFoundError:
            pass
        raise
PY
