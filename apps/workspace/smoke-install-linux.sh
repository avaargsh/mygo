#!/usr/bin/env bash
# CI acceptance only: exercise a local build in a disposable HOME.
set -euo pipefail
if [[ $# -lt 1 || $# -gt 2 || ( $# == 2 && $2 != --deb-installed && $2 != --verify-deb && $2 != --headless-recovery ) ]]; then
  echo 'Usage: smoke-install-linux.sh DIST_DIRECTORY [--deb-installed | --verify-deb | --headless-recovery]' >&2
  exit 2
fi
dist=$(cd "$1" && pwd -P)
mode=${2:-}
recovery_test=${MYGO_WORKSPACE_RECOVERY_TEST_BINARY:-}
if [[ "$mode" == --headless-recovery && -z "$recovery_test" ]]; then
  echo 'FAIL: headless recovery requires MYGO_WORKSPACE_RECOVERY_TEST_BINARY' >&2
  exit 1
fi
probe=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)/probe-installed-search-linux.py
work=$(mktemp -d)
pid=''
wid=''
cleanup() {
  rc=$?
  if [[ -n "$pid" ]]; then
    kill "$pid" 2>/dev/null || true
    # A failed UI assertion can leave a dirty test window or dialog open.
    for ((i=0; i<20; i++)); do
      if ! kill -0 "$pid" 2>/dev/null; then break; fi
      sleep 0.1
    done
    if (( i == 20 )); then kill -KILL "$pid" 2>/dev/null || true; fi
    wait "$pid" 2>/dev/null || true
  fi
  if [[ $rc != 0 && -f "$work/app.log" ]]; then
    cat "$work/app.log" >&2
  fi
  rm -rf -- "$work"
  exit "$rc"
}
trap cleanup EXIT
export HOME="$work/home"
export XDG_CONFIG_HOME="$HOME/.config"
export XDG_DATA_HOME="$HOME/.local/share"
export XDG_CACHE_HOME="$HOME/.cache"
mkdir -p "$HOME" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_CACHE_HOME"
cd "$dist"
archive=mygo-workspace-0.1.0-linux-amd64.tar.gz
# Checking a manifest does not prove that it lists every required artifact.
# Require exactly one canonical record for each artifact used by this mode.
required=("$archive" install.sh)
if [[ "$mode" == --deb-installed || "$mode" == --verify-deb ]]; then
  required=("$archive" mygo-workspace_0.1.0_amd64.deb)
fi
for artifact in "${required[@]}"; do
  if ! awk -v name="$artifact" '
    length($1) == 64 && $1 ~ /^[[:xdigit:]]+$/ &&
      (substr($0, 65) == "  " name || substr($0, 65) == " *" name) { count++ }
    END { exit count != 1 }
  ' SHA256SUMS; then
    echo "FAIL: SHA256SUMS must contain exactly one entry for $artifact" >&2
    exit 1
  fi
done
sha256sum --strict -c SHA256SUMS
# CI can verify the candidate before apt is allowed to execute package scripts.
if [[ "$mode" == --verify-deb ]]; then
  echo 'PASS: DEB and TAR checksums verified before installation'
  exit 0
fi
if [[ "$mode" == --deb-installed ]]; then
  test "$(dpkg-query -W -f='${Status} ${Version}' mygo-workspace)" = 'install ok installed 0.1.0'
  launcher=/usr/bin/mygo-workspace
  app=/opt/mygo-workspace
  installed_notice=/usr/share/doc/mygo-workspace/copyright
  desktop=/usr/share/applications/mygo-workspace.desktop
else
  sh ./install.sh "./$archive"
  launcher="$HOME/.local/bin/mygo-workspace"
  app="$HOME/.local/mygo-workspace.app"
  installed_notice="$app/copyright"
  desktop="$XDG_DATA_HOME/applications/mygo-workspace.desktop"
fi
# A version string and an installation success message do not prove that the
# installed launcher is about to execute this candidate. The checksummed TAR
# is the common reference for both installation modes.
if ! [[ -x "$launcher" && -L "$launcher" ]] ||
   [[ "$(readlink -f -- "$launcher")" != "$(readlink -f -- "$app/mygo-workspace")" ]]; then
  echo 'FAIL: installed launcher does not resolve to the candidate executable' >&2
  exit 1
fi
for payload in mygo-workspace libghostty-vt.so .mygo-files copyright; do
  if ! [[ -f "$app/$payload" && ! -L "$app/$payload" ]] ||
     ! tar -xOzf "$archive" "$payload" | cmp - "$app/$payload"; then
    echo "FAIL: installed $payload does not match the checksummed archive" >&2
    exit 1
  fi
done
if ! [[ -f "$installed_notice" && ! -L "$installed_notice" && -s "$installed_notice" ]] ||
   ! tar -xOzf "$archive" copyright | cmp - "$installed_notice"; then
  echo 'FAIL: installed notice does not match the checksummed archive' >&2
  exit 1
fi
# The application menu can bypass the CLI symlink. Bind its actual entry to
# the same executable and verify the complete entry, not merely its presence.
if [[ "$mode" == --deb-installed ]]; then
  dpkg-deb --fsys-tarfile mygo-workspace_0.1.0_amd64.deb |
    tar -xOf - ./usr/share/applications/mygo-workspace.desktop >"$work/expected.desktop"
  expected_exec="Exec=$app/mygo-workspace"
else
  tar -xOzf "$archive" mygo-workspace.desktop |
    awk -v entry="Exec=\"$app/mygo-workspace\"" '$0 == "Exec=mygo-workspace" { $0=entry } { print }' >"$work/expected.desktop"
  expected_exec="Exec=\"$app/mygo-workspace\""
fi
if ! [[ -f "$desktop" && ! -L "$desktop" ]] ||
   [[ "$(grep -c '^Exec=' "$desktop" || true)" != 1 ]] ||
   ! grep -Fxq "$expected_exec" "$desktop" ||
   ! cmp "$work/expected.desktop" "$desktop"; then
  echo 'FAIL: installed desktop entry does not match the candidate or executable' >&2
  exit 1
fi
echo 'PASS: installed desktop entry and update inventory match candidate payload'
echo 'PASS: installed launcher, executable, library and notice match candidate payload'
# Use the actual installed launcher, not a separate developer build. The
# fixture never needs DISPLAY or an engine and writes only disposable roots.
# Explicit evidence is required: a skipped Go test can otherwise exit zero.
if [[ -n "$recovery_test" ]]; then
  if ! [[ "$recovery_test" = /* && -f "$recovery_test" && -x "$recovery_test" && ! -L "$recovery_test" ]]; then
    echo 'FAIL: recovery fixture must be an absolute executable regular file' >&2
    exit 1
  fi
  MYGO_XERJ_WORKSPACE_BINARY="$launcher" timeout 60s "$recovery_test" \
    -test.run '^TestWorkspaceRecoveryCommandColdFixture$' -test.v -test.count=1 -test.timeout=45s | tee "$work/recovery.log"
  if ! grep -Eq '^--- PASS: TestWorkspaceRecoveryCommandColdFixture \([0-9.]+s\)$' "$work/recovery.log" ||
     ! grep -Fq 'headless Workspace recovery cold fixture: 6 refusals, exact reconciliation, historical bytes and cold roots unchanged' "$work/recovery.log"; then
    echo 'FAIL: installed recovery fixture did not provide required success evidence' >&2
    exit 1
  fi
  echo 'PASS: installed launcher cold recovery command verified'
fi
uninstall_user_app() {
  mkdir -p "$XDG_CONFIG_HOME/MyGoWorkspace"
  printf 'retained data\n' > "$XDG_CONFIG_HOME/MyGoWorkspace/acceptance-marker"
  sh ./install.sh --uninstall
  for installed in "$launcher" "$app" "$desktop"; do
    if [[ -e "$installed" || -L "$installed" ]]; then
      echo "FAIL: uninstall left $installed" >&2
      return 1
    fi
  done
  grep -Fx 'retained data' "$XDG_CONFIG_HOME/MyGoWorkspace/acceptance-marker"
}
if [[ "$mode" == --headless-recovery ]]; then
  uninstall_user_app
  echo 'PASS: headless installed recovery, uninstall and data preservation'
  exit 0
fi

start_app() {
  "$launcher" >>"$work/app.log" 2>&1 &
  pid=$!
  for ((i=0; i<100; i++)); do
    kill -0 "$pid" || return 1
    if wid=$(xdotool search --onlyvisible --name '^MyGo Workspace$' | head -n 1) && [[ -n "$wid" ]]; then
      timeout 5s xdotool windowfocus --sync "$wid"
      return
    fi
    sleep 0.2
  done
  return 1
}
close_app() {
  xdotool key --clearmodifiers ctrl+w
  for ((i=0; i<100; i++)); do
    if ! kill -0 "$pid" 2>/dev/null; then
      wait "$pid"
      pid=''
      return
    fi
    sleep 0.2
  done
  echo 'Workspace did not close normally' >&2
  return 1
}
find_close_dialog() {
  local id
  while IFS= read -r id; do
    if [[ "$id" =~ ^[0-9]+$ && "$id" != "$wid" ]]; then
      printf '%s\n' "$id"
      return 0
    fi
  done < <(xdotool search --onlyvisible --name '^MyGo Workspace$')
  return 1
}
cancel_dirty_close() {
  local dialog='' i
  xdotool key --clearmodifiers ctrl+w
  for ((i=0; i<100; i++)); do
    kill -0 "$pid" || { echo 'Workspace exited without protecting changes' >&2; return 1; }
    if dialog=$(find_close_dialog); then break; fi
    sleep 0.2
  done
  [[ -n "$dialog" ]] || { echo 'Unsaved-change dialog did not appear' >&2; return 1; }
  timeout 5s xdotool windowfocus --sync "$dialog"
  xdotool key --clearmodifiers Escape
  for ((i=0; i<100; i++)); do
    kill -0 "$pid" || { echo 'Cancel did not keep the Workspace open' >&2; return 1; }
    if ! find_close_dialog >/dev/null; then
      timeout 5s xdotool windowfocus --sync "$wid"
      [[ ! -e "$state" ]] || { echo 'Cancel unexpectedly wrote workspace state' >&2; return 1; }
      echo 'PASS: canceling an unsaved close keeps the installed Workspace open without writing state'
      return
    fi
    sleep 0.2
  done
  echo 'Unsaved-change dialog did not close after Escape' >&2
  return 1
}
wait_for_state() {
  for ((i=0; i<100; i++)); do
    [[ ! -s "$state" ]] || return 0
    sleep 0.2
  done
  return 1
}
state="$XDG_CONFIG_HOME/MyGoWorkspace/state.json"
# The provider candidate has a separate installed first-use/restart gate.
# Use disposable configuration so the existing layout/Search smoke starts
# with precisely the same fresh state even when this gate is enabled.
if [[ "${MYGO_VERIFY_INSTALLED_MODEL:-0}" == 1 ]]; then
  workspace_config="$XDG_CONFIG_HOME"
  XDG_CONFIG_HOME="$work/model-config"
  mkdir -p "$XDG_CONFIG_HOME"
  state="$XDG_CONFIG_HOME/MyGoWorkspace/state.json"
  start_app
  /usr/bin/python3 "$probe" --provider
  xdotool key --clearmodifiers ctrl+s
  wait_for_state
  close_app
  start_app
  /usr/bin/python3 "$probe" --check-provider
  close_app
  XDG_CONFIG_HOME="$workspace_config"
  state="$XDG_CONFIG_HOME/MyGoWorkspace/state.json"
fi
# Exercise Terminal in its own fresh configuration before the search/browser flow.
# The explicit flag also permits independent installed acceptance without XERJ.
if [[ "${MYGO_VERIFY_INSTALLED_TERMINAL:-0}" == 1 || -n "${MYGO_XERJ_APP_LIVE_INDEX:-}" ]]; then
  workspace_config="$XDG_CONFIG_HOME"
  XDG_CONFIG_HOME="$work/terminal-config"
  mkdir -p "$XDG_CONFIG_HOME"
  state="$XDG_CONFIG_HOME/MyGoWorkspace/state.json"
  SHELL=/bin/sh start_app
  MYGO_TERMINAL_TEST_HOME="$HOME" /usr/bin/python3 "$probe" --open-terminal-interaction
  xdotool key --clearmodifiers ctrl+s
  wait_for_state
  close_app
  XDG_CONFIG_HOME="$workspace_config"
  state="$XDG_CONFIG_HOME/MyGoWorkspace/state.json"
fi
start_app
xdotool key --clearmodifiers ctrl+shift+e
cancel_dirty_close
xdotool key --clearmodifiers ctrl+s
wait_for_state
python3 - "$state" <<'PY'
import json, sys
with open(sys.argv[1]) as f:
    s = json.load(f)
w = s["workspace"]
assert s["version"] == 1 and len(w["panes"]) == 2, s
assert w["layout"]["direction"] == "horizontal", s
assert len(w["layout"]["children"]) == 2, s
assert w["activePane"] in w["panes"], s
PY
cp "$state" "$work/expected.json"
close_app
start_app
# Prove a save recreated the state from the restored in-memory layout.
rm -- "$state"
xdotool key --clearmodifiers ctrl+s
wait_for_state
cmp "$work/expected.json" "$state"
if [[ -n "${MYGO_XERJ_APP_LIVE_INDEX:-}" ]]; then
  /usr/bin/python3 "$probe"
  /usr/bin/python3 "$probe" --workspace
  # Opening a Search tab changes layout. Save it explicitly before shutdown.
  rm -- "$state"
  xdotool key --clearmodifiers ctrl+s
  wait_for_state
  python3 - "$state" "$MYGO_XERJ_APP_LIVE_INDEX" <<'PY_CHECK'
import json, pathlib, sys
raw = pathlib.Path(sys.argv[1]).read_text()
snapshot = json.loads(raw)["workspace"]
panes = snapshot["panes"]
assert len(panes) == 2 and abs(snapshot["layout"]["ratio"] - 0.5) > 0.02, snapshot
tabs = [tab["SessionID"] for pane in panes.values() for tab in (pane["tabs"] or [])]
assert {"browser", "terminal", "notes", "chat", "search"}.issubset(tabs) and "home" not in tabs, tabs
assert all(pane["tabs"] for pane in panes.values()), panes
for private in (sys.argv[2], "asterquill", "guide.md", "127.0.0.1:9200"):
    assert private not in raw.lower(), "Search data was written to workspace state"
PY_CHECK
  cp "$state" "$work/full-workspace.json"
  close_app
  start_app
  /usr/bin/python3 "$probe" --check-idle
  rm -- "$state"
  xdotool key --clearmodifiers ctrl+s
  wait_for_state
  cmp "$work/full-workspace.json" "$state"
  echo 'PASS: resized divider and tab positions restored byte-for-byte'
  /usr/bin/python3 "$probe" --check-workspace
  rm -- "$state"
  xdotool key --clearmodifiers ctrl+s
  wait_for_state
fi
close_app
echo 'PASS: installed save, graceful close, restart and restored layout'
if [[ "$mode" == --deb-installed ]]; then
  echo 'PASS: apt-installed app startup and installed copyright'
  exit 0
fi
uninstall_user_app
echo 'PASS: user install, visible startup, uninstall, data preservation'
