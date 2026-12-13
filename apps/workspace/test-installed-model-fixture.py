#!/usr/bin/env python3
"""Exercise the installed provider HTTP fixture without claiming native UI."""
import importlib.util
import json
import sys
import unittest
from http.client import HTTPConnection
from http.server import ThreadingHTTPServer
from pathlib import Path
from threading import Event, Thread

sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("installed_probe", Path(__file__).with_name("probe-installed-search-linux.py"))
probe = importlib.util.module_from_spec(spec)
spec.loader.exec_module(probe)


class InstalledModelFixtureTest(unittest.TestCase):
    def start_fixture(self, fail_first_chat=False):
        self.requests = []
        self.completed = Event()
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), probe.workspace_fixture(
            Event(), self.completed, self.requests.append, fail_first_chat=fail_first_chat,
        ))
        self.worker = Thread(target=self.server.serve_forever, daemon=True)
        self.worker.start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.worker.join, 5)
        self.addCleanup(self.server.shutdown)

    def request(self, method, path, payload=None, headers=None):
        c = HTTPConnection("127.0.0.1", self.server.server_port, timeout=5)
        try:
            c.request(method, path, body=json.dumps(payload).encode() if payload is not None else None,
                      headers=headers or {})
            r = c.getresponse()
            return r.status, r.read()
        finally:
            c.close()

    def post(self, prompt, **options):
        payload = {"model": probe.MODEL, "stream": True,
                   "messages": [{"role": "user", "content": prompt}]}
        payload.update(options)
        return self.request("POST", "/v1/chat/completions", payload)

    def test_explicit_probe_then_failure_and_retry(self):
        self.start_fixture(fail_first_chat=True)
        status, body = self.request("GET", "/v1/models")
        self.assertEqual(status, 200)
        self.assertEqual(json.loads(body)["data"], [{"id": probe.MODEL}])
        status, body = self.post(probe.PROBE_PROMPT, max_tokens=8)
        self.assertEqual(status, 200)
        self.assertIn(b"OK", body)
        self.assertIn(b"data: [DONE]", body)
        self.assertFalse(self.completed.is_set(), "probe falsely reported Chat completion")
        status, body = self.post(probe.QUESTION)
        self.assertEqual(status, 429)
        self.assertIn(probe.PRIVATE_PROVIDER_BODY.encode(), body)
        self.assertFalse(self.completed.is_set())
        status, body = self.post(probe.QUESTION)
        self.assertEqual(status, 200)
        self.assertIn(probe.ANSWER.encode(), body)
        self.assertIn(b"data: [DONE]", body)
        self.assertTrue(self.completed.wait(1))
        self.assertEqual(self.requests, ["catalog", "probe", "chat", "chat"])

    def test_invalid_requests_do_not_consume_first_chat_failure(self):
        self.start_fixture(fail_first_chat=True)
        bad_requests = [
            (probe.PROBE_PROMPT, {}),
            (probe.PROBE_PROMPT, {"max_tokens": 7}),
            (probe.PROBE_PROMPT, {"max_tokens": 8, "messages": [
                {"role": "user", "content": "leaked history"},
                {"role": "user", "content": probe.PROBE_PROMPT},
            ]}),
            (probe.QUESTION, {"max_tokens": 8}),
            (probe.QUESTION, {"stream": False}),
        ]
        for prompt, options in bad_requests:
            with self.subTest(prompt=prompt, options=options):
                self.assertEqual(self.post(prompt, **options)[0], 400)
        self.assertEqual(self.request("POST", "/v1/chat/completions", {
            "model": probe.MODEL, "stream": True, "messages": [{"role": "user", "content": probe.QUESTION}],
        }, {"Authorization": "Bearer unexpected"})[0], 400)
        self.assertEqual(self.requests, ["invalid"] * 6)
        self.assertFalse(self.completed.is_set())
        self.assertEqual(self.post(probe.QUESTION)[0], 429)
        self.assertEqual(self.post(probe.QUESTION)[0], 200)

    def test_original_workspace_fixture_still_succeeds(self):
        self.start_fixture()
        status, body = self.post(probe.QUESTION)
        self.assertEqual(status, 200)
        self.assertIn(probe.ANSWER.encode(), body)
        self.assertTrue(self.completed.wait(1))
        self.assertEqual(self.requests, ["chat"])


if __name__ == "__main__":
    unittest.main()
