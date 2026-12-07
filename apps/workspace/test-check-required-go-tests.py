#!/usr/bin/env python3
"""Regression fixtures for required Go test evidence, not test execution proof."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).with_name('check-required-go-tests.py')
PACKAGE = 'fixture.example/evidence'
TEST = 'TestRequired'
CHILD = TEST+'/child'


def event(action, test=None, package=PACKAGE):
    value = dict(Action=action, Package=package)
    if test is not None:
        value['Test'] = test
    return value


def complete():
    return [event('start'), event('run', TEST), event('run', CHILD),
            event('pass', CHILD), event('pass', TEST), event('pass')]


class RequiredEvidenceTests(unittest.TestCase):
    def check(self, events, ok=False, required=None):
        with tempfile.TemporaryDirectory() as tmp:
            log = Path(tmp)/'tests.jsonl'
            log.write_text(''.join(json.dumps(e)+'\n' for e in events), encoding='utf-8')
            names = required if required is not None else [PACKAGE+'::'+TEST, PACKAGE+'::'+CHILD]
            result = subprocess.run([sys.executable, str(SCRIPT), str(log), *names],
                                    capture_output=True, text=True)
            self.assertEqual(result.returncode, 0 if ok else 1, result.stdout+result.stderr)

    def test_complete_nested_and_interleaved_packages(self):
        other = 'fixture.example/other'
        events = complete()
        events.insert(1, event('start', package=other))
        events.insert(3, event('run', 'TestOther', other))
        events.extend([event('pass', 'TestOther', other), event('pass', package=other)])
        self.check(events, ok=True, required=[PACKAGE+'::'+TEST, PACKAGE+'::'+CHILD,
                                             other+'::TestOther'])

    def test_unrequired_skip_allowed(self):
        events = complete()
        events[1:1] = [event('run', 'TestOptional'), event('skip', 'TestOptional')]
        self.check(events, ok=True)

    def test_optional_failure_contradicts_package_pass(self):
        events = complete()
        events[1:1] = [event('run', 'TestOptional'), event('fail', 'TestOptional')]
        self.check(events)

    def test_child_cannot_run_before_required_parent(self):
        self.check([event('start'), event('run', CHILD), event('pass', CHILD),
                    event('run', TEST), event('pass', TEST), event('pass')])

    def test_parent_cannot_pass_before_required_child(self):
        self.check([event('start'), event('run', TEST), event('run', CHILD),
                    event('pass', TEST), event('pass', CHILD), event('pass')])

    def test_incomplete_or_invalid_lifecycle(self):
        cases = {
            'pass-only': [event('pass', TEST), event('pass', CHILD)],
            'missing-package-start': complete()[1:],
            'missing-package-pass': complete()[:-1],
            'package-failure': complete()[:-1]+[event('fail')],
            'package-skip': complete()[:-1]+[event('skip')],
            'missing-required-run': complete()[:2]+complete()[3:],
            'duplicate-run': complete()[:2]+[event('run', TEST)]+complete()[2:],
            'duplicate-pass': complete()[:-1]+[event('pass', TEST), event('pass')],
            'early-package-pass': complete()[:2]+[event('pass')]+complete()[2:-1],
            'late-failure': complete()+[event('fail')],
            'duplicate-package-start': [event('start')]+complete(),
        }
        for name, events in cases.items():
            with self.subTest(name=name):
                self.check(events)


if __name__ == '__main__':
    unittest.main(verbosity=2)
