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
	if [ "${enrolled:-}" = 1 ]; then
		echo "epiak: this host is already enrolled but its agent is not running; fix the cause above and run the install command again (a new command, from Epiak, replaces the key)" >&2
	fi
	exit 1
}

[ "$(id -u)" = 0 ] || fail "run this as root"
[ -n "${EPIAK_URL:-}" ] || fail "EPIAK_URL is not set"
[ -n "${EPIAK_TOKEN:-}" ] || fail "EPIAK_TOKEN is not set"
command -v curl >/dev/null 2>&1 || fail "curl is required (Alpine: apk add curl)"

# systemd, or OpenRC (Alpine, Gentoo): the service is the only thing that differs. What booted the
# host decides, as the agent decides at run time, not which tools are installed: a host booted with
# OpenRC can have systemctl, and a container image can ship it with no systemd running.
if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
	init=systemd
elif [ -f /run/openrc/softlevel ] && command -v rc-service >/dev/null 2>&1 && command -v rc-update >/dev/null 2>&1 && [ -x /sbin/openrc-run ]; then
	init=openrc
else
	fail "systemd or OpenRC is required"
fi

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
enrolled=1

if [ "$init" = systemd ]; then
	systemctl stop epiak-agent 2>/dev/null || true
else
	rc-service epiak-agent stop >/dev/null 2>&1 || true
fi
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

if [ "$init" = systemd ]; then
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
else
	# supervise-daemon restarts the agent when it exits, which is how an update starts the new
	# binary. The log goes to syslog, tagged epiak-agent.
	cat >/etc/init.d/epiak-agent <<'EOF'
#!/sbin/openrc-run
description="Epiak agent"
command=/usr/local/bin/epiak-agent
supervisor=supervise-daemon
respawn_delay=5
respawn_max=0
output_logger="logger -t epiak-agent"
error_logger="logger -t epiak-agent"

depend() {
	need net
	after firewall
}
EOF
	chmod 0755 /etc/init.d/epiak-agent
	rc-update add epiak-agent default >/dev/null 2>&1 || fail "could not add the agent service to the default runlevel"
	rc-service epiak-agent start >/dev/null 2>&1 || fail "the agent service did not start; see: rc-service epiak-agent status, and /var/log/messages"
fi
echo "epiak: agent installed and started"
