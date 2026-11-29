#!/usr/bin/env bash
# Copyright The Epiak Authors
# SPDX-License-Identifier: Apache-2.0
#
# Release check of ADR-0008 and spec 003 (SC-008): the agent must be no larger and no heavier than
# the stock node_exporter it replaces. Run it on a Linux host where epiak-agent is installed and
# connected. It downloads node_exporter's release of the version Epiak builds on, checks it against
# the release's checksums, runs it with its default collectors and scrapes it every 60 s, as a
# server would, for as long as the agent has been running at least. Then it compares binary sizes
# and resident memory, and fails if the agent is larger or heavier.
#
# usage: bench/agent/compare.sh [minutes]   (default 10)
# NODE_EXPORTER overrides the version (default: the one in go.mod, when run from the repository).
# Needs root, systemd, curl, sha256sum and python3. Everything it creates lives under $WORK (default
# /var/tmp/epiak-agent-compare) and is removed first.
set -euo pipefail

MINUTES=${1:-10}
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
VERSION=${NODE_EXPORTER:-$(awk '$1 == "github.com/prometheus/node_exporter" {print $2}' "$ROOT/go.mod" 2>/dev/null)}
[ -n "$VERSION" ] || { echo "set NODE_EXPORTER (for example v1.12.1)" >&2; exit 2; }
WORK=${WORK:-/var/tmp/epiak-agent-compare}
UNIT=epiak-compare-node-exporter
PORT=19100
AGENT=/usr/local/bin/epiak-agent

case "$(uname -m)" in
  x86_64) ARCH=amd64 ;;
  aarch64) ARCH=arm64 ;;
  *) echo "unsupported machine $(uname -m)" >&2; exit 2 ;;
esac
PID=$(systemctl show -p MainPID --value epiak-agent)
[ "${PID:-0}" -gt 0 ] || { echo "epiak-agent is not running" >&2; exit 2; }

cleanup() {
  systemctl stop "$UNIT" 2>/dev/null || true
  systemctl reset-failed "$UNIT" 2>/dev/null || true
}
trap cleanup EXIT
cleanup
rm -rf "$WORK" && mkdir -p "$WORK"

echo "== node_exporter $VERSION, linux-$ARCH, from its release"
NAME=node_exporter-${VERSION#v}.linux-$ARCH
BASE=https://github.com/prometheus/node_exporter/releases/download/$VERSION
curl -fsSL -o "$WORK/$NAME.tar.gz" "$BASE/$NAME.tar.gz"
curl -fsSL -o "$WORK/sha256sums.txt" "$BASE/sha256sums.txt"
(cd "$WORK" && grep " $NAME.tar.gz\$" sha256sums.txt | sha256sum -c --quiet -)
tar -xzf "$WORK/$NAME.tar.gz" -C "$WORK"
NE=$WORK/$NAME/node_exporter

systemd-run --quiet --unit="$UNIT" "$NE" --web.listen-address="127.0.0.1:$PORT"
for _ in $(seq 1 50); do curl -fs -o /dev/null "http://127.0.0.1:$PORT/metrics" && break; sleep 0.2; done
NE_PID=$(systemctl show -p MainPID --value "$UNIT")

# The agent runs for the whole time too, so both are measured after at least the same span.
started=$(date -d "$(systemctl show -p ActiveEnterTimestamp --value epiak-agent)" +%s)
WAIT=$(( MINUTES * 60 ))
AGENT_UP=$(( $(date +%s) - started ))
echo "== scrape node_exporter every 60 s for $MINUTES minutes (the agent has run for $(( AGENT_UP / 60 )) minutes)"
end=$(( $(date +%s) + WAIT ))
while [ "$(date +%s)" -lt "$end" ]; do
  curl -fs -o /dev/null "http://127.0.0.1:$PORT/metrics"
  sleep 60
done
[ "$(systemctl show -p MainPID --value epiak-agent)" = "$PID" ] || { echo "the agent restarted during the run" >&2; exit 1; }

rss() { awk '/^VmRSS/ {print $2}' "/proc/$1/status"; }
AGENT_RSS=$(rss "$PID"); NE_RSS=$(rss "$NE_PID")
AGENT_SIZE=$(stat -c %s "$AGENT"); NE_SIZE=$(stat -c %s "$NE")
SERIES=$(curl -fs "http://127.0.0.1:$PORT/metrics" | grep -cv '^#')

python3 - "$VERSION" "$ARCH" "$MINUTES" "$AGENT_SIZE" "$NE_SIZE" "$AGENT_RSS" "$NE_RSS" "$SERIES" "$WORK/report.json" <<'PY'
import json, sys
version, arch, minutes, a_size, n_size, a_rss, n_rss, series, out = sys.argv[1:]
mb = lambda b: round(int(b) / 1e6, 1)
mib = lambda kib: round(int(kib) / 1024, 1)
checks = {
    "binary size (MB)": (mb(a_size), mb(n_size)),
    "resident memory (MiB)": (mib(a_rss), mib(n_rss)),
}
report = {"node_exporter": version, "arch": arch, "minutes": int(minutes),
          "node_exporter_series": int(series),
          "checks": {k: {"agent": a, "node_exporter": n, "ok": a <= n} for k, (a, n) in checks.items()}}
json.dump(report, open(out, "w"), indent=2)
print(json.dumps(report, indent=2))
sys.exit(0 if all(c["ok"] for c in report["checks"].values()) else 1)
PY
