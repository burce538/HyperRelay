"""Only impair the dedicated P02 tunnel, never the NIC root or control ports."""
import fcntl
import json
import pathlib
import subprocess
import sys
import time

DEV, IFB, OWNER = 'ens32', 'np_p02_ifb', 'nyanpass-review-P02-netem'
STATE = pathlib.Path('/run/nyanpass-review-p02-netem.json')
PEERS = {'ingress': ('192.168.0.206', '192.168.0.235', 'src_port'),
         'egress': ('192.168.0.235', '192.168.0.206', 'dst_port')}
PROFILES = {'baseline': [], 'delay': ['delay', '40ms'],
            'loss': ['loss', 'random', '1%'],
            'jitter': ['delay', '20ms', '10ms', 'distribution', 'normal'],
            'rate': ['rate', '10mbit']}


def run(*args, optional=False):
    p = subprocess.run(args, text=True, capture_output=True, timeout=12)
    if p.returncode and not optional:
        raise RuntimeError(' '.join(args) + ': ' + p.stderr.strip())
    return p


def objects(*args):
    return json.loads(run(*args).stdout)


def roots():
    return [x for x in objects('tc', '-j', 'qdisc', 'show', 'dev', DEV)
            if x['kind'] not in ('clsact', 'ingress')]


def snapshot():
    x = dict(monotonic=time.monotonic(), root_qdisc=roots(), ingress_filters=objects('tc', '-s', '-j', 'filter', 'show', 'dev', DEV, 'ingress'))
    p = run('ip', '-j', '-d', 'link', 'show', 'dev', IFB, optional=True)
    x['ifb'] = json.loads(p.stdout) if p.returncode == 0 else []
    x['ifb_qdisc'] = objects('tc', '-s', '-j', 'qdisc', 'show', 'dev', IFB) if x['ifb'] else []
    return x


def persist(s):
    STATE.write_text(json.dumps(s))
    STATE.chmod(0o600)


def cleanup():
    if not STATE.exists():
        return dict(cleaned=True, owned_state_present=False)
    s = json.loads(STATE.read_text())
    assert s['owner'] == OWNER
    p = run('ip', '-j', '-d', 'link', 'show', 'dev', IFB, optional=True)
    if p.returncode == 0:
        assert json.loads(p.stdout)[0].get('ifalias') == OWNER, 'IFB ownership changed'
    filters = objects('tc', '-j', 'filter', 'show', 'dev', DEV, 'ingress')
    for pref in [49190, 49191]:
        matches = [f for f in filters if f.get('pref') == pref]
        if matches:
            # iproute2 emits a header object and detailed objects at each pref.
            # Validate all detailed filters; a header has no actions/keys.
            details = [f for f in matches if 'options' in f]
            src, dst, port_key = PEERS[s['role']]
            proto = 'tcp' if pref == 49190 else 'udp'
            expected = dict(eth_type='ipv4', ip_proto=proto, src_ip=src, dst_ip=dst, **{port_key: 29190})
            assert details and all(f.get('kind') == 'flower' and f.get('protocol') == 'ip' for f in matches)
            assert all(f['options'].get('keys') == expected and
                       all(a.get('kind') == 'mirred' and a.get('to_dev') == IFB and
                           a.get('mirred_action') == 'redirect' and a.get('direction') == 'egress'
                           for a in f['options'].get('actions', [])) and f['options'].get('actions')
                       for f in details), 'Foreign filter at owned priority'
            run('tc', 'filter', 'del', 'dev', DEV, 'ingress', 'protocol', 'ip', 'pref', str(pref))
    if p.returncode == 0:
        run('ip', 'link', 'del', 'dev', IFB)
    if s['created_clsact']:
        remaining = objects('tc', '-j', 'filter', 'show', 'dev', DEV, 'ingress')
        outgoing = objects('tc', '-j', 'filter', 'show', 'dev', DEV, 'egress')
        if remaining or outgoing:
            raise RuntimeError('Other filters now use clsact; retained rather than deleting foreign state')
        run('tc', 'qdisc', 'del', 'dev', DEV, 'clsact')
    assert roots() == s['root_qdisc'], 'NIC root qdisc changed'
    STATE.unlink()
    return dict(cleaned=True, root_qdisc_restored=True)


def setup(role):
    assert role in PEERS
    if STATE.exists():
        raise RuntimeError('Prior owned state must be cleaned first')
    assert run('ip', 'link', 'show', 'dev', IFB, optional=True).returncode != 0, 'IFB name occupied'
    q = objects('tc', '-j', 'qdisc', 'show', 'dev', DEV)
    assert not any(x['kind'] == 'ingress' for x in q), 'Existing ingress qdisc unsupported'
    existing = any(x['kind'] == 'clsact' for x in q)
    assert not any(x.get('pref') in [49190, 49191] for x in objects('tc', '-j', 'filter', 'show', 'dev', DEV, 'ingress'))
    state = dict(owner=OWNER, role=role, root_qdisc=roots(), created_clsact=False)
    persist(state)  # Recovery ownership exists before the first mutation.
    try:
        run('ip', 'link', 'add', 'name', IFB, 'type', 'ifb')
        run('ip', 'link', 'set', 'dev', IFB, 'alias', OWNER)
        run('ip', 'link', 'set', 'dev', IFB, 'up')
        run('tc', 'qdisc', 'add', 'dev', IFB, 'root', 'handle', '2919:', 'netem', 'limit', '4096')
        if not existing:
            run('tc', 'qdisc', 'add', 'dev', DEV, 'clsact')
            state['created_clsact'] = True
            persist(state)
        src, dst, port_key = PEERS[role]
        for i, proto in enumerate(['tcp', 'udp']):
            run('tc', 'filter', 'add', 'dev', DEV, 'ingress', 'protocol', 'ip', 'pref', str(49190 + i),
                'flower', 'skip_hw', 'src_ip', src + '/32', 'dst_ip', dst + '/32',
                'ip_proto', proto, port_key, '29190', 'action', 'mirred', 'egress', 'redirect', 'dev', IFB)
        assert roots() == state['root_qdisc']
        return snapshot()
    except BaseException:
        cleanup()
        raise


if __name__ == '__main__':
    action = sys.argv[1]
    with open('/run/nyanpass-review-p02-netem.lock', 'w') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if action == 'setup':
            result = setup(sys.argv[2])
        elif action == 'profile':
            name = sys.argv[2]
            assert name in PROFILES and STATE.exists()
            s = json.loads(STATE.read_text())
            assert s['owner'] == OWNER
            links = objects('ip', '-j', '-d', 'link', 'show', 'dev', IFB)
            assert links[0].get('ifalias') == OWNER
            # Same-kind replace is a change and may retain omitted attributes
            # (notably rate). Recreate only our IFB root, never the physical root.
            run('tc', 'qdisc', 'del', 'dev', IFB, 'root')
            run('tc', 'qdisc', 'add', 'dev', IFB, 'root', 'handle', '2919:', 'netem', 'limit', '4096', *PROFILES[name])
            result = dict(profile=name, **snapshot())
            opt=result['ifb_qdisc'][0]['options']
            assert opt.get('rate', {}).get('rate', 0) == (1250000 if name == 'rate' else 0)
            assert opt.get('loss-random', {}).get('loss', 0) == (.01 if name == 'loss' else 0)
            assert opt.get('delay', {}).get('delay', 0) == (.04 if name == 'delay' else .02 if name == 'jitter' else 0)
            assert opt.get('delay', {}).get('jitter', 0) == (.01 if name == 'jitter' else 0)
        elif action == 'snapshot':
            result = snapshot()
        elif action == 'cleanup':
            result = cleanup()
        else:
            raise ValueError('Unknown action')
        print(json.dumps(result))
