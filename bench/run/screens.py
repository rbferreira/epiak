# Copyright The Epiak Authors
# SPDX-License-Identifier: Apache-2.0
"""The two screens ADR-0011 limits and spec 073 sped up, one call at a time (issue #91).

usage: screens.py <base-url> <admin-password> <hosts> <rounds> [host-label]

Run it against a server started on the data directory a benchmark left behind (bench/run/run.sh
keeps $WORK/data), pinned to one core, for example:

    taskset -c 3 env GOMAXPROCS=1 EPIAK_ADMIN_PASSWORD=... epiak --data-dir <copy> --listen 127.0.0.1:18443

It prints, per request, the median and the 95th percentile over <rounds> rounds: the knowledge search
for the words browse.py uses, and each request of a host page over 24 hours (its API calls and its six
charts), alone and then all of the page's requests at once, as the browser sends them. Only the
standard library.
"""
import http.cookiejar
import json
import random
import ssl
import sys
import time
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor

base, password, hosts, rounds = sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4])
label = sys.argv[5] if len(sys.argv) > 5 else "job"
ctx = ssl.create_default_context()
ctx.check_hostname = False
ctx.verify_mode = ssl.CERT_NONE
jar = http.cookiejar.CookieJar()
opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar), urllib.request.HTTPSHandler(context=ctx))
req = urllib.request.Request(base + "/api/v1/auth/login", data=json.dumps({"username": "admin", "password": password}).encode(),
                             headers={"Content-Type": "application/json"})
opener.open(req).read()
random.seed(91)


def fetch(path):
    t0 = time.perf_counter()
    try:
        with opener.open(base + path, timeout=60) as r:
            body = r.read()
    except urllib.error.HTTPError as e:
        if e.code != 404:
            raise
        body = b""
    return (time.perf_counter() - t0) * 1000, body


def pct(xs, f):
    xs = sorted(xs)
    return xs[int(f * (len(xs) - 1))]


def row(name, xs):
    print(f"| {name} | {pct(xs, .5):.1f} | {pct(xs, .95):.1f} | {len(xs)} |")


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
    return [("chart " + str(i + 1), "/prometheus/api/v1/query_range?" + urllib.parse.urlencode(
        {"query": e, "start": now - period, "end": now, "step": step})) for i, e in enumerate(exprs)]


def page(host):
    h = urllib.parse.quote(host)
    return [("GET /hosts/{name}", f"/api/v1/hosts/{h}"), ("GET /checks?host=", f"/api/v1/checks?host={h}"),
            ("GET /hosts/{name}/agent", f"/api/v1/hosts/{h}/agent"),
            ("GET /incidents?object=", "/api/v1/incidents?" + urllib.parse.urlencode({"object": "host:" + host, "state": "all", "limit": 10})),
            ("GET /knowledge/retrieve", "/api/v1/knowledge/retrieve?" + urllib.parse.urlencode({"object": "host:" + host}))] + charts(host, 86400)


words = ["disk", "nginx", "certificate rotation", "replication lag", "packet loss gateway", "full disk on", "manutencao"]
print("| request | p50 ms | p95 ms | n |\n|---|---:|---:|---:|")
for w in words:
    row(f"knowledge search: {w}", [fetch("/api/v1/knowledge?" + urllib.parse.urlencode({"q": w}))[0] for _ in range(rounds)])
row("knowledge search: disk, page 3", [fetch("/api/v1/knowledge?" + urllib.parse.urlencode({"q": "disk", "offset": 100}))[0] for _ in range(rounds)])

single, whole = {}, []
for _ in range(rounds):
    host = f"host-{random.randrange(hosts):03d}"
    reqs = page(host)
    for name, path in reqs:
        single.setdefault(name, []).append(fetch(path)[0])
    with ThreadPoolExecutor(len(reqs)) as pool:
        whole.append(max(pool.map(lambda r: fetch(r[1])[0], reqs)))
for name, xs in single.items():
    row(name, xs)
row("host page 24 h, all requests at once (slowest)", whole)
