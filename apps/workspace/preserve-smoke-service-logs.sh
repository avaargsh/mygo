#!/usr/bin/env bash
set -euo pipefail
if [[ $# != 2 ]]; then
  echo 'Usage: preserve-smoke-service-logs.sh SOURCE_DIR DESTINATION_DIR' >&2
  exit 2
fi
source_dir=$(realpath "$1")
destination_dir=$2
mkdir -p -- "$destination_dir"
chmod 700 -- "$destination_dir"
python3 - "$source_dir" "$destination_dir" <<'PY'
from pathlib import Path
import sys

source = Path(sys.argv[1])
destination = Path(sys.argv[2])
key_path = source / "key"
secret = key_path.read_bytes().strip() if key_path.is_file() and not key_path.is_symlink() else b""
for name in ("xerj.log", "llama.log"):
    source_file = source / name
    if not source_file.is_file() or source_file.is_symlink():
        continue
    content = source_file.read_bytes()
    if secret:
        content = content.replace(secret, b"[REDACTED]")
    destination_file = destination / name
    if destination_file.is_symlink():
        destination_file.unlink()
    destination_file.write_bytes(content)
    destination_file.chmod(0o600)
PY
