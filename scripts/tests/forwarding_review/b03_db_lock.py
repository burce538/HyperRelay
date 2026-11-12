"""Bounded external SQLite lock fixture; changes no business data."""
import json
import pathlib
import sqlite3
import sys
import time

uid, duration, count = int(sys.argv[1]), float(sys.argv[2]), int(sys.argv[3])
marker = pathlib.Path(sys.argv[4])
if duration not in [.15, 6.5] or not 1 <= count <= 8:
    raise ValueError('Unexpected lock parameters')
if marker.parent.resolve() != pathlib.Path('/opt/nyanpass/review-tests/B03'):
    raise ValueError('Marker outside owned test directory')
completed = 0
for index in range(count):
    conn = sqlite3.connect('/opt/nyanpass/data/data.db', timeout=2, isolation_level=None)
    try:
        row = conn.execute('SELECT username FROM users WHERE id=?', (uid,)).fetchone()
        if not row or not row[0].startswith('review_B03_'):
            raise RuntimeError('Test account no longer exists')
        conn.execute('BEGIN EXCLUSIVE')
        marker.write_text(json.dumps(dict(state='locked', index=index, time=time.time())))
        time.sleep(duration)
        conn.execute('ROLLBACK')
        completed += 1
        marker.write_text(json.dumps(dict(state='released', index=index, completed=completed)))
    finally:
        conn.close()
    time.sleep(.1)
print(json.dumps(dict(completed=completed, duration=duration)))
