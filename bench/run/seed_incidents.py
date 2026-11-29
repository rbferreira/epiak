# Copyright The Epiak Authors
# SPDX-License-Identifier: Apache-2.0
"""Five years of resolved incidents for the Insights screen under the benchmark (spec 008, R11).

usage: seed_incidents.py <epiak.db> <hosts> <per-day>

Writes straight into the database while Epiak runs, as history only: every incident is resolved,
so the engine, which loads open incidents at start, never sees them. About 20 a day for 500 hosts
is 36 500 rows. Only the standard library.
"""
import random
import sqlite3
import sys
from datetime import datetime, timedelta, timezone

path, hosts, per_day = sys.argv[1], int(sys.argv[2]), float(sys.argv[3])
random.seed(8)
now = datetime.now(timezone.utc) - timedelta(hours=1)  # nothing overlaps what the run produces
t = now - timedelta(days=5 * 365)
fmt = "%Y-%m-%dT%H:%M:%S.000000000Z"
rows = []
while True:
    t += timedelta(seconds=random.expovariate(per_day / 86400))
    if t >= now:
        break
    down = timedelta(seconds=random.lognormvariate(6.5, 1.2))
    ack = t + timedelta(seconds=random.lognormvariate(5, 1)) if random.random() < 0.7 else None
    host = f"host-{random.randrange(hosts):03d}"
    sev = random.choice(["critical", "high", "high", "medium"])
    rows.append((f"host:{host}", host, sev, "resolved", "", 0, 1, ack and "bench", ack and min(ack, t + down).strftime(fmt),
                 t.strftime(fmt), (t + down).strftime(fmt), "recovered", random.choice([0, 0, 0, 0, 6])))
db = sqlite3.connect(path, timeout=60)
db.executemany("""INSERT INTO incidents (root, root_name, severity, state, reason, maintenance, notified, acknowledged_by,
  acknowledged_at, opened_at, resolved_at, resolution, changes) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)""", rows)
db.commit()
print(len(rows))
