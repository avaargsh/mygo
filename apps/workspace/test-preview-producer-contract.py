#!/usr/bin/env python3
"""Execute the workflow's provenance producer against a disposable Git merge.

The payload and Go version are fixtures, not real distribution artifacts.
This verifies the producer/consumer format contract, not hosted acceptance.
"""
import hashlib
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

HERE = Path(__file__).resolve().parent
WORKFLOW = HERE.parents[1]/'.github/workflows/workspace-distribution.yml'
VERIFIER = HERE/'verify-preview-artifact.py'
FILES = ('mygo-workspace_0.1.0_amd64.deb', 'mygo-workspace-0.1.0-linux-amd64.tar.gz',
         'install.sh', 'GO-BUILD-INFO.txt')


def producer_script():
    lines = WORKFLOW.read_text(encoding='utf-8').splitlines()
    start = lines.index('      - name: Record verified Preview candidate provenance')
    end = next(i for i in range(start+1, len(lines)) if lines[i].startswith('      - '))
    run = lines.index('        run: |', start, end)
    body = lines[run+1:end]
    if not body or any(line and not line.startswith('          ') for line in body):
        raise ValueError('unexpected provenance step format')
    return '\n'.join(line[10:] for line in body)+'\n'


class PreviewProducerContract(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        self.repo = root/'repo'
        self.repo.mkdir()
        self.git('init', '-q')
        self.git('config', 'user.name', 'Preview contract fixture')
        self.git('config', 'user.email', 'preview@example.invalid')
        (self.repo/'base').write_text('base')
        self.git('add', 'base')
        self.git('commit', '-qm', 'base')
        base = self.git('rev-parse', 'HEAD')
        self.git('switch', '-qc', 'feature')
        (self.repo/'feature').write_text('feature')
        self.git('add', 'feature')
        self.git('commit', '-qm', 'feature')
        head = self.git('rev-parse', 'HEAD')
        self.git('switch', '-q', '--detach', base)
        self.git('merge', '-q', '--no-ff', '-m', 'synthetic merge', head)
        self.identity = dict(commit=self.git('rev-parse', 'HEAD'),
                             tree=self.git('rev-parse', 'HEAD^{tree}'),
                             base=base, head=head, run_id='123', run_attempt='2')
        self.bundle = self.repo/'dist'
        self.bundle.mkdir()
        for name in FILES[:3]:
            (self.bundle/name).write_bytes(b'synthetic payload '+name.encode())
        (self.bundle/FILES[3]).write_text('app: go1.27.4\n\tbuild\tvcs.revision='+self.identity['commit']+
                                          '\n\tbuild\tvcs.modified=false\n\tbuild\tCGO_ENABLED=0\n')
        (self.bundle/'SHA256SUMS').write_text(''.join(
            hashlib.sha256((self.bundle/name).read_bytes()).hexdigest()+'  '+name+'\n' for name in FILES))
        # Only the toolchain string is stubbed; Git, Bash and checksum commands are real.
        bin_dir = root/'bin'
        bin_dir.mkdir()
        go = bin_dir/'go'
        go.write_text('#!/bin/sh\n[ "$*" = "env GOVERSION" ] || exit 1\nprintf "go1.27.4\\n"\n')
        go.chmod(0o700)
        self.env = dict(os.environ, PATH=str(bin_dir)+os.pathsep+os.environ['PATH'],
                        MYGO_VERIFY_INSTALLED_SEARCH='true', GITHUB_SHA=self.identity['commit'],
                        GITHUB_RUN_ID='123', GITHUB_RUN_ATTEMPT='2', GITHUB_EVENT_NAME='pull_request')

    def git(self, *args):
        return subprocess.check_output(['git', '-C', str(self.repo), *args], text=True).strip()

    def produce(self, **changes):
        return subprocess.run(['bash', '-c', producer_script()], cwd=self.bundle,
                              env=dict(self.env, **changes), capture_output=True, text=True)

    def verify(self):
        args = [sys.executable, str(VERIFIER), str(self.bundle)]
        for key, value in self.identity.items():
            args.extend(['--'+key.replace('_', '-'), value])
        return subprocess.run(args, capture_output=True, text=True)

    def test_actual_pr_producer_matches_verifier(self):
        result = self.produce()
        self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
        checked = self.verify()
        self.assertEqual(checked.returncode, 0, checked.stdout+checked.stderr)

    def test_non_pr_producer_not_accepted_by_pr_verifier(self):
        result = self.produce(GITHUB_EVENT_NAME='workflow_dispatch')
        self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
        checked = self.verify()
        self.assertEqual(checked.returncode, 1, checked.stdout+checked.stderr)

    def test_producer_rejects_wrong_commit(self):
        result = self.produce(GITHUB_SHA='0'*40)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.bundle/'PREVIEW-PROVENANCE.txt').exists())

    def test_producer_requires_installed_search(self):
        result = self.produce(MYGO_VERIFY_INSTALLED_SEARCH='false')
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.bundle/'PREVIEW-PROVENANCE.txt').exists())

    def test_producer_rejects_changed_payload(self):
        (self.bundle/FILES[0]).write_bytes(b'changed')
        result = self.produce()
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.bundle/'PREVIEW-PROVENANCE.txt').exists())


if __name__ == '__main__':
    unittest.main(verbosity=2)
