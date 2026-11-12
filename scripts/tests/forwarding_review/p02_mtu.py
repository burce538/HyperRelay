"""Port-scoped route MTU on the existing lab; never change interface MTU."""
import fcntl
import json
import pathlib
import subprocess
import sys
import time

STATE = pathlib.Path('/run/nyanpass-review-p02-mtu.json')
OWNER, TABLE, DEV = 'nyanpass-review-P02-mtu', 29190, 'ens32'
LINK = 'np_p02_mtu'
PEERS = {'ingress': ('192.168.0.235', '192.168.0.206', 'dport'),
         'egress': ('192.168.0.206', '192.168.0.235', 'sport')}


def run(*a, optional=False):
    p = subprocess.run(a, text=True, capture_output=True, timeout=10)
    if p.returncode and not optional:
        raise RuntimeError(' '.join(a) + ': ' + p.stderr.strip())
    return p


def obj(*a):
    return json.loads(run(*a).stdout)


def table():
    p = run('ip', '-4', '-j', 'route', 'show', 'table', str(TABLE), optional=True)
    if p.returncode:
        assert 'FIB table does not exist' in p.stderr
        return []
    return json.loads(p.stdout)


def rules():
    return obj('ip', '-4', '-j', 'rule', 'show')


def physical():
    return dict(main=obj('ip', '-4', '-j', 'route', 'show', 'table', 'main'),
                qdisc=[q for q in obj('tc', '-j', 'qdisc', 'show', 'dev', DEV)
                       if q['kind'] not in ['clsact', 'ingress']],
                mtu=obj('ip', '-j', 'link', 'show', 'dev', DEV)[0]['mtu'])


def filters():
    return obj('tc', '-j', 'filter', 'show', 'dev', DEV, 'ingress')


def expected_filter(role, proto):
    local, peer, _ = PEERS[role]
    port = 'src_port' if role == 'ingress' else 'dst_port'
    return dict(eth_type='ipv4', ip_proto=proto, src_ip=peer, dst_ip=local, **{port: 29190})


def clean_receive_redirect(s):
    for i, proto in enumerate(['tcp', 'udp']):
        matched = [f for f in filters() if f.get('pref') == 49290 + i]
        if not matched:
            continue
        details = [f for f in matched if 'options' in f]
        assert details and all(f['kind'] == 'flower' and f['protocol'] == 'ip' for f in matched)
        for f in details:
            assert f['options']['keys'] == expected_filter(s['role'], proto)
            actions = f['options']['actions']
            assert actions and all(a['kind'] == 'mirred' and a['to_dev'] == LINK and
                                   a['mirred_action'] == 'redirect' and a['direction'] == 'ingress'
                                   for a in actions)
        run('tc', 'filter', 'del', 'dev', DEV, 'ingress', 'protocol', 'ip', 'pref', str(49290 + i))
    if s.get('created_clsact'):
        assert not filters() and not obj('tc', '-j', 'filter', 'show', 'dev', DEV, 'egress')
        run('tc', 'qdisc', 'del', 'dev', DEV, 'clsact')


def check_rule(r, s):
    local, peer, port = PEERS[s['role']]
    assert r['priority'] in [31910, 31911] and int(r['table']) == TABLE
    assert r['src'] == 'all' and r['iif'] == 'lo' and r['dst'].removesuffix('/32') == peer
    assert r['ipproto'] == ('tcp' if r['priority'] == 31910 else 'udp')
    assert str(r[port]) == '29190'
    assert not (set(r) - {'priority', 'src', 'dst', 'table', 'ipproto', port, 'protocol', 'iif'})


def check_route(r, s):
    local, peer, _ = PEERS[s['role']]
    assert len(r) == 1 and r[0]['dst'].removesuffix('/32') == peer
    assert r[0]['dev'] == s.get('link', DEV) and r[0]['prefsrc'] == local and r[0]['protocol'] == 'static'
    assert r[0].get('metrics', [{}])[0].get('mtu') in [1280, 1500]


def snapshot(role):
    local, peer, port = PEERS[role]
    queries = {}
    for proto in ['tcp', 'udp']:
        for bound in [True, False]:
            for matched in [True, False]:
                ports = {'sport': 21000, 'dport': 21000}
                ports[port] = 29190 if matched else 29191
                queries[proto + ('' if bound else '_unbound') + ('_test' if matched else '_canary')] = obj(
                    'ip', '-4', '-j', 'route', 'get', peer, *(['from', local] if bound else []), 'ipproto', proto,
                    'sport', str(ports['sport']), 'dport', str(ports['dport']))
    p = run('ip', '-s', '-j', '-d', 'link', 'show', 'dev', LINK, optional=True)
    link = json.loads(p.stdout) if p.returncode == 0 else []
    return dict(monotonic=time.monotonic(), role=role, rules=rules(), table=table(),
                queries=queries, physical=physical(), virtual_link=link, ingress_filters=filters())


def owned_link():
    x = obj('ip', '-j', '-d', 'link', 'show', 'dev', LINK)[0]
    assert x['ifalias'] == OWNER and x['linkinfo']['info_kind'] == 'ipvlan'
    assert x['linkinfo']['info_data']['mode'] == 'l2'
    assert x.get('link') == DEV
    assert obj('ip', '-j', 'addr', 'show', 'dev', LINK)[0]['addr_info'] == []
    return x


def persist(s):
    STATE.write_text(json.dumps(s))
    STATE.chmod(0o600)


def cleanup():
    if not STATE.exists():
        return dict(cleaned=True, owned_state_present=False)
    s = json.loads(STATE.read_text())
    assert s['owner'] == OWNER
    if s.get('link'):
        clean_receive_redirect(s)
    owned = [r for r in rules() if r['priority'] in [31910, 31911]]
    for r in owned:
        check_rule(r, s)
    routes = table()
    if routes:
        check_route(routes, s)
    for r in owned:
        local, peer, port = PEERS[s['role']]
        run('ip', '-4', 'rule', 'del', 'pref', str(r['priority']), 'iif', 'lo',
            'to', peer + '/32', 'ipproto', r['ipproto'], port, '29190', 'table', str(TABLE))
    if routes:
        run('ip', '-4', 'route', 'del', PEERS[s['role']][1] + '/32', 'table', str(TABLE))
    if s.get('link'):
        p = run('ip', 'link', 'show', 'dev', LINK, optional=True)
        if p.returncode == 0:
            owned_link()
            run('ip', 'link', 'del', 'dev', LINK)
    assert rules() == s['rules'] and not table() and physical() == s['physical']
    if s.get('link'):
        assert obj('tc', '-j', 'qdisc', 'show', 'dev', DEV) == s['original_qdisc']
        assert filters() == s['original_filters']
    STATE.unlink()
    return dict(cleaned=True, original_rules_routes_qdisc_interface_mtu_restored=True)


def setup(role, device=False):
    assert role in PEERS and not STATE.exists()
    assert not table() and not any(r['priority'] in [31910, 31911] for r in rules())
    s = dict(owner=OWNER, role=role, rules=rules(), physical=physical())
    if device:
        assert run('ip', 'link', 'show', 'dev', LINK, optional=True).returncode != 0
        s['link'] = LINK
        s['original_qdisc'] = obj('tc', '-j', 'qdisc', 'show', 'dev', DEV)
        s['original_filters'] = filters()
        s['created_clsact'] = False
        assert not any(q['kind'] == 'ingress' for q in s['original_qdisc'])
        assert not any(f.get('pref') in [49290, 49291] for f in s['original_filters'])
    assert s['physical']['mtu'] == 1500
    persist(s)
    local, peer, port = PEERS[role]
    try:
        if device:
            neighbours = obj('ip', '-j', 'neigh', 'show', 'dev', DEV, 'to', peer)
            if not any(x.get('lladdr') for x in neighbours):
                run('ping', '-c', '1', '-W', '1', peer)
                neighbours = obj('ip', '-j', 'neigh', 'show', 'dev', DEV, 'to', peer)
            mac = next(x['lladdr'] for x in neighbours if x.get('lladdr'))
            run('ip', 'link', 'add', 'link', DEV, 'name', LINK, 'type', 'ipvlan', 'mode', 'l2')
            run('ip', 'link', 'set', 'dev', LINK, 'alias', OWNER)
            run('ip', 'link', 'set', 'dev', LINK, 'addrgenmode', 'none')
            run('ip', 'link', 'set', 'dev', LINK, 'mtu', '1500', 'up')
            owned_link()
            run('ip', 'neigh', 'add', peer, 'lladdr', mac, 'nud', 'permanent', 'dev', LINK)
            run('sysctl', '-q', '-w', 'net.ipv4.conf.' + LINK + '.rp_filter=0')
            if not any(q['kind'] == 'clsact' for q in s['original_qdisc']):
                run('tc', 'qdisc', 'add', 'dev', DEV, 'clsact')
                s['created_clsact'] = True
                persist(s)
            for i, proto in enumerate(['tcp', 'udp']):
                port_key = 'src_port' if role == 'ingress' else 'dst_port'
                run('tc', 'filter', 'add', 'dev', DEV, 'ingress', 'protocol', 'ip', 'pref', str(49290 + i),
                    'flower', 'skip_hw', 'src_ip', peer + '/32', 'dst_ip', local + '/32',
                    'ip_proto', proto, port_key, '29190', 'action', 'mirred', 'ingress', 'redirect', 'dev', LINK)
        run('ip', '-4', 'route', 'add', peer + '/32', 'table', str(TABLE), 'dev', s.get('link', DEV),
            'scope', 'link', 'src', local, 'proto', 'static', 'mtu', '1500')
        for i, proto in enumerate(['tcp', 'udp']):
            run('ip', '-4', 'rule', 'add', 'pref', str(31910 + i), 'iif', 'lo',
                'to', peer + '/32', 'ipproto', proto, port, '29190', 'table', str(TABLE))
        return snapshot(role)
    except BaseException:
        cleanup()
        raise


def profile(mtu):
    assert mtu in [1280, 1500] and STATE.exists()
    s = json.loads(STATE.read_text())
    assert s['owner'] == OWNER
    check_route(table(), s)
    for r in rules():
        if r['priority'] in [31910, 31911]:
            check_rule(r, s)
    local, peer, _ = PEERS[s['role']]
    if s.get('link'):
        owned_link()
        run('ip', 'link', 'set', 'dev', LINK, 'mtu', str(mtu))
    run('ip', '-4', 'route', 'replace', peer + '/32', 'table', str(TABLE), 'dev', s.get('link', DEV),
        'scope', 'link', 'src', local, 'proto', 'static', 'mtu', str(mtu))
    result = snapshot(s['role'])
    for k, r in result['queries'].items():
        if k.endswith('_test'):
            assert int(r[0]['table']) == TABLE and r[0]['metrics'][0]['mtu'] == mtu
        else:
            assert r[0].get('table') in [None, 'main', 254]
    assert physical() == s['physical']
    return result


if __name__ == '__main__':
    with open('/run/nyanpass-review-p02-mtu.lock', 'w') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        action = sys.argv[1]
        if action == 'setup':
            result = setup(sys.argv[2], len(sys.argv) > 3 and sys.argv[3] == 'device')
        elif action == 'profile':
            result = profile(int(sys.argv[2]))
        elif action == 'snapshot':
            result = snapshot(sys.argv[2])
        elif action == 'cleanup':
            result = cleanup()
        else:
            raise ValueError('Unknown action')
        print(json.dumps(result))
