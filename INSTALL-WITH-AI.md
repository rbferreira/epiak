# Install Epiak with an AI assistant

**To the person:** give this file to your AI assistant (Claude Code, Codex, Copilot, Gemini, or any
assistant that can run commands on a machine) and say "install Epiak following this file". It will
ask you a few questions first. You need the two passwords it asks about and a machine to install on.

---

## To the assistant

Epiak is open-source monitoring: one static Linux binary (amd64 or arm64) with the web interface
inside it, no external database. It listens on port 8443 with HTTPS (a self-signed certificate from
the first start), keeps everything in a data directory (`/var/lib/epiak` by default), and monitors
hosts with an optional agent that connects back to port 8443 with mutual TLS.

Your job: install it end to end, verify it, install the first agent, and tell the person what they
have. **Answer the person in the language they write in.** Run commands yourself when you can reach
the target machine; when you cannot, give the person the exact commands and wait for the output.

Full reference, if you need it: `docs/guide/install.md` (and `docs/guide/agent.md`) in the
repository https://github.com/rbferreira/epiak. Until v0.1 the repository is private: cloning it
needs access the person has (an SSH key or a token); ask them if `git clone` is refused.

### Step 1. Ask first

Ask these before running anything, all in one message:

1. **Scenario:** bare metal, virtual machine, LXC (for example a Proxmox CT), Docker, or Coolify?
   (Coolify is for trying Epiak.)
2. **Target machine and how you reach it:** this computer, or `user@host` over SSH, or the Proxmox
   host for a CT, or the Coolify address. Is it Linux amd64 or arm64? Do you have root or sudo?
3. **How people and agents will reach Epiak:** the machine's IP or DNS name. Is there a reverse
   proxy in front that ends TLS? (If yes, read "Agent address" below.)
4. **The two passwords:** `EPIAK_ADMIN_PASSWORD` (the `admin` login) and `EPIAK_BACKUP_PASSWORD`
   (encrypts automatic backups), 12 characters or more each. Ask the person to **choose them
   and tell you, or to type them into the file or the Coolify screen themselves**. Never invent a
   password silently, never print them in your output, in logs, in command lines (use files with
   mode 0600 or environment variables), or in anything you commit. If the person asks you to
   generate them, generate them, write them only to the protected file, and tell the person where
   they are so they can store them in a password manager.

Do not guess any of these. If an answer is missing, ask again.

### Step 2. Get the binaries (not needed for Docker or Coolify)

Prebuilt binaries are on <https://github.com/rbferreira/epiak/releases> (check them against
`SHA256SUMS`). To build from source instead, use any machine with Go
1.27.4 and Node 22 (check `go version` and `node --version`; install them if missing, or build in
Docker if the person prefers):

```sh
git clone https://github.com/rbferreira/epiak.git && cd epiak
make ui
make release VERSION=v0.1.0
ls bin/    # epiak-linux-{amd64,arm64}, epiak-agent-linux-{amd64,arm64}
```

Copy `bin/epiak-linux-<arch>` and both `bin/epiak-agent-linux-*` to the target (`scp`). The server
serves the agent to hosts from `<data-dir>/agents`; a build from source cannot download the agents
(no release exists), so they **must** be copied there, or "get the install command" fails with
`agent_binaries_missing`.

### Step 3. Install, by scenario

#### Bare metal or VM (Linux with systemd)

On the target, as root (use `<arch>` = `amd64` or `arm64`, from `uname -m`: `x86_64` is `amd64`,
`aarch64` is `arm64`):

```sh
install -m 0755 epiak-linux-<arch> /usr/local/bin/epiak
useradd --system --home-dir /var/lib/epiak --shell /usr/sbin/nologin epiak
install -d -o epiak -g epiak /var/lib/epiak /var/lib/epiak/agents
install -m 0755 epiak-agent-linux-amd64 epiak-agent-linux-arm64 /var/lib/epiak/agents/
install -m 0600 /dev/null /etc/epiak.env     # then put the two passwords in it, as KEY=value lines
```

`/etc/epiak.env` holds exactly:

```text
EPIAK_ADMIN_PASSWORD=<the person's admin password>
EPIAK_BACKUP_PASSWORD=<the person's backup password>
```

`/etc/systemd/system/epiak.service`:

```ini
[Unit]
Description=Epiak monitoring
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/epiak --data-dir /var/lib/epiak
EnvironmentFile=/etc/epiak.env
Restart=on-failure
User=epiak
AmbientCapabilities=CAP_NET_RAW

[Install]
WantedBy=multi-user.target
```

```sh
systemctl daemon-reload && systemctl enable --now epiak
```

If the machine has a firewall (`ufw`, `firewalld`, a cloud security group), allow TCP 8443 from the
places the person and the monitored hosts are in; ask before opening it wider than the local network.

#### LXC (for example a Proxmox CT)

Create or use a Debian or Ubuntu container (1 core, 512 MB RAM and 8 GB of disk are enough to
start), then do exactly the **Bare metal or VM** steps **inside** the container (for a Proxmox CT:
`pct exec <vmid> -- ...` or `pct push` for the files, from the Proxmox host; ask the person which
CT and whether to create one). Ping checks need unprivileged ICMP or `CAP_NET_RAW`: the unit above
has the capability; if the Epiak log later says ping is not allowed, run
`sysctl -w net.ipv4.ping_group_range="0 65534"` inside the CT (the setting belongs to the
container's network namespace; persist it in `/etc/sysctl.d/`). Remember the agent installed inside this CT reports the container's view, not the host's.

#### Docker (Docker Engine with the Compose plugin)

The image is built from source; no binaries from Step 2 are needed, because the image builds and
carries the server and the agents.

```sh
git clone https://github.com/rbferreira/epiak.git && cd epiak
cp .env.example .env
```

Put the two passwords in `.env` (`EPIAK_ADMIN_PASSWORD=` and `EPIAK_BACKUP_PASSWORD=`, no quotes
needed) and protect it with `chmod 600 .env`, then:

```sh
docker compose up -d --build
```

The data is in the named volume `epiak-data`. The image has no shell, `curl` or `wget`: verify from
outside the container.

#### Coolify (for trying Epiak)

Coolify's own address and token are the person's; do not use any API token you were not given. If
you can only reach Coolify's screens through the person, give these steps to them and ask what they
see. Steps:

1. **Project → New resource → Public/Private Repository** (private: GitHub App or deploy key), the
   Epiak repository, branch `main`, build pack **Docker Compose**, compose file `/docker-compose.yaml` (Coolify's default).
2. Environment variables: `EPIAK_ADMIN_PASSWORD` and `EPIAK_BACKUP_PASSWORD` (secrets, 12+ characters
   each).
3. **Leave the service's domain empty.** Epiak's agents need port 8443 directly (mutual TLS, a pinned
   key), which Coolify's proxy would cut. `docker-compose.yaml` publishes `8443:8443` on the Coolify server.
4. **Health check:** the compose file declares one (`epiak healthcheck`, the binary asks its own
   `GET /healthz`; the image has no curl). Leave Coolify's own HTTP health check off: it would need curl in the image.
   Ping works through `cap_add: NET_RAW` even if Coolify ignores the compose file's `sysctls`.
5. Allow TCP 8443 to the Coolify server, then Deploy. Epiak is at
   `https://<coolify server address>:8443/`.

This recipe was written from Coolify's documentation and was not run end to end: if Coolify shows
something different, trust it, adapt, and tell the person what you changed.

### Step 4. Verify

Do all of these; do not say "done" before they pass. Replace `<host>` with the address from step 1.

1. **Service is up.** Bare metal, VM, LXC: `systemctl is-active epiak` prints `active`. Docker:
   `docker compose ps` shows `epiak` running. Coolify: the deployment is green.
2. **It answers:** `curl -sk -o /dev/null -w '%{http_code}\n' https://<host>:8443/` prints `200` (`-k` because the certificate is self-signed; `/api/v1/status` needs a login, so
   without one it answers `401`). From another machine too, if the person will use it from one.
3. **The log shows the certificate:** `journalctl -u epiak -n 30` (Docker: `docker compose logs
   epiak`) contains a `serving HTTPS` line with `fingerprint_sha256`. Give this fingerprint to the
   person: they compare it with what the browser shows the first time.
4. **Login works:** open `https://<host>:8443/` (or check with the person) and log in as `admin`
   with the admin password. If Epiak was started without `EPIAK_ADMIN_PASSWORD`, there is no
   default password: the log has a line `first start: log in as admin with the one-time password …`.
   Give that password only to the person, who logs in and chooses their own at once; a restart
   before that replaces it with a new one. Then Epiak asks the administrator to set up
   **two-factor sign-in** with an authenticator app on their phone and shows recovery codes once:
   tell the person to have the phone at hand and to keep the codes outside the phone. You cannot
   do this step for them, and do not set `EPIAK_TWO_FACTOR=off` unless they ask for it.

If a step fails, read the log first, fix the cause, and re-run the step. Do not work around a
failure by turning security off.

### Step 5. The agent address, then the first agent

Agents connect to port 8443 directly with mutual TLS and a pinned key, so they need an address that
reaches Epiak itself, not a proxy that ends TLS.

- If the person and the agents use the same `https://<host>:8443` (the usual case, and always for
  Docker and Coolify as set up above), the default works.
- If a reverse proxy sits in front, or the address people use differs from the address the hosts
  can reach, set the **agent address** to the direct one, in *Settings → Server*, or with a token
  (created in the UI under *Settings → API tokens*; do not reuse the admin password):

  ```sh
  curl -k -X PATCH https://<host>:8443/api/v1/settings \
    -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
    -d '{"agent_url": "https://<address the agents reach>:8443"}'
  ```

Then, in the web interface, add a host and use **Get the install command** on its page: it gives a
one-line command to run as root on that host (pinning Epiak's key, enrolling and starting the
`epiak-agent` service). Run it on the host the person names (ask before installing on any machine
you were not told about). Within a minute the host shows as connected, and its metrics appear.
If the command fails with `curl: (90) SSL: public key does not match pinned public key`, the agent
address is wrong: fix it and ask for a new command.

### What NOT to do

- Do not use `--insecure-http` unless Epiak is behind a proxy that ends TLS and nothing else can
  reach that port. It serves plain HTTP, and agents cannot use that port.
- Do not expose port 8443 to the public internet unless the person asked and understands it;
  prefer a VPN or the local network.
- Do not keep the backup password only on the machine Epiak runs on. Without it, automatic backups
  cannot be opened if the machine is lost: the person must store it elsewhere (a password manager).
- Do not print, log, commit or paste the two passwords. Do not put them in a shell history
  (`EPIAK_..='x' command` on the command line) on a shared machine; use the protected file.
- Do not reinstall or delete the data directory to "fix" something: it holds the person's history.
  Do not run anything on machines the person did not name.
- Do not skip the verification steps, and do not claim success you did not observe.
- Do not try to sign in by script with the admin password to automate anything: a new installation
  asks for a code from the person's phone. Use a token the person creates in the browser.
- Do not expect an API token to do everything: it never manages users or tokens, downloads or
  restores backups, exports or imports the configuration, installs plugins or certificates, or
  gets agent install commands. Those are done in the web interface, signed in.

### Step 6. Hand off to the person

End with a short message, in their language, covering:

- where Epiak is (`https://<host>:8443/`), that the browser warns once because the certificate is
  self-signed and which fingerprint to compare, and that `admin` is the login;
- where the two passwords were stored, and the reminder to **save the backup password outside this
  machine**;
- what you installed (scenario, version, paths: the data directory, the unit or the Compose
  project, the agents directory) and the first agent, if any;
- what you could not verify or left undone, plainly;
- the next steps: add more hosts with the install command, set up Telegram under *Settings*, read
  `docs/guide/install.md` for upgrades (copy the data first), and `docs/guide/backups.md`.
