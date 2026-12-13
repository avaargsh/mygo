#!/usr/bin/env python3
"""Drive the installed GTK application using AT-SPI labels and X11 input."""

import json
import os
import shlex
import subprocess
import sys
import tempfile
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from threading import Event, Lock, Thread
from urllib.parse import urlsplit


def walk(node):
    yield node
    try:
        for i in range(node.childCount):
            child = node.getChildAtIndex(i)
            if child is not None:
                yield from walk(child)
    except (LookupError, RuntimeError):
        return


def find(name, *, contains=False, component=False):
    deadline = time.monotonic() + 12
    observed = []
    while time.monotonic() < deadline:
        observed = []
        for node in walk(pyatspi.Registry.getDesktop(0)):
            try:
                label = node.name or ""
                observed.append(label)
                match = name.casefold() in label.casefold() if contains else name == label
                if not match:
                    continue
                if not component:
                    return node
                bounds = node.queryComponent().getExtents(pyatspi.DESKTOP_COORDS)
                if bounds.width > 0 and bounds.height > 0:
                    return bounds
            except (LookupError, NotImplementedError, RuntimeError):
                continue
        time.sleep(0.15)
    raise RuntimeError(f"Missing on-screen {name!r}; labels: {sorted(set(observed))[:100]}")


def xdotool(*args):
    subprocess.run(["xdotool", *args], check=True, timeout=5)


def click(label):
    bounds = find(label, component=True)
    xdotool("mousemove", str(bounds.x + bounds.width // 2), str(bounds.y + bounds.height // 2), "click", "1")


def enter(label, value):
    node = find(label)
    bounds = find(label, component=True)
    # Click the first editable line, not the middle of a multiline editor.
    dx = min(16, bounds.width // 2)
    dy = min(12, bounds.height // 2)
    xdotool("mousemove", str(bounds.x + dx), str(bounds.y + dy), "click", "1")
    deadline = time.monotonic() + 3
    focused = False
    while time.monotonic() < deadline:
        if find(label).getState().contains(pyatspi.STATE_FOCUSED):
            focused = True
            break
        time.sleep(0.05)
    xdotool("key", "--clearmodifiers", "ctrl+a")
    xdotool("type", "--clearmodifiers", "--delay", "5", value)
    deadline = time.monotonic() + 3
    while time.monotonic() < deadline:
        actual = find(label).queryText().getText(0, -1)
        if actual == value:
            return
        time.sleep(0.05)
    raise RuntimeError(
        f"Input {label!r} ({node.getRoleName()}, bounds={bounds}, focused={focused}) "
        f"value was {actual!r}, expected {value!r}"
    )


NOTE = "Workspace note acceptance marker"
QUESTION = "What is the synthetic Workspace marker?"
ANSWER = "The synthetic Workspace marker is blue."
PROBE_PROMPT = "Reply with exactly OK."
PRIVATE_PROVIDER_BODY = "private-native-model-fixture-body"
MODEL = "workspace-fixture"
PROFILE_ID = "native-model"
PROFILE_NAME = "Native model fixture"


def workspace_fixture(page_requested, model_requested, record_model, *, fail_first_chat=False):
    """Shared loopback protocol fixture; independent of the native AT-SPI driver."""
    chat_count, chat_lock = 0, Lock()
    class Fixture(BaseHTTPRequestHandler):
        def do_GET(self):
            if self.path == "/v1/models":
                record_model("catalog")
                if self.headers.get("Authorization"):
                    self.send_error(400)
                    return
                body = json.dumps({"object": "list", "data": [{"id": MODEL}]}).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)
                return
            if self.path != "/workspace-probe":
                self.send_error(404)
                return
            page = b"<!doctype html><title>Workspace fixture</title><p>Local web page</p>"
            self.send_response(200)
            self.send_header("Content-Type", "text/html; charset=utf-8")
            self.send_header("Content-Length", str(len(page)))
            self.end_headers()
            self.wfile.write(page)
            page_requested.set()

        def do_POST(self):
            nonlocal chat_count
            if self.path != "/v1/chat/completions":
                self.send_error(404)
                return
            try:
                length = int(self.headers["Content-Length"])
                if not 0 < length <= 65536:
                    raise ValueError("invalid fixture body length")
                request = json.loads(self.rfile.read(length))
            except (TypeError, ValueError):
                request = {}
            common = (
                isinstance(request, dict)
                and request.get("model") == MODEL
                and request.get("stream") is True
                and not self.headers.get("Authorization")
            )
            if common and request.get("messages") == [{"role": "user", "content": PROBE_PROMPT}] and (
                type(request.get("max_tokens")) is int and request["max_tokens"] == 8
            ):
                record_model("probe")
                answer = "OK"
                is_chat = False
            elif common and request.get("messages") == [{"role": "user", "content": QUESTION}] and "max_tokens" not in request:
                record_model("chat")
                with chat_lock:
                    chat_count += 1
                    fail = fail_first_chat and chat_count == 1
                if fail:
                    self.send_error(429, PRIVATE_PROVIDER_BODY)
                    return
                answer = ANSWER
                is_chat = True
            else:
                record_model("invalid")
                self.send_error(400)
                return
            events = [
                {"choices": [{"index": 0, "delta": {"role": "assistant", "content": answer}}]},
                {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}]},
            ]
            body = ("".join(f"data: {json.dumps(e)}\n\n" for e in events) + "data: [DONE]\n\n").encode()
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            if is_chat:
                model_requested.set()

    return Fixture


def exercise_workspace():
    page_requested, model_requested = Event(), Event()
    with ThreadingHTTPServer(("127.0.0.1", 0), workspace_fixture(page_requested, model_requested, lambda _: None)) as server:
        worker = Thread(target=server.serve_forever, daemon=True)
        worker.start()
        origin = f"http://127.0.0.1:{server.server_port}"
        try:
            state = os.path.join(os.environ["XDG_CONFIG_HOME"], "MyGoWorkspace", "state.json")
            with open(state, encoding="utf-8") as file:
                search_pane = json.load(file)["workspace"]["activePane"]
            click("Search (active)")
            click("Move tab to next pane")
            find("pane-root (focused)")
            click("Close Home")
            click(search_pane)
            find(f"{search_pane} (focused)")

            divider = find("divider", contains=True, component=True)
            x, y = divider.x + divider.width // 2, divider.y + divider.height // 2
            xdotool("mousemove", str(x), str(y), "mousedown", "1", "mousemove", str(x + 70), str(y), "sleep", "0.2", "mouseup", "1")
            click("Browser")
            enter("Browser address", origin + "/workspace-probe")
            click("Go")
            if not page_requested.wait(10):
                raise RuntimeError("Browser tab did not request the loopback web page")
            print("PASS: installed Browser loaded the loopback fixture page")

            click("Terminal")
            click("Start shell")
            find("Terminal: running")
            print("PASS: installed Terminal started a local shell")

            click("Notes")
            enter("Markdown source", NOTE)
            click("Save note")
            find("Note saved")
            note = os.path.join(os.environ["XDG_CONFIG_HOME"], "MyGoWorkspace", "notes.md")
            with open(note, encoding="utf-8") as file:
                if file.read().strip() != NOTE:
                    raise RuntimeError("Saved note did not match typed text")
            print("PASS: installed Notes saved edited Markdown")

            click("Chat")
            enter("Chat completions endpoint", origin + "/v1/chat/completions")
            enter("Model name", MODEL)
            enter("Message", QUESTION)
            send = find("Send message")
            if not send.getState().contains(pyatspi.STATE_ENABLED):
                raise RuntimeError("Send message stayed disabled after text entry")
            bounds = send.queryComponent().getExtents(pyatspi.DESKTOP_COORDS)
            window = find("MyGo Workspace", component=True)
            if not (
                window.x <= bounds.x < window.x + window.width
                and window.y <= bounds.y
                and bounds.y + bounds.height <= window.y + window.height
            ):
                raise RuntimeError(f"Send message is clipped: control {bounds}, window {window}")
            click("Send message")
            if not model_requested.wait(10):
                labels = sorted({node.name for node in walk(pyatspi.Registry.getDesktop(0)) if node.name})
                raise RuntimeError(f"Chat did not reach the local model fixture. Labels: {labels[:100]}")
            find(ANSWER, contains=True)
            find("Finish: stop")
            print("PASS: installed Chat rendered and completed a streamed response without credentials")

            click("Search (active)")
            find("Search local documents")
        finally:
            server.shutdown()
            worker.join(timeout=5)

def saved_provider(expected_endpoint=None):
    path = os.path.join(os.environ["XDG_CONFIG_HOME"], "MyGoWorkspace", "providers.json")
    with open(path, encoding="utf-8") as file:
        registry = json.load(file)
    profiles = registry.get("profiles", [])
    if len(profiles) != 1:
        raise RuntimeError("Expected exactly one installed fixture provider")
    endpoint = profiles[0].get("endpoint", "")
    url = urlsplit(endpoint)
    if (
        url.scheme != "http" or url.hostname != "127.0.0.1" or url.port is None
        or url.path != "/v1/chat/completions" or url.query or url.fragment or url.username or url.password
        or (expected_endpoint is not None and endpoint != expected_endpoint)
    ):
        raise RuntimeError("Saved provider endpoint is not the expected loopback fixture")
    expected = {
        "version": 1, "default_id": PROFILE_ID,
        "profiles": [{"id": PROFILE_ID, "name": PROFILE_NAME, "endpoint": endpoint, "model": MODEL}],
    }
    if registry != expected:
        raise RuntimeError("Unexpected provider registry schema or values")
    return endpoint


def assert_applied_provider(endpoint):
    # Model providers is hidden by the modal. Waiting for it again verifies
    # that the Use profile action closed the modal before inspecting inputs.
    find("Model providers")
    for label, expected in (("Chat completions endpoint", endpoint), ("Model name", MODEL)):
        if find(label).queryText().getText(0, -1) != expected:
            raise RuntimeError(f"Explicit provider selection did not update {label}")


def exercise_provider():
    requests, lock = [], Lock()
    model_requested = Event()

    def record(request):
        with lock:
            requests.append(request)

    def require_requests(expected):
        with lock:
            if requests != expected:
                raise RuntimeError(f"Unexpected model request sequence: {requests!r}, expected {expected!r}")

    handler = workspace_fixture(Event(), model_requested, record, fail_first_chat=True)
    with ThreadingHTTPServer(("127.0.0.1", 0), handler) as server:
        worker = Thread(target=server.serve_forever, daemon=True)
        worker.start()
        endpoint = f"http://127.0.0.1:{server.server_port}/v1/chat/completions"
        try:
            click("Chat")
            click("Model providers")
            enter("Profile ID", PROFILE_ID)
            enter("Display name", PROFILE_NAME)
            enter("Chat completions endpoint", endpoint)
            require_requests([])
            click("Discover models")
            click(MODEL)
            require_requests(["catalog"])
            click("Save as default")
            find(f"{PROFILE_NAME} ({PROFILE_ID}) · Default")
            saved_provider(endpoint)
            # No scroll or direct handler invocation: the first-use action
            # must be actually clickable after closing the discovered list.
            click("Use profile")
            assert_applied_provider(endpoint)
            require_requests(["catalog"])
            print("PASS: installed Model discovered, saved and explicitly applied a provider without generating")
            # A probe must be explicit and isolated, even with an unsent draft.
            enter("Message", QUESTION)
            click("Test model inference")
            find("Last model inference succeeded.")
            require_requests(["catalog", "probe"])
            assert_applied_provider(endpoint)
            if find("Message").queryText().getText(0, -1) != QUESTION:
                raise RuntimeError("Inference test overwrote the unsent Chat draft")
            if find("Clear conversation").getState().contains(pyatspi.STATE_ENABLED):
                raise RuntimeError("Inference test created a Chat turn")
            print("PASS: installed Model verified isolated 8-token inference without changing Chat")

            click("Send message")
            find("Assistant · failed")
            find("Chat failed after the last successful model test; test again if needed.")
            find("Rate limited (HTTP 429). Wait or check your quota before retrying.")
            require_requests(["catalog", "probe", "chat"])
            click("Prepare retry draft")
            if find("Message").queryText().getText(0, -1) != QUESTION:
                raise RuntimeError("Retry did not restore the failed prompt")
            require_requests(["catalog", "probe", "chat"])
            click("Send message")
            if not model_requested.wait(10):
                raise RuntimeError("Installed Model did not reach its loopback streaming fixture")
            find(ANSWER, contains=True)
            find("Finish: stop")
            require_requests(["catalog", "probe", "chat", "chat"])
            print("PASS: installed Model exposed the failure, invalidated readiness, and required explicit retry")

            click("Run History")
            find("Run 1 · failed")
            find("Failure: rate_limit (HTTP 429)")
            find("Run 2 · completed")
            # Inspect only the current app: these fixture strings must not appear
            # in its process-local diagnostics or leak a provider response body.
            labels = {node.name or "" for node in walk(find("MyGo Workspace"))}
            if not {"Run 1 · failed", "Run 2 · completed", "Failure: rate_limit (HTTP 429)"}.issubset(labels):
                raise RuntimeError("Could not inspect Run History's app accessibility subtree")
            for label in labels:
                if any(private in label for private in (QUESTION, ANSWER, PRIVATE_PROVIDER_BODY, endpoint)):
                    raise RuntimeError("Run History exposed private model data")
            require_requests(["catalog", "probe", "chat", "chat"])
            print("PASS: installed Run History retained sanitized failure and distinct retry outcomes")
            click("Chat")
            find("Model chat")
            require_requests(["catalog", "probe", "chat", "chat"])
        finally:
            server.shutdown()
            worker.join(timeout=5)


def check_restored_provider():
    endpoint = saved_provider()
    # Chat is restored as the active tab. It must reopen idle, not
    # automatically bind or replay the saved conversation.
    find("Model providers")
    for label in ("Chat completions endpoint", "Model name", "Message"):
        if find(label).queryText().getText(0, -1):
            raise RuntimeError(f"Restart unexpectedly restored Chat input {label}")
    for node in walk(pyatspi.Registry.getDesktop(0)):
        if node.name in (QUESTION, ANSWER, "Assistant · completed"):
            raise RuntimeError("Restart unexpectedly restored the synthetic Chat transcript")
    # Inspect runtime-only evidence before applying a profile, since explicit
    # profile selection itself intentionally invalidates readiness.
    for node in walk(find("MyGo Workspace")):
        if (node.name or "").startswith(("Last model inference", "Last test:", "Chat failed after the last successful model test")):
            raise RuntimeError("Restart restored stale model readiness evidence")
    click("Run History")
    find("No Chat runs in this session.")
    click("Chat")
    find("Model providers")
    click("Model providers")
    find(f"{PROFILE_NAME} ({PROFILE_ID}) · Default")
    click("Use profile")
    assert_applied_provider(endpoint)
    print("PASS: installed registry survived restart, readiness and run history did not; explicit selection required")


def check_restored_workspace():
    click("Notes")
    value = find("Markdown source").queryText().getText(0, -1)
    if value.strip() != NOTE:
        raise RuntimeError("Saved note did not reopen with its contents")
    click("Terminal")
    find("Start shell to open a local interactive terminal.")
    click("Search")
    find("Search local documents")
    print("PASS: saved note restored and restored Terminal remained idle")

def terminal_view():
    """Find the terminal surface, not the identically named launcher button."""
    deadline = time.monotonic() + 12
    while time.monotonic() < deadline:
        for node in walk(pyatspi.Registry.getDesktop(0)):
            try:
                if node.name != "Terminal" or node.getRole() == pyatspi.ROLE_PUSH_BUTTON:
                    continue
                if not node.getState().contains(pyatspi.STATE_FOCUSABLE):
                    continue
                bounds = node.queryComponent().getExtents(pyatspi.DESKTOP_COORDS)
                return node, bounds
            except (LookupError, NotImplementedError, RuntimeError):
                continue
        time.sleep(0.15)
    raise RuntimeError("No accessible focusable Terminal surface")


def exercise_terminal_interaction():
    # Run in a disposable HOME with a fresh, idle Terminal tab already active.
    home = os.environ.get("MYGO_TERMINAL_TEST_HOME")
    if not home or not os.path.isabs(home) or os.path.realpath(home) != os.path.realpath(os.environ["HOME"]):
        raise RuntimeError("Set MYGO_TERMINAL_TEST_HOME to the disposable application HOME")
    find("Start shell to open a local interactive terminal.")
    click("Start shell")
    find("Terminal: running")
    _, bounds = terminal_view()
    window = find("MyGo Workspace", component=True)
    # This dedicated probe assumes a normal desktop window, not a tiny split.
    # A nonzero rectangle alone would accept the observed cursor-only sliver.
    if (
        bounds.width < 160 or bounds.height < 100
        or bounds.x < window.x or bounds.y < window.y
        or bounds.x + bounds.width > window.x + window.width
        or bounds.y + bounds.height > window.y + window.height
    ):
        raise RuntimeError(f"Terminal surface is too small or clipped: {bounds}; window={window}")
    print(f"PASS: Terminal surface geometry {bounds}", flush=True)
    xdotool("mousemove", str(bounds.x + bounds.width // 2), str(bounds.y + bounds.height // 2), "click", "1")
    deadline = time.monotonic() + 3
    while not terminal_view()[0].getState().contains(pyatspi.STATE_FOCUSED):
        if time.monotonic() >= deadline:
            raise RuntimeError("Click did not focus the Terminal surface")
        time.sleep(0.05)
    print("PASS: Terminal surface acquired keyboard focus", flush=True)

    with tempfile.TemporaryDirectory(prefix="mygo-pty-probe-", dir=home) as directory:
        marker = os.path.join(directory, "marker")
        size = os.path.join(directory, "size")
        command = (
            "printf '%s' mygo-pty-ok > " + shlex.quote(marker)
            + "; stty size > " + shlex.quote(size)
        )
        xdotool("type", "--clearmodifiers", "--delay", "5", command)
        xdotool("key", "--clearmodifiers", "Return")
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            if os.path.isfile(marker) and os.path.isfile(size):
                with open(marker, encoding="utf-8") as file:
                    value = file.read()
                with open(size, encoding="utf-8") as file:
                    dimensions = file.read().split()
                if value == "mygo-pty-ok" and len(dimensions) == 2:
                    rows, cols = map(int, dimensions)
                    if rows < 4 or cols < 10:
                        raise RuntimeError(f"Unusable PTY dimensions: {rows}x{cols}")
                    print(f"PASS: typed command executed in PTY ({rows}x{cols})", flush=True)
                    break
            time.sleep(0.1)
        else:
            raise RuntimeError("Typed command did not produce the expected marker and PTY size")

        xdotool("type", "--clearmodifiers", "--delay", "5", "exit 7")
        xdotool("key", "--clearmodifiers", "Return")
        find("Exit code: 7")
        print("PASS: natural shell exit code 7 displayed", flush=True)


def main():
    global pyatspi
    import pyatspi

    if sys.argv[1:] == ["--provider"]:
        exercise_provider()
        return
    if sys.argv[1:] == ["--check-provider"]:
        check_restored_provider()
        return
    if sys.argv[1:] == ["--open-terminal-interaction"]:
        click("Terminal")
        exercise_terminal_interaction()
        return
    if sys.argv[1:] == ["--terminal-interaction"]:
        exercise_terminal_interaction()
        return
    if sys.argv[1:] == ["--workspace"]:
        exercise_workspace()
        return
    if sys.argv[1:] == ["--check-workspace"]:
        check_restored_workspace()
        return
    if sys.argv[1:] == ["--check-idle"]:
        find("Search local documents")
        for label in ("Exact index name", "Search text"):
            value = find(label).queryText().getText(0, -1)
            if value:
                raise RuntimeError(f"Restart restored private {label}")
        if find("Find passages").getState().contains(pyatspi.STATE_ENABLED):
            raise RuntimeError("Restored Search should require fresh input")
        print("PASS: installed Search tab reopened idle without saved index or query")
        return

    index = os.environ["MYGO_XERJ_APP_LIVE_INDEX"]
    click("Search")
    find("Search local documents")
    enter("Exact index name", index)
    enter("Search text", "asterquill")
    keyboard = os.environ.get("MYGO_XERJ_SEARCH_KEYBOARD") == "1"
    if keyboard:
        if not find("Search text").getState().contains(pyatspi.STATE_FOCUSED):
            raise RuntimeError("Cannot submit with Enter: Search text does not have focus")
        xdotool("key", "--clearmodifiers", "Return")
    else:
        click("Find passages")
    find('"guide.md":1', contains=True)
    find("synthetic runbook verification marker", contains=True)
    method = "Enter" if keyboard else "Find passages"
    print(f"PASS: installed GTK Search ({method}) returned the real XERJ excerpt and guide.md:1 from {index}")


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, subprocess.SubprocessError) as error:
        sys.exit(str(error))
