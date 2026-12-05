#!/usr/bin/env bash
# Compare exactly pinned engines on fresh, synthetic local fixtures only.
# The installed/combined-model baseline remains rc.103.
set -euo pipefail
if [[ $# != 2 ]]; then
  echo 'Usage: bash apps/workspace/smoke-search-xerj-ranking-linux.sh XERJ_RC103 XERJ_RC105' >&2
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
# Build once, before starting either server, with exact same client/UI.
go test -race -p 2 -c -o "$tmp/workspace.test" ./apps/workspace/cmd/mygo
mkdir -p "$tmp/corpus"
cat > "$tmp/corpus/冷却手册.md" <<'DOC'
# 冷却操作手册

机柜冷却液泄漏时，立即停止受影响机柜的计算任务，并通知值班工程师。处理标记：青铜冷却。
DOC
cat > "$tmp/corpus/网络手册.md" <<'DOC'
# 网络操作手册

交换机链路故障时，核对网络端口和光模块。处理标记：蓝色网络。
DOC
cat > "$tmp/corpus/存储手册.md" <<'DOC'
# 存储操作手册

磁盘容量不足时，检查日志和存储卷。处理标记：白色存储。
DOC
unset http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY
export XERJ_DISABLE_FEEDBACK=true
for version in rc.103 rc.105; do
  if [[ "$version" == rc.103 ]]; then xerj="$old"; else xerj="$new"; fi
  test "$("$xerj" --version)" = "xerj v1.0.0-$version"
  root="$tmp/$version"
  export HOME="$root/home" XDG_CONFIG_HOME="$root/config" XDG_DATA_HOME="$root/share" XDG_STATE_HOME="$root/state"
  mkdir -p "$HOME" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_STATE_HOME"
  # Reserve-check the HTTP and adjacent service ports together.
  port=$(python3 - <<'PY'
import socket
for port in range(19700, 19800, 3):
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
  ready=
  for ((i=0; i<60; i++)); do
    kill -0 "$pid"
    if curl -fsS --max-time 1 "$endpoint/" >/dev/null 2>&1; then ready=1; break; fi
    sleep 1
  done
  test "$ready" = 1
  # Directly index two complete body fields: autoindex would chunk them,
  # obscuring the length-counter comparison. No synthetic match scores.
  python3 - "$endpoint" <<'PY'
import json, sys, urllib.request
endpoint = sys.argv[1]
index = "/mygorank-long"
def request(path, body, method):
    req = urllib.request.Request(endpoint + path, data=json.dumps(body).encode(),
                                 headers={"Content-Type": "application/json"}, method=method)
    with urllib.request.urlopen(req, timeout=10) as response:
        return json.load(response)
assert request(index, {"mappings": {"properties": {"body": {"type": "text"},
    "path": {"type": "keyword"}, "line": {"type": "integer"}}}}, "PUT")["acknowledged"]
for name, body in (
    ("answer.md", "Asterquill diagnostic reset procedure. ALPHACOBALT." + " neutralword" * 500),
    ("long.md", "asterquill diagnostic reset procedure " * 3 + "irrelevantword " * 10000),
):
    result = request(index + "/_doc/" + name, {"body": body, "path": name, "line": 1}, "PUT")
    assert result["result"] == "created"
assert request(index + "/_refresh", {}, "POST")["_shards"]["failed"] == 0
PY
  "$xerj" autoindex "$tmp/corpus" --url "$endpoint" --prefix mygorank-zh --state-dir "$root/autoindex" --workers 1 --no-semantic --progress none --disable-feedback
  curl -fsS --max-time 5 "$endpoint/_cat/indices?format=json&h=index" | python3 -c '
import json, sys
names = sorted(x["index"] for x in json.load(sys.stdin) if x["index"].startswith("mygorank-"))
assert names == ["mygorank-long", "mygorank-zh-docs"], names
'
  echo "Testing $version through MyGo Workspace"
  package=github.com/egoist/mygo/apps/workspace/cmd/mygo
  MYGO_XERJ_RANKING_ENDPOINT="$endpoint" MYGO_XERJ_RANKING_VERSION="$version" \
    go tool test2json -p "$package" -t "$tmp/workspace.test" -test.v=test2json -test.count=1 -test.timeout=3m -test.run '^TestWorkspaceXERJRankingLive$' \
    | tee "$root/rank-tests.jsonl"
  python3 apps/workspace/check-required-go-tests.py "$root/rank-tests.jsonl" \
    "$package::TestWorkspaceXERJRankingLive" \
    "$package::TestWorkspaceXERJRankingLive/long_field" \
    "$package::TestWorkspaceXERJRankingLive/chinese_cooling" \
    "$package::TestWorkspaceXERJRankingLive/chinese_network" \
    "$package::TestWorkspaceXERJRankingLive/chinese_storage"
  kill "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
  pid=
done
echo 'PASS: paired pinned XERJ ranking and Chinese query compatibility'
