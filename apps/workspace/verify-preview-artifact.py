#!/usr/bin/env python3
"""Check an extracted PR Preview bundle before installation.

Supply identities from a trusted GitHub run/commit record, not the bundle.
Use a private, stable directory. This is consistency checking, not signature
verification, archive extraction, native acceptance or release approval.
"""
import argparse
import hashlib
from pathlib import Path
import re
import sys

FILES = ('mygo-workspace_0.1.0_amd64.deb', 'mygo-workspace-0.1.0-linux-amd64.tar.gz',
         'install.sh', 'GO-BUILD-INFO.txt', 'PREVIEW-PROVENANCE.txt')


def require(condition, message):
    if not condition:
        raise ValueError(message)


def digest(path):
    result = hashlib.sha256()
    with path.open('rb') as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b''):
            result.update(block)
    return result.hexdigest()


def small_text(path, limit=1024*1024):
    with path.open('rb') as stream:
        data = stream.read(limit+1)
    require(len(data) <= limit, 'metadata exceeds size limit')
    return data.decode('utf-8')


def verify(root, expected):
    require(root.is_dir() and not root.is_symlink(), 'expected a real directory')
    require({p.name for p in root.iterdir()} == set(FILES) | {'SHA256SUMS'}, 'unexpected or missing files')
    for name in (*FILES, 'SHA256SUMS'):
        path = root/name
        require(not path.is_symlink() and path.is_file() and path.stat().st_nlink == 1,
                'not an independent regular file: '+name)
        require(path.stat().st_size > 0, 'empty bundle file: '+name)
    hashes = {}
    for line in small_text(root/'SHA256SUMS', 16384).splitlines():
        match = re.fullmatch(r'([0-9a-f]{64}) [ *](.+)', line)
        require(match is not None, 'invalid checksum line')
        value, name = match.groups()
        require(name in FILES and name not in hashes, 'unexpected or duplicate checksum entry')
        hashes[name] = value
    require(set(hashes) == set(FILES), 'incomplete checksum manifest')
    for name in FILES:
        require(digest(root/name) == hashes[name], 'checksum mismatch: '+name)
    provenance = {}
    for line in small_text(root/'PREVIEW-PROVENANCE.txt', 16384).splitlines():
        key, sep, value = line.partition('=')
        require(sep and key not in provenance, 'invalid or duplicate provenance field')
        provenance[key] = value
    required = dict(kind='preview-acceptance-only', event='pull_request', go='go1.27.4', **expected)
    require(provenance == required, 'provenance does not match expected PR/run identity')
    info = small_text(root/'GO-BUILD-INFO.txt').splitlines()
    require(info and info[0].endswith(': go1.27.4'), 'unexpected build toolchain')
    for key, value in [('vcs.revision', expected['commit']), ('vcs.modified', 'false'), ('CGO_ENABLED', '0')]:
        entries = [line.split('=', 1)[1] for line in info if line.strip().startswith('build\t'+key+'=')]
        require(entries == [value], 'unexpected build setting: '+key)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('directory', type=Path)
    for name in ('commit', 'tree', 'base', 'head', 'run-id', 'run-attempt'):
        parser.add_argument('--'+name, required=True)
    args = vars(parser.parse_args())
    root = args.pop('directory')
    try:
        for key, value in args.items():
            pattern = r'[1-9][0-9]*' if key.startswith('run_') else r'[0-9a-f]{40}'
            require(re.fullmatch(pattern, value) is not None, 'invalid expected '+key)
        verify(root, args)
    except (OSError, ValueError) as error:
        print('FAIL: '+str(error), file=sys.stderr)
        return 1
    print('PASS: Preview bundle consistency only; no installation or release approval')
    return 0


if __name__ == '__main__':
    sys.exit(main())
