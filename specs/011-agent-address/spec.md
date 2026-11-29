# Feature Specification: Agent Address

**Feature Branch**: `011-agent-address`

**Created**: 2026-11-03

**Status**: Draft

**Input**: User description: "Agent address apart from the public URL: a server setting for the
address agents use (install command and enrollment), falling back to public_url then the
request's host. Behind a TLS-terminating proxy the pinned key does not match and mTLS cannot
pass. Backlog item, found 2026-10-25, hit again 2026-11-03 installing the agent on agent-box."

**Decisions this spec builds on**: ADR-0008 (outbound-only agent; the install command pins the
server's key, and the agent speaks mutual TLS to the server). Spec 003 gives the install command
(FR-001, research R5); spec 002 gives the public address (`public_url`); spec 006 makes every
setting editable on a screen. No new ADR: this adds one setting, it does not change a decision.

## The problem

The install command of spec 003 is built on Epiak's public address, or the address the browser
used when none is set. Many people put Epiak behind a reverse proxy that ends TLS with its own
certificate (a wildcard from Let's Encrypt, say) and reach the UI through it. Then:

- the command's `--pinnedpubkey` holds the key of Epiak's own certificate, but the proxy shows
  another key, so `curl` refuses before anything is downloaded
  (`curl: (90) SSL: public key does not match pinned public key`);
- even with the pin taken out, the agent could not work: it speaks mutual TLS to the server, and
  a proxy that ends TLS cannot pass the agent's certificate along.

The address people read Epiak at and the address agents must reach are two different things. In
the maintainer's homelab every one of the 20 agents was installed by editing the command by hand
to `https://10.100.1.210:8443`; installing one more on `agent-box` on 2026-11-03 failed the same
way.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - The install command works behind a proxy (Priority: P1)

An administrator runs Epiak behind a reverse proxy that ends TLS, at `https://epiak.example.com`,
while Epiak itself listens at `https://10.0.0.5:8443`. In the server settings they set the agent
address to `https://10.0.0.5:8443`. From then on, "Get install command" on any host gives a line
that names that address both for the download and for the agent, and pasting it on the host
installs and starts the agent with no editing.

**Why this priority**: it is the whole feature; without it the command is wrong in every such
setup.

**Independent Test**: on the lab, with a public address pointing at a proxy that ends TLS and
the agent address pointing at Epiak itself, the command from the UI installs an agent on a fresh
machine, pasted as given, and the host shows its metrics.

**Acceptance Scenarios**:

1. **Given** an agent address set, **When** an install command is generated, **Then** the
   address it downloads from and the address the agent enrolls and connects to are the agent
   address, whatever the public address is and whatever address the browser used.
2. **Given** no agent address and a public address set, **When** an install command is
   generated, **Then** it uses the public address, as before this spec.
3. **Given** neither set, **When** an install command is generated, **Then** it uses the address
   the request came in on, as before this spec.
4. **Given** an agent address set, **When** a message, a panel link or a knowledge link is
   written, **Then** it still uses the public address: the agent address is only for agents.

---

### User Story 2 - Set the agent address where the other addresses are (Priority: P1)

The administrator finds the agent address in Settings → Server, next to the public address, with
a hint that says what it is for. It is saved, refused and audited like every other server
setting, and it travels in the configuration export and import.

**Why this priority**: Principle III: a setting that only an API call can change is not done.

**Independent Test**: set the address on the screen, reload, see it kept; export the
configuration, see it in the file; import a file with another value, see it applied.

**Acceptance Scenarios**:

1. **Given** the Server screen, **When** it opens, **Then** the agent address is in the same
   group as the public address, empty by default, with an example and a hint saying it is the
   address agents reach Epiak at directly, without a proxy that ends TLS, and that empty follows
   the public address.
2. **Given** a value that is not an `https://` address with a host (an `http://` address, a bare
   host name, an address with a user, a query or a path), **When** it is saved, **Then** it is
   refused with a message that says what is allowed, and nothing changes.
3. **Given** a valid value saved, **When** the audit log is read, **Then** the settings change is
   there as for any setting.
4. **Given** a configuration export, **When** the agent address is set, **Then** the file
   carries it; importing a file with it sets it, and a file without it leaves it unchanged.

### Edge Cases

- **A trailing slash** (`https://10.0.0.5:8443/`) is accepted and the command never has a double
  slash.
- **Agents already installed** keep the address they enrolled with: changing the setting changes
  the next install commands only. Moving enrolled agents to a new address is out of scope; the
  guide says to reinstall them with a new command.
- **An address that does not reach Epiak itself** (still the proxy, say) is the administrator's
  to fix: the command fails as it does today, and the guide's troubleshooting names the `curl`
  error and this setting.
- **An `http://` public address** keeps working for links; only the agent address is limited to
  `https://`, because agents speak TLS only.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The server settings MUST have an agent address, empty by default.
- **FR-002**: The install command MUST use, for both the script download and the agent's server
  address, the agent address when set, otherwise the public address when set, otherwise the
  address the request came in on.
- **FR-003**: The agent address MUST be either empty or an `https://` address with a host, no
  user information, no query or fragment, and no path other than `/`; anything else is refused
  naming what is allowed.
- **FR-004**: The agent address MUST NOT change any link Epiak writes for people (messages,
  panel links, knowledge links); those keep using the public address.
- **FR-005**: The agent address MUST be readable and writable through the settings API, editable
  on the Server settings screen with a hint in English and Brazilian Portuguese, and carried by
  the configuration export and import.
- **FR-006**: The agent guide (English and Brazilian Portuguese) MUST explain when to set the
  agent address, and name the pinned-key error as its symptom.

### Key Entities

- **Server settings**: gain the agent address (`agent_url`), next to the public address.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Behind a proxy that ends TLS, an agent is installed by pasting the command exactly
  as Epiak gives it: zero hand edits, against one edit of two addresses before.
- **SC-002**: With the agent address empty, every install command is the same as before this
  spec (no change for anyone who does not set it).
- **SC-003**: The agent address appears on the Server screen and in the configuration file;
  the configuration screens' check that every API setting has a screen keeps passing.

## Assumptions

- One agent address serves all agents. Agents in networks that reach Epiak at different
  addresses (a NAT, a second site) are out of scope; they can still edit the command by hand.
- Epiak does not test the address when it is saved (a server reaching its own address is not
  always possible, for example without NAT loopback); the hint and the guide carry the rule.
- No change to the agent, the install script or the enrollment protocol: they already take the
  address from the command.
- Out of scope: moving enrolled agents to a new address, and per-host addresses.
