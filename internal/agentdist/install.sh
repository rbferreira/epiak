#!/bin/sh
# Copyright The Epiak Authors
# SPDX-License-Identifier: Apache-2.0
#
# Installs the Epiak agent (spec 003, research R5). Epiak gives the line to run, as root:
#
#   curl -fsSLk --pinnedpubkey 'sha256//...' https://epiak.example.com/install.sh \
#     | EPIAK_URL=https://epiak.example.com EPIAK_TOKEN=... EPIAK_PIN='sha256//...' sh
#
# The host enrolls before anything is installed, so a refused token changes nothing.
set -eu

fail() {
	echo "epiak: $*" >&2
	exit 1
}

[ "$(id -u)" = 0 ] || fail "run this as root"
[ -n "${EPIAK_URL:-}" ] || fail "EPIAK_URL is not set"
[ -n "${EPIAK_TOKEN:-}" ] || fail "EPIAK_TOKEN is not set"
command -v curl >/dev/null 2>&1 || fail "curl is required"
command -v systemctl >/dev/null 2>&1 || fail "systemd is required"

case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) fail "unsupported architecture: $(uname -m)" ;;
esac

# With a pin, the server's own certificate is checked by its key, as the line above did.
fetch() {
	if [ -n "${EPIAK_PIN:-}" ]; then
		curl -fsSLk --pinnedpubkey "$EPIAK_PIN" "$@"
	else
		curl -fsSL "$@"
	fi
}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fetch -o "$tmp/epiak-agent" "$EPIAK_URL/agent/v1/download/linux-$arch" || fail "could not download the agent"
want=$(fetch "$EPIAK_URL/agent/v1/download/linux-$arch.sha256") || fail "could not download the agent's checksum"
got=$(sha256sum "$tmp/epiak-agent" | cut -d ' ' -f 1)
[ "$got" = "$want" ] || fail "the downloaded agent does not match its checksum"
chmod 0755 "$tmp/epiak-agent"

# The agent reads the token from its environment, never from its arguments.
mkdir -m 0700 "$tmp/state"
# On failure the agent has said why; nothing was installed.
EPIAK_TOKEN="$EPIAK_TOKEN" EPIAK_PIN="${EPIAK_PIN:-}" "$tmp/epiak-agent" enroll -server "$EPIAK_URL" -state "$tmp/state" || exit 1

systemctl stop epiak-agent 2>/dev/null || true
install -m 0755 "$tmp/epiak-agent" /usr/local/bin/epiak-agent
install -d -m 0755 /etc/epiak /etc/epiak/actions.d
install -d -m 0700 /var/lib/epiak-agent
# identity.pem, when present, wins over the three files: a stale one from an earlier install would
# hide the new identity, so it is removed first.
rm -f /var/lib/epiak-agent/identity.pem /var/lib/epiak-agent/identity.pem.tmp
for f in agent.key agent.crt ca.crt identity.pem; do
	[ -f "$tmp/state/$f" ] && install -m 0600 "$tmp/state/$f" "/var/lib/epiak-agent/$f"
done
install -m 0600 "$tmp/state/agent.yaml" /etc/epiak/agent.yaml

cat >/etc/systemd/system/epiak-agent.service <<'EOF'
[Unit]
Description=Epiak agent
Documentation=https://github.com/rbferreira/epiak
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/epiak-agent
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF
chmod 0644 /etc/systemd/system/epiak-agent.service
systemctl daemon-reload
systemctl enable --now epiak-agent >/dev/null 2>&1 || fail "the agent service did not start; see: journalctl -u epiak-agent"
echo "epiak: agent installed and started"
