#!/usr/bin/env python3
"""Offline fixture tests; no real package or installation is exercised."""
import hashlib
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).with_name('verify-preview-artifact.py')
FILES = ('mygo-workspace_0.1.0_amd64.deb', 'mygo-workspace-0.1.0-linux-amd64.tar.gz',
         'install.sh', 'GO-BUILD-INFO.txt', 'PREVIEW-PROVENANCE.txt')
IDENTITY = dict(commit='a'*40, tree='b'*40, base='c'*40, head='d'*40,
                run_id='123', run_attempt='2')


class PreviewTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        for name in FILES[:3]:
            (self.root/name).write_bytes(b'fixture package bytes')
        (self.root/FILES[3]).write_text('app: go1.27.4\n\tbuild\tvcs.revision=' + IDENTITY['commit'] +
                                      '\n\tbuild\tvcs.modified=false\n\tbuild\tCGO_ENABLED=0\n')
        self.provenance = dict(kind='preview-acceptance-only', event='pull_request', go='go1.27.4', **IDENTITY)
        self.write_provenance()

    def manifest(self):
        (self.root/'SHA256SUMS').write_text(''.join(hashlib.sha256((self.root/name).read_bytes()).hexdigest()
                                                 + '  ' + name + '\n' for name in FILES))

    def write_provenance(self):
        (self.root/FILES[4]).write_text(''.join(f'{k}={v}\n' for k, v in self.provenance.items()))
        self.manifest()

    def check(self, ok=False, **changes):
        args = dict(IDENTITY, **changes)
        cmd = [sys.executable, str(SCRIPT), str(self.root)]
        for key, value in args.items():
            cmd.extend(['--'+key.replace('_', '-'), value])
        result = subprocess.run(cmd, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0 if ok else 1, result.stdout+result.stderr)

    def test_valid(self):
        self.check(ok=True)

    def test_empty_payload_even_with_valid_hashes(self):
        for name in FILES[:3]:
            with self.subTest(name=name):
                p = self.root/name
                original = p.read_bytes()
                p.write_bytes(b'')
                self.manifest()
                try:
                    self.check()
                finally:
                    p.write_bytes(original)
                    self.manifest()

    def test_hardlinked_payload(self):
        p = self.root/FILES[0]
        p.unlink()
        p.hardlink_to(self.root/FILES[1])
        self.check()

    def test_wrong_build_toolchain(self):
        p = self.root/FILES[3]
        p.write_text(p.read_text().replace('go1.27.4', 'go1.27.3'))
        self.manifest()
        self.check()

    def test_cgo_enabled(self):
        p = self.root/FILES[3]
        p.write_text(p.read_text().replace('CGO_ENABLED=0', 'CGO_ENABLED=1'))
        self.manifest()
        self.check()

    def test_tampered_package(self):
        (self.root/FILES[0]).write_bytes(b'tampered')
        self.check()

    def test_wrong_identity_even_with_valid_hashes(self):
        for field in IDENTITY:
            with self.subTest(field=field):
                self.check(**{field: '9'*40 if field in ('commit','tree','base','head') else '999'})

    def test_non_pr_event(self):
        self.provenance['event'] = 'push'
        self.write_provenance()
        self.check()

    def test_duplicate_provenance(self):
        with (self.root/FILES[4]).open('a') as stream:
            stream.write('commit='+IDENTITY['commit']+'\n')
        self.manifest()
        self.check()

    def test_wrong_build_revision(self):
        p = self.root/FILES[3]
        p.write_text(p.read_text().replace(IDENTITY['commit'], 'e'*40))
        self.manifest()
        self.check()

    def test_dirty_build(self):
        p = self.root/FILES[3]
        p.write_text(p.read_text().replace('modified=false', 'modified=true'))
        self.manifest()
        self.check()

    def test_missing_manifest_entry(self):
        p = self.root/'SHA256SUMS'
        p.write_text('\n'.join(p.read_text().splitlines()[:-1])+'\n')
        self.check()

    def test_duplicate_manifest_entry(self):
        p = self.root/'SHA256SUMS'
        p.write_text(p.read_text()+p.read_text().splitlines()[0]+'\n')
        self.check()

    def test_path_traversal(self):
        p = self.root/'SHA256SUMS'
        p.write_text(p.read_text().replace(FILES[0], '../'+FILES[0]))
        self.check()

    def test_symlink(self):
        p = self.root/FILES[0]
        p.unlink()
        p.symlink_to(FILES[1])
        self.check()

    def test_unexpected_file(self):
        (self.root/'extra.sh').write_text('extra')
        self.check()


if __name__ == '__main__':
    unittest.main(verbosity=2)
