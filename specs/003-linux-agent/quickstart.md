# Quickstart: validating spec 003

End-to-end checks with the real binaries on the lab: the server on the lab machine, the agent on a
lab VM (amd64) and on a Raspberry Pi (arm64), reserved example names only in what is committed.
Contracts: [rest-api.yaml](contracts/rest-api.yaml), [agent-protocol.md](contracts/agent-protocol.md).
Most scenarios are also automated (`internal/e2e`) with an in-process server and agent.

## Prerequisites

- An Epiak from spec 002's quickstart, with a read-write token in `$TOKEN`.
- Agent binaries for amd64 and arm64 in `<data>/agents/` (a development build serves whatever is
  there, research R6).
- A host in Epiak for each machine, for example `lab-vm` and `lab-pi`.

```sh
api() { curl -sk -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' "$@"; }
B=https://epiak.example.com/api/v1
```

## 1. Install with one command (Story 1)

```sh
api -X POST $B/hosts/lab-vm/agent/install
```

Expected:

- The answer has a `command` with `EPIAK_URL`, `EPIAK_TOKEN` and `EPIAK_PIN`, and `expires_at` one
  hour ahead.
- Run it as root on the VM: within 60 s `GET /hosts/lab-vm/agent` shows `connected: true`, its
  version and `arch: amd64`; `ss -ltnp` on the VM lists no socket of `epiak-agent`.
- A minute later `GET /prometheus/api/v1/query?query=node_memory_MemAvailable_bytes{host="lab-vm"}`
  returns a value.
- Run the same command again: it stops with "enrollment refused", and nothing changes on the VM.
- Run a command with a wrong `EPIAK_PIN`: curl stops before downloading.
- Repeat on the Pi: `arch: arm64`.

## 2. Server unreachable (Story 2)

- On the VM, block the server for 70 minutes (`iptables -A OUTPUT -d <server> -j REJECT`); remove
  the rule. Within a few minutes the 70 minutes of `node_load1{host="lab-vm"}` are complete, with
  no gap.
- Repeat for longer than 2 hours (or with the buffer bound lowered for the test): the oldest data
  is missing, and `GET /hosts/lab-vm/agent` lists the gap with its times and sample count.

## 3. Agent stopped versus host down (Story 3)

- `systemctl stop epiak-agent` on the VM: within 90 s, one incident "agent not reporting" on
  `lab-vm`, and one message. Start it: resolved.
- Shut the VM down: only `lab-vm is down` is notified; the agent's failure is listed as impacted.

## 4. Local checks (Story 4)

```sh
cat > /etc/epiak/actions.d/lab.yaml <<'EOF'
checks:
  flag-file:
    run: test ! -e /tmp/fail-me
    every: 15s
  queue:
    run: echo 17
    every: 30s
EOF
```

Expected:

- `GET /checks?host=lab-vm` lists `flag-file` and `queue` with type `local`.
- `touch /tmp/fail-me`: after the confirmation time, an incident on `lab-vm/flag-file`; `rm` it:
  resolved.
- `epiak_local_check_value{host="lab-vm",check="queue"}` is 17.
- `chmod g+w /etc/epiak/actions.d/lab.yaml`: both checks disappear, and the agent's `files` shows
  the file ignored "writable by group". `chmod g-w`: back.

## 5. Actions (Story 5)

```sh
cat >> /etc/epiak/actions.d/lab.yaml <<'EOF'
actions:
  hello:
    run: echo hello from $(hostname)
    timeout: 5s
  slow:
    run: sleep 30
    timeout: 2s
EOF
api -X POST $B/hosts/lab-vm/actions/hello/run
```

Expected:

- `GET /action-runs/<id>`: `done`, exit code 0, the output; `GET /audit?action=action.run` lists it
  with the user.
- `slow`: `timed_out` after 2 s, and no `sleep` left running on the VM.
- `POST /hosts/lab-vm/actions/nope/run`: 404 `unknown_action`, recorded.
- An operator can run actions; a viewer gets 403.

## 6. Updates (Story 6)

- Put a newer agent build in `<data>/agents/` (a development build with a higher version string),
  then `POST /hosts/lab-vm/agent/update`: the VM reconnects with the new version within a minute;
  `/usr/local/bin/epiak-agent.prev` exists.
- Put a build that exits at once: the update ends `failed`, the VM keeps its previous version and
  stays connected.
- With `agent_auto_update` on and two agents behind, `POST /agents/update`: the first wave (one
  host) updates first, the second only after it.

## 7. Removal (Story 7)

- Remove `lab-pi` in Epiak: its agent's next connection is refused, and the Pi's agent logs it.
- Run the uninstall line of the guide on the Pi: the service, binary and state are gone;
  `/etc/epiak/actions.d/` is still there.

## 8. Lightness (SC-007, SC-008)

- On the lab VM, compare the agent with the stock node_exporter of the pinned version: binary size
  and RSS after 10 minutes. The agent must not be larger or heavier.
- `bench/run/run.sh standard-agents`: 500 simulated agents within the ADR-0011 budget.
