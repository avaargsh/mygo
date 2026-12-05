#!/usr/bin/env bash
# Cold-copy qualification only. Never point this at user data or downgrade a
# directory written by rc.105. The rollback starts from an untouched snapshot.
set -euo pipefail
if [[ $# != 2 ]]; then
  echo 'Usage: bash apps/workspace/smoke-search-xerj-upgrade-linux.sh XERJ_RC103 XERJ_RC105' >&2
  exit 2
fi
old=$(realpath "$1")
new=$(realpath "$2")
cd "$(dirname "$0")/../.."
test "$(uname -s)" = Linux
test "$(uname -m)" = x86_64
printf '%s  %s\n' \
  925eb8ea41c37e26a69b60e862c1cb20476de730015a1defef0795e2da9b80e2 "$old" \
  78175bbee92c44be38634b3ec86da6fcb4efb532cdf00d96a5f8fcdd3c9f0921 "$new" | sha256sum -c -
test "$("$old" --version)" = "xerj v1.0.0-rc.103"
test "$("$new" --version)" = "xerj v1.0.0-rc.105"
export CGO_ENABLED=1 GOTOOLCHAIN=local GOPROXY=off
export GOMODCACHE="$(go env GOMODCACHE)" GOCACHE="$(go env GOCACHE)"
tmp=$(mktemp -d)
pid=
cleanup() {
  if [[ -n "$pid" ]]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
go test -race -p 2 -c -o "$tmp/workspace.test" ./apps/workspace/cmd/mygo
mkdir -p "$tmp/en" "$tmp/zh"
printf '# Asterquill reference\n\nAsterquill answer marker is ALPHACOBALT.\n' > "$tmp/en/guide.md"
cat > "$tmp/zh/冷却手册.md" <<'DOC'
# 冷却操作手册

机柜冷却液泄漏时，立即停止受影响机柜的计算任务，并通知值班工程师。处理标记：青铜冷却。
DOC
cat > "$tmp/zh/网络手册.md" <<'DOC'
# 网络操作手册

交换机链路故障时，核对网络端口和光模块。处理标记：蓝色网络。
DOC
unset http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY
export XERJ_DISABLE_FEEDBACK=true

start_node() {
  local xerj="$1" root="$2"
  export HOME="$root/home" XDG_CONFIG_HOME="$root/config" XDG_DATA_HOME="$root/share" XDG_STATE_HOME="$root/state"
  mkdir -p "$HOME" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_STATE_HOME"
  local port
  port=$(python3 - <<'PY'
import socket
for port in range(19800, 19900, 3):
    sockets = []
    try:
        for p in range(port, port + 3):
            s = socket.socket()
            sockets.append(s)
            s.bind(("127.0.0.1", p))
        print(port)
        break
    except OSError:
        pass
    finally:
        for s in sockets:
            s.close()
PY
)
  test -n "$port"
  endpoint="http://127.0.0.1:$port"
  (cd "$root"; exec "$xerj" --insecure --bind 127.0.0.1 --port "$port" --data-dir "$root/data") > "$root/server.log" 2>&1 & pid=$!
  local ready= i
  for ((i=0; i<60; i++)); do
    kill -0 "$pid"
    if curl -fsS --max-time 1 "$endpoint/" >/dev/null 2>&1; then ready=1; break; fi
    sleep 1
  done
  test "$ready" = 1
}
stop_node() {
  kill -TERM "$pid"
  # A failed/forced shutdown is not a valid cold snapshot.
  wait "$pid"
  pid=
}
index_folder() {
  "$1" autoindex "$2" --url "$endpoint" --prefix "$3" --state-dir "$4" --workers 1 --no-semantic --progress none --disable-feedback
}
assert_catalog() {
  curl -fsS --max-time 5 "$endpoint/_cat/indices?format=json&h=index" | python3 -c '
import json, sys
names = sorted(x["index"] for x in json.load(sys.stdin) if x["index"].startswith(("mygolegacy-", "mygonew-")))
assert names == sorted(sys.argv[1:]), names
' "$@"
}
run_ui() {
  local phase="$1"
  local package=github.com/egoist/mygo/apps/workspace/cmd/mygo
  echo "Testing XERJ upgrade phase: $phase"
  MYGO_XERJ_UPGRADE_ENDPOINT="$endpoint" MYGO_XERJ_UPGRADE_PHASE="$phase" \
    go tool test2json -p "$package" -t "$tmp/workspace.test" -test.v=test2json -test.count=1 -test.timeout=3m -test.run '^TestWorkspaceXERJUpgradeLive$' \
    | tee "$tmp/$phase-tests.jsonl"
  python3 apps/workspace/check-required-go-tests.py "$tmp/$phase-tests.jsonl" \
    "$package::TestWorkspaceXERJUpgradeLive" \
    "$package::TestWorkspaceXERJUpgradeLive/legacy_english" \
    "$package::TestWorkspaceXERJUpgradeLive/legacy_chinese" \
    "$package::TestWorkspaceXERJUpgradeLive/new_chinese"
}
manifest() {
  (cd "$1" && find . -type f -print0 | LC_ALL=C sort -z | xargs -0 -r sha256sum)
}

start_node "$old" "$tmp/old"
index_folder "$old" "$tmp/en" mygolegacy-en "$tmp/old/auto-en"
index_folder "$old" "$tmp/zh" mygolegacy-zh "$tmp/old/auto-zh"
assert_catalog mygolegacy-en-docs mygolegacy-zh-docs
run_ui baseline
stop_node
mkdir "$tmp/snapshot"
cp -a "$tmp/old/data/." "$tmp/snapshot/"
manifest "$tmp/old/data" > "$tmp/source.sha256"
manifest "$tmp/snapshot" > "$tmp/snapshot.sha256"
test -s "$tmp/snapshot.sha256"
cmp "$tmp/source.sha256" "$tmp/snapshot.sha256"
echo "PASS: clean rc.103 shutdown and verified cold-copy manifest"

mkdir -p "$tmp/upgraded/data"
cp -a "$tmp/snapshot/." "$tmp/upgraded/data/"
manifest "$tmp/upgraded/data" > "$tmp/candidate-before.sha256"
cmp "$tmp/snapshot.sha256" "$tmp/candidate-before.sha256"
start_node "$new" "$tmp/upgraded"
assert_catalog mygolegacy-en-docs mygolegacy-zh-docs
# Reindex source into a distinct candidate prefix with a fresh state dir:
# no deletion/mutation of legacy indexes and no implicit switch in MyGo.
index_folder "$new" "$tmp/zh" mygonew-zh "$tmp/upgraded/auto-new"
assert_catalog mygolegacy-en-docs mygolegacy-zh-docs mygonew-zh-docs
run_ui upgraded
stop_node
# Reopen the candidate-written copy without another autoindex. Both old and
# newly created indexes must survive an actual clean stop and restart.
start_node "$new" "$tmp/upgraded"
assert_catalog mygolegacy-en-docs mygolegacy-zh-docs mygonew-zh-docs
run_ui reopened
stop_node
manifest "$tmp/snapshot" > "$tmp/snapshot-after.sha256"
cmp "$tmp/snapshot.sha256" "$tmp/snapshot-after.sha256"
echo 'PASS: original snapshot byte hashes unchanged after candidate writes'

mkdir -p "$tmp/restored/data"
cp -a "$tmp/snapshot/." "$tmp/restored/data/"
manifest "$tmp/restored/data" > "$tmp/restored-before.sha256"
cmp "$tmp/snapshot.sha256" "$tmp/restored-before.sha256"
start_node "$old" "$tmp/restored"
assert_catalog mygolegacy-en-docs mygolegacy-zh-docs
run_ui restored
stop_node
manifest "$tmp/snapshot" > "$tmp/snapshot-final.sha256"
cmp "$tmp/snapshot.sha256" "$tmp/snapshot-final.sha256"
echo 'PASS: rc.103 snapshot restoration, no downgrade of rc.105-written data'
