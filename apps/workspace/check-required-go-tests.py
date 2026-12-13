#!/usr/bin/env python3
"""Require explicit PASS events for named Go tests in a go test -json log."""
import argparse
import json
import sys


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('log')
    parser.add_argument('required', nargs='+', metavar='PACKAGE::TEST')
    args = parser.parse_args()
    required = set(args.required)
    if any(len(name.split('::')) != 2 or not all(name.split('::')) for name in required):
        parser.error('required tests must use PACKAGE::TEST')
    passed, rejected = set(), set()
    with open(args.log, encoding='utf-8') as log:
        for line in log:
            event = json.loads(line)
            key = event.get('Package', '') + '::' + event.get('Test', '')
            if key not in required:
                continue
            action = event.get('Action')
            if action == 'pass':
                passed.add(key)
            elif action in ('skip', 'fail'):
                rejected.add(key)
    missing = required - passed
    if missing or rejected:
        for name in sorted(missing):
            print(f'Missing PASS: {name}', file=sys.stderr)
        for name in sorted(rejected):
            print(f'Skipped or failed: {name}', file=sys.stderr)
        return 1
    print(f'PASS: all {len(required)} required Go tests executed successfully')
    return 0


if __name__ == '__main__':
    sys.exit(main())
