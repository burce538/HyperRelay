"""Local fixtures for the supplementary Linux console regression."""
from datetime import datetime, timedelta
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import sqlite3
import sys
from threading import Lock
from zoneinfo import ZoneInfo


directory = Path(sys.argv[1]).resolve()
config = json.loads((directory / 'lab.json').read_text())
events = []
updates = {}
updates_lock = Lock()
verified_binding_users = set()


def history(values):
    uid, gid = int(values['uid']), int(values['gid'])
    now = datetime.now(ZoneInfo('Asia/Shanghai'))
    today = now.replace(hour=0, minute=0, second=0, microsecond=0)
    previous_month = today.replace(day=1) - timedelta(days=1)
    with sqlite3.connect(directory / 'lab.db', timeout=8) as db:
        db.execute('BEGIN IMMEDIATE')
        user = db.execute('select username from users where id=?', (uid,)).fetchone()
        group = db.execute('select name from device_groups where id=?', (gid,)).fetchone()
        assert user and group and user[0].startswith(config['prefix'] + '-') and group[0].startswith(config['prefix'] + '-')
        prefix = user[0].removesuffix('-buyer')
        assert user[0] == prefix + '-buyer' and group[0] == prefix + '-entry'
        for day, amount in ((today, 3072), (today - timedelta(days=1), 8192)):
            for kind, key in [('user_traffic', uid), ('user_raw_traffic', uid), ('node_traffic', gid)]:
                db.execute('insert or replace into statistics (type,key,time,number) values (?,?,?,?)',
                           (kind, str(key), int(day.timestamp()), amount))
        updated = db.execute('update forward_rules set traffic_used=5120 where uid=? and name=?', (uid, prefix + '-tcp'))
        if not values.get('history_only'):
            assert updated.rowcount == 1
        paid = int(previous_month.timestamp())
        db.execute('''insert or ignore into orders (uid,order_no,status,type,amount,open_time,paid_time,created_at,updated_at)
                      values (?,?,?,?,?,?,?,?,?)''', (uid, prefix + '-historical-order', 'OrderStatus_Finished',
                                                      'OrderType_DepositToBalance', '17.28', paid, paid,
                                                      previous_month.isoformat(), previous_month.isoformat()))


def income_history(values):
    uid = int(values['uid'])
    today = datetime.now(ZoneInfo('Asia/Shanghai')).replace(hour=0, minute=0, second=0, microsecond=0)
    yesterday = today - timedelta(days=1)
    first = today.replace(day=1)
    prev_first = (first - timedelta(days=1)).replace(day=1)
    deposit, paid = 'OrderType_DepositToBalance', 'OrderStatus_Finished'
    entries = (
        ('today-exact', today, yesterday, '2.17', deposit, paid),
        ('yesterday-last', today - timedelta(seconds=1), yesterday, '3.29', deposit, paid),
        ('month-exact', first, first - timedelta(seconds=1), '5.41', deposit, paid),
        ('prev-last', first - timedelta(seconds=1), prev_first, '7.63', deposit, paid),
        ('prev-exact', prev_first, prev_first, '11.73', deposit, paid),
        ('prev-before', prev_first - timedelta(seconds=1), prev_first, '61.00', deposit, paid),
        ('tomorrow-exact', today + timedelta(days=1), today, '63.00', deposit, paid),
        ('unpaid', today, today, '67.00', deposit, 'OrderStatus_Open'),
        ('closed', today, today, '69.00', deposit, 'OrderStatus_Closed'),
        ('purchase', today, today, '71.00', 'OrderType_PurchaseByBalance', paid),
        ('accounting', today, today, '73.00', 'OrderType_Accounting', paid),
        ('aff-transfer', today, today, '79.00', deposit, paid),
    )
    with sqlite3.connect(directory / 'lab.db', timeout=8) as db:
        db.execute('BEGIN IMMEDIATE')
        user = db.execute('select username from users where id=?', (uid,)).fetchone()
        assert user and user[0].startswith(config['prefix'] + '-')
        for name, settled, opened, amount, order_type, status in entries:
            reference = ('AFF_' if name == 'aff-transfer' else '') + f'closure-history-{uid}-{name}'
            db.execute('''insert into orders (uid,order_no,status,type,amount,open_time,paid_time,created_at,updated_at)
                          values (?,?,?,?,?,?,?,?,?)''', (uid, reference, status, order_type, amount, int(opened.timestamp()),
                                                          int(settled.timestamp()) if status == paid else 0,
                                                          opened.isoformat(), settled.isoformat()))
        return {'today': '2.17', 'yesterday': '3.29', 'this_month': '10.87', 'last_month': '19.36'} if today.day > 2 else {
            'today': '7.58' if today.day == 1 else '2.17',
            'yesterday': '10.92' if today.day == 1 else '8.70',
            'this_month': '7.58' if today.day == 1 else '10.87',
            'last_month': '22.65' if today.day == 1 else '19.36',
        }


def device_counters(values):
    gids = [int(value) for value in values['gids']]
    assert len(gids) == len(set(gids)) == 3
    with sqlite3.connect(directory / 'lab.db', timeout=8) as db:
        db.execute('BEGIN IMMEDIATE')
        for gid, amount in zip(gids, (2048, 4096, 8192), strict=True):
            group = db.execute('select name from device_groups where id=?', (gid,)).fetchone()
            assert group and group[0].startswith(config['prefix'] + '-')
            db.execute('update device_groups set traffic_used=? where id=?', (amount, gid))


def orphaned_user_rule(values):
    rule_id = int(values['id'])
    with sqlite3.connect(directory / 'lab.db', timeout=8) as db:
        db.execute('BEGIN IMMEDIATE')
        fixture = db.execute('select name, uid from forward_rules where id=?', (rule_id,)).fetchone()
        assert fixture and fixture[0].startswith(config['prefix'] + '-') and fixture[1] > 1
        row = db.execute('select username from users where id=?', (fixture[1],)).fetchone()
        assert row and row[0].startswith(config['prefix'] + '-')
        missing = db.execute('select coalesce(max(id),0)+100000 from users').fetchone()[0]
        db.execute('update forward_rules set uid=? where id=?', (missing, rule_id))


def binding_exists(values):
    uid = int(values['uid'])
    with sqlite3.connect(f'file:{directory / "lab.db"}?mode=ro', uri=True, timeout=8) as db:
        user = db.execute('select username from users where id=?', (uid,)).fetchone()
        if user and user[0].startswith(config['prefix'] + '-') and uid > 1:
            verified_binding_users.add(uid)
        assert uid in verified_binding_users
        binding = db.execute('select 1 from kvs where key=?', (f'telegram-bind:{uid}',)).fetchone()
        return {'exists': binding is not None}


def chain_rows(values):
    group_id = int(values['group_id'])
    with sqlite3.connect(f'file:{directory / "lab.db"}?mode=ro', uri=True, timeout=8) as db:
        row = db.execute('select name from device_groups where id=?', (group_id,)).fetchone()
        assert row and row[0].startswith(config['prefix'] + '-')
        return db.execute(
            'select seq, this_hop, next_hop, mux from chain_outbounds where group_id=? order by seq',
            (group_id,),
        ).fetchall()


class Fixture(BaseHTTPRequestHandler):
    def reply(self, value, status=200):
        self.send_response(status)
        self.send_header('Content-Type', 'application/json')
        self.end_headers()
        self.wfile.write(json.dumps(value).encode())

    def do_GET(self):
        if self.path != '/events' or self.headers.get('X-Fixture-Key') != config['fixture_key']:
            return self.reply({}, 404)
        self.reply(events)

    def do_POST(self):
        payload = json.loads(self.rfile.read(int(self.headers.get('Content-Length', '0'))) or b'{}')
        if self.path == '/history' and self.headers.get('X-Fixture-Key') == config['fixture_key']:
            history(payload)
            return self.reply({'ok': True})
        if self.path == '/income_history' and self.headers.get('X-Fixture-Key') == config['fixture_key']:
            return self.reply(income_history(payload))
        if self.path == '/device_counters' and self.headers.get('X-Fixture-Key') == config['fixture_key']:
            device_counters(payload)
            return self.reply({'ok': True})
        if self.path == '/orphaned_user_rule' and self.headers.get('X-Fixture-Key') == config['fixture_key']:
            orphaned_user_rule(payload)
            return self.reply({'ok': True})
        if self.path == '/binding_exists' and self.headers.get('X-Fixture-Key') == config['fixture_key']:
            return self.reply(binding_exists(payload))
        if self.path == '/chain_rows' and self.headers.get('X-Fixture-Key') == config['fixture_key']:
            return self.reply(chain_rows(payload))
        if self.path == '/updates' and self.headers.get('X-Fixture-Key') == config['fixture_key']:
            with updates_lock:
                updates[int(payload['update_id'])] = payload
            return self.reply({'ok': True})
        base = config['bot_token']
        ordinary = self.path.startswith('/bot' + base + '/')
        alternate = self.path.startswith('/qa-alternate/bot' + base + '_acceptance_alt/')
        alternative_token = self.path.startswith('/bot' + base + '_acceptance_alt/')
        if ordinary or alternate or alternative_token:
            method = self.path.rsplit('/', 1)[-1]
            result = True
            if method == 'sendMessage':
                events.append({'chat_id': payload.get('chat_id'), 'text': payload.get('text'), 'alternate': alternate})
            if method == 'getUpdates':
                offset = int(payload.get('offset', 0))
                with updates_lock:
                    result = [updates[key] for key in sorted(updates) if key >= offset]
            return self.reply({'ok': True, 'result': result})
        self.reply({}, 404)

    def log_message(self, *_):
        pass


assert directory.name.startswith('hyperrelay-coverage-') and config['isolated'] is True
ThreadingHTTPServer((config['fixture_bind'], config['fixture_port']), Fixture).serve_forever()
