#!/usr/bin/env bash
# Copyright The Epiak Authors
# SPDX-License-Identifier: Apache-2.0
#
# Resource benchmark of ADR-0011. Runs Epiak under the CPU and memory limits of a profile, with
# synthetic exporters, and reports memory, CPU, disk and query latency against the budget.
#
# usage: bench/run/run.sh small|standard|standard-agents [minutes]
# standard-agents is standard with 500 simulated agents sending by remote-write instead of 500
# scrape targets (spec 003, research R15). REPLAY=<n> (default 50) of them hold their metrics for
# 5 minutes and then send a 2-hour backlog, as agents do when their server comes back: the cost of
# the storage's out-of-order window. REPLAY=0 gives the run to compare it with.
# CPU_QUOTA overrides the profile's CPU limit (for example 400%), or "none" for the whole machine.
# CPU is reported as a percentage of the profile's vCPUs whatever the quota (ADR-0013).
# KNOWLEDGE=<n> (default 10000) knowledge entries are imported before the run (spec 009).
# The simulated agents send the series the Linux package keeps on the lab VM (spec 005, research
# R12). The 500-host profiles also read a simulated Proxmox VE cluster of 10 nodes and PVE=<n>
# (default 200) guests, 190 of them the benchmark's own hosts; PVE=0 leaves it out.
# AI=1 (default) sets a simulated AI provider answering after AI_DELAY (default 10s) and switches every
# AI feature on (spec 010): the report checks that at most two calls ran at once and how long opening
# messages waited for the probable cause. AI=0 leaves AI off.
# PREBUILT=<dir> uses <dir>/epiak, <dir>/loadgen, <dir>/agentsim, <dir>/pvesim and <dir>/aisim instead of building, for a
# machine without Go (a Raspberry Pi: build them elsewhere with GOARCH=arm64).
# Needs root, systemd (systemd-run limits the process like a container would), Go, curl and
# python3. Everything it creates lives under $WORK (default /tmp/epiak-bench) and is removed first.
set -euo pipefail

PROFILE=${1:?small, standard or standard-agents}
MINUTES=${2:-20}
MODE=scrape
case "$PROFILE" in
  small)    HOSTS=50;  MEM=512M; CPU=100%; VCPUS=1; RSS_LIMIT_MIB=384;  CPU_LIMIT=50; PVE=${PVE:-0} ;;
  standard) HOSTS=500; MEM=2G;   CPU=200%; VCPUS=2; RSS_LIMIT_MIB=1024; CPU_LIMIT=50; PVE=${PVE:-200} ;;
  standard-agents) HOSTS=500; MEM=2G; CPU=200%; VCPUS=2; RSS_LIMIT_MIB=1024; CPU_LIMIT=50; MODE=agents; PVE=${PVE:-200} ;;
  *) echo "unknown profile $PROFILE" >&2; exit 2 ;;
esac
REPLAY=${REPLAY:-50}; [ "$MODE" = agents ] || REPLAY=0
P95_LIMIT_MS=500 # host page over the available range; ADR-0011 sets 500 ms for 24 h

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
WORK=${WORK:-/tmp/epiak-bench}
PORT=18443
PVE_PORT=18006
LOADGEN_PORT=19300
DNS_PORT=19353
STORM=$(( HOSTS - 1 < 50 ? HOSTS - 1 : 50 ))
PASS=bench-admin-password
UNIT=epiak-bench
API=https://127.0.0.1:$PORT/api/v1
CURL=(curl -sk --globoff)

cleanup() {
  systemctl stop "$UNIT" 2>/dev/null || true
  systemctl reset-failed "$UNIT" 2>/dev/null || true
  [ -n "${LOADGEN_PID:-}" ] && kill "$LOADGEN_PID" 2>/dev/null || true
  [ -n "${AGENTSIM_PID:-}" ] && kill "$AGENTSIM_PID" 2>/dev/null || true
  [ -n "${PVESIM_PID:-}" ] && kill "$PVESIM_PID" 2>/dev/null || true
  [ -n "${AISIM_PID:-}" ] && kill "$AISIM_PID" 2>/dev/null || true
}
trap cleanup EXIT
cleanup
rm -rf "$WORK" && mkdir -p "$WORK"

if [ -n "${PREBUILT:-}" ]; then
  echo "== prebuilt binaries from $PREBUILT"
  cp "$PREBUILT/epiak" "$PREBUILT/loadgen" "$PREBUILT/agentsim" "$PREBUILT/pvesim" "$PREBUILT/aisim" "$WORK/"
else
  echo "== build"
  (cd "$ROOT" && CGO_ENABLED=0 go build -trimpath -o "$WORK/epiak" ./cmd/epiak && go build -o "$WORK/loadgen" ./bench/loadgen \
    && go build -o "$WORK/agentsim" ./bench/agentsim && go build -o "$WORK/pvesim" ./bench/pvesim && go build -o "$WORK/aisim" ./bench/aisim)
fi
# Simulated agents download nothing, but the server gives install commands only while it can serve
# the agent binaries; a development build serves whatever files are there.
mkdir -p "$WORK/data/agents"
for a in amd64 arm64; do echo "benchmark placeholder" >"$WORK/data/agents/epiak-agent-linux-$a"; done

echo "== start $HOSTS synthetic hosts and Epiak ($PROFILE: $CPU CPU, $MEM memory)"
"$WORK/loadgen" -listen "127.0.0.1:$LOADGEN_PORT" -hosts "$HOSTS" -storm "$STORM" -dns "127.0.0.1:$DNS_PORT" >"$WORK/loadgen.log" 2>&1 &
LOADGEN_PID=$!
CPU=${CPU_QUOTA:-$CPU}
QUOTA=(-p CPUQuota="$CPU"); [ "$CPU" = none ] && QUOTA=()
systemd-run --quiet --unit="$UNIT" -p MemoryMax="$MEM" "${QUOTA[@]}" \
  --setenv=EPIAK_ADMIN_PASSWORD="$PASS" --setenv=EPIAK_TWO_FACTOR=off "$WORK/epiak" --data-dir "$WORK/data" --listen "127.0.0.1:$PORT"
for _ in $(seq 1 50); do "${CURL[@]}" -o /dev/null "$API/me" && break; sleep 0.2; done

JAR="$WORK/jar"
CSRF=$("${CURL[@]}" -c "$JAR" -H 'Content-Type: application/json' \
  -d "{\"username\":\"admin\",\"password\":\"$PASS\"}" "$API/auth/login" | python3 -c 'import sys,json;print(json.load(sys.stdin)["csrf_token"])')
call() { "${CURL[@]}" -b "$JAR" -H "X-Epiak-CSRF: $CSRF" "$@"; }
TOKEN=$(call -H 'Content-Type: application/json' -d '{"name":"bench","scope":"read"}' "$API/tokens" \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["value_once"])')

echo "== register hosts, 5 checks each, a webhook and ($MODE) targets through a configuration import"
python3 - "$HOSTS" "$LOADGEN_PORT" "$DNS_PORT" "$STORM" "$MODE" >"$WORK/targets.yaml" <<'PY'
import sys
hosts, port, dns, storm, mode = int(sys.argv[1]), sys.argv[2], sys.argv[3], int(sys.argv[4]), sys.argv[5]
print("apiVersion: epiak/v1\nkind: Configuration")
if mode == "scrape":  # with agents, the hosts send their metrics themselves
    print("targets:")
    for n in range(hosts):
        print(f"  host-{n:03d}:\n    url: http://127.0.0.1:{port}/h/{n}/metrics\n    interval_s: 60\n    host: host-{n:03d}")
print("hosts:")
for n in range(hosts):
    print(f"  host-{n:03d}:\n    address: 127.0.0.1\n    host_check: alive")
    if 1 <= n <= storm:  # the incident storm: one host with up to 50 dependents (ADR-0011)
        print("    depends_on: [host-000]")
    print("    checks:")
    print(f"      alive: {{type: http, severity: critical, params: {{url: 'http://127.0.0.1:{port}/alive/{n}'}}}}")
    print("      ping: {type: ping, params: {address: 127.0.0.1}}")
    print(f"      port: {{type: tcp, params: {{address: 127.0.0.1, port: {port}}}}}")
    print(f"      page: {{type: http, params: {{url: 'http://127.0.0.1:{port}/c/{n}', expected_content: ok}}}}")
    print(f"      name: {{type: dns, params: {{name: host-{n}.bench.example, server: '127.0.0.1:{dns}'}}}}")
print(f"channels:\n  bench:\n    kind: webhook\n    url: http://127.0.0.1:{port}/hook")
PY
HASH=$(call -H 'Content-Type: application/yaml' --data-binary @"$WORK/targets.yaml" "$API/config/import/preview" \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["diff_hash"])')
call -o /dev/null -H 'Content-Type: application/yaml' --data-binary @"$WORK/targets.yaml" "$API/config/import/apply?diff_hash=$HASH"

AI=${AI:-1}
AI_PORT=19400
if [ "$AI" = 1 ]; then
  echo "== a simulated AI provider answering after ${AI_DELAY:-10s}, every feature on (spec 010)"
  "$WORK/aisim" -listen "127.0.0.1:$AI_PORT" -delay "${AI_DELAY:-10s}" >"$WORK/aisim.log" 2>&1 &
  AISIM_PID=$!
  call -o /dev/null -X PUT -H 'Content-Type: application/json'     -d "{\"kind\":\"openai\",\"base_url\":\"http://127.0.0.1:$AI_PORT/v1\",\"model\":\"bench\",\"key\":\"bench\"}" "$API/ai/provider"
  call "$API/ai/features" | python3 -c 'import sys,json;[print(f["feature"],f["version"]) for f in json.load(sys.stdin)]' |
    while read -r feature version; do
      call -o /dev/null -X PUT -H 'Content-Type: application/json' -H "If-Match: $version" -d '{"enabled":true}' "$API/ai/features/$feature"
    done
fi

echo "== five years of resolved incidents, for Insights (spec 008)"
echo "   $(python3 "$ROOT/bench/run/seed_incidents.py" "$WORK/data/epiak.db" "$HOSTS" "$(( HOSTS * 20 / 500 > 1 ? HOSTS * 20 / 500 : 1 ))") incidents"
# A knowledge base at the size ADR-0015 budgets for, through the import as a person would bring it.
KNOWLEDGE=${KNOWLEDGE:-10000}
echo "== import $KNOWLEDGE knowledge entries (spec 009)"
for f in $(python3 "$ROOT/bench/run/seed_knowledge.py" "$HOSTS" "$KNOWLEDGE" "$WORK/knowledge"); do
  KHASH=$(call -H 'Content-Type: application/x-tar' --data-binary @"$f" "$API/knowledge/import/preview"     | python3 -c 'import sys,json;print(json.load(sys.stdin)["hash"])')
  call -o /dev/null -H 'Content-Type: application/x-tar' --data-binary @"$f" "$API/knowledge/import/apply?diff_hash=$KHASH"
done

if [ "$PVE" -gt 0 ]; then
  echo "== a Proxmox VE cluster of 10 nodes and $PVE guests (spec 005)"
  "$WORK/pvesim" -listen "127.0.0.1:$PVE_PORT" -nodes 10 -guests "$PVE" -adopt $(( PVE * 19 / 20 < HOSTS ? PVE * 19 / 20 : HOSTS )) \
    -fingerprint "$WORK/pvesim.fp" >"$WORK/pvesim.log" 2>&1 &
  PVESIM_PID=$!
  for _ in $(seq 1 50); do [ -s "$WORK/pvesim.fp" ] && break; sleep 0.2; done
  BODY=$(python3 -c 'import json,sys;print(json.dumps({"name":"bench","url":sys.argv[1],"token_id":"bench@pve!epiak",
    "secret":"00000000-0000-0000-0000-000000000000","tls_fingerprint":open(sys.argv[2]).read().strip()}))' \
    "https://127.0.0.1:$PVE_PORT" "$WORK/pvesim.fp")
  call -o /dev/null -w '   cluster added: %{http_code}\n' -H 'Content-Type: application/json' -d "$BODY" "$API/proxmox/clusters"
fi

# Series carry the target's name as job when scraped, and the host's name as host from an agent.
SEL=job
if [ "$MODE" = agents ]; then
  SEL=host
  echo "== enroll $HOSTS simulated agents ($REPLAY of them replay a 2-hour backlog after 5 minutes)"
  call -H 'Content-Type: application/json' -d '{"name":"agentsim","scope":"read-write"}' "$API/tokens" \
    | python3 -c 'import sys,json;print(json.load(sys.stdin)["value_once"])' >"$WORK/agentsim.token"
  "$WORK/agentsim" -server "https://127.0.0.1:$PORT" -token-file "$WORK/agentsim.token" -hosts "$HOSTS" \
    -state "$WORK/agents-state" -ready "$WORK/agentsim.ready" -replay "$REPLAY" >"$WORK/agentsim.log" 2>&1 &
  AGENTSIM_PID=$!
  for _ in $(seq 1 600); do [ -e "$WORK/agentsim.ready" ] && break; kill -0 "$AGENTSIM_PID" 2>/dev/null || break; sleep 1; done
  [ -e "$WORK/agentsim.ready" ] || { echo "agentsim did not enroll its agents:" >&2; tail -5 "$WORK/agentsim.log" >&2; exit 1; }
fi

CG=/sys/fs/cgroup/system.slice/$UNIT.service
cpu_usec() { awk '/^usage_usec/ {print $2}' "$CG/cpu.stat"; }
echo "== collect for $MINUTES minutes, with three users browsing (spec 004)"
START_CPU=$(cpu_usec); START=$(date +%s)
python3 "$ROOT/bench/run/browse.py" "https://127.0.0.1:$PORT" "$TOKEN" "$HOSTS" "$((MINUTES * 60 - 30))" "$SEL" "$WORK/browse.json" &
BROWSE_PID=$!
sleep $((MINUTES * 60))
wait "$BROWSE_PID" || true
END_CPU=$(cpu_usec); END=$(date +%s)
# Without the memory controller (Raspberry Pi kernels) MemoryMax is not enforced and the cgroup has
# no memory files: the peak is then the process's own high-water mark.
MEM_ENFORCED=true
if ! PEAK=$(cat "$CG/memory.peak" 2>/dev/null || cat "$CG/memory.current" 2>/dev/null); then
  MEM_ENFORCED=false
  PEAK=$(( $(awk '/^VmHWM/ {print $2}' "/proc/$(systemctl show -p MainPID --value "$UNIT")/status") * 1024 ))
fi

echo "== query the host page of 20 hosts (8 queries each, last hour, 60 s step)"
LAT="$WORK/latency.txt"; : >"$LAT"
for n in $(seq 0 19); do
  h=$(printf 'host-%03d' "$n")
  UP="up{job=\"$h\"}"; [ "$MODE" = agents ] && UP="epiak_check_up{host=\"$h\",check=\"alive\"}"
  for q in "rate(node_cpu_seconds_total{$SEL=\"$h\",mode!=\"idle\"}[5m])" "node_memory_MemAvailable_bytes{$SEL=\"$h\"}" \
           "node_load1{$SEL=\"$h\"}" "rate(node_disk_read_bytes_total{$SEL=\"$h\"}[5m])" \
           "rate(node_network_receive_bytes_total{$SEL=\"$h\"}[5m])" "node_filesystem_avail_bytes{$SEL=\"$h\"}" \
           "max_over_time(node_load5{$SEL=\"$h\"}[1h])" "$UP"; do
    "${CURL[@]}" -o /dev/null -w '%{time_total}\n' -H "Authorization: Bearer $TOKEN" \
      --data-urlencode "query=$q" --data-urlencode "start=$((END - 3600))" --data-urlencode "end=$END" \
      --data-urlencode "step=60" "https://127.0.0.1:$PORT/prometheus/api/v1/query_range" >>"$LAT"
  done
done

APPENDED=$("${CURL[@]}" -H "Authorization: Bearer $TOKEN" --data-urlencode 'query=prometheus_tsdb_head_samples_appended_total' \
  "https://127.0.0.1:$PORT/prometheus/api/v1/query" | python3 -c 'import sys,json;r=json.load(sys.stdin)["data"]["result"];print(sum(float(x["value"][1]) for x in r))')
DISK=$(du -s --block-size=1 "$WORK/data/tsdb" | cut -f1)
# On time: the collections and scheduled checks recorded over the run, against what the intervals
# ask for (60 s collection, 30 s checks). A machine that cannot keep up falls behind here first.
instant() { "${CURL[@]}" -H "Authorization: Bearer $TOKEN" --data-urlencode "query=$1" --data-urlencode "time=$END" \
  "https://127.0.0.1:$PORT/prometheus/api/v1/query" | python3 -c 'import sys,json;r=json.load(sys.stdin)["data"]["result"];print(r[0]["value"][1] if r else 0)'; }
# A collection is one node_load1 sample, scraped or sent; replayed samples older than the run do
# not count.
SCRAPES=$(instant "sum(count_over_time(node_load1[$((END - START))s]))")
CHECK_RUNS=$(instant "sum(count_over_time(epiak_check_up[$((END - START))s]))")
SCRAPE_MAX=$(instant "max(max_over_time(scrape_duration_seconds[$((END - START))s]))")
OOO=$(instant "sum(prometheus_tsdb_head_out_of_order_samples_appended_total)")
# The series the projection counts: every series written in the last minutes of the run, agents',
# checks', the cluster's and Epiak's own, and how many of them are counters.
SERIES=$(instant 'count({__name__=~".+"})')
COUNTERS=$(instant 'count({__name__=~".+_total"})')
PVE_STATUS='{}'
[ "$PVE" -gt 0 ] && PVE_STATUS=$(call "$API/proxmox/clusters/bench" | python3 -c 'import sys,json;print(json.dumps(json.load(sys.stdin)["status"]))')
PVE_HOSTS=$(call "$API/hosts" | python3 -c 'import sys,json;d=json.load(sys.stdin);d=d.get("hosts",d) if isinstance(d,dict) else d;print(len(d))')
DROPPED=$(instant "sum(epiak_agent_dropped_samples_total)")
AGENTSIM='{}'
if [ "$MODE" = agents ]; then
  kill "$AGENTSIM_PID" 2>/dev/null || true; wait "$AGENTSIM_PID" 2>/dev/null || true; AGENTSIM_PID=
  AGENTSIM=$(grep '^{' "$WORK/agentsim.log" | tail -1)
fi
INCIDENTS=$(call "$API/incidents?state=all&limit=1000" | python3 -c 'import sys,json;print(len(json.load(sys.stdin)))')
HOOKS=$("${CURL[@]}" "http://127.0.0.1:$LOADGEN_PORT/stats" | python3 -c 'import sys,json;print(json.load(sys.stdin)["hook_events"])')
FAILED=$(call "$API/deliveries?state=failed&limit=1000" | python3 -c 'import sys,json;print(len(json.load(sys.stdin)))')
echo "incidents: $INCIDENTS, webhook events received: $HOOKS, failed deliveries: $FAILED"
AI_STATS='{}'
if [ "$AI" = 1 ]; then
  AI_STATS=$("${CURL[@]}" "http://127.0.0.1:$AI_PORT/stats")
  echo "AI: $AI_STATS; usage $(call "$API/ai/usage" | python3 -c 'import sys,json;print(json.dumps(json.load(sys.stdin)["features"]))')"
fi
# How long each opening waited between its incident and its message, for SC-003 of spec 010.
OPEN_WAITS=$(call "$API/deliveries?limit=1000" | python3 -c '
import sys, json
from datetime import datetime
def t(s): return datetime.fromisoformat(s.replace("Z", "+00:00"))
w = sorted((t(d["sent_at"]) - t(d["created_at"])).total_seconds() for d in json.load(sys.stdin) if d["event"] == "opened" and d["sent_at"])
print(json.dumps({"count": len(w), "p95_s": w[int(0.95 * (len(w) - 1))] if w else 0}))')
echo "opening messages: $OPEN_WAITS"

SERIES=$SERIES COUNTERS=$COUNTERS PVE_STATUS=$PVE_STATUS PVE_HOSTS=$PVE_HOSTS MEM_ENFORCED=$MEM_ENFORCED CPU_QUOTA_USED=$CPU SCRAPES=$SCRAPES CHECK_RUNS=$CHECK_RUNS SCRAPE_MAX=$SCRAPE_MAX \
  AI_STATS=$AI_STATS OPEN_WAITS=$OPEN_WAITS MODE=$MODE REPLAY=$REPLAY OOO=$OOO DROPPED=$DROPPED AGENTSIM=$AGENTSIM VCPUS=$VCPUS BROWSE="$(cat "$WORK/browse.json" 2>/dev/null || echo '{}')" python3 - "$PROFILE" "$HOSTS" "$PEAK" "$RSS_LIMIT_MIB" "$START_CPU" "$END_CPU" "$START" "$END" "$CPU_LIMIT" "$LAT" "$P95_LIMIT_MS" "$APPENDED" "$DISK" "$WORK/report.json" <<'PY'
import json, os, sys
(profile, hosts, peak, rss_limit, c0, c1, t0, t1, cpu_limit, lat, p95_limit, appended, disk, out) = sys.argv[1:]
peak_mib = int(peak) / 2**20
vcpus = int(os.environ["VCPUS"])
cpu_pct = (int(c1) - int(c0)) / 1e6 / (int(t1) - int(t0)) / vcpus * 100
lats = sorted(float(x) * 1000 for x in open(lat) if x.strip())
p95 = lats[int(0.95 * (len(lats) - 1))]
# Five years for this profile, level by level (ADR-0003), at the densities the storage
# prototype measured after compaction (ADR-0004): 2.06 B per raw sample, 1.25 B per rollup value.
# A 20-minute run cannot measure compacted density itself; its own disk use is informational.
series = int(float(os.environ["SERIES"]))
counters = int(float(os.environ["COUNTERS"]))
gauges = series - counters
values_per_bucket = (gauges * 4 + counters * 2) / series
D, R, N = 15, 1825, 9
b = [D * (R / D) ** (k / N) for k in range(N + 1)]
res_min = [1, 5, 15, 30, 60, 120, 240, 480, 1440]
projection = D * series * 1440 * 2.06
for k in range(N):
    days = b[k + 1] - b[k]
    if res_min[k] <= 1:  # collected every 60 s: kept as raw samples at the 1-minute level
        projection += days * series * 1440 * 2.06
    else:
        projection += days * series * (1440 / res_min[k]) * values_per_bucket * 1.25
projection_gb = projection / 1e9
appended, disk = float(appended), int(disk)
b_per_sample = disk / appended if appended else 0
disk_limit_gb = {"small": 6, "standard": 30, "standard-agents": 30}[profile]
checks = {
    "five-year disk projection (GB)": (round(projection_gb, 1), float(disk_limit_gb)),
    "peak memory (MiB)": (round(peak_mib, 1), float(rss_limit)),
    f"CPU, ingestion and checks (% of the profile's {vcpus} vCPU{'s' if vcpus > 1 else ''})": (round(cpu_pct, 2), float(cpu_limit)),
    "query p95 (ms)": (round(p95, 1), float(p95_limit)),
}
# The screens' latency limits of ADR-0011, with three users browsing during the collection.
browse = json.loads(os.environ.get("BROWSE") or "{}")
for key, name, limit in (("overview", "overview page p95 (ms)", 300.0), ("overview_metrics", "overview host numbers p95 (ms)", 500.0),
                         ("host_24h", "host page, 24 h, p95 (ms)", 500.0),
                         ("host_30d", "host page, 30 days, p95 (ms)", 2000.0),
                         ("knowledge_search", "knowledge search, 10 000 entries, p95 (ms)", 1000.0),
                         ("knowledge_retrieve", "knowledge of a host page, p95 (ms)", 1000.0),
                         ("insights", "insights, 30 days to 5 years, p95 (ms)", 2000.0)):
    if key in browse:
        checks[name] = (browse[key]["p95_ms"], limit)
# Spec 010: at most two model calls at once, and openings not held back by the probable cause.
ai = json.loads(os.environ["AI_STATS"])
if ai:
    checks["AI calls at once"] = (float(ai["max_in_flight"]), 2.0)
waits = json.loads(os.environ["OPEN_WAITS"])
if waits["count"]:
    checks["opening message wait p95 (s)"] = (round(waits["p95_s"], 2), 3.0)
report = {"profile": profile, "hosts": int(hosts), "series": series, "samples_appended": appended,
          "informational": {"tsdb_bytes_uncompacted": disk, "bytes_per_sample_uncompacted": round(b_per_sample, 2),
                            "memory_limit_enforced": os.environ["MEM_ENFORCED"] == "true",
                            "checks": int(hosts) * 5, "cpu_quota": os.environ["CPU_QUOTA_USED"],
                            "collections_on_time_pct": round(float(os.environ["SCRAPES"]) / (int(hosts) * (int(t1) - int(t0)) / 60) * 100, 1),
                            "check_runs_on_time_pct": round(float(os.environ["CHECK_RUNS"]) / (int(hosts) * 5 * (int(t1) - int(t0)) / 30) * 100, 1),
                            "slowest_collection_s": round(float(os.environ["SCRAPE_MAX"]), 3),
                            "collection": os.environ["MODE"], "replaying_agents": int(os.environ["REPLAY"]),
                            "out_of_order_samples": float(os.environ["OOO"]),
                            "dropped_agent_samples": float(os.environ["DROPPED"]),
                            "agentsim": json.loads(os.environ["AGENTSIM"]),
                            "ai": ai, "opening_waits": waits,
                            "counter_series": counters, "hosts_registered": int(os.environ["PVE_HOSTS"]),
                            "proxmox": json.loads(os.environ["PVE_STATUS"]),
                            "browsing": browse},
          "checks": {k: {"measured": v, "limit": l, "ok": v <= l} for k, (v, l) in checks.items()}}
json.dump(report, open(out, "w"), indent=2)
print(json.dumps(report, indent=2))
sys.exit(0 if all(c["ok"] for c in report["checks"].values()) else 1)
PY
