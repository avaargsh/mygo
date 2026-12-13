#!/usr/bin/env bash
# Opt-in, Linux x64 only. Uses trusted, already installed fixture binaries and
# weights; never downloads, installs, or operates on a user's corpus.
set -euo pipefail
if [[ $# != 3 && $# != 4 ]]; then
  echo 'Usage: bash apps/workspace/smoke-search-model-linux.sh XERJ LLAMA_SERVER QWEN_GGUF [rc.103|rc.105]' >&2
  exit 2
fi
version=${4-rc.103}
case "$version" in
  rc.103) xerj_sha=925eb8ea41c37e26a69b60e862c1cb20476de730015a1defef0795e2da9b80e2 ;;
  rc.105) xerj_sha=78175bbee92c44be38634b3ec86da6fcb4efb532cdf00d96a5f8fcdd3c9f0921 ;;
  *) echo 'Unsupported XERJ fixture version' >&2; exit 2 ;;
esac
xerj=$(realpath "$1")
llama=$(realpath "$2")
model=$(realpath "$3")
cd "$(dirname "$0")/../.."
test "$(uname -s)" = Linux
test "$(uname -m)" = x86_64
export CGO_ENABLED=1 GOTOOLCHAIN=local GOPROXY=off
printf '%s  %s\n' "$xerj_sha" "$xerj" 412a1711a9d50284dd4fd36a699ea52932e90bf4d5d9a8dd60dd38c1e10202ec "$llama" 7671c0c304e6ce5a7fc577bcb12aba01e2c155cc2efd29b2213c95b18edaf6ed "$model" | sha256sum -c -
test "$("$xerj" --version)" = "xerj v1.0.0-$version"
echo "Combined fixture XERJ: $version"
export GOMODCACHE="$(go env GOMODCACHE)" GOCACHE="$(go env GOCACHE)"
tmp=$(mktemp -d)
xp=
mp=
cleanup() {
  local rc=$?
  for p in "$xp" "$mp"; do
    if [[ -n "$p" ]]; then
      kill "$p" 2>/dev/null || true
      wait "$p" 2>/dev/null || true
    fi
  done
  if [[ $rc != 0 ]]; then
    if [[ -n ${MYGO_COMBINED_LOG_DIR:-} ]]; then
      if bash apps/workspace/preserve-smoke-service-logs.sh "$tmp" "$MYGO_COMBINED_LOG_DIR"; then
        echo "Combined fixture failed (exit $rc); allowlisted service logs preserved." >&2
      else
        echo "Combined fixture failed (exit $rc); service-log preservation also failed." >&2
      fi
    else
      echo "Combined fixture failed (exit $rc); fixture logs removed with disposable state." >&2
    fi
  fi
  rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
# Compile before loading either service: the race compiler and a loaded model
# can otherwise exhaust memory together on small CPU-only runners.
go test -p 2 -race -c -o "$tmp/workspace.test" ./apps/workspace/cmd/mygo
export HOME="$tmp/home" XDG_CONFIG_HOME="$tmp/config" XDG_DATA_HOME="$tmp/share" XDG_STATE_HOME="$tmp/state" XERJ_DISABLE_FEEDBACK=true
mkdir -p "$HOME" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_STATE_HOME" "$tmp/corpus"
# Go modules and the complete trusted llama distribution must be prepared first.
printf '# Asterquill reference\n\nThe answer code is ALPHACOBALT. This is a selected synthetic reference.\n' > "$tmp/corpus/first.md"
printf '# Asterquill reference\n\nThe unrelated answer code is BETAVIOLET. This is a separate synthetic reference.\n' > "$tmp/corpus/second.md"
# Never route fixture traffic through an inherited HTTP proxy.
unset http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY
read -r port modelport < <(python3 - <<'PY'
import socket
for p in range(19600,19700,3):
    sockets=[]
    try:
        for q in range(p,p+3):
            a=socket.socket(); sockets.append(a); a.bind(('127.0.0.1',q))
        a=socket.socket(); sockets.append(a); a.bind(('127.0.0.1',0))
        print(p, a.getsockname()[1]); break
    except OSError: pass
    finally:
        for a in sockets:a.close()
PY
)
test -n "$port" && test -n "$modelport"
key="mygo-combined-$(python3 -c 'import secrets;print(secrets.token_hex(12))')"
printf '%s\n' "$key" > "$tmp/key"; chmod 600 "$tmp/key"
(cd "$tmp"; exec "$xerj" --insecure --bind 127.0.0.1 --port "$port" --data-dir "$tmp/xerj-data") > "$tmp/xerj.log" 2>&1 & xp=$!
"$llama" -m "$model" --alias qwen2.5-0.5b-local --host 127.0.0.1 --port "$modelport" --api-key-file "$tmp/key" -c 1024 -n 64 -t 4 -tb 4 -np 1 -ngl 0 > "$tmp/llama.log" 2>&1 & mp=$!
endpoint="http://127.0.0.1:$port"
ready=
for ((i=0; i<60; i++)); do
  kill -0 "$xp"
  kill -0 "$mp"
  if curl -fsS --max-time 1 "$endpoint/" >/dev/null 2>&1 &&
     curl -fsS --max-time 1 "http://127.0.0.1:$modelport/health" >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 1
done
test "$ready" = 1
"$xerj" autoindex "$tmp/corpus" --url "$endpoint" --prefix mygocombined --state-dir "$tmp/autoindex" --workers 1 --no-semantic --progress none --disable-feedback
# The pinned release and this synthetic corpus have the verified exact slug.
# Do not accept a different index just because the prefix matches.
index=mygocombined-docs
curl -fsS --max-time 5 "$endpoint/_cat/indices?format=json&h=index" | python3 -c '
import json, sys
rows = [r["index"] for r in json.load(sys.stdin)
        if r["index"] == "mygocombined" or r["index"].startswith("mygocombined-")]
if rows != [sys.argv[1]]:
    sys.exit("unexpected synthetic fixture index catalog")
' "$index"
export MYGO_COMBINED_XERJ_ENDPOINT="$endpoint" MYGO_COMBINED_XERJ_INDEX="$index" MYGO_COMBINED_MODEL_BASE="http://127.0.0.1:$modelport" MYGO_COMBINED_MODEL_KEY="$key"
package=github.com/egoist/mygo/apps/workspace/cmd/mygo
(
  cd apps/workspace/cmd/mygo
  go tool test2json -p "$package" -t "$tmp/workspace.test" -test.v=test2json -test.count=1 -test.timeout=3m -test.run '^TestWorkspaceSearchModelCombinedLive$'
) | tee "$tmp/combined-tests.jsonl"
python3 apps/workspace/check-required-go-tests.py "$tmp/combined-tests.jsonl" \
  "$package::TestWorkspaceSearchModelCombinedLive"
