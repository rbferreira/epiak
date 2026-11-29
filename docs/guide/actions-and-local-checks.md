# Local checks and actions

Some things only the host can tell: how long the mail queue is, whether a backup file is fresh,
whether an application answers on a socket only it can reach. Other times you want to act on the
host from an incident, such as restarting a service. The [agent](agent.md) does both, from files
that only root on the host can write.

Epiak never decides what runs on a host. It can only ask the agent to run an action **by its name**;
the command is the one written in the host's file.

## The files

Put YAML files in `/etc/epiak/actions.d/` on the host. Each may define actions, checks or both:

```yaml
actions:
  restart-nginx:
    run: systemctl restart nginx
    timeout: 30s        # 1s to 1h; 60s if left out

checks:
  mail-queue:
    run: /usr/local/bin/count-mail-queue.sh
    every: 60s          # 10s to 1h
    timeout: 20s        # at most every; every if left out
  backup-fresh:
    run: test "$(find /srv/backup -name '*.tar' -mmin -1500 | head -1)"
    every: 10m
```

- Names use lowercase letters, digits, dots, hyphens and underscores, starting with a letter or a
  digit, up to 63 characters. A name may appear in only one file.
- `run` is given to `/bin/sh -c`, in the directory `/`, with a minimal environment (`PATH`,
  `LANG`, `HOME`). Commands run in a process group of their own: at the timeout, the command and
  everything it started are killed.
- Unknown keys make the file invalid, so a typo is reported instead of ignored.

The agent reads the directory at start, notices changes within a second, and reads it again every
5 minutes anyway.

## Only root decides

A file is used only if:

- it is a regular file, not a symbolic link;
- it and every directory above it up to `/etc` (`/etc/epiak/actions.d`, `/etc/epiak`, `/etc`) are
  owned by root;
- none of them can be written by their group or by other users.

A file that breaks any rule, or has any error, is ignored as a whole.
`GET /api/v1/hosts/web1/agent` lists every file with `loaded` or `ignored` and the reason, for
example "can be written by its group". The usual fix:

```sh
chown root:root /etc/epiak/actions.d/*.yaml && chmod 644 /etc/epiak/actions.d/*.yaml
```

## Local checks

A local check appears in Epiak under its host, with type `local`, and works like any check:
confirmation time, flapping, micro-outages, reminders, maintenance windows and availability.

- Exit code 0 is up; anything else is down. The first line of the output, up to 200 characters,
  becomes the incident's reason.
- When the command prints a single number, Epiak keeps it as the series
  `epiak_local_check_value{host="web1",check="mail-queue"}`.

The command, the interval and the timeout come from the file and can only be changed there.
Severity (high by default), confirmation time, flapping, micro-outages, reminders and `enabled`
are set in Epiak, like for other checks, and survive changes to the file. Removing a check from
the file removes it from Epiak and closes its open incident as removed.

Local checks are not part of a configuration export, and an import leaves them alone: they belong
to their hosts.

## Actions

`GET /api/v1/hosts/web1/actions` lists the actions the host's agent declared: name, timeout and
file. The command itself stays on the host.

An operator or an administrator runs one by name. No body is sent:

```sh
curl -X POST https://epiak.example.com:8443/api/v1/hosts/web1/actions/restart-nginx/run \
  -H "Authorization: Bearer $TOKEN"
```

The answer, `202`, is the run, and `GET /api/v1/action-runs/<id>` follows it:

| State | Meaning |
|---|---|
| `sent` | on its way to the agent |
| `running` | the agent started it |
| `done` | finished; `exit_code` and the first 4 KiB of `output` are kept |
| `timed_out` | killed at its timeout |
| `refused` | the agent does not know that name: nothing ran |
| `agent_offline` | the agent was not connected, or never answered |

A name the host does not declare is refused by Epiak (`404 unknown_action`), and the agent refuses
it again on its side. Every request, refusal and result is in the audit log (`action.run`,
`action.refused`, `action.finished`), with who asked. A viewer cannot run actions.

## Did it fix it?

When an action finishes (`done` or `timed_out`), Epiak runs the host's failing checks again at
once, without waiting for their interval, and writes one line on the timeline of each incident they
belong to: "Checked again after restart-nginx: 2 checks pass", or "still failing: shop". Only the
checks Epiak itself runs are re-run (ping, TCP, HTTP, TLS...); the host's local checks report on their
own interval. The line does not close the incident: it closes by its usual rules, when the checks
have passed.

## Diagnose from an incident

On an open incident whose object is a host, an operator sees **Diagnose**. Three read-only
diagnostics ship inside the agent, so nobody has to write a file for them:

| Diagnostic | What it shows |
|---|---|
| Disk usage | `df -P -h` |
| Service status | `systemctl status` of a unit you name |
| Top processes | the 15 busiest by CPU |

The agent runs a fixed command for each, with no shell; the only thing you can type is a unit
name (letters, digits and `. _ : @ -`, up to 120 characters, never starting with `-`). The output
(at most 4 KiB) shows under the button and joins the incident's timeline and the context given to
the AI; there it is marked as data reported by the host. It needs the same permission as running
an action (operator). An agent older than this version cannot run them: the panel says so, and
updating the agent adds them.

```sh
curl -X POST https://epiak.example.com:8443/api/v1/hosts/web1/diagnostics/service/run   -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json"   -d '{"param": "nginx.service", "incident": 42}'
```

The answer is a run like any action's, followed at `GET /api/v1/action-runs/<id>`. Requests are in
the audit log as `diagnostic.run` (or `diagnostic.refused`).
