#!/usr/bin/env python3
"""Require complete named tests and consistent observed lifecycles in a Go JSON log."""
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
    packages = {name.split('::')[0] for name in required}
    package_state = dict.fromkeys(packages, 'pending')
    test_state = dict.fromkeys(required, 'pending')
    try:
        with open(args.log, encoding='utf-8') as log:
            for line in log:
                event = json.loads(line)
                package, test, action = event.get('Package', ''), event.get('Test', ''), event.get('Action')
                if package not in packages:
                    continue
                # Cached Go results replay run/pass events but are not fresh execution.
                if not test and action == 'output':
                    fields = event.get('Output', '').split('\t')
                    if (len(fields) >= 3 and fields[0].strip() == 'ok' and
                            fields[1] == package and fields[2].strip() == '(cached)'):
                        raise ValueError('cached test evidence in required package: '+package)
                key = package+'::'+test
                if test and action == 'fail':
                    raise ValueError('failed test in required package: '+key)
                if not test and action in ('start', 'pass', 'fail', 'skip'):
                    if action == 'start' and package_state[package] == 'pending':
                        package_state[package] = 'running'
                    elif action == 'pass' and package_state[package] == 'running' and all(
                            (state == 'passed' if name in required else state in ('passed', 'skipped'))
                            for name, state in test_state.items() if name.split('::')[0] == package):
                        package_state[package] = 'passed'
                    else:
                        raise ValueError('invalid package lifecycle: '+package+' '+action)
                elif test and action in ('run', 'pass', 'skip'):
                    # Optional tests may be skipped, but their observed run must
                    # still have exactly one terminal event within the package.
                    if package_state[package] != 'running':
                        raise ValueError('test outside running package: '+key)
                    state = test_state.get(key, 'pending')
                    if action == 'run' and state == 'pending':
                        if key in required and any(key.startswith(parent+'/') and test_state[parent] != 'running'
                                                   for parent in required):
                            raise ValueError('required child outside running parent: '+key)
                        test_state[key] = 'running'
                    elif action == 'pass' and state == 'running':
                        if key in required and any(child.startswith(key+'/') and test_state[child] != 'passed'
                                                   for child in required):
                            raise ValueError('required parent passed before child: '+key)
                        test_state[key] = 'passed'
                    elif action == 'skip' and state == 'running' and key not in required:
                        test_state[key] = 'skipped'
                    else:
                        raise ValueError('invalid test lifecycle: '+key+' '+action)
        if any(state != 'passed' for state in package_state.values()) or any(
                (state != 'passed' if name in required else state not in ('passed', 'skipped'))
                for name, state in test_state.items()):
            raise ValueError('incomplete required test or package lifecycle')
    except (OSError, ValueError, AttributeError, TypeError) as error:
        print('FAIL: '+str(error), file=sys.stderr)
        return 1
    print(f'PASS: all {len(required)} required Go tests executed successfully')
    return 0


if __name__ == '__main__':
    sys.exit(main())
