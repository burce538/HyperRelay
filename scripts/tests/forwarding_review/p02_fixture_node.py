"""Token stays in a protected remote file; never print the config or arguments."""
import json
import os
import pathlib
import sys

p = pathlib.Path(sys.argv[1]).resolve()
assert p.parent.parent == pathlib.Path('/opt/nyanpass/review-tests/P02')
assert p.parent.name.startswith(('weak-', 'mtu-', 'soak-')) and p.name == 'node-private.json'
assert p.stat().st_mode & 0o077 == 0
cfg = json.loads(p.read_text())
os.environ['NYANPASS_DIAGNOSTICS'] = '1'
os.execv('/usr/local/bin/nyanpass-node', ['/usr/local/bin/nyanpass-node', '-o', '-t', cfg['token'],
         '-u', 'http://192.168.0.194:18888', '-ws-port', '29190', '-trust-private-network',
         '-state-dir', str(p.parent / 'state')])
