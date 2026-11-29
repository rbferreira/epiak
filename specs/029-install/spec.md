# Feature Specification: Install

**Feature Branch**: `install-docker`

**Created**: 2026-11-14

**Status**: Draft

**Input**: Maintainer, 2026-11-13: "why does the repo have no Dockerfile (or compose), no install
instructions, and not that file I asked for so anyone can just hand the instructions to an AI and
it does everything?" Backlog issues #172 (Docker), #173 (install instructions), #174 (a file for
an AI to install Epiak), #175 (recipes for bare metal, VM, LXC, Docker and Coolify, Coolify to try
Epiak).

**Decisions this spec builds on**: ADR-0002 (one static binary), ADR-0008 (the agent speaks mutual
TLS straight to the server's port), spec 003 (the agent and its install command; the server serves
agents from `<data>/agents`), spec 011 (agent address). No new ADR: no decision changes; this adds
packaging and documentation.

## The problem

Epiak is one binary, but the repository gave nobody a way to get it running: no container files,
an install guide that assumed a binary already existed (there are no releases before v0.1), and
nothing for a person who would rather have an AI assistant do the work. Running behind Docker or
Coolify also hides the address agents must reach (spec 011), and a from-source install has no
agents to serve.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Docker Compose in three commands (Priority: P1)

Someone clones the repository, copies `.env.example` to `.env`, sets two passwords and runs
`docker compose up -d --build`. Epiak is at `https://<machine>:8443`, with both agents inside the
image so "get the install command" works at once.

**Independent Test**: on a machine with Docker, the three commands, then `curl -k
https://localhost:8443/api/v1/status` answers and login works with the password from `.env`.

**Acceptance Scenarios**:

1. **Given** no `.env` values, **When** Compose starts, **Then** it refuses and names the missing
   variable (no default password exists).
2. **Given** the container is running, **When** a host asks for an install command, **Then** the
   server serves the agent from the image, with no download.

### User Story 2 - The guide covers every scenario (Priority: P1)

The install guide, in English and Brazilian Portuguese, has a section for bare metal or VM
(binary and systemd unit), LXC (a Proxmox CT), Docker and Compose, and Coolify, plus building from
source, first login, installing agents (the agent address), upgrading and the existing reference
sections. The README opens with a short Install section.

**Acceptance Scenarios**:

1. **Given** a source checkout and no release, **When** a reader follows the bare-metal steps,
   **Then** they build, place the agents in the agents directory and reach a running service.
2. **Given** the two languages, **Then** both have the same sections and commands.

### User Story 3 - A file to hand to an AI assistant (Priority: P1)

`INSTALL-WITH-AI.md` is one self-contained file. An assistant that reads it asks the person the
scenario, target, address and password handling; installs; verifies; sets the agent address;
installs the first agent; and ends with a hand-off message, never inventing passwords silently
and never exposing the port or the proxy-less HTTP mode carelessly.

### User Story 4 - A Coolify recipe to try Epiak (Priority: P2)

A person with Coolify deploys Epiak from the repository's `docker-compose.yaml` to try it, with the health
check off and port 8443 published, and installs an agent against that address.

## Requirements *(mandatory)*

- **FR-001**: The repository MUST carry a `Dockerfile` and a `docker-compose.yaml` that build Epiak from
  source, run it as non-root with the data in a volume, and carry the agents of the same build.
- **FR-002**: `docker-compose.yaml` MUST refuse to start without the two passwords; `.env.example` MUST
  hold them empty.
- **FR-003**: The server MUST accept `--agents-dir` / `EPIAK_AGENTS_DIR`, default `<data-dir>/agents`.
- **FR-004**: `docs/guide/install.md` and `docs/guide/pt-BR/install.md` MUST cover bare metal or VM,
  LXC, Docker and Compose, and Coolify, building from source, the first login, the agent address,
  and upgrading, with identical content.
- **FR-005**: The README MUST have an Install section near the top linking the guide and
  `INSTALL-WITH-AI.md`.
- **FR-006**: `INSTALL-WITH-AI.md` MUST ask before acting, never invent or print passwords, give
  exact steps per scenario, list verification steps, say what not to do, and end with a hand-off.
- **FR-007**: The Coolify recipe MUST be marked as for trying Epiak and MUST say what was not verified.

## Success Criteria

- **SC-001**: A reader with Docker is at the login screen after three commands.
- **SC-002**: An assistant given only `INSTALL-WITH-AI.md` and a target machine can install and
  verify Epiak in any of the five scenarios.

## Assumptions

Made for the maintainer, who could not be asked:

1. **Version in the examples** is `v0.0.10`, a placeholder: the reader uses their own `VERSION`.
2. **From source only**: there are no releases before v0.1, so the guide builds binaries and copies
   the agents into the agents directory (a release build would try GitHub and fail). When releases
   exist, the guide gains a download path and this spec a follow-up.
3. **Coolify, no domain**: agents need port 8443 directly with mutual TLS (ADR-0008), which Traefik
   ends; so the test recipe publishes 8443 and leaves the domain empty. A domain would need TLS
   passthrough, and `EPIAK_INSECURE_HTTP=true` leaves agents without a port (one listener). Neither
   path was verified; the recipe itself was written from Coolify's documentation, not run.
4. **Health check off in Coolify**: the image is distroless, without `curl` or `wget`.
5. **LXC** is the bare-metal recipe inside the container, with `CAP_NET_RAW` in the unit and the
   `ping_group_range` sysctl as the fallback (see `internal/probe/ping.go`).
6. **The AI file is in English** and tells the assistant to answer in the person's language.
7. **Upgrade** is "copy the data first, replace the binary or rebuild the image"; the
   pre-migration copy of the database is mentioned, not relied on.
8. **systemd unit** uses an `EnvironmentFile` with mode 0600 for the passwords, so they are not in
   the unit or in process flags.
9. **Not verified**: no command in these docs was run (docs-only change on a PC that builds
   nothing); the Docker files are tested by the orchestrator.
