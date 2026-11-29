# Copyright The Epiak Authors
# SPDX-License-Identifier: Apache-2.0
"""Three users browsing Epiak during the resource benchmark (ADR-0011, spec 004 research R15).

usage: browse.py <base-url> <token> <hosts> <seconds> <label> <out.json>

Each user, every 10 s, opens the overview and the page of a random host (its API calls and the six
charts over 24 hours, in parallel, as the browser does); once a minute, also the numbers of the
overview's host table (spec 007: CPU, memory and fullest disk of every host, three instant queries
in parallel), a host page over 30 days, the availability report of a host over 30 days and Insights over
30 days, 12 months or five years in turn (spec 008). Three event streams stay open throughout.
A page's time is the time of its slowest request. Only the standard library: it runs on the
Raspberry Pi as it is.
"""
import json
import random
import ssl
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor

base, token, hosts, seconds, label, out = sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4]), sys.argv[5], sys.argv[6]
ctx = ssl.create_default_context()
ctx.check_hostname = False
ctx.verify_mode = ssl.CERT_NONE
headers = {"Authorization": "Bearer " + token, "Accept-Encoding": "gzip"}
end = time.time() + seconds
lock = threading.Lock()
times = {"overview": [], "overview_metrics": [], "host_24h": [], "host_30d": [], "availability_30d": [],
         "knowledge_search": [], "knowledge_retrieve": [],
         "insights": []}
# Words of the benchmark's knowledge (seed_knowledge.py), alone and together, as people search.
knowledge_words = ["disk", "nginx", "certificate rotation", "replication lag", "packet loss gateway", "full disk on", "manutencao"]
errors = []


def fetch(path):
    t0 = time.perf_counter()
    req = urllib.request.Request(base + path, headers=headers)
    try:
        with urllib.request.urlopen(req, context=ctx, timeout=60) as r:
            r.read()
    except urllib.error.HTTPError as e:
        if e.code != 404:  # a host with no agent answers 404 on its agent, as the page expects
            with lock:
                errors.append(f"{path}: {e}")
    except Exception as e:  # noqa: BLE001 - every failure is a benchmark finding
        with lock:
            errors.append(f"{path}: {e}")
    return (time.perf_counter() - t0) * 1000


def charts(host, period):
    now = int(time.time())
    step = max(60, period // 800 // 60 * 60 or 60)
    window = f"{max(300, step)}s"
    sel = f'{label}="{host}"'
    exprs = [
        f'1 - avg(rate(node_cpu_seconds_total{{{sel},mode="idle"}}[{window}]))',
        f"node_memory_MemTotal_bytes{{{sel}}} - node_memory_MemAvailable_bytes{{{sel}}}",
        f"1 - node_filesystem_avail_bytes{{{sel}}} / node_filesystem_size_bytes{{{sel}}}",
        f"sum(rate(node_disk_read_bytes_total{{{sel}}}[{window}]))",
        f"sum(rate(node_network_receive_bytes_total{{{sel}}}[{window}]))",
        f"node_load1{{{sel}}}",
    ]
    q = lambda e: "/prometheus/api/v1/query_range?" + urllib.parse.urlencode(
        {"query": e, "start": now - period, "end": now, "step": step})
    return [q(e) for e in exprs]


def overview_metrics():
    # The queries of web/app/src/routes/host-metrics.ts, on the benchmark's host label.
    real = 'fstype!~"tmpfs|devtmpfs|overlay|squashfs|ramfs|nsfs|tracefs"'
    exprs = [
        f'100 * (1 - avg by ({label}) (rate(node_cpu_seconds_total{{{label}!="",mode="idle"}}[5m])))',
        f'100 * (1 - sum by ({label}) (node_memory_MemAvailable_bytes{{{label}!=""}}) / sum by ({label}) (node_memory_MemTotal_bytes{{{label}!=""}}))',
        f'topk by ({label}) (1, 100 * (1 - node_filesystem_avail_bytes{{{label}!="",{real}}} / node_filesystem_size_bytes{{{label}!="",{real}}}))',
    ]
    paths = ["/prometheus/api/v1/query?" + urllib.parse.urlencode({"query": e}) for e in exprs]
    with ThreadPoolExecutor(len(paths)) as pool:
        return max(pool.map(fetch, paths))


def page(host, period):
    h = urllib.parse.quote(host)
    paths = [f"/api/v1/hosts/{h}", f"/api/v1/checks?host={h}", f"/api/v1/hosts/{h}/agent",
             "/api/v1/incidents?" + urllib.parse.urlencode({"object": "host:" + host, "state": "all", "limit": 10}),
             "/api/v1/knowledge/retrieve?" + urllib.parse.urlencode({"object": "host:" + host})]
    paths += charts(host, period)
    with ThreadPoolExecutor(len(paths)) as pool:
        return max(pool.map(fetch, paths))


def user():
    last_long = 0.0
    while time.time() < end:
        t = fetch("/api/v1/overview")
        host = f"host-{random.randrange(hosts):03d}"
        t24 = page(host, 86400)
        rec = {"overview": t, "host_24h": t24,
               "knowledge_retrieve": fetch("/api/v1/knowledge/retrieve?" + urllib.parse.urlencode({"object": "host:" + host}))}
        if time.time() - last_long >= 60:
            last_long = time.time()
            rec["overview_metrics"] = overview_metrics()
            rec["host_30d"] = page(host, 30 * 86400)
            rec["knowledge_search"] = fetch("/api/v1/knowledge?" + urllib.parse.urlencode({"q": random.choice(knowledge_words)}))
            now = time.time()
            rec["availability_30d"] = fetch("/api/v1/availability?" + urllib.parse.urlencode({
                "host": host, "from": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(now - 30 * 86400)),
                "to": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(now))}))
            days = random.choice([30, 365, 5 * 365])
            rec["insights"] = fetch("/api/v1/insights?" + urllib.parse.urlencode({
                "from": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(now - days * 86400)),
                "to": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(now))}))
        with lock:
            for k, v in rec.items():
                times[k].append(v)
        time.sleep(10)


def stream():
    req = urllib.request.Request(base + "/api/v1/events", headers={"Authorization": "Bearer " + token})
    while time.time() < end:
        try:
            with urllib.request.urlopen(req, context=ctx, timeout=30) as r:
                while time.time() < end and r.readline():
                    pass
        except Exception:  # noqa: BLE001 - a dropped stream reconnects, as the UI does
            time.sleep(1)


threads = [threading.Thread(target=user) for _ in range(3)] + [threading.Thread(target=stream, daemon=True) for _ in range(3)]
for th in threads:
    th.start()
for th in threads[:3]:
    th.join()


def p95(xs):
    xs = sorted(xs)
    return round(xs[int(0.95 * (len(xs) - 1))], 1) if xs else 0.0


json.dump({k: {"p95_ms": p95(v), "count": len(v)} for k, v in times.items()} | {"errors": errors[:20], "error_count": len(errors)},
          open(out, "w"), indent=2)
