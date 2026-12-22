"""Run audited legacy-function checks against prepared, disposable Linux fixtures."""
import argparse
import ast
from collections import Counter
import json
import os
from pathlib import Path
import re
import subprocess
import sys
from urllib.parse import urlsplit


TESTS = Path(__file__).resolve().parent
REPO = TESTS.parent.parent
DOCS = REPO / 'docs'
STATIONS = REPO / 'scripts/tests/full_system_suite'
# The admin phases share the account created by client_live. The remaining fixture
# profiles define their own lab input. Each process writes a separate result file.
PROFILES = {
    'client-admin': [('client_live.py',), ('admin_live.py',)],
    'coverage': [('coverage_live.py',)],
    'pending': [('pending_live.py',)],
    'list-parity': [('list_parity_live.py',)],
    'parity': [('parity_fixes_live.py',)],
    'probe': [('probe_metrics_live.py',)],
    'audit-fixes': [('audit_fixes_live.py',)],
    'spec-repairs': [('spec_repairs_live.py',)],
    'acceptance-edits': [('acceptance_edits_live.py',)],
    'maintenance': [('maintenance_live.py', 'terminal'), ('maintenance_live.py', 'bad'),
                    ('maintenance_live.py', 'good'), ('maintenance_live.py', 'batch'), ('maintenance_live.py', 'all')],
}
INTEGRATION = ('stations', 'browser', 'captcha', 'manual-parity', 'linkage-dataplane', 'multinode-proxy-ota', 'tls-inbound-nat')


def audit_matrix():
    specification = (DOCS / 'LEGACY_FRONTEND_FUNCTIONAL_SPEC.md').read_text(encoding='utf-8')
    expected = set(re.findall(r'^## (\d{2}) ', specification, re.MULTILINE)) | {'A', 'X'}
    filenames = {entry[0] for entries in PROFILES.values() for entry in entries}
    functions = {}
    for filename in filenames:
        module = ast.parse((TESTS / filename).read_text(encoding='utf-8'))
        functions[filename] = {item.name for item in module.body if isinstance(item, ast.FunctionDef)}
    stations = {path.name.split('_', 1)[0] for path in STATIONS.glob('station[0-9]*_*.js')}
    matrix = (DOCS / 'LEGACY_FRONTEND_TEST_COVERAGE.md').read_text(encoding='utf-8')
    ids = set()
    groups = Counter()
    for match in re.finditer(r'^\| ((\d\d|A|X)-\d\d) \| [^|]+ \| ([^|]+) \|$', matrix, re.MULTILINE):
        code, group, citations = match.groups()
        if code in ids:
            raise ValueError(f'Duplicate case {code}')
        ids.add(code)
        groups[group] += 1
        refs = re.findall(r'`([^`]+)`', citations)
        if not refs:
            raise ValueError(f'No executable case in {code}')
        for ref in refs:
            filename, separator, function = ref.partition('#')
            if (separator and function in functions.get(filename, set())) or (not separator and ref in stations):
                continue
            raise ValueError(f'{code} references missing case {ref}')
    if set(groups) != expected:
        raise ValueError(f'Missing or extra sections {sorted(expected ^ set(groups))}')
    return {'menu_pages': len(expected - {'A', 'X'}), 'items': len(ids), 'by_section': dict(sorted(groups.items()))}


def read_fixture(path):
    directory = Path(path).resolve(strict=True)
    settings = json.loads((directory / 'config.json').read_text(encoding='utf-8'))
    url = urlsplit(settings['root'])
    if settings.get('isolated') is not True or url.port in (None, 18888) or url.scheme not in ('http', 'https'):
        raise ValueError(f'{directory} must identify a disposable instance with isolated: true and an explicit test port')
    return directory


def execute(output, label, command, env, needs_checks=False):
    result_path = output / f'{label}.json'
    log_path = output / f'{label}.log'
    print('Running ' + label, flush=True)
    with log_path.open('w', encoding='utf-8') as log:
        code = subprocess.run(command, cwd=REPO, stdout=log, stderr=subprocess.STDOUT,
                              env={**env, 'HYPERRELAY_CLIENT_TEST_RESULT': str(result_path)}).returncode
    log_summary = log_path.read_text(encoding='utf-8', errors='replace')
    skips = sum(line.startswith('SKIP ') for line in log_summary.splitlines())
    checks = json.loads(result_path.read_text(encoding='utf-8')) if result_path.exists() else []
    integration_complete = True
    if label == 'stations':
        rows = re.findall(r'^STATION (\d+)  passed=(\d+) failed=(\d+) incomplete=(\d+)$', log_summary, re.MULTILINE)
        expected = {path.name.split('_')[0][7:] for path in STATIONS.glob('station[0-9]*_*.js')}
        integration_complete = len(rows) == len(expected) and {row[0] for row in rows} == expected
        checks = [{'check': 'Station ' + number, 'status': 'PASS' if int(passed) and failed == skipped == '0' else 'FAIL',
                   'passed': int(passed), 'failed': int(failed), 'incomplete': int(skipped)}
                  for number, passed, failed, skipped in rows]
    elif label == 'browser':
        checks = [{'check': line[5:], 'status': 'PASS'} for line in log_summary.splitlines() if line.startswith('PASS ')]
        integration_complete = bool(checks)
    elif label == 'manual-parity':
        checks = [{'check': line[7:] if line.startswith('[PASS] ') else line[5:], 'status': 'PASS'}
                  for line in log_summary.splitlines() if line.startswith('[PASS] ') or line.startswith('PASS ')]
        integration_complete = 'ALL MANUAL PARITY E2E CHECKS PASSED' in log_summary and bool(checks)
    elif label == 'linkage-dataplane':
        checks = [{'check': line[7:], 'status': 'PASS'} for line in log_summary.splitlines() if line.startswith('[PASS] ')]
        integration_complete = 'ALL_LINKAGE_DATAPLANE_E2E_PASSED' in log_summary and len(checks) >= 10
    elif label == 'multinode-proxy-ota':
        checks = [{'check': line[7:], 'status': 'PASS'} for line in log_summary.splitlines() if line.startswith('[PASS] ')]
        integration_complete = 'ALL_MULTINODE_AND_PROXY_OTA_E2E_PASSED' in log_summary and len(checks) >= 12
    elif label == 'tls-inbound-nat':
        checks = [{'check': line[7:], 'status': 'PASS'} for line in log_summary.splitlines() if line.startswith('[PASS] ')]
        integration_complete = 'ALL_TLS_INBOUND_AND_NAT_E2E_PASSED' in log_summary and len(checks) >= 9
    elif label == 'captcha':
        integration_complete = 'Chromium tested reset, refresh, cancellation, failed point order and successful registration with invite' in log_summary
        if integration_complete:
            checks = [{'check': '验证码准确点击、必填邀请码及注册落库', 'status': 'PASS'}]
    if checks and label in INTEGRATION:
        result_path.write_text(json.dumps(checks, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    counts = Counter(row['status'] for row in checks)
    complete = code == 0 and not skips and integration_complete and set(counts) <= {'PASS'} and (bool(counts) or not needs_checks)
    return {'suite': label, 'completed': complete, 'exit_code': code, 'checks': dict(counts), 'skips': skips,
            'log': log_path.name, 'result': result_path.name if checks else None}


def run(args, matrix):
    if sys.platform != 'linux' or not __debug__:
        raise ValueError('Run legacy functional testing on Linux with assertions enabled')
    env = os.environ.copy()
    selected = args.only or [*INTEGRATION, *PROFILES]
    profiles = json.loads(args.fixtures.read_text(encoding='utf-8')) if args.fixtures else {}
    jobs = {profile: [(filename, phase, read_fixture(profiles[profile][phase[0]] if profile == 'maintenance'
                                                   else profiles[profile]))
                      for filename, *phase in PROFILES[profile]] for profile in selected if profile in PROFILES}
    args.output.mkdir(mode=0o700, parents=True, exist_ok=False)
    output = args.output.resolve()
    results = []
    for profile in selected:
        if profile == 'stations':
            results.append(execute(output, profile, ['bash', str(STATIONS / 'run-linux.sh')], env))
        elif profile == 'browser':
            results.append(execute(output, profile, ['bash', str(TESTS / 'run-linux.sh')], env))
        elif profile == 'manual-parity':
            results.append(execute(output, profile, ['node', str(TESTS / 'manual_parity_e2e.mjs')], env))
        elif profile == 'linkage-dataplane':
            results.append(execute(output, profile, [sys.executable, str(STATIONS / 'linkage_dataplane_e2e.py')], env))
        elif profile == 'multinode-proxy-ota':
            results.append(execute(output, profile, [sys.executable, str(STATIONS / 'multinode_and_proxy_ota_e2e.py')], env))
        elif profile == 'tls-inbound-nat':
            results.append(execute(output, profile, [sys.executable, str(STATIONS / 'tls_inbound_and_nat_e2e.py')], env))
        elif profile == 'captcha':
            build = env.get('CONSOLE_TEST_BUILD_DIR')
            assets = Path(build).resolve() / 'public/console' if build else TESTS.parent / 'dist'
            if not (assets / 'index.html').is_file():
                raise ValueError('Build frontend/dist or select browser before captcha')
            name = '^TestCaptchaCheckAndInviteRegistration$'
            binary = env.get('CONSOLE_TEST_API_TEST')
            command = [str(Path(binary).resolve()), '-test.run', name, '-test.v'] if binary else [
                'go', 'test', './internal/master/api', '-run', name, '-count=1', '-v']
            results.append(execute(output, profile, command, {**env,
                'HYPERRELAY_CAPTCHA_TEST_ASSETS': str(assets), 'HYPERRELAY_CAPTCHA_TEST_PY': str(TESTS / 'captcha_fixture_browser.py')}))
        else:
            for filename, phase, directory in jobs[profile]:
                label = '-'.join([Path(filename).stem, *phase])
                results.append(execute(output, label, [sys.executable, str(TESTS / filename), *phase],
                               {**env, 'HYPERRELAY_CLIENT_TEST_DIR': str(directory)}, needs_checks=True))
        (output / 'summary.json').write_text(json.dumps({'matrix': matrix, 'selected': selected, 'results': results},
                                                      ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    return int(not all(row['completed'] for row in results))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest='action', required=True)
    modes.add_parser('audit', help='Check all 19 menu sections and their referenced executable cases')
    execute_mode = modes.add_parser('run', help='Run browser/API suites and retain machine-readable results')
    execute_mode.add_argument('--fixtures', type=Path, help='JSON object mapping fixture profile names to directories')
    execute_mode.add_argument('--output', type=Path, required=True, help='New directory for reports and logs')
    execute_mode.add_argument('--only', choices=[*INTEGRATION, *PROFILES], nargs='+')
    args = parser.parse_args()
    try:
        matrix = audit_matrix()
        if args.action == 'audit':
            print(json.dumps(matrix, ensure_ascii=False))
            return 0
        return run(args, matrix)
    except (ValueError, KeyError, OSError) as error:
        parser.exit(2, f'{error}\n')


if __name__ == '__main__':
    sys.exit(main())
