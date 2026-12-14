# MyGo Workspace

Personal AI Workspace — Universal Content, Local-first, Agent-native, MCP-native.

This is an independent product layer within the existing MyGo Go module.
It does not change framework APIs or require a second module.

## XERJ ranking compatibility (rc.105 candidate)

The Workspace uses the selected local node's lexical ranking as returned;
it does not independently rerank, rewrite queries or build indexes.
A separate paired acceptance test exercises pinned **rc.103 and rc.105**
using fresh disposable indexes and identical synthetic documents. It checks
one whole-field long-document competition (direct index, not autoindex
chunking) and three Chinese queries against a freshly autoindexed folder.
The headless Workspace UI checks result order, source and passage, then
explicitly attaches the first rc.105 passage to Chat without sending it.

Prepare the two trusted Linux x86_64 executables and Go dependencies, then run:

    bash apps/workspace/smoke-search-xerj-ranking-linux.sh /path/to/rc103/xerj /path/to/rc105/xerj

The script validates both binary digests and exact version strings. The
real-model CI job separately pins both release archives, runs the comparison
and retains its output. This narrow regression is not a recall benchmark
or native GUI acceptance.

A second acceptance test opens an independently copied, cleanly stopped rc.103
data directory using rc.105. It checks that the old English index remains
readable, the old Chinese analyzer still has the baseline behavior, and a
new distinct index built from the same Chinese source returns the expected
passage and survives a clean rc.105 restart. It restores rc.103 from a
separately retained cold snapshot,
verifies its file digests stayed unchanged, and checks the candidate index
is absent. It never opens a candidate-written directory in rc.103:

    bash apps/workspace/smoke-search-xerj-upgrade-linux.sh /path/to/rc103/xerj /path/to/rc105/xerj

The upstream [rc.105 upgrade notes](https://github.com/xerj-org/xerj/releases/tag/v1.0.0-rc.105)
explain that old segment lengths and index analyzers can remain until
rewrite/reindex, and a downgrade requires a pre-upgrade snapshot or rebuild.
This fixture is not a general migration guarantee or a production migration
tool. Keep a verified backup and qualify a separate copy; MyGo never
upgrades, reindexes or swaps a user's node automatically.

The same full real-model smoke runs on rc.103 and rc.105 with the pinned
llama.cpp and Qwen weights. Three arguments default to rc.103; rc.105 must
be explicitly selected and match its pinned binary digest:

    bash apps/workspace/smoke-search-model-linux.sh /path/to/rc105/xerj /path/to/llama-server /path/to/qwen.gguf rc.105

The installed/native acceptance baseline stays pinned to rc.103 pending
separate native qualification.

## Current preview readiness

The release target is Linux x64 first; the framework's platform support
does not imply that Workspace has passed equivalent desktop acceptance on
macOS or Windows. The historical evidence below applies only to the tested
slices and toolchains, not automatically to the current commit.

Before publishing a preview, record the exact candidate SHA, Go version,
platform, workflow run URL, and outcome of each gate:

| Gate | Required evidence |
| --- | --- |
| Workspace Gate | Successful build, package tests, race, vet and native E2E for the candidate; record skipped steps separately. |
| Search | Pinned installed XERJ smoke on the relevant main-branch candidate; verify an explicit excerpt attachment. |
| Workspace switching | Create two workspaces; verify independent notes/layouts, retained live sessions, last selection on restart and cancellation of close with hidden unsaved changes. |
| Chat | Verify explicit save/load of a local plaintext archive, excluded API keys/drafts, explicit connection confirmation on load and no automatic send on restore. |
| Desktop smoke | Real graphical host: WebView focus/mount, terminal start/exit/release, Files grant/revoke, split and theme restore. |
| Distribution | Install and launch the exact DEB and per-user tar.gz in separate clean environments; verify checksums, notices and uninstall behavior. |

Use the existing [Workspace Gate workflow](../../.github/workflows/workspace-gate.yml)
for automated evidence and the manual first-session checks below for real
desktop/distribution evidence. A missing result is **not verified**, not a
pass. Keep release artifacts unpublished until the required evidence exists.
Do not treat isolated Go 1.23.2 slice tests as Go 1.27.4 release verification.

## Linux x64 preview: first session

These instructions describe the intended Preview first-use flow, not proof
that a build has been published or accepted. Use a bundle from a successful
Workspace Distribution run for the intended candidate. Extract all files
from that one bundle and verify them before installing:

    sha256sum -c SHA256SUMS

For a CI Preview artifact, compare `PREVIEW-PROVENANCE.txt` (commit, tree,
run ID, attempt and Go version) with the trusted Actions run and candidate.
Checksums alone establish file consistency, not publisher authenticity.
Do not install an artifact from an unrelated or unverified run.

For a PR Preview artifact, run the offline consistency verifier from a
trusted checkout of MyGo that includes it, before installing either package.
Use an already extracted private, stable directory and take the expected
merge commit, tree, ordered base/head, run ID and attempt from independently
verified GitHub PR/run records, not from the downloaded bundle:

```sh
python3 apps/workspace/verify-preview-artifact.py /private/extracted-bundle \
  --commit "$MERGE_SHA" --tree "$TREE_SHA" --base "$BASE_SHA" --head "$HEAD_SHA" \
  --run-id "$RUN_ID" --run-attempt "$RUN_ATTEMPT"
```

Stop on any nonzero exit. The verifier checks exact nonempty regular files,
SHA256 manifest, PR provenance and recorded clean Go build metadata. It does
not authenticate signatures, extract archives safely, inspect binary metadata
directly, protect against concurrent directory changes, or prove that the
software installs and runs. Use the trusted Actions artifact and complete
the native/manual acceptance separately. Non-PR bundles use the original
manual verification process.

Choose one install path (not both):

- System installation: `sudo apt install ./mygo-workspace_0.1.0_amd64.deb`
- Per-user installation: `sh ./install.sh ./mygo-workspace-0.1.0-linux-amd64.tar.gz`.
  The host needs GTK 3 and WebKitGTK 4.1. Install the distributions' required
  desktop packages if the installer reports them missing.

Launch **MyGo Workspace** from the application menu or run
`mygo-workspace` (for the per-user method, the installed command is at
`~/.local/bin/mygo-workspace`).

1. Open **Browser**, type an HTTP(S) URL, and choose **Go**.
2. Open **Terminal** and choose **Start shell**. It runs your local shell
   as your current user; it is not an isolated sandbox.
3. Use **Split right** or **Split down**, then drag the divider or focus it
   and use arrow keys. Choose **Move tab to next pane** to move the active
   tab; use each tab's close control to close its view.
4. Open **Notes**, edit the Markdown, and click **Save note**.
5. Open **Chat**. Enter the model name and its OpenAI-compatible chat
   completions URL. A remote endpoint must use HTTPS. If your provider
   requires an API key, enter it in the password field, then send a message.
6. Open **Search** and select an exact index on a separately running,
   local XERJ node. Enter keywords and choose **Find passages**. MyGo does
   not build an index or start the XERJ node on your behalf. To use a
   result in Chat, attach it there before sending.
7. Click **Save workspace**, quit, and reopen. The split sizes, tabs,
   selection, theme and saved note return. Web navigation and terminal
   processes do not resume automatically. Search configuration/results,
   credentials and Chat transcripts are not part of the workspace snapshot.
   To retain a conversation, explicitly save a Chat archive as described below.

Workspace state, selection records and Notes are local private files.
Symbolic links (including dangling links), named pipes and other nonregular
files are rejected rather than read or replaced. If a restored Notes tab
cannot open its file, correct the file and choose **Retry content**.
A failed note save keeps the unsaved edit dirty; an invalid state file
blocks restoration instead of silently starting a new workspace.
This protects against existing linked or special files, not concurrent
same-user path substitution, hard links or parent-directory redirects.

A test-only CI run may exercise these steps without publishing a download.
Use a distribution artifact explicitly provided for your platform; a CI
link by itself is not an installer.

## Connect a model and resume a conversation (provider candidate)

The following is the intended first-use flow for the Model Provider candidate.
It is not evidence of a published installer or successful native UI acceptance.

- Start your own OpenAI-compatible server with a loaded model. For a local
  server listening on port 8000, the endpoint is
  `http://127.0.0.1:8000/v1/chat/completions`. Substitute the actual port
  and path. Remote endpoints require HTTPS; MyGo does not start the server.
- On Home, choose **Open model chat** (or open Chat from Explorer). Enter
  an endpoint and model directly, or choose **Model providers**, enter a
  profile ID, display name and the full chat completions endpoint. **Discover models** explicitly
  sends one catalog request to the sibling models endpoint; use its separate
  optional password field. Filter and select a model, or enter its exact
  name manually if the server does not support catalog discovery.
- For the first profile, choose **Save as default**. Choose **Use profile**
  in the list to bind an idle, empty conversation. Enter the optional
  inference credential separately. Before sending a chat turn, use
  **Test model inference** to make one explicit streaming request with a fixed,
  non-sensitive prompt with an 8-token output cap. This checks the same SSE path used by Chat, does not
  add a turn or retain generated text, and clears the entered credential after
  the request starts. It may consume provider quota or incur charges; it never
  runs automatically. A catalog listing alone does not establish inference
  readiness.
- Each workspace shell admits at most four simultaneous Chat generations
  and explicit inference tests combined, including hidden chats. A rejected
  request is not queued or retried; its draft, selected excerpt and entered
  credential and pending archive confirmation remain available for an explicit
  later attempt. Canceling a request releases its slot only after the
  client-side stream returns and resources are released. This is not a server-side compute or catalog limit.
- After a failed generation, preparing a retry draft requires the
  original connection, an empty draft, no attached excerpt and no pending
  archive confirmation. The previous prompt is restored without sending a
  request; newly entered credentials are kept and old credentials or excerpts
  are never restored. Review the draft and explicitly send it.
- Save the chat archive explicitly. After closing its tab and restarting with
  the saved layout, use Home's **Browse saved chats**, open the saved Chat,
  explicitly load its archive and confirm the restored model before sending
  a follow-up.
  Saving and restoring must not issue network requests. Profiles and
  archives are local plaintext; credentials are not stored in them.
  Do not include secrets in profile fields or chat content. Chat archives must be
  regular files in their workspace; symbolic links and special files are
  rejected on load and save. An invalid archive leaves the current chat
  unchanged.
- Reopen the workspace and verify its own saved profiles are present.
  A separate workspace must not inherit them.

For the deterministic adapter-level workflow, run from the repository root
with its required Go toolchain:

```sh
go test -race -count=1 ./apps/workspace/adapters/model -run '^TestWorkspaceProviderWorkflow$'
go test -race -count=1 ./apps/workspace/adapters/model -run '^(TestConnectionTestSession|TestStreamWithMaxTokens)'
go test -race -count=1 ./apps/workspace/cmd/mygo -run '^TestProviderPickerAtDefaultWindow$'
go test -race -count=1 ./apps/workspace/adapters/model -run '^TestRequestBudget'
go test -race -count=1 ./apps/workspace/cmd/mygo -run '^TestWorkspaceRequestBudget'
```

The first test uses a loopback protocol fixture and real temporary files,
exercises model discovery, explicit profile persistence, workspace separation,
SSE chat, archive restore and a follow-up request, and checks that fixture
credentials are absent from persisted files. The connection-test session
tests exercise explicit inference, cancellation, stale-binding invalidation,
sanitized failure status and bounded output-token configuration. The UI test
drives the explicit inference check through a loopback SSE fixture and verifies
that it does not mutate chat history or persist the credential. These are
protocol and UI-fixture tests, not a real provider deployment or native
installer acceptance. Before release, repeat the flow against an actual
supported model server, including a failed authentication attempt and explicit
cancellation, and record the tested artifact identity.

The Linux distribution gate also requires the installed provider smoke via
`MYGO_VERIFY_INSTALLED_MODEL=1` and `smoke-install-linux.sh` (both archive and
apt-installed modes). On a compatible graphical host it drives the actual
window through AT-SPI/X11 input using a disposable local catalog/SSE fixture:
discover, save, explicitly apply, run an isolated 8-token inference test
without consuming the draft, surface HTTP 429 and stale readiness, prepare
a retry without dispatch, explicitly send, verify sanitized Run History,
then restart and select the persisted profile with empty readiness/history.
The fixture's HTTP contract is separately checked with
`python3 -B apps/workspace/test-installed-model-fixture.py`; neither this
test nor the widget tester is installed-window execution. The native smoke
does not require XERJ or a model download and is not a real-model inference
or upstream cancellation gate.

The distribution gate compares TAR and DEB executable/library bytes with
the exact clean build and verifies its VCS revision. The installed smoke
checks the actual launcher target and installed executable/library/notice
and update inventory against the checksummed archive before launching either
installation mode. The desktop entry must also match the candidate (with the
archive installer’s expected Exec rewrite, or directly from the DEB) and contain
exactly one Exec pointing to the installed executable. The negative provenance
regression rejects altered or symlinked inventories, notices and desktop entries
as well as altered binaries/libraries before execution, without a display.
The apt lane additionally requires removal from the installed package database
and no remaining launcher, application bundle, documentation or desktop entry,
including dangling links. The archive lane verifies user data preservation.

## Opt-in real Search → Chat → archive regression (Linux x64)

For headless integration acceptance, run from the repository root with the
required Go toolchain, race-test prerequisites, Python 3, curl, and a populated
Go module cache. Prepare the following pinned, trusted distributions first
(including llama.cpp's accompanying shared libraries):

- XERJ v1.0.0-rc.103, Linux x86_64 musl release archive
  (`xerj-1.0.0-rc.103-x86_64-unknown-linux-musl.tar.gz`),
  SHA-256 `cfb2b680ef0f8528c873a5056d4e1e6842b0a53b30d3ee5282dc7cb6d9dbe78b`.
- llama.cpp b12909, Ubuntu x64 release archive
  (`llama-b12909-bin-ubuntu-x64.tar.gz`),
  SHA-256 `ccccd27421ff50287d7cccc4a6e333f519693cbe5077f2c6af333fc562b7457d`.
- Qwen2.5-0.5B-Instruct Q4_0 GGUF, repository revision
  `9217f5db79a29953eb74d5343926648285ec7e67`,
  SHA-256 `7671c0c304e6ce5a7fc577bcb12aba01e2c155cc2efd29b2213c95b18edaf6ed`.

```sh
bash apps/workspace/smoke-search-model-linux.sh /path/to/xerj /path/to/llama-server /path/to/qwen.gguf
```

The script checks the executable and weight hashes before starting anything.
It uses unused numeric-loopback ports, a disposable HOME, two synthetic
documents, a generated test-only key, real lexical search and real CPU model
inference. It removes the temporary state and stops both services on exit.
Never substitute a production model endpoint, real credentials or user data.

The regression exercises Workspace widgets through `ui.NewTester`, checks
real model discovery and explicit profile selection at the default window
size, an actual isolated 8-token inference check, HTTP 401 with structured
failure and stale readiness, the exact selected excerpt sent over HTTP (not the other passage or source metadata), stale-result
rejection, no implicit inference, archive confirmation, profile/workspace
isolation and explicit restore/connection confirmation. After real inference
and a follow-up, it cancels a real HTTP response held by the local relay and
verifies that the incomplete turn is excluded from a subsequent successful
request. This does not establish immediate upstream compute cancellation,
grade model accuracy, or open a native window. The live test is skipped only
when all four `MYGO_COMBINED_*`
fixture variables are empty; partial or invalid configuration fails before
network activity. Ordinary unit tests do not require either service.
The distribution workflow retains the existing manual and diagnostics-branch
push gates, and runs this real-model test for the same-repository stacked
provider-inference PR after the Linux distribution job succeeds. It verifies
the exact event SHA and both ordered merge parents before downloading the
pinned fixtures, retaining the source identity with the evidence. A local
pass is not a substitute for hosted CI, desktop/installer acceptance or
independent review.

## Run from the repository root

Requires the toolchain specified in the root go.mod and the platform
prerequisites in docs/getting-started.md.

    go test ./apps/workspace/core
    go test -race ./apps/workspace/core
    go build -o workspace-dev ./apps/workspace/cmd/mygo
    go run ./apps/workspace/cmd/mygo

On a graphical desktop, open Runtime info, split right or down, focus a pane,
open Home or Runtime info in it, resize by dragging the native divider (double-click resets to 50%), move
an active tab to the next pane, then close an empty pane. Repeat with nested
splits. Verify that moving a tab retains its session reference and closing a
nonempty pane is disabled. The runtime page displays real Go runtime facts,
not sampled CPU utilization or a simulated system monitor.

Choose Light, Dark or System, click Save workspace, quit and reopen.
The saved layout, pane focus, tab order, active tabs and theme should return.
Unsaved changes are explicitly marked. Closing the window or quitting asks whether
to save or discard layout and note changes, including edits in a closed Notes
tab. A failed save keeps the window open. An OS shutdown is not cancelable;
save before ending your session. New IDs avoid
collisions with restored IDs. The app writes state.json under MyGoWorkspace
in os.UserConfigDir(). A corrupt or unsupported file stops startup without
overwriting it. To recover manually, back up the file and move it aside.

The Linux preview carries a `copyright` file in the per-user app directory
(`~/.local/mygo-workspace.app/copyright`) and in the Debian package at
`/usr/share/doc/mygo-workspace/copyright`. The distribution job also records
the packaged binary's Go module inventory in `GO-BUILD-INFO.txt`. That
inventory is an input to reviewing additional linked dependency notices,
not a substitute for them.

To check the native view without a desktop window:
    go test ./apps/workspace/cmd/mygo -run TestWorkspaceShellSplitMoveSave

To probe two real embedded WebViews (does not touch workspace state):
    go run ./apps/workspace/cmd/mygo --webview-smoke

On a graphical Linux/macOS/Windows host, type different text into each page,
drag the divider, hide the second page and restore it; confirm the two pages
retain their own values and keyboard focus works. These are manual acceptance
steps, not verified desktop test results. The probe uses local HTML and
untrusted page options; it does not establish browser storage isolation.

The [Content Lifecycle Contract](content-lifecycle.md) defines the shared
ownership and restore rules for providers, instances, sessions, views and executions.

## Create and switch local workspaces

Choose **Workspaces** in the window header, or run **Switch workspace** from
Commands. Enter a name and choose **Create workspace** to open it. Select
another workspace from the same picker to switch back.

Each workspace has its own layout, theme, Notes, Chat archives and live
sessions. Switching retains the previous workspace's running tasks and unsaved
edits in memory. Closing the window checks unsaved changes in every loaded
workspace. **Save workspace** saves the current layout, and **Save note** saves
the current workspace's note.

On restart, the last selected workspace opens with its saved layout. If that
workspace's directory is missing, MyGo opens **Default** and leaves the saved
selection unchanged. Restore the missing directory to reopen it on the next
launch. To replace the saved selection, select another workspace or choose
**Keep Default on startup** in **Workspaces**. A partially restored directory
without a valid `profile.json` still reports an error. Existing files under `MyGoWorkspace` belong to **Default**. Named workspaces use private
directories under `MyGoWorkspace/workspaces/<id>`. Names are for display, and
stable IDs select storage and the named Browser partitions. The local picker
supports creating up to 32 workspaces including Default.

## Architecture and status

- core owns tab identity, ordering and active selection; a tab is a view
  reference, not an owner of a content session.
- cmd/mygo is the native UI composition root. Only the UI thread mutates
  the workspace. The workspace owns the layout and panes; layout leaves and
  pane identities must match. Tab IDs are unique across the workspace. Background services must later marshal commands to that owner.
- The content manager registers built-in sessions, including Browser,
  Terminal, Files, Notes, Search and Chat. Closing a tab detaches its view
  without destroying the session. Multiple views can share a session; Chat
  also supports independently created instances. Unknown providers are
  rejected and failed opens can be retried. Resourceful sessions have
  explicit release or cancellation actions; window closure requests teardown.
- Versioned workspace snapshots round-trip layout, panes, tabs and selection;
  invalid or unknown versions are rejected. The desktop state uses validated
  versioned JSON, a 4 MiB cap and same-directory temp-file replacement;
  explicit Save avoids synchronous disk writes on each resize frame.
  Each workspace uses its own snapshot and content files. A workspace's
  content files assume a single writing app instance. Power-loss durability
  across platforms is unverified.
  The shell uses native split handles and moves tabs to the next pane in tree order.
- Workspace-only theme tokens use native light/dark/system appearance, theme
  surface/border colors, shared spacing, radius and a green accent.
- Reuse framework native UI, embedded WebViews, terminal and SQLite where
  validated. Do not fork the rendering or window layer.

## Roadmap and release gates

M0: standalone entry, real desktop smoke test, framework capability matrix.
Verify multiple independently managed embedded WebViews on the target
platform, native/WebView focus, clipboard and layout, and existing CI.
M1: themes, workspace identity, recursive split tree, tab operations,
command palette, layout persistence and recovery.
M2: Browser, Terminal, Notes, Files and System Info, with independent
session lifecycle and real data.
M3: model streaming, MCP, scoped context, policy and approvals, artifacts
and run journal. M4 onward: system and application management, advanced
content, extensions and cross-platform release.

No privileged IPC, shell automation, remote listeners, external telemetry,
or model/tool calls are introduced in M0. Later external content and tool
integrations must be isolated from privileged application APIs, default deny
access, and record approvals and actual execution evidence.

Local evidence: 17 core tests passed (13 existing and 4 new storage tests),
including race detection and go vet using Go 1.23.2 in an isolated
standard-library-only directory. The new storage tests failed compilation
before implementation (RED), and passed after (GREEN). The remote storage
file blob hashes match the tested files. Tests covered disk round trip,
replacement, invalid state, oversize input and write-failure cleanup.

Full repository builds with the current Go 1.27.4 toolchain, the native view test, existing CI,
actual desktop startup, packaging and the dual-WebView probe remain
unverified: the local toolchain is Go 1.23.2 and cannot resolve GitHub.
No native UI or cross-platform crash durability pass is claimed.

## Notes (M2 first slice)

Open Notes from the toolbar, type Markdown source, and click Save note.
The note is stored as UTF-8 in notes.md next to state.json (1 MiB maximum).
Layout saving and note saving are independent. Closing and reopening the
Notes tab in the same process retains unsaved edits; the status area offers
Save note changes even when its tab is closed. Closing the window checks
unsaved layout, note edits, and unsaved Chat content in every loaded workspace,
including closed tabs and hidden workspaces. Choose **Save and Close**,
**Close Without Saving**, or **Cancel** for layout and notes. If Chat has
unsent input, an attached excerpt, unarchived turns, or an active generation,
the dialog explicitly identifies Chat loss and defaults to Cancel. Saving
layout and notes never saves a Chat archive; cancel and use Chat's explicit
archive confirmation to retain the conversation. Credentials, unsent drafts
and excerpts are never archived. A failed layout or note save prevents
closing. OS session shutdown is not cancelable. Unsaved drafts are not
automatically recovered after process exit. On restart saved notes are read
when their session is opened or restored. Invalid note data
is rejected rather than overwritten by opening. This is one local note,
not a full note library or conflict-aware multi-instance editor.

## M2 validation

On Go 1.23.2 the isolated, standard-library-only core passed 21 tests
(17 existing and 4 new), race detection and vet. New tests initially
failed compilation before the implementation. The two new core file
blob hashes match the locally tested files. Native shell integration and
its tests were committed but have not been compiled or executed locally.
The root build needs the toolchain specified in go.mod and a reachable dependency source.

## Browser (M2 second slice)

Open Browser from the toolbar. Enter an explicit HTTP or HTTPS address and
choose Go. A native WebView is created only
on a successful explicit navigation request; restored tabs do not start
network requests. Back, Forward, Reload and Use current URL are available.
The address field is an editable request address, not a continuously
synchronized navigation indicator.

The singleton browser session keeps its native resource when tab views
close or move. Only one visible pane mounts the WebView; another view can
take ownership using Show browser here. Close browser page releases the
native resource; when no browser tab is visible, Close hidden browser page
provides the same action. The next Go creates a new view. Browser addresses,
history and page state are not persisted by the workspace.

All browser pages are untrusted, with no application service bindings.
The app rejects non-HTTP(S) navigation requests and retains the framework's
default denial of permissions, downloads and popups for untrusted pages.
This is not a network sandbox, an incognito browser, or a guarantee of
cookie isolation. URL validation does not restrict subresources or private
network access. Actual platform behavior must be verified.

Manual desktop acceptance: launch Workspace, open Browser, navigate to a
user-chosen test page, exercise back/forward/reload and current URL, split
the window and open Browser in both panes. Verify only one WebView is
mounted, move focus and confirm retained state, close the visible tab and
reopen it, then release the hidden resource. Save layout, restart and
confirm no page is loaded automatically. Verify a file URL is rejected and
permission/download/popup behavior is denied. No desktop pass is claimed.

Local evidence: 24 isolated core tests passed (3 new tests RED to GREEN),
race detection and vet passed, using Go 1.23.2 with GO111MODULE=off. The
two browser core files match the remotely committed Git blob hashes.
Native integration and headless shell acceptance test are unexecuted
because GitHub DNS and the required full Go 1.27.3+ toolchain remain
unavailable locally.

## Terminal (M2 third slice)

The Linux distribution gate drives the production Workspace terminal view
at 1000×680 and 1200×800 with the *packaged* Ghostty library and a real PTY.
It verifies noncollapsed geometry, actual painted ANSI color, PTY resize
when the sidebar is hidden, retained session when switching tabs, keyboard
focus/input and displayed process exit. Run independently after building:

    MYGO_GHOSTTY_VT="$PWD/apps/workspace/cmd/mygo/dist/linux-amd64/libghostty-vt.so" \
      go test -race -count=1 -run '^TestWorkspaceLiveTerminalLayoutAndInput$' ./apps/workspace/cmd/mygo

This uses the offscreen UI Tester for drawing/input and is not GTK/X11 or
installed desktop acceptance. The separate native Workspace Gate now requires
XTEST clicks and keystrokes through the PTY and both WebViews, observing the
hidden and resized viewports before continuing. A compatible display and
successful execution of that gate and the installed probes remain required.


Open Terminal and explicitly choose Start shell. The existing MyGo terminal
plugin starts the user's local default shell with Ghostty/libghostty-vt.
No shell starts from a restored tab, nor is any command automatically typed.
The lifecycle owner distinguishes idle, active (running or launching),
stopping, and exited. Exit code is available only after the plugin's Done
signal. Natural exit keeps output until released; Close terminal requests
teardown and refuses a replacement until Done. Closing a tab leaves the
session active, and Close hidden terminal releases a hidden session.
Only one pane mounts the singleton terminal; window closure requests cleanup.
Program-initiated clipboard reads and writes are denied in the plugin options.
The user's interactive shell runs with the user's normal privileges; it is
not an agent command API or a sandbox.

On a compatible graphical host, prepare the native terminal library as in
docs/plugins/terminal.md (the MyGo CLI packages native libraries). Run the
repository build and tests, then launch the workspace and open Terminal.
Explicitly start the shell, type a harmless command, switch/split/move views,
reopen a closed tab, exit the shell, inspect the exit code, restart, close
the hidden terminal, and confirm that the process exits. Save the workspace,
restart and verify the restored terminal remains idle. Check the native
library loading error path. Descendant process cleanup and platform-specific
PTY behavior are not yet verified.

Actual local evidence: Go 1.23.2, isolated Core 27/27 tests (3 new lifecycle
tests RED to GREEN), race and vet passed. New terminal core file hashes
match the committed blobs. The lifecycle tests use a fake resource with a
controllable Done signal; they do not execute a native shell. The desktop
integration test, full module build and native Ghostty/PTTY smoke remain
pending. The user's updated host is not connected to this execution container.

## Files (M2 fourth slice)

Open Files, choose a folder using the native picker, and browse its directory
entries. Parent and Refresh are supported. The production adapter uses Go
os.OpenRoot for traversal containment; the core validates single
directory names and refuses non-directory entries. Root grants are memory-only
and can be revoked even when their view is hidden. Restoring a Files tab does
not access any directory. Bounded UTF-8 text preview is available; editing, upload, recursive scan
and deletion are not implemented. Directory reads run off the UI thread; the
5000-entry limit stops enumeration after at most 5001 entries. A pending
operation can be canceled or its folder grant revoked without blocking the
interface on the operation.

Core tests: 30/30 passed in the isolated Go 1.23.2 container, including 3 new
RED-to-GREEN file navigation tests, race detection and vet. The remote files.go
and files_test.go hashes match the locally tested source. Native root grant
test and complete UI compilation require the module's Go 1.27.3+ toolchain
and have not been executed here.

## Cloud development host verification

From a clean checkout of the exact PR commit in the already configured
Go 1.27.4 cloud-host environment, run:

    bash apps/workspace/verify-cloud.sh

This refuses tracked or untracked checkout changes and requires the exact Go
version in go.mod before module or build commands. Ignored build outputs are
not checked. Run `bash apps/workspace/verify-cloud-test.sh` for isolated
preflight regression tests; these use a fake Go executable, not the full build.

This records the HEAD and Go version, verifies dependencies, executes
Workspace tests and Core/system-adapter race tests, runs vet, builds the entire repository
cross-compiles the system adapter for macOS and Windows, and emits the desktop binary and log in a temporary evidence directory.
Set MYGO_FULL_TEST=1 to additionally run the entire repository test suite.
No package install, checkout reset or automatic desktop launch occurs.
The script is syntax-checked but not yet executed on the updated cloud host
from this conversation. Real display/WebView/PTY smoke tests remain separate.

## System Info (M2 fifth slice)

Open System Info and explicitly refresh to sample the local host. Linux currently
uses procfs CPU counters, MemTotal/MemAvailable, /proc/net/dev interface byte
counters (loopback excluded), and statfs for the root filesystem. CPU utilization
is derived from two monotonic counter samples; the first sample intentionally
shows Sampling rather than a fabricated 0%. Memory uses MemAvailable and is
reported unavailable if the kernel does not expose it. Disk uses unprivileged
available blocks. Network values are cumulative byte counters, not rates.
Refresh is user initiated; there is no background polling.

Each metric is optional. Missing, malformed, overflowing or unsupported data
is surfaced as Unavailable, never replaced with zero. The Linux provider is
implemented and fixture-tested. macOS and Windows currently compile through an
explicit unsupported adapter and report all metrics unavailable; native
providers for those platforms remain future work. GPU metrics are not part of
this provider.

Local isolated evidence: 4 core system tests and 6 Linux provider tests passed,
including race detection and vet, on Go 1.23.2. These checks used a temporary
local compatibility shim for the x/sys Statfs API and do not replace the
repository's full Go 1.27.3+ build. The exact Linux provider integration,
native UI build and updated cloud-host verification remain pending.

## Files text preview (M2 sixth slice)

Files now marks regular files and symlinks separately. A selected regular file
can be previewed as UTF-8 text. The core only reads a single filename present
in the current directory snapshot, rejects path separators, directories,
symlinks and non-regular files, rechecks the path and opened handle before
reading, and limits one read to at most 1 MiB. Stale entries replaced by
links or special files are rejected, including changed ancestor directories.
On Unix, nonblocking rooted opens prevent a substituted FIFO from hanging
the open even between checks. Failed navigation and refresh retain the
previous listing; refresh after correcting a path restores normal use. The UI uses a stricter 256 KiB limit and
rejects invalid UTF-8. Preview is read-only; there is no edit, save, delete,
upload, recursive indexing or arbitrary file-open action. A directory grant
is still memory-only and revocable.

Files runs folder open, listing, navigation and preview on a background
worker (at most one operation per workspace Files session). The UI owns the
last successful listing and collects a completed result on the UI thread; a
failed folder selection preserves the previous grant. Closing or switching
tabs does not cancel work. Cancel discards even a queued completion; revoke
also closes the active root. A hidden pending grant can be revoked through
Session Manager. Until an abandoned operation returns and any new root is
closed, new operations are disabled. This does not force an uninterruptible
kernel filesystem call to terminate; the UI remains interactive while waiting.
The OS-root adapter confines access to the selected root,
but path checks are not atomic against concurrent renames, hard links are
not excluded, and this feature is not a malware scanner.

## Command Palette (M2 next slice)

Choose Commands in the window header, search by title, stable command ID or
keywords (including some Chinese terms), and click an enabled Run action.
The existing toolbar and palette share one built-in registry. Layout actions
recheck the active workspace immediately before dispatch. Opening Terminal,
Browser or Files still does not start a shell, navigate or grant directory
access. This registry is UI-owned, not a shell executor or Agent/MCP tool API.
Search is side-effect free; a successful dispatch closes the palette. A
dispatch result only confirms that a registered callback ran; operation-specific
errors remain in the workspace status. Keyboard shortcut binding and an
overlay layout are deferred pending native UI validation.

Evidence: three command registry tests were run in the isolated Go 1.23.2
container (RED compilation failure, GREEN after implementation), plus race
and vet. The two new core file Git blob hashes match the locally tested files.
The existing isolated core directory also passed regression tests, but it
does not contain every latest remote file. Native palette tests and complete
Go 1.27.3+ desktop build are not yet run. The Browser input uses the explicit Go
button rather than relying on an unverified submit callback API.

## Model transport (M3 first slice)

The standard-library-only model adapter implements explicit text-only
OpenAI-compatible Chat Completions calls, using the full endpoint URL and
model name selected by the caller. It does not connect on construction,
automatically attach workspace contents, execute tools, or store credentials.
API keys are passed per call. HTTPS is required except literal loopback HTTP;
redirects and environment proxies are disabled. Requests and responses are
bounded (1 MiB and 2 MiB respectively), requests have a 60-second timeout,
and caller context cancellation is supported. Remote error bodies and raw
transport errors are not exposed. Model replies containing tool calls or
legacy function calls are rejected. Returned text is untrusted content, not
an instruction to execute.

The non-streaming transport has not been wired into a Chat Tab or keychain.
The later streaming slice adds a text-only SSE transport. No live external model or private gateway was contacted.
The six adapter tests ran against local httptest servers with Go 1.23.2,
including a RED-to-GREEN regression for legacy function replies. Race and
vet passed. The two remote blobs match the exact locally tested files.
Full repository/native UI and Go 1.27.4 cloud verification remain pending.


## Model SSE transport (M3 second slice)

Client.Stream shares the existing validated request, endpoint and credential
boundary with Complete. It requests stream=true and requires text/event-stream.
Each nonempty text delta is delivered synchronously to the caller; the caller
must return promptly and retain partial text separately if desired. A successful
Completion requires both a supported finish reason and a [DONE] event. EOF,
cancellation, callback failure, malformed events, unsupported tool/function
calls and unsupported choices fail instead of reporting a completed reply.
The 60-second HTTP timeout still applies. No automatic retry or resume occurs.
Limits: 256 KiB per SSE line/data event, 8 MiB response body read budget,
2 MiB accumulated text. Usage-only events after the final choice are ignored.
Only a single text choice is supported; this is not a general-purpose SSE
implementation or an Agent execution API.

Local evidence: exact model package sources tested on Go 1.23.2 against
local HTTP servers. 11 top-level tests passed (6 existing, 5 streaming);
race and vet passed. Incremental delivery was explicitly verified with a
server that waited for the consumer callback before sending the finish event.
Remote blobs match the locally tested sources. No live model, native Chat
Tab or complete Go 1.27.4 cloud-host build was verified.


## Chat session and native view (M3 third slice)

Open Chat from the toolbar or Commands. Enter a full Chat Completions endpoint,
model name, optional API key, and message, then explicitly choose Send message.
Opening or restoring the tab makes no network request. Chat sends the
prompt and prior completed turns, plus one Search excerpt when you choose
to attach it. Once a send is accepted,
the endpoint and model are bound to the conversation; clear it to switch.
The password field is cleared after accepting a send and on window close.
Credentials are not persisted by Chat; clearing a Go string is not a
guarantee of secure memory erasure. Chat history is not automatically saved
in the workspace snapshot. Explicit **Save chat archive**, followed by
**Confirm archive save**, writes a local plaintext archive and replaces the
previous archive for that session. Unsent drafts are not archived. Do not
include secrets in chat content.
Use **Load chat archive** only in an idle, empty conversation without a
draft, credential or attached excerpt. Review the endpoint and model, then
choose **Confirm restored model** before sending. Loading does not send a
network request.

Use **Chat history** in Explorer or Commands to find explicitly saved
archives in the current workspace, including named conversations whose tabs
were closed before restart. The paginated list shows session IDs and file
modification times, not conversation text. Open a saved Chat tab, choose
**Load chat archive**, and confirm its model before sending. An already
open conversation is focused without replacing its live state. History
does not read archive contents until explicit load, does not create sessions
when listing, and respects the existing 16 named-live-chat limit. Refresh
after files change; links, directories, and unrelated names are excluded.
The directory scan is bounded to 5,000 entries; corrupt archives are rejected
by the existing explicit loader. There is no automatic history loading,
draft recovery or archive deletion.

The concurrent model.ChatSession supports one worker per session, snapshots,
incremental text, cancellation with a stopping state, and a terminal outcome.
Failed/canceled turns retain partial text locally but are excluded from future
requests. Completion requires transport success with matching delivered text
and supported finish reason. Limits: 32 turns, 32 KiB prompt, 256 KiB reply,
512 KiB outgoing history content (the transport also enforces its JSON limit).
The view polls active snapshots at 100 ms intervals, with no direct UI callback
from the network worker. Closing a tab retains its session. Hidden generation
can be stopped from the status area; closing the window requests cancellation.
Chat supports a default conversation and up to 16 independently created
live Chat instances per loaded workspace. Each has its own explicit archive.
The **Sessions** panel shows named Chat capacity. After closing every tab
that references a named Chat, use **Release** to free its slot. Only idle,
empty or fully archived Chats without an unsent draft or attached excerpt
can be released. Wait for generation, inference test and catalog workers
to settle. Releasing a conversation revalidates the local archive against
its current settled turns and model binding; missing, damaged or changed
archives block release. It clears live connection settings, credentials
and the transcript in memory without modifying the archive or removing
settled Run History evidence. It never automatically writes plaintext.
Use **Chat history** to reopen the same ID and explicitly load its saved
conversation again; the default Chat is not evicted.
It is text-only, not a tool-executing Agent. No automatic retries,
reconnection, keychain integration, or token accounting.

Evidence: Go 1.23.2 isolated model package, RED compilation failure before
ChatSession implementation and GREEN after. 15 top-level tests passed
(11 existing transport tests and 4 ChatSession tests), race and vet passed.
The new chat.go/chat_test.go remote blobs match locally tested sources.
One test uses the actual SSE Client with a local HTTP server; cancellation
and history tests use controlled stream functions. Native Chat UI tests
are committed but not executed; no external model endpoint or full
Go 1.27.4 cloud-host desktop build is claimed.


## Merge-readiness follow-up

A rejected chat delta now permanently fails the current turn, even if a
faulty stream adapter ignores the callback error and returns a successful
completion. Partial valid text is preserved and the failed turn is excluded
from subsequent requests. Regression reproduced RED and verified GREEN.
All 16 top-level model package tests, race detection and vet passed in the
Go 1.23.2 isolated model package; both changed blobs were verified against
the tested files.

The separate Workspace Gate workflow runs Linux Go 1.27.4 workspace tests,
core/model/system race tests, vet and desktop binary compilation with the
repository's JavaScript build and desktop runtime dependencies. It does not
replace the existing full cross-platform CI or actual desktop/WebView/PTY
smoke verification. Workflow YAML was parsed and structurally checked
locally; a successful Actions run is not yet established.

## Search an existing local XERJ index

Open **Search** in the toolbar or choose **Open Search** from Commands.
Enter the numeric loopback HTTP origin of a running XERJ node (default
`http://127.0.0.1:9200`), its exact index slug (not a project or folder
name), and search text. Choose **Find passages** or press Enter in the search
field. Results show a source path, a line when supplied and supported by the
passage offset, and a plain-text excerpt. A source is a label, not a link or a verified citation.

See [the XERJ adapter guide](../../plugins/xerj/README.md) to prepare a local
node and look up its indexed slug. Ordinary Search does not install or start
XERJ, scan folders, create indices, or contact a remote node. Connection settings,
queries and results are not written to workspace state. Switching away from
Search does not cancel a running query. To cancel it without reopening Search,
choose **Sessions** and then **Cancel hidden search**. A saved Search tab
reopens idle.

### Explicit managed migration search (Linux amd64 only)

Normal launches keep manual Search. An independently authorized local
operator in a trusted, exclusive environment may start Workspace with:

```sh
mygo-workspace --migration-search-config /absolute/private/migration.json
```

This option is not a migration wizard or an approval mechanism. The file
must be a regular, canonical, same-owner file with mode 0600 (no group or
other permissions), at most 64 KiB; it is read once and never persisted by
Workspace. Do not derive launch permission from a historical receipt or
use a synthetic test receipt for real data. Bind the file to the currently
active workspace ID (`default` or its local profile ID). Supply independent
pins and the already-stopped approved plan:

| JSON field | Meaning |
|---|---|
| `version` | 1 |
| `workspace` | exact current local profile ID |
| `journal` | absolute existing selected journal path |
| `identity` | independent `MigrationIdentity` (id, plan_sha256, baseline_sha256, corpus_sha256) |
| `plan` | `OfflineMigrationPlan` JSON fields: FromVersion, FromSHA256, ToVersion, ToSHA256, BaselineData, CandidateData, RollbackData, Corpus, LegacyPrefix, FreshPrefix |
| `selection_sha256` | independently retained terminal selection digest |
| `choice` | CANDIDATE or ROLLBACK, never automatic |
| `binary` | absolute pinned XERJ binary path for that choice |
| `expected` | map of exact approved index slugs to {"Expected":{"relative-source-path":"independent-content-sha256"}} |

The operator must independently authorize the action, prove shutdown,
control stable roots and binaries, and keep the local host trusted. The
historical journal is opened read-only; a nonterminal journal is rejected
without recording interruption. No automatic launch on config load,
layout restore or tab open. Open Search, check the exact target and root,
and explicitly choose **Start selected migration runtime**. The app
prepares and starts the child on a worker; the UI displays Starting,
Ready, Stopping, Stopped or Unavailable. Only Ready permits queries,
through the guarded service; manual endpoint/index editing is unavailable
in this mode. Managed excerpts are not offered to Chat.

Stop cancels pending reads, clears visible results, and reaps the owned
child in the background. Closing a Search tab retains the session;
**Sessions → Stop hidden migration runtime** stops it. Switching away
from the authorized workspace (not merely switching tabs) irrevocably
revokes the managed attempt. Application close requests cancellation;
final quit drains owned workers and canceled requests even if the Search
tab is hidden. No automatic fallback, retry, restart or persisted activation.
To return to normal manual Search, relaunch without the option. A new
managed attempt needs fresh independent authorization and cold verification.

On Linux an abrupt owner exit or abnormal owned-child exit retains a shared
runtime fence that blocks both explicit choices. The UI shows an offline
recovery requirement (or an active owner), without restarting or falling
back. Recovery is a separate, headless invocation:

```sh
mygo --recover-migration-search-config /absolute/private/config.json
```

Use the **original** private config, matching active workspace, identity,
receipt and choice. First independently establish that all previous engines
are stopped and restore the exact authorized cold contents **in the original
directory inode**. The command only reconciles a recognized marker under
both locks and rechecks cold fingerprints; it never restores data, signals
PIDs, modifies the journal or launches XERJ. A malformed/partial marker,
changed directory identity or mismatched config requires offline
investigation. A successful command exits; a fresh explicitly authorized
launch is still necessary.

This is an explicit local preview for the pinned rc.103/105 migration, not
a production multi-user or process-tree supervisor, filesystem power-loss
guarantee or formal authorization service. See the [XERJ runtime boundaries](../../plugins/xerj/README.md).
The disposable smoke builds both the Workspace UI Tester and the actual
Workspace main executable. It exercises the real candidate, kills a
separately owned real XERJ runtime, and invokes the headless recovery command
on that crash marker. Wrong workspace, choice and receipt, a held lock,
dirty contents, and repeated recovery must fail closed; exact cold recovery
must succeed without altering the original config, journal or cold tree.
The harness then explicitly launches again and verifies both runtime targets.
An independent command-only test can also run without a display or engine:

```sh
CGO_ENABLED=0 go build -o /tmp/mygo-recovery-cli ./apps/workspace/cmd/mygo
MYGO_XERJ_WORKSPACE_BINARY=/tmp/mygo-recovery-cli \
  go test -race -count=1 -run '^TestWorkspaceRecoveryCommandColdFixture$' ./plugins/xerj
```

The command-only fixture uses deliberately absent engine files; its success
is evidence of cold reconciliation, not of engine startup or native GUI
behavior. The Linux distribution CI also runs it through the verified
installed TAR launcher and apt-installed DEB launcher before native UI
acceptance. The smoke refuses a skipped test and requires its exact success
evidence. On a host with the distribution files and their SHA256SUMS but
no display, the disposable user-install lane can be run separately:

```sh
CGO_ENABLED=1 go test -race -c -o /tmp/mygo-recovery-test ./plugins/xerj
MYGO_WORKSPACE_RECOVERY_TEST_BINARY=/tmp/mygo-recovery-test \
  bash apps/workspace/smoke-install-linux.sh \
  apps/workspace/cmd/mygo/dist/linux-amd64 --headless-recovery
```

This mode verifies installed payload provenance, recovery command behavior,
and user uninstall cleanup/data preservation only. It never starts the native
GUI and does not replace either CI package lane's visible-startup checks.

### Use a Search excerpt in Chat

Run Search, then open the Chat conversation that should receive the excerpt.
Choose **Attach Search excerpt**, read the results, and attach one passage.
Use **Review attached excerpt** to see the exact text or **Remove excerpt** to
drop it. **Send message with excerpt** adds the text to the current user
message sent to the displayed model endpoint.

An attachment belongs to its Chat draft. The Search query, index and source
label stay local. The excerpt is consumed when the send is accepted and is
not stored in workspace state or in the archived user turn. Later requests
use the original prompt and the assistant reply as conversation history.
The model may quote the excerpt in its reply. The combined message and
excerpt must fit within Chat's 32 KiB message limit.

### View and stop Chat runs

Open **Run History** from the Explorer or Commands to see generations in
the current Workspace session, including runs whose Chat tab is closed.
Each entry shows its run number, conversation, start time and status.
**Stop run** targets that generation. After a cancellation request, the
run displays `stopping` until the model worker exits, then `canceled`.

Clearing a conversation leaves its run outcomes visible. The history keeps
the most recent 64 entries and preserves active runs while pruning older
finished ones. It displays execution metadata only. The Run History tab
can reopen with the saved layout, but its entries are kept in memory and
start empty after the app restarts.

go test -race -count=1 ./apps/workspace/adapters/model -run '^TestConnectionTestSession'
go test -race -count=1 ./apps/workspace/cmd/mygo -run '^TestProviderPickerAtDefaultWindowmodel discovery, explicit profile persistence, workspace separation, SSE chat,
archive restore and a follow-up request, and checks that fixture credentials
are absent from persisted files. It does not run model inference, native
widgets or the Linux installer. Before release, repeat the above UI flow
against an actual supported model server, including a failed authentication
attempt and explicit cancellation, and record the tested artifact identity.

The Linux distribution gate also requires the installed provider smoke via
`MYGO_VERIFY_INSTALLED_MODEL=1` and `smoke-install-linux.sh` (both archive and
apt-installed modes). On a compatible graphical host it drives the actual
window through AT-SPI/X11 input using a disposable local catalog/SSE fixture:
discover, save, explicitly apply, run an isolated 8-token inference test
without consuming the draft, surface HTTP 429 and stale readiness, prepare
a retry without dispatch, explicitly send, verify sanitized Run History,
then restart and select the persisted profile with empty readiness/history.
The fixture's HTTP contract is separately checked with
`python3 -B apps/workspace/test-installed-model-fixture.py`; neither this
test nor the widget tester is installed-window execution. The native smoke
does not require XERJ or a model download and is not a real-model inference
or upstream cancellation gate.

The distribution gate compares TAR and DEB executable/library bytes with
the exact clean build and verifies its VCS revision. The installed smoke
checks the actual launcher target and installed executable/library/notice
against the checksummed archive before launching either installation mode.
The negative provenance regression runs without a display and must reject
altered or symlinked payloads before execution.

## Opt-in real Search → Chat → archive regression (Linux x64)

For headless integration acceptance, run from the repository root with the
required Go toolchain, race-test prerequisites, Python 3, curl, and a populated
Go module cache. Prepare the following pinned, trusted distributions first
(including llama.cpp's accompanying shared libraries):

- XERJ v1.0.0-rc.103, Linux x86_64 musl release archive
  (`xerj-1.0.0-rc.103-x86_64-unknown-linux-musl.tar.gz`),
  SHA-256 `cfb2b680ef0f8528c873a5056d4e1e6842b0a53b30d3ee5282dc7cb6d9dbe78b`.
- llama.cpp b12909, Ubuntu x64 release archive
  (`llama-b12909-bin-ubuntu-x64.tar.gz`),
  SHA-256 `ccccd27421ff50287d7cccc4a6e333f519693cbe5077f2c6af333fc562b7457d`.
- Qwen2.5-0.5B-Instruct Q4_0 GGUF, repository revision
  `9217f5db79a29953eb74d5343926648285ec7e67`,
  SHA-256 `7671c0c304e6ce5a7fc577bcb12aba01e2c155cc2efd29b2213c95b18edaf6ed`.

```sh
bash apps/workspace/smoke-search-model-linux.sh /path/to/xerj /path/to/llama-server /path/to/qwen.gguf
```

The script checks the executable and weight hashes before starting anything.
It uses unused numeric-loopback ports, a disposable HOME, two synthetic
documents, a generated test-only key, real lexical search and real CPU model
inference. It removes the temporary state and stops both services on exit.
Never substitute a production model endpoint, real credentials or user data.

The regression exercises Workspace widgets through `ui.NewTester`, checks
real model discovery and explicit profile selection at the default window
size, an actual upstream HTTP 401 and safe failure hint, the exact selected
excerpt sent over HTTP (not the other passage or source metadata), stale-result
rejection, no implicit inference, archive confirmation, profile/workspace
isolation and explicit restore/connection confirmation. After real inference
and a follow-up, it cancels a real HTTP response held by the local relay and
verifies that the incomplete turn is excluded from a subsequent successful
request. This does not establish immediate upstream compute cancellation,
grade model accuracy, or open a native window. The live test is skipped only
when all four `MYGO_COMBINED_*`
fixture variables are empty; partial or invalid configuration fails before
network activity. Ordinary unit tests do not require either service.
This is a local opt-in test, not a substitute for hosted CI, desktop/installer
acceptance or independent review.

## Run from the repository root

Requires the toolchain specified in the root go.mod and the platform
prerequisites in docs/getting-started.md.

    go test ./apps/workspace/core
    go test -race ./apps/workspace/core
    go build -o workspace-dev ./apps/workspace/cmd/mygo
    go run ./apps/workspace/cmd/mygo

On a graphical desktop, open Runtime info, split right or down, focus a pane,
open Home or Runtime info in it, resize by dragging the native divider (double-click resets to 50%), move
an active tab to the next pane, then close an empty pane. Repeat with nested
splits. Verify that moving a tab retains its session reference and closing a
nonempty pane is disabled. The runtime page displays real Go runtime facts,
not sampled CPU utilization or a simulated system monitor.

Choose Light, Dark or System, click Save workspace, quit and reopen.
The saved layout, pane focus, tab order, active tabs and theme should return.
Unsaved changes are explicitly marked. Closing the window or quitting asks whether
to save or discard layout and note changes, including edits in a closed Notes
tab. A failed save keeps the window open. An OS shutdown is not cancelable;
save before ending your session. New IDs avoid
collisions with restored IDs. The app writes state.json under MyGoWorkspace
in os.UserConfigDir(). A corrupt or unsupported file stops startup without
overwriting it. To recover manually, back up the file and move it aside.

The Linux preview carries a `copyright` file in the per-user app directory
(`~/.local/mygo-workspace.app/copyright`) and in the Debian package at
`/usr/share/doc/mygo-workspace/copyright`. The distribution job also records
the packaged binary's Go module inventory in `GO-BUILD-INFO.txt`. That
inventory is an input to reviewing additional linked dependency notices,
not a substitute for them.

To check the native view without a desktop window:
    go test ./apps/workspace/cmd/mygo -run TestWorkspaceShellSplitMoveSave

To probe two real embedded WebViews (does not touch workspace state):
    go run ./apps/workspace/cmd/mygo --webview-smoke

On a graphical Linux/macOS/Windows host, type different text into each page,
drag the divider, hide the second page and restore it; confirm the two pages
retain their own values and keyboard focus works. These are manual acceptance
steps, not verified desktop test results. The probe uses local HTML and
untrusted page options; it does not establish browser storage isolation.

The [Content Lifecycle Contract](content-lifecycle.md) defines the shared
ownership and restore rules for providers, instances, sessions, views and executions.

## Create and switch local workspaces

Choose **Workspaces** in the window header, or run **Switch workspace** from
Commands. Enter a name and choose **Create workspace** to open it. Select
another workspace from the same picker to switch back.

Each workspace has its own layout, theme, Notes, Chat archives and live
sessions. Switching retains the previous workspace's running tasks and unsaved
edits in memory. Closing the window checks unsaved changes in every loaded
workspace. **Save workspace** saves the current layout, and **Save note** saves
the current workspace's note.

On restart, the last selected workspace opens with its saved layout. If that
workspace's directory is missing, MyGo opens **Default** and leaves the saved
selection unchanged. Restore the missing directory to reopen it on the next
launch. To replace the saved selection, select another workspace or choose
**Keep Default on startup** in **Workspaces**. A partially restored directory
without a valid `profile.json` still reports an error. Existing files under `MyGoWorkspace` belong to **Default**. Named workspaces use private
directories under `MyGoWorkspace/workspaces/<id>`. Names are for display, and
stable IDs select storage and the named Browser partitions. The local picker
supports creating up to 32 workspaces including Default.

## Architecture and status

- core owns tab identity, ordering and active selection; a tab is a view
  reference, not an owner of a content session.
- cmd/mygo is the native UI composition root. Only the UI thread mutates
  the workspace. The workspace owns the layout and panes; layout leaves and
  pane identities must match. Tab IDs are unique across the workspace. Background services must later marshal commands to that owner.
- The content manager registers built-in sessions, including Browser,
  Terminal, Files, Notes, Search and Chat. Closing a tab detaches its view
  without destroying the session. Multiple views can share a session; Chat
  also supports independently created instances. Unknown providers are
  rejected and failed opens can be retried. Resourceful sessions have
  explicit release or cancellation actions; window closure requests teardown.
- Versioned workspace snapshots round-trip layout, panes, tabs and selection;
  invalid or unknown versions are rejected. The desktop state uses validated
  versioned JSON, a 4 MiB cap and same-directory temp-file replacement;
  explicit Save avoids synchronous disk writes on each resize frame.
  Each workspace uses its own snapshot and content files. A workspace's
  content files assume a single writing app instance. Power-loss durability
  across platforms is unverified.
  The shell uses native split handles and moves tabs to the next pane in tree order.
- Workspace-only theme tokens use native light/dark/system appearance, theme
  surface/border colors, shared spacing, radius and a green accent.
- Reuse framework native UI, embedded WebViews, terminal and SQLite where
  validated. Do not fork the rendering or window layer.

## Roadmap and release gates

M0: standalone entry, real desktop smoke test, framework capability matrix.
Verify multiple independently managed embedded WebViews on the target
platform, native/WebView focus, clipboard and layout, and existing CI.
M1: themes, workspace identity, recursive split tree, tab operations,
command palette, layout persistence and recovery.
M2: Browser, Terminal, Notes, Files and System Info, with independent
session lifecycle and real data.
M3: model streaming, MCP, scoped context, policy and approvals, artifacts
and run journal. M4 onward: system and application management, advanced
content, extensions and cross-platform release.

No privileged IPC, shell automation, remote listeners, external telemetry,
or model/tool calls are introduced in M0. Later external content and tool
integrations must be isolated from privileged application APIs, default deny
access, and record approvals and actual execution evidence.

Local evidence: 17 core tests passed (13 existing and 4 new storage tests),
including race detection and go vet using Go 1.23.2 in an isolated
standard-library-only directory. The new storage tests failed compilation
before implementation (RED), and passed after (GREEN). The remote storage
file blob hashes match the tested files. Tests covered disk round trip,
replacement, invalid state, oversize input and write-failure cleanup.

Full repository builds with the current Go 1.27.4 toolchain, the native view test, existing CI,
actual desktop startup, packaging and the dual-WebView probe remain
unverified: the local toolchain is Go 1.23.2 and cannot resolve GitHub.
No native UI or cross-platform crash durability pass is claimed.

## Notes (M2 first slice)

Open Notes from the toolbar, type Markdown source, and click Save note.
The note is stored as UTF-8 in notes.md next to state.json (1 MiB maximum).
Layout saving and note saving are independent. Closing and reopening the
Notes tab in the same process retains unsaved edits; the status area offers
Save note changes even when its tab is closed. Closing the window checks
unsaved layout, note edits, and unsaved Chat content in every loaded workspace,
including closed tabs and hidden workspaces. Choose **Save and Close**,
**Close Without Saving**, or **Cancel** for layout and notes. If Chat has
unsent input, an attached excerpt, unarchived turns, or an active generation,
the dialog explicitly identifies Chat loss and defaults to Cancel. Saving
layout and notes never saves a Chat archive; cancel and use Chat's explicit
archive confirmation to retain the conversation. Credentials, unsent drafts
and excerpts are never archived. A failed layout or note save prevents
closing. OS session shutdown is not cancelable. Unsaved drafts are not
automatically recovered after process exit. On restart saved notes are read
when their session is opened or restored. Invalid note data
is rejected rather than overwritten by opening. This is one local note,
not a full note library or conflict-aware multi-instance editor.

## M2 validation

On Go 1.23.2 the isolated, standard-library-only core passed 21 tests
(17 existing and 4 new), race detection and vet. New tests initially
failed compilation before the implementation. The two new core file
blob hashes match the locally tested files. Native shell integration and
its tests were committed but have not been compiled or executed locally.
The root build needs the toolchain specified in go.mod and a reachable dependency source.

## Browser (M2 second slice)

Open Browser from the toolbar. Enter an explicit HTTP or HTTPS address and
choose Go. A native WebView is created only
on a successful explicit navigation request; restored tabs do not start
network requests. Back, Forward, Reload and Use current URL are available.
The address field is an editable request address, not a continuously
synchronized navigation indicator.

The singleton browser session keeps its native resource when tab views
close or move. Only one visible pane mounts the WebView; another view can
take ownership using Show browser here. Close browser page releases the
native resource; when no browser tab is visible, Close hidden browser page
provides the same action. The next Go creates a new view. Browser addresses,
history and page state are not persisted by the workspace.

All browser pages are untrusted, with no application service bindings.
The app rejects non-HTTP(S) navigation requests and retains the framework's
default denial of permissions, downloads and popups for untrusted pages.
This is not a network sandbox, an incognito browser, or a guarantee of
cookie isolation. URL validation does not restrict subresources or private
network access. Actual platform behavior must be verified.

Manual desktop acceptance: launch Workspace, open Browser, navigate to a
user-chosen test page, exercise back/forward/reload and current URL, split
the window and open Browser in both panes. Verify only one WebView is
mounted, move focus and confirm retained state, close the visible tab and
reopen it, then release the hidden resource. Save layout, restart and
confirm no page is loaded automatically. Verify a file URL is rejected and
permission/download/popup behavior is denied. No desktop pass is claimed.

Local evidence: 24 isolated core tests passed (3 new tests RED to GREEN),
race detection and vet passed, using Go 1.23.2 with GO111MODULE=off. The
two browser core files match the remotely committed Git blob hashes.
Native integration and headless shell acceptance test are unexecuted
because GitHub DNS and the required full Go 1.27.3+ toolchain remain
unavailable locally.

## Terminal (M2 third slice)

The Linux distribution gate drives the production Workspace terminal view
at 1000×680 and 1200×800 with the *packaged* Ghostty library and a real PTY.
It verifies noncollapsed geometry, actual painted ANSI color, PTY resize
when the sidebar is hidden, retained session when switching tabs, keyboard
focus/input and displayed process exit. Run independently after building:

    MYGO_GHOSTTY_VT="$PWD/apps/workspace/cmd/mygo/dist/linux-amd64/libghostty-vt.so" \
      go test -race -count=1 -run '^TestWorkspaceLiveTerminalLayoutAndInput$' ./apps/workspace/cmd/mygo

This uses the offscreen UI Tester for drawing/input and is not GTK/X11 or
installed desktop acceptance. The separate native Workspace Gate now requires
XTEST clicks and keystrokes through the PTY and both WebViews, observing the
hidden and resized viewports before continuing. A compatible display and
successful execution of that gate and the installed probes remain required.


Open Terminal and explicitly choose Start shell. The existing MyGo terminal
plugin starts the user's local default shell with Ghostty/libghostty-vt.
No shell starts from a restored tab, nor is any command automatically typed.
The lifecycle owner distinguishes idle, active (running or launching),
stopping, and exited. Exit code is available only after the plugin's Done
signal. Natural exit keeps output until released; Close terminal requests
teardown and refuses a replacement until Done. Closing a tab leaves the
session active, and Close hidden terminal releases a hidden session.
Only one pane mounts the singleton terminal; window closure requests cleanup.
Program-initiated clipboard reads and writes are denied in the plugin options.
The user's interactive shell runs with the user's normal privileges; it is
not an agent command API or a sandbox.

On a compatible graphical host, prepare the native terminal library as in
docs/plugins/terminal.md (the MyGo CLI packages native libraries). Run the
repository build and tests, then launch the workspace and open Terminal.
Explicitly start the shell, type a harmless command, switch/split/move views,
reopen a closed tab, exit the shell, inspect the exit code, restart, close
the hidden terminal, and confirm that the process exits. Save the workspace,
restart and verify the restored terminal remains idle. Check the native
library loading error path. Descendant process cleanup and platform-specific
PTY behavior are not yet verified.

Actual local evidence: Go 1.23.2, isolated Core 27/27 tests (3 new lifecycle
tests RED to GREEN), race and vet passed. New terminal core file hashes
match the committed blobs. The lifecycle tests use a fake resource with a
controllable Done signal; they do not execute a native shell. The desktop
integration test, full module build and native Ghostty/PTTY smoke remain
pending. The user's updated host is not connected to this execution container.

## Files (M2 fourth slice)

Open Files, choose a folder using the native picker, and browse its directory
entries. Parent and Refresh are supported. The production adapter uses Go
os.OpenRoot for traversal containment; the core validates single
directory names and refuses non-directory entries. Root grants are memory-only
and can be revoked even when their view is hidden. Restoring a Files tab does
not access any directory. Bounded UTF-8 text preview is available; editing, upload, recursive scan
and deletion are not implemented. Directory reads run off the UI thread; the
5000-entry limit stops enumeration after at most 5001 entries. A pending
operation can be canceled or its folder grant revoked without blocking the
interface on the operation.

Core tests: 30/30 passed in the isolated Go 1.23.2 container, including 3 new
RED-to-GREEN file navigation tests, race detection and vet. The remote files.go
and files_test.go hashes match the locally tested source. Native root grant
test and complete UI compilation require the module's Go 1.27.3+ toolchain
and have not been executed here.

## Cloud development host verification

From a clean checkout of the exact PR commit in the already configured
Go 1.27.4 cloud-host environment, run:

    bash apps/workspace/verify-cloud.sh

This refuses tracked or untracked checkout changes and requires the exact Go
version in go.mod before module or build commands. Ignored build outputs are
not checked. Run `bash apps/workspace/verify-cloud-test.sh` for isolated
preflight regression tests; these use a fake Go executable, not the full build.

This records the HEAD and Go version, verifies dependencies, executes
Workspace tests and Core/system-adapter race tests, runs vet, builds the entire repository
cross-compiles the system adapter for macOS and Windows, and emits the desktop binary and log in a temporary evidence directory.
Set MYGO_FULL_TEST=1 to additionally run the entire repository test suite.
No package install, checkout reset or automatic desktop launch occurs.
The script is syntax-checked but not yet executed on the updated cloud host
from this conversation. Real display/WebView/PTY smoke tests remain separate.

## System Info (M2 fifth slice)

Open System Info and explicitly refresh to sample the local host. Linux currently
uses procfs CPU counters, MemTotal/MemAvailable, /proc/net/dev interface byte
counters (loopback excluded), and statfs for the root filesystem. CPU utilization
is derived from two monotonic counter samples; the first sample intentionally
shows Sampling rather than a fabricated 0%. Memory uses MemAvailable and is
reported unavailable if the kernel does not expose it. Disk uses unprivileged
available blocks. Network values are cumulative byte counters, not rates.
Refresh is user initiated; there is no background polling.

Each metric is optional. Missing, malformed, overflowing or unsupported data
is surfaced as Unavailable, never replaced with zero. The Linux provider is
implemented and fixture-tested. macOS and Windows currently compile through an
explicit unsupported adapter and report all metrics unavailable; native
providers for those platforms remain future work. GPU metrics are not part of
this provider.

Local isolated evidence: 4 core system tests and 6 Linux provider tests passed,
including race detection and vet, on Go 1.23.2. These checks used a temporary
local compatibility shim for the x/sys Statfs API and do not replace the
repository's full Go 1.27.3+ build. The exact Linux provider integration,
native UI build and updated cloud-host verification remain pending.

## Files text preview (M2 sixth slice)

Files now marks regular files and symlinks separately. A selected regular file
can be previewed as UTF-8 text. The core only reads a single filename present
in the current directory snapshot, rejects path separators, directories,
symlinks and non-regular files, rechecks the path and opened handle before
reading, and limits one read to at most 1 MiB. Stale entries replaced by
links or special files are rejected, including changed ancestor directories.
On Unix, nonblocking rooted opens prevent a substituted FIFO from hanging
the open even between checks. Failed navigation and refresh retain the
previous listing; refresh after correcting a path restores normal use. The UI uses a stricter 256 KiB limit and
rejects invalid UTF-8. Preview is read-only; there is no edit, save, delete,
upload, recursive indexing or arbitrary file-open action. A directory grant
is still memory-only and revocable.

Files runs folder open, listing, navigation and preview on a background
worker (at most one operation per workspace Files session). The UI owns the
last successful listing and collects a completed result on the UI thread; a
failed folder selection preserves the previous grant. Closing or switching
tabs does not cancel work. Cancel discards even a queued completion; revoke
also closes the active root. A hidden pending grant can be revoked through
Session Manager. Until an abandoned operation returns and any new root is
closed, new operations are disabled. This does not force an uninterruptible
kernel filesystem call to terminate; the UI remains interactive while waiting.
The OS-root adapter confines access to the selected root,
but path checks are not atomic against concurrent renames, hard links are
not excluded, and this feature is not a malware scanner.

## Command Palette (M2 next slice)

Choose Commands in the window header, search by title, stable command ID or
keywords (including some Chinese terms), and click an enabled Run action.
The existing toolbar and palette share one built-in registry. Layout actions
recheck the active workspace immediately before dispatch. Opening Terminal,
Browser or Files still does not start a shell, navigate or grant directory
access. This registry is UI-owned, not a shell executor or Agent/MCP tool API.
Search is side-effect free; a successful dispatch closes the palette. A
dispatch result only confirms that a registered callback ran; operation-specific
errors remain in the workspace status. Keyboard shortcut binding and an
overlay layout are deferred pending native UI validation.

Evidence: three command registry tests were run in the isolated Go 1.23.2
container (RED compilation failure, GREEN after implementation), plus race
and vet. The two new core file Git blob hashes match the locally tested files.
The existing isolated core directory also passed regression tests, but it
does not contain every latest remote file. Native palette tests and complete
Go 1.27.3+ desktop build are not yet run. The Browser input uses the explicit Go
button rather than relying on an unverified submit callback API.

## Model transport (M3 first slice)

The standard-library-only model adapter implements explicit text-only
OpenAI-compatible Chat Completions calls, using the full endpoint URL and
model name selected by the caller. It does not connect on construction,
automatically attach workspace contents, execute tools, or store credentials.
API keys are passed per call. HTTPS is required except literal loopback HTTP;
redirects and environment proxies are disabled. Requests and responses are
bounded (1 MiB and 2 MiB respectively), requests have a 60-second timeout,
and caller context cancellation is supported. Remote error bodies and raw
transport errors are not exposed. Model replies containing tool calls or
legacy function calls are rejected. Returned text is untrusted content, not
an instruction to execute.

The non-streaming transport has not been wired into a Chat Tab or keychain.
The later streaming slice adds a text-only SSE transport. No live external model or private gateway was contacted.
The six adapter tests ran against local httptest servers with Go 1.23.2,
including a RED-to-GREEN regression for legacy function replies. Race and
vet passed. The two remote blobs match the exact locally tested files.
Full repository/native UI and Go 1.27.4 cloud verification remain pending.


## Model SSE transport (M3 second slice)

Client.Stream shares the existing validated request, endpoint and credential
boundary with Complete. It requests stream=true and requires text/event-stream.
Each nonempty text delta is delivered synchronously to the caller; the caller
must return promptly and retain partial text separately if desired. A successful
Completion requires both a supported finish reason and a [DONE] event. EOF,
cancellation, callback failure, malformed events, unsupported tool/function
calls and unsupported choices fail instead of reporting a completed reply.
The 60-second HTTP timeout still applies. No automatic retry or resume occurs.
Limits: 256 KiB per SSE line/data event, 8 MiB response body read budget,
2 MiB accumulated text. Usage-only events after the final choice are ignored.
Only a single text choice is supported; this is not a general-purpose SSE
implementation or an Agent execution API.

Local evidence: exact model package sources tested on Go 1.23.2 against
local HTTP servers. 11 top-level tests passed (6 existing, 5 streaming);
race and vet passed. Incremental delivery was explicitly verified with a
server that waited for the consumer callback before sending the finish event.
Remote blobs match the locally tested sources. No live model, native Chat
Tab or complete Go 1.27.4 cloud-host build was verified.


## Chat session and native view (M3 third slice)

Open Chat from the toolbar or Commands. Enter a full Chat Completions endpoint,
model name, optional API key, and message, then explicitly choose Send message.
Opening or restoring the tab makes no network request. Chat sends the
prompt and prior completed turns, plus one Search excerpt when you choose
to attach it. Once a send is accepted,
the endpoint and model are bound to the conversation; clear it to switch.
The password field is cleared after accepting a send and on window close.
Credentials are not persisted by Chat; clearing a Go string is not a
guarantee of secure memory erasure. Chat history is not automatically saved
in the workspace snapshot. Explicit **Save chat archive**, followed by
**Confirm archive save**, writes a local plaintext archive and replaces the
previous archive for that session. Unsent drafts are not archived. Do not
include secrets in chat content.
Use **Load chat archive** only in an idle, empty conversation without a
draft, credential or attached excerpt. Review the endpoint and model, then
choose **Confirm restored model** before sending. Loading does not send a
network request.

Use **Chat history** in Explorer or Commands to find explicitly saved
archives in the current workspace, including named conversations whose tabs
were closed before restart. The paginated list shows session IDs and file
modification times, not conversation text. Open a saved Chat tab, choose
**Load chat archive**, and confirm its model before sending. An already
open conversation is focused without replacing its live state. History
does not read archive contents until explicit load, does not create sessions
when listing, and respects the existing 16 named-live-chat limit. Refresh
after files change; links, directories, and unrelated names are excluded.
The directory scan is bounded to 5,000 entries; corrupt archives are rejected
by the existing explicit loader. There is no automatic history loading,
draft recovery or archive deletion.

The concurrent model.ChatSession supports one worker per session, snapshots,
incremental text, cancellation with a stopping state, and a terminal outcome.
Failed/canceled turns retain partial text locally but are excluded from future
requests. Completion requires transport success with matching delivered text
and supported finish reason. Limits: 32 turns, 32 KiB prompt, 256 KiB reply,
512 KiB outgoing history content (the transport also enforces its JSON limit).
The view polls active snapshots at 100 ms intervals, with no direct UI callback
from the network worker. Closing a tab retains its session. Hidden generation
can be stopped from the status area; closing the window requests cancellation.
Chat supports a default conversation and up to 16 independently created
live Chat instances per loaded workspace. Each has its own explicit archive.
The **Sessions** panel shows named Chat capacity. After closing every tab
that references a named Chat, use **Release** to free its slot. Only idle,
empty or fully archived Chats without an unsent draft or attached excerpt
can be released. Wait for generation, inference test and catalog workers
to settle. Releasing a conversation revalidates the local archive against
its current settled turns and model binding; missing, damaged or changed
archives block release. It clears live connection settings, credentials
and the transcript in memory without modifying the archive or removing
settled Run History evidence. It never automatically writes plaintext.
Use **Chat history** to reopen the same ID and explicitly load its saved
conversation again; the default Chat is not evicted.
It is text-only, not a tool-executing Agent. No automatic retries,
reconnection, keychain integration, or token accounting.

Evidence: Go 1.23.2 isolated model package, RED compilation failure before
ChatSession implementation and GREEN after. 15 top-level tests passed
(11 existing transport tests and 4 ChatSession tests), race and vet passed.
The new chat.go/chat_test.go remote blobs match locally tested sources.
One test uses the actual SSE Client with a local HTTP server; cancellation
and history tests use controlled stream functions. Native Chat UI tests
are committed but not executed; no external model endpoint or full
Go 1.27.4 cloud-host desktop build is claimed.


## Merge-readiness follow-up

A rejected chat delta now permanently fails the current turn, even if a
faulty stream adapter ignores the callback error and returns a successful
completion. Partial valid text is preserved and the failed turn is excluded
from subsequent requests. Regression reproduced RED and verified GREEN.
All 16 top-level model package tests, race detection and vet passed in the
Go 1.23.2 isolated model package; both changed blobs were verified against
the tested files.

The separate Workspace Gate workflow runs Linux Go 1.27.4 workspace tests,
core/model/system race tests, vet and desktop binary compilation with the
repository's JavaScript build and desktop runtime dependencies. It does not
replace the existing full cross-platform CI or actual desktop/WebView/PTY
smoke verification. Workflow YAML was parsed and structurally checked
locally; a successful Actions run is not yet established.

## Search an existing local XERJ index

Open **Search** in the toolbar or choose **Open Search** from Commands.
Enter the numeric loopback HTTP origin of a running XERJ node (default
`http://127.0.0.1:9200`), its exact index slug (not a project or folder
name), and search text. Choose **Find passages** or press Enter in the search
field. Results show a source path, a line when supplied and supported by the
passage offset, and a plain-text excerpt. A source is a label, not a link or a verified citation.

See [the XERJ adapter guide](../../plugins/xerj/README.md) to prepare a local
node and look up its indexed slug. Ordinary Search does not install or start
XERJ, scan folders, create indices, or contact a remote node. Connection settings,
queries and results are not written to workspace state. Switching away from
Search does not cancel a running query. To cancel it without reopening Search,
choose **Sessions** and then **Cancel hidden search**. A saved Search tab
reopens idle.

### Use a Search excerpt in Chat

Run Search, then open the Chat conversation that should receive the excerpt.
Choose **Attach Search excerpt**, read the results, and attach one passage.
Use **Review attached excerpt** to see the exact text or **Remove excerpt** to
drop it. **Send message with excerpt** adds the text to the current user
message sent to the displayed model endpoint.

An attachment belongs to its Chat draft. The Search query, index and source
label stay local. The excerpt is consumed when the send is accepted and is
not stored in workspace state or in the archived user turn. Later requests
use the original prompt and the assistant reply as conversation history.
The model may quote the excerpt in its reply. The combined message and
excerpt must fit within Chat's 32 KiB message limit.

### View and stop Chat runs

Open **Run History** from the Explorer or Commands to see generations in
the current Workspace session, including runs whose Chat tab is closed.
Each entry shows its run number, conversation, start time and status.
**Stop run** targets that generation. After a cancellation request, the
run displays `stopping` until the model worker exits, then `canceled`.

Clearing a conversation leaves its run outcomes visible. The history keeps
the most recent 64 entries and preserves active runs while pruning older
finished ones. It displays execution metadata only. The Run History tab
can reopen with the saved layout, but its entries are kept in memory and
start empty after the app restarts.

```

The first test uses a loopback protocol fixture and real temporary files, exercises
model discovery, explicit profile persistence, workspace separation, SSE chat,
archive restore and a follow-up request, and checks that fixture credentials
are absent from persisted files. It does not run model inference, native
widgets or the Linux installer. Before release, repeat the above UI flow
against an actual supported model server, including a failed authentication
attempt and explicit cancellation, and record the tested artifact identity.

The Linux distribution gate also requires the installed provider smoke via
`MYGO_VERIFY_INSTALLED_MODEL=1` and `smoke-install-linux.sh` (both archive and
apt-installed modes). On a compatible graphical host it drives the actual
window through AT-SPI/X11 input using a disposable local catalog/SSE fixture:
discover, save, explicitly apply, run an isolated 8-token inference test
without consuming the draft, surface HTTP 429 and stale readiness, prepare
a retry without dispatch, explicitly send, verify sanitized Run History,
then restart and select the persisted profile with empty readiness/history.
The fixture's HTTP contract is separately checked with
`python3 -B apps/workspace/test-installed-model-fixture.py`; neither this
test nor the widget tester is installed-window execution. The native smoke
does not require XERJ or a model download and is not a real-model inference
or upstream cancellation gate.

The distribution gate compares TAR and DEB executable/library bytes with
the exact clean build and verifies its VCS revision. The installed smoke
checks the actual launcher target and installed executable/library/notice
against the checksummed archive before launching either installation mode.
The negative provenance regression runs without a display and must reject
altered or symlinked payloads before execution.

## Opt-in real Search → Chat → archive regression (Linux x64)

For headless integration acceptance, run from the repository root with the
required Go toolchain, race-test prerequisites, Python 3, curl, and a populated
Go module cache. Prepare the following pinned, trusted distributions first
(including llama.cpp's accompanying shared libraries):

- XERJ v1.0.0-rc.103, Linux x86_64 musl release archive
  (`xerj-1.0.0-rc.103-x86_64-unknown-linux-musl.tar.gz`),
  SHA-256 `cfb2b680ef0f8528c873a5056d4e1e6842b0a53b30d3ee5282dc7cb6d9dbe78b`.
- llama.cpp b12909, Ubuntu x64 release archive
  (`llama-b12909-bin-ubuntu-x64.tar.gz`),
  SHA-256 `ccccd27421ff50287d7cccc4a6e333f519693cbe5077f2c6af333fc562b7457d`.
- Qwen2.5-0.5B-Instruct Q4_0 GGUF, repository revision
  `9217f5db79a29953eb74d5343926648285ec7e67`,
  SHA-256 `7671c0c304e6ce5a7fc577bcb12aba01e2c155cc2efd29b2213c95b18edaf6ed`.

```sh
bash apps/workspace/smoke-search-model-linux.sh /path/to/xerj /path/to/llama-server /path/to/qwen.gguf
```

The script checks the executable and weight hashes before starting anything.
It uses unused numeric-loopback ports, a disposable HOME, two synthetic
documents, a generated test-only key, real lexical search and real CPU model
inference. It removes the temporary state and stops both services on exit.
Never substitute a production model endpoint, real credentials or user data.

The regression exercises Workspace widgets through `ui.NewTester`, checks
real model discovery and explicit profile selection at the default window
size, an actual upstream HTTP 401 and safe failure hint, the exact selected
excerpt sent over HTTP (not the other passage or source metadata), stale-result
rejection, no implicit inference, archive confirmation, profile/workspace
isolation and explicit restore/connection confirmation. After real inference
and a follow-up, it cancels a real HTTP response held by the local relay and
verifies that the incomplete turn is excluded from a subsequent successful
request. This does not establish immediate upstream compute cancellation,
grade model accuracy, or open a native window. The live test is skipped only
when all four `MYGO_COMBINED_*`
fixture variables are empty; partial or invalid configuration fails before
network activity. Ordinary unit tests do not require either service.
This is a local opt-in test, not a substitute for hosted CI, desktop/installer
acceptance or independent review.

## Run from the repository root

Requires the toolchain specified in the root go.mod and the platform
prerequisites in docs/getting-started.md.

    go test ./apps/workspace/core
    go test -race ./apps/workspace/core
    go build -o workspace-dev ./apps/workspace/cmd/mygo
    go run ./apps/workspace/cmd/mygo

On a graphical desktop, open Runtime info, split right or down, focus a pane,
open Home or Runtime info in it, resize by dragging the native divider (double-click resets to 50%), move
an active tab to the next pane, then close an empty pane. Repeat with nested
splits. Verify that moving a tab retains its session reference and closing a
nonempty pane is disabled. The runtime page displays real Go runtime facts,
not sampled CPU utilization or a simulated system monitor.

Choose Light, Dark or System, click Save workspace, quit and reopen.
The saved layout, pane focus, tab order, active tabs and theme should return.
Unsaved changes are explicitly marked. Closing the window or quitting asks whether
to save or discard layout and note changes, including edits in a closed Notes
tab. A failed save keeps the window open. An OS shutdown is not cancelable;
save before ending your session. New IDs avoid
collisions with restored IDs. The app writes state.json under MyGoWorkspace
in os.UserConfigDir(). A corrupt or unsupported file stops startup without
overwriting it. To recover manually, back up the file and move it aside.

The Linux preview carries a `copyright` file in the per-user app directory
(`~/.local/mygo-workspace.app/copyright`) and in the Debian package at
`/usr/share/doc/mygo-workspace/copyright`. The distribution job also records
the packaged binary's Go module inventory in `GO-BUILD-INFO.txt`. That
inventory is an input to reviewing additional linked dependency notices,
not a substitute for them.

To check the native view without a desktop window:
    go test ./apps/workspace/cmd/mygo -run TestWorkspaceShellSplitMoveSave

To probe two real embedded WebViews (does not touch workspace state):
    go run ./apps/workspace/cmd/mygo --webview-smoke

On a graphical Linux/macOS/Windows host, type different text into each page,
drag the divider, hide the second page and restore it; confirm the two pages
retain their own values and keyboard focus works. These are manual acceptance
steps, not verified desktop test results. The probe uses local HTML and
untrusted page options; it does not establish browser storage isolation.

The [Content Lifecycle Contract](content-lifecycle.md) defines the shared
ownership and restore rules for providers, instances, sessions, views and executions.

## Create and switch local workspaces

Choose **Workspaces** in the window header, or run **Switch workspace** from
Commands. Enter a name and choose **Create workspace** to open it. Select
another workspace from the same picker to switch back.

Each workspace has its own layout, theme, Notes, Chat archives and live
sessions. Switching retains the previous workspace's running tasks and unsaved
edits in memory. Closing the window checks unsaved changes in every loaded
workspace. **Save workspace** saves the current layout, and **Save note** saves
the current workspace's note.

On restart, the last selected workspace opens with its saved layout. If that
workspace's directory is missing, MyGo opens **Default** and leaves the saved
selection unchanged. Restore the missing directory to reopen it on the next
launch. To replace the saved selection, select another workspace or choose
**Keep Default on startup** in **Workspaces**. A partially restored directory
without a valid `profile.json` still reports an error. Existing files under `MyGoWorkspace` belong to **Default**. Named workspaces use private
directories under `MyGoWorkspace/workspaces/<id>`. Names are for display, and
stable IDs select storage and the named Browser partitions. The local picker
supports creating up to 32 workspaces including Default.

## Architecture and status

- core owns tab identity, ordering and active selection; a tab is a view
  reference, not an owner of a content session.
- cmd/mygo is the native UI composition root. Only the UI thread mutates
  the workspace. The workspace owns the layout and panes; layout leaves and
  pane identities must match. Tab IDs are unique across the workspace. Background services must later marshal commands to that owner.
- The content manager registers built-in sessions, including Browser,
  Terminal, Files, Notes, Search and Chat. Closing a tab detaches its view
  without destroying the session. Multiple views can share a session; Chat
  also supports independently created instances. Unknown providers are
  rejected and failed opens can be retried. Resourceful sessions have
  explicit release or cancellation actions; window closure requests teardown.
- Versioned workspace snapshots round-trip layout, panes, tabs and selection;
  invalid or unknown versions are rejected. The desktop state uses validated
  versioned JSON, a 4 MiB cap and same-directory temp-file replacement;
  explicit Save avoids synchronous disk writes on each resize frame.
  Each workspace uses its own snapshot and content files. A workspace's
  content files assume a single writing app instance. Power-loss durability
  across platforms is unverified.
  The shell uses native split handles and moves tabs to the next pane in tree order.
- Workspace-only theme tokens use native light/dark/system appearance, theme
  surface/border colors, shared spacing, radius and a green accent.
- Reuse framework native UI, embedded WebViews, terminal and SQLite where
  validated. Do not fork the rendering or window layer.

## Roadmap and release gates

M0: standalone entry, real desktop smoke test, framework capability matrix.
Verify multiple independently managed embedded WebViews on the target
platform, native/WebView focus, clipboard and layout, and existing CI.
M1: themes, workspace identity, recursive split tree, tab operations,
command palette, layout persistence and recovery.
M2: Browser, Terminal, Notes, Files and System Info, with independent
session lifecycle and real data.
M3: model streaming, MCP, scoped context, policy and approvals, artifacts
and run journal. M4 onward: system and application management, advanced
content, extensions and cross-platform release.

No privileged IPC, shell automation, remote listeners, external telemetry,
or model/tool calls are introduced in M0. Later external content and tool
integrations must be isolated from privileged application APIs, default deny
access, and record approvals and actual execution evidence.

Local evidence: 17 core tests passed (13 existing and 4 new storage tests),
including race detection and go vet using Go 1.23.2 in an isolated
standard-library-only directory. The new storage tests failed compilation
before implementation (RED), and passed after (GREEN). The remote storage
file blob hashes match the tested files. Tests covered disk round trip,
replacement, invalid state, oversize input and write-failure cleanup.

Full repository builds with the current Go 1.27.4 toolchain, the native view test, existing CI,
actual desktop startup, packaging and the dual-WebView probe remain
unverified: the local toolchain is Go 1.23.2 and cannot resolve GitHub.
No native UI or cross-platform crash durability pass is claimed.

## Notes (M2 first slice)

Open Notes from the toolbar, type Markdown source, and click Save note.
The note is stored as UTF-8 in notes.md next to state.json (1 MiB maximum).
Layout saving and note saving are independent. Closing and reopening the
Notes tab in the same process retains unsaved edits; the status area offers
Save note changes even when its tab is closed. Closing the window checks
unsaved layout, note edits, and unsaved Chat content in every loaded workspace,
including closed tabs and hidden workspaces. Choose **Save and Close**,
**Close Without Saving**, or **Cancel** for layout and notes. If Chat has
unsent input, an attached excerpt, unarchived turns, or an active generation,
the dialog explicitly identifies Chat loss and defaults to Cancel. Saving
layout and notes never saves a Chat archive; cancel and use Chat's explicit
archive confirmation to retain the conversation. Credentials, unsent drafts
and excerpts are never archived. A failed layout or note save prevents
closing. OS session shutdown is not cancelable. Unsaved drafts are not
automatically recovered after process exit. On restart saved notes are read
when their session is opened or restored. Invalid note data
is rejected rather than overwritten by opening. This is one local note,
not a full note library or conflict-aware multi-instance editor.

## M2 validation

On Go 1.23.2 the isolated, standard-library-only core passed 21 tests
(17 existing and 4 new), race detection and vet. New tests initially
failed compilation before the implementation. The two new core file
blob hashes match the locally tested files. Native shell integration and
its tests were committed but have not been compiled or executed locally.
The root build needs the toolchain specified in go.mod and a reachable dependency source.

## Browser (M2 second slice)

Open Browser from the toolbar. Enter an explicit HTTP or HTTPS address and
choose Go. A native WebView is created only
on a successful explicit navigation request; restored tabs do not start
network requests. Back, Forward, Reload and Use current URL are available.
The address field is an editable request address, not a continuously
synchronized navigation indicator.

The singleton browser session keeps its native resource when tab views
close or move. Only one visible pane mounts the WebView; another view can
take ownership using Show browser here. Close browser page releases the
native resource; when no browser tab is visible, Close hidden browser page
provides the same action. The next Go creates a new view. Browser addresses,
history and page state are not persisted by the workspace.

All browser pages are untrusted, with no application service bindings.
The app rejects non-HTTP(S) navigation requests and retains the framework's
default denial of permissions, downloads and popups for untrusted pages.
This is not a network sandbox, an incognito browser, or a guarantee of
cookie isolation. URL validation does not restrict subresources or private
network access. Actual platform behavior must be verified.

Manual desktop acceptance: launch Workspace, open Browser, navigate to a
user-chosen test page, exercise back/forward/reload and current URL, split
the window and open Browser in both panes. Verify only one WebView is
mounted, move focus and confirm retained state, close the visible tab and
reopen it, then release the hidden resource. Save layout, restart and
confirm no page is loaded automatically. Verify a file URL is rejected and
permission/download/popup behavior is denied. No desktop pass is claimed.

Local evidence: 24 isolated core tests passed (3 new tests RED to GREEN),
race detection and vet passed, using Go 1.23.2 with GO111MODULE=off. The
two browser core files match the remotely committed Git blob hashes.
Native integration and headless shell acceptance test are unexecuted
because GitHub DNS and the required full Go 1.27.3+ toolchain remain
unavailable locally.

## Terminal (M2 third slice)

The Linux distribution gate drives the production Workspace terminal view
at 1000×680 and 1200×800 with the *packaged* Ghostty library and a real PTY.
It verifies noncollapsed geometry, actual painted ANSI color, PTY resize
when the sidebar is hidden, retained session when switching tabs, keyboard
focus/input and displayed process exit. Run independently after building:

    MYGO_GHOSTTY_VT="$PWD/apps/workspace/cmd/mygo/dist/linux-amd64/libghostty-vt.so" \
      go test -race -count=1 -run '^TestWorkspaceLiveTerminalLayoutAndInput$' ./apps/workspace/cmd/mygo

This uses the offscreen UI Tester for drawing/input and is not GTK/X11 or
installed desktop acceptance. The separate native Workspace Gate now requires
XTEST clicks and keystrokes through the PTY and both WebViews, observing the
hidden and resized viewports before continuing. A compatible display and
successful execution of that gate and the installed probes remain required.


Open Terminal and explicitly choose Start shell. The existing MyGo terminal
plugin starts the user's local default shell with Ghostty/libghostty-vt.
No shell starts from a restored tab, nor is any command automatically typed.
The lifecycle owner distinguishes idle, active (running or launching),
stopping, and exited. Exit code is available only after the plugin's Done
signal. Natural exit keeps output until released; Close terminal requests
teardown and refuses a replacement until Done. Closing a tab leaves the
session active, and Close hidden terminal releases a hidden session.
Only one pane mounts the singleton terminal; window closure requests cleanup.
Program-initiated clipboard reads and writes are denied in the plugin options.
The user's interactive shell runs with the user's normal privileges; it is
not an agent command API or a sandbox.

On a compatible graphical host, prepare the native terminal library as in
docs/plugins/terminal.md (the MyGo CLI packages native libraries). Run the
repository build and tests, then launch the workspace and open Terminal.
Explicitly start the shell, type a harmless command, switch/split/move views,
reopen a closed tab, exit the shell, inspect the exit code, restart, close
the hidden terminal, and confirm that the process exits. Save the workspace,
restart and verify the restored terminal remains idle. Check the native
library loading error path. Descendant process cleanup and platform-specific
PTY behavior are not yet verified.

Actual local evidence: Go 1.23.2, isolated Core 27/27 tests (3 new lifecycle
tests RED to GREEN), race and vet passed. New terminal core file hashes
match the committed blobs. The lifecycle tests use a fake resource with a
controllable Done signal; they do not execute a native shell. The desktop
integration test, full module build and native Ghostty/PTTY smoke remain
pending. The user's updated host is not connected to this execution container.

## Files (M2 fourth slice)

Open Files, choose a folder using the native picker, and browse its directory
entries. Parent and Refresh are supported. The production adapter uses Go
os.OpenRoot for traversal containment; the core validates single
directory names and refuses non-directory entries. Root grants are memory-only
and can be revoked even when their view is hidden. Restoring a Files tab does
not access any directory. Bounded UTF-8 text preview is available; editing, upload, recursive scan
and deletion are not implemented. Directory reads run off the UI thread; the
5000-entry limit stops enumeration after at most 5001 entries. A pending
operation can be canceled or its folder grant revoked without blocking the
interface on the operation.

Core tests: 30/30 passed in the isolated Go 1.23.2 container, including 3 new
RED-to-GREEN file navigation tests, race detection and vet. The remote files.go
and files_test.go hashes match the locally tested source. Native root grant
test and complete UI compilation require the module's Go 1.27.3+ toolchain
and have not been executed here.

## Cloud development host verification

From a clean checkout of the exact PR commit in the already configured
Go 1.27.4 cloud-host environment, run:

    bash apps/workspace/verify-cloud.sh

This refuses tracked or untracked checkout changes and requires the exact Go
version in go.mod before module or build commands. Ignored build outputs are
not checked. Run `bash apps/workspace/verify-cloud-test.sh` for isolated
preflight regression tests; these use a fake Go executable, not the full build.

This records the HEAD and Go version, verifies dependencies, executes
Workspace tests and Core/system-adapter race tests, runs vet, builds the entire repository
cross-compiles the system adapter for macOS and Windows, and emits the desktop binary and log in a temporary evidence directory.
Set MYGO_FULL_TEST=1 to additionally run the entire repository test suite.
No package install, checkout reset or automatic desktop launch occurs.
The script is syntax-checked but not yet executed on the updated cloud host
from this conversation. Real display/WebView/PTY smoke tests remain separate.

## System Info (M2 fifth slice)

Open System Info and explicitly refresh to sample the local host. Linux currently
uses procfs CPU counters, MemTotal/MemAvailable, /proc/net/dev interface byte
counters (loopback excluded), and statfs for the root filesystem. CPU utilization
is derived from two monotonic counter samples; the first sample intentionally
shows Sampling rather than a fabricated 0%. Memory uses MemAvailable and is
reported unavailable if the kernel does not expose it. Disk uses unprivileged
available blocks. Network values are cumulative byte counters, not rates.
Refresh is user initiated; there is no background polling.

Each metric is optional. Missing, malformed, overflowing or unsupported data
is surfaced as Unavailable, never replaced with zero. The Linux provider is
implemented and fixture-tested. macOS and Windows currently compile through an
explicit unsupported adapter and report all metrics unavailable; native
providers for those platforms remain future work. GPU metrics are not part of
this provider.

Local isolated evidence: 4 core system tests and 6 Linux provider tests passed,
including race detection and vet, on Go 1.23.2. These checks used a temporary
local compatibility shim for the x/sys Statfs API and do not replace the
repository's full Go 1.27.3+ build. The exact Linux provider integration,
native UI build and updated cloud-host verification remain pending.

## Files text preview (M2 sixth slice)

Files now marks regular files and symlinks separately. A selected regular file
can be previewed as UTF-8 text. The core only reads a single filename present
in the current directory snapshot, rejects path separators, directories,
symlinks and non-regular files, rechecks the path and opened handle before
reading, and limits one read to at most 1 MiB. Stale entries replaced by
links or special files are rejected, including changed ancestor directories.
On Unix, nonblocking rooted opens prevent a substituted FIFO from hanging
the open even between checks. Failed navigation and refresh retain the
previous listing; refresh after correcting a path restores normal use. The UI uses a stricter 256 KiB limit and
rejects invalid UTF-8. Preview is read-only; there is no edit, save, delete,
upload, recursive indexing or arbitrary file-open action. A directory grant
is still memory-only and revocable.

Files runs folder open, listing, navigation and preview on a background
worker (at most one operation per workspace Files session). The UI owns the
last successful listing and collects a completed result on the UI thread; a
failed folder selection preserves the previous grant. Closing or switching
tabs does not cancel work. Cancel discards even a queued completion; revoke
also closes the active root. A hidden pending grant can be revoked through
Session Manager. Until an abandoned operation returns and any new root is
closed, new operations are disabled. This does not force an uninterruptible
kernel filesystem call to terminate; the UI remains interactive while waiting.
The OS-root adapter confines access to the selected root,
but path checks are not atomic against concurrent renames, hard links are
not excluded, and this feature is not a malware scanner.

## Command Palette (M2 next slice)

Choose Commands in the window header, search by title, stable command ID or
keywords (including some Chinese terms), and click an enabled Run action.
The existing toolbar and palette share one built-in registry. Layout actions
recheck the active workspace immediately before dispatch. Opening Terminal,
Browser or Files still does not start a shell, navigate or grant directory
access. This registry is UI-owned, not a shell executor or Agent/MCP tool API.
Search is side-effect free; a successful dispatch closes the palette. A
dispatch result only confirms that a registered callback ran; operation-specific
errors remain in the workspace status. Keyboard shortcut binding and an
overlay layout are deferred pending native UI validation.

Evidence: three command registry tests were run in the isolated Go 1.23.2
container (RED compilation failure, GREEN after implementation), plus race
and vet. The two new core file Git blob hashes match the locally tested files.
The existing isolated core directory also passed regression tests, but it
does not contain every latest remote file. Native palette tests and complete
Go 1.27.3+ desktop build are not yet run. The Browser input uses the explicit Go
button rather than relying on an unverified submit callback API.

## Model transport (M3 first slice)

The standard-library-only model adapter implements explicit text-only
OpenAI-compatible Chat Completions calls, using the full endpoint URL and
model name selected by the caller. It does not connect on construction,
automatically attach workspace contents, execute tools, or store credentials.
API keys are passed per call. HTTPS is required except literal loopback HTTP;
redirects and environment proxies are disabled. Requests and responses are
bounded (1 MiB and 2 MiB respectively), requests have a 60-second timeout,
and caller context cancellation is supported. Remote error bodies and raw
transport errors are not exposed. Model replies containing tool calls or
legacy function calls are rejected. Returned text is untrusted content, not
an instruction to execute.

The non-streaming transport has not been wired into a Chat Tab or keychain.
The later streaming slice adds a text-only SSE transport. No live external model or private gateway was contacted.
The six adapter tests ran against local httptest servers with Go 1.23.2,
including a RED-to-GREEN regression for legacy function replies. Race and
vet passed. The two remote blobs match the exact locally tested files.
Full repository/native UI and Go 1.27.4 cloud verification remain pending.


## Model SSE transport (M3 second slice)

Client.Stream shares the existing validated request, endpoint and credential
boundary with Complete. It requests stream=true and requires text/event-stream.
Each nonempty text delta is delivered synchronously to the caller; the caller
must return promptly and retain partial text separately if desired. A successful
Completion requires both a supported finish reason and a [DONE] event. EOF,
cancellation, callback failure, malformed events, unsupported tool/function
calls and unsupported choices fail instead of reporting a completed reply.
The 60-second HTTP timeout still applies. No automatic retry or resume occurs.
Limits: 256 KiB per SSE line/data event, 8 MiB response body read budget,
2 MiB accumulated text. Usage-only events after the final choice are ignored.
Only a single text choice is supported; this is not a general-purpose SSE
implementation or an Agent execution API.

Local evidence: exact model package sources tested on Go 1.23.2 against
local HTTP servers. 11 top-level tests passed (6 existing, 5 streaming);
race and vet passed. Incremental delivery was explicitly verified with a
server that waited for the consumer callback before sending the finish event.
Remote blobs match the locally tested sources. No live model, native Chat
Tab or complete Go 1.27.4 cloud-host build was verified.


## Chat session and native view (M3 third slice)

Open Chat from the toolbar or Commands. Enter a full Chat Completions endpoint,
model name, optional API key, and message, then explicitly choose Send message.
Opening or restoring the tab makes no network request. Chat sends the
prompt and prior completed turns, plus one Search excerpt when you choose
to attach it. Once a send is accepted,
the endpoint and model are bound to the conversation; clear it to switch.
The password field is cleared after accepting a send and on window close.
Credentials are not persisted by Chat; clearing a Go string is not a
guarantee of secure memory erasure. Chat history is not automatically saved
in the workspace snapshot. Explicit **Save chat archive**, followed by
**Confirm archive save**, writes a local plaintext archive and replaces the
previous archive for that session. Unsent drafts are not archived. Do not
include secrets in chat content.
Use **Load chat archive** only in an idle, empty conversation without a
draft, credential or attached excerpt. Review the endpoint and model, then
choose **Confirm restored model** before sending. Loading does not send a
network request.

Use **Chat history** in Explorer or Commands to find explicitly saved
archives in the current workspace, including named conversations whose tabs
were closed before restart. The paginated list shows session IDs and file
modification times, not conversation text. Open a saved Chat tab, choose
**Load chat archive**, and confirm its model before sending. An already
open conversation is focused without replacing its live state. History
does not read archive contents until explicit load, does not create sessions
when listing, and respects the existing 16 named-live-chat limit. Refresh
after files change; links, directories, and unrelated names are excluded.
The directory scan is bounded to 5,000 entries; corrupt archives are rejected
by the existing explicit loader. There is no automatic history loading,
draft recovery or archive deletion.

The concurrent model.ChatSession supports one worker per session, snapshots,
incremental text, cancellation with a stopping state, and a terminal outcome.
Failed/canceled turns retain partial text locally but are excluded from future
requests. Completion requires transport success with matching delivered text
and supported finish reason. Limits: 32 turns, 32 KiB prompt, 256 KiB reply,
512 KiB outgoing history content (the transport also enforces its JSON limit).
The view polls active snapshots at 100 ms intervals, with no direct UI callback
from the network worker. Closing a tab retains its session. Hidden generation
can be stopped from the status area; closing the window requests cancellation.
Chat supports a default conversation and up to 16 independently created
live Chat instances per loaded workspace. Each has its own explicit archive.
The **Sessions** panel shows named Chat capacity. After closing every tab
that references a named Chat, use **Release** to free its slot. Only idle,
empty or fully archived Chats without an unsent draft or attached excerpt
can be released. Wait for generation, inference test and catalog workers
to settle. Releasing a conversation revalidates the local archive against
its current settled turns and model binding; missing, damaged or changed
archives block release. It clears live connection settings, credentials
and the transcript in memory without modifying the archive or removing
settled Run History evidence. It never automatically writes plaintext.
Use **Chat history** to reopen the same ID and explicitly load its saved
conversation again; the default Chat is not evicted.
It is text-only, not a tool-executing Agent. No automatic retries,
reconnection, keychain integration, or token accounting.

Evidence: Go 1.23.2 isolated model package, RED compilation failure before
ChatSession implementation and GREEN after. 15 top-level tests passed
(11 existing transport tests and 4 ChatSession tests), race and vet passed.
The new chat.go/chat_test.go remote blobs match locally tested sources.
One test uses the actual SSE Client with a local HTTP server; cancellation
and history tests use controlled stream functions. Native Chat UI tests
are committed but not executed; no external model endpoint or full
Go 1.27.4 cloud-host desktop build is claimed.


## Merge-readiness follow-up

A rejected chat delta now permanently fails the current turn, even if a
faulty stream adapter ignores the callback error and returns a successful
completion. Partial valid text is preserved and the failed turn is excluded
from subsequent requests. Regression reproduced RED and verified GREEN.
All 16 top-level model package tests, race detection and vet passed in the
Go 1.23.2 isolated model package; both changed blobs were verified against
the tested files.

The separate Workspace Gate workflow runs Linux Go 1.27.4 workspace tests,
core/model/system race tests, vet and desktop binary compilation with the
repository's JavaScript build and desktop runtime dependencies. It does not
replace the existing full cross-platform CI or actual desktop/WebView/PTY
smoke verification. Workflow YAML was parsed and structurally checked
locally; a successful Actions run is not yet established.

## Search an existing local XERJ index

Open **Search** in the toolbar or choose **Open Search** from Commands.
Enter the numeric loopback HTTP origin of a running XERJ node (default
`http://127.0.0.1:9200`), its exact index slug (not a project or folder
name), and search text. Choose **Find passages** or press Enter in the search
field. Results show a source path, a line when supplied and supported by the
passage offset, and a plain-text excerpt. A source is a label, not a link or a verified citation.

See [the XERJ adapter guide](../../plugins/xerj/README.md) to prepare a local
node and look up its indexed slug. Ordinary Search does not install or start
XERJ, scan folders, create indices, or contact a remote node. Connection settings,
queries and results are not written to workspace state. Switching away from
Search does not cancel a running query. To cancel it without reopening Search,
choose **Sessions** and then **Cancel hidden search**. A saved Search tab
reopens idle.

### Use a Search excerpt in Chat

Run Search, then open the Chat conversation that should receive the excerpt.
Choose **Attach Search excerpt**, read the results, and attach one passage.
Use **Review attached excerpt** to see the exact text or **Remove excerpt** to
drop it. **Send message with excerpt** adds the text to the current user
message sent to the displayed model endpoint.

An attachment belongs to its Chat draft. The Search query, index and source
label stay local. The excerpt is consumed when the send is accepted and is
not stored in workspace state or in the archived user turn. Later requests
use the original prompt and the assistant reply as conversation history.
The model may quote the excerpt in its reply. The combined message and
excerpt must fit within Chat's 32 KiB message limit.

### View and stop Chat runs

Open **Run History** from the Explorer or Commands to see generations in
the current Workspace session, including runs whose Chat tab is closed.
Each entry shows its run number, conversation, start time and status.
**Stop run** targets that generation. After a cancellation request, the
run displays `stopping` until the model worker exits, then `canceled`.

Clearing a conversation leaves its run outcomes visible. The history keeps
the most recent 64 entries and preserves active runs while pruning older
finished ones. It displays execution metadata only. The Run History tab
can reopen with the saved layout, but its entries are kept in memory and
start empty after the app restarts.

### Preview producer/consumer contract regression

`python3 -B apps/workspace/test-preview-producer-contract.py` executes the
provenance step extracted from Workspace Distribution against a disposable
two-parent Git merge and feeds its generated manifest and provenance to the
offline verifier. Actual Git, Bash and checksum utilities are used; package
bytes, Go build metadata and the toolchain version string are synthetic.
It checks a valid PR fixture, rejects a non-PR bundle, and requires the
producer to reject a wrong commit, a changed payload and disabled installed
Search acceptance. Workspace Gate runs this regression in addition to the
existing verifier unit suite. It does not build, install or authenticate a
real Preview package or expand artifact upload/release eligibility.

### Required Go test evidence lifecycle

The shared `check-required-go-tests.py` now requires a package start, one
ordered run/pass pair for every named required test (including explicitly
listed subtests), and a successful package terminal event after those
tests. Truncated, duplicate, out-of-order and failed/skipped required
lifecycles are rejected. Interleaved packages and skips of unrequired
tests remain supported. The regression covers both complete and malformed
JSON event sequences. The checker is a consistency gate for trusted logs,
not authentication, freshness or proof against fabricated events; callers
must still preserve the actual command exit status, use uncached execution,
and retain exact candidate provenance. Workspace Gate runs its regression.
