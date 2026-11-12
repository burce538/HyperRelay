import re
import sqlite3
import sys

action, identity = sys.argv[1:]
assert action in ('add', 'remove') and identity.isdigit()
name = 'nyanpass_review_B02_' + identity
assert re.fullmatch(r'nyanpass_review_B02_[0-9]+', name)
with sqlite3.connect('/opt/nyanpass/data/data.db', timeout=10) as database:
    if action == 'add':
        database.execute('CREATE TRIGGER ' + name + ' BEFORE UPDATE ON forward_rules WHEN OLD.id=' + identity + " BEGIN SELECT RAISE(ABORT, 'B02 scoped transaction failure'); END")
    else:
        database.execute('DROP TRIGGER IF EXISTS ' + name)
