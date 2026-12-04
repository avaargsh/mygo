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
for name in xerj.log llama.log; do
  source_file="$source_dir/$name"
  if [[ -f "$source_file" && ! -L "$source_file" ]]; then
    install -m 600 -- "$source_file" "$destination_dir/$name"
  fi
done
