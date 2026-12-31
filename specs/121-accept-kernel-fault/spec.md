# Feature Specification: A kernel fault that a restart does not clear

**Feature Branch**: `kernel-fault-accept`

**Created**: 2026-12-11

**Status**: Draft

**Input**: Incident 522 of the maintainer's installation, and his decision of 2026-12-11 ("segue
com a opção B"). A kernel release logs a harmless warning at every boot (a known upstream
regression). The incident's words said the flag "stays until the next boot", which read as
"restart the host and it closes". The host restarted three more times; the warning came back each
time and the incident said nothing of it. Its flag is set again by each boot, so the incident
stays open until a kernel without the warning is installed, and nobody knows when that will be.
Turning the limit off for the host would also hide a real fault of the same kind, on this kernel
or the next.

**Builds on**: spec 120 (what a kernel fault was: the `kernel_fault` host event with where it
happened and the kernel's release), spec 005 (a host's own values for a threshold), spec 099
(plain messages, how an incident closes), constitution principle III (every write has a screen).

## User story

As the administrator, on the page of a kernel fault incident, I read which fault the kernel logs
and on which kernel, and I accept it as known for that kernel. The incident closes saying that I
did. Epiak says nothing of that fault again, through any number of restarts, until the kernel logs
another fault of the kind or another kernel is installed; then it is evaluated as if I had never
accepted anything. I can take the acceptance back from the same page.

## Requirements

- **FR-001** An acceptance is one per host and flag, and holds: the fault (its file and line, or
  the kernel's own words when it gave no place), the kernel's release, who accepted and when. It
  is configuration (ADR-0007), goes with its host when the host is removed, and follows a rename.
- **FR-002** Only a fault that can be told from the next one is accepted: since the host last
  restarted the agent read exactly one fault of the flag, with the kernel's release. With none
  read (an older agent, a log that cannot be read) the request is refused, `kernel_fault_unread`;
  with different faults of the flag, `kernel_fault_several`: accepting one would hide the others.
- **FR-003** An acceptance holds while nothing the kernel logged since the host last restarted
  contradicts it: every fault of the flag is the accepted one, on the accepted release. A restart
  before its fault is read contradicts nothing, so a restart opens no incident. Another fault of
  the flag, or the same fault on another release, ends it without anyone doing anything; the row
  stays, and holds again if a later boot logs only the accepted fault on that release.
- **FR-004** While an acceptance holds, the series of the flag for that host is not watched: no
  incident opens. An incident open on it closes with the resolution `accepted`, naming who
  accepted, and its notification says so: "{who} accepted this fault as known for the kernel it
  happens on. Epiak says nothing of it until the kernel logs another fault or another kernel is
  installed". Accepting is applied before the request answers.
- **FR-005** An incident closed as accepted does not count for an escalation, as one closed
  because its object was removed does not.
- **FR-006** `POST /incidents/{id}/kernel-fault/accept` accepts the fault of an open kernel fault
  incident; `DELETE` on the same path takes the acceptance back, on an open or a closed incident,
  and twice changes nothing. Both need an administrator, as a host's own values for a threshold
  do. `GET /incidents/{id}` carries `kernel_fault`: the host, the flag, the fault and the release
  that could be accepted, whether there are several, and the acceptance in force; null for any
  other incident. Both writes are in the audit log.
- **FR-007** The incident's page has a "Known fault" panel: for an open incident, the fault and
  the kernel with "Accept for this kernel", or the reason it cannot be accepted; with an
  acceptance in force, who accepted what and when, with "Stop accepting". Someone who is not an
  administrator reads the same without the buttons. Taken back with the fault still there, the
  incident opens again.
- **FR-008** The reason of a kernel fault incident no longer says the flag "stays until the next
  boot": it goes with the next boot only if the fault does not happen again.
- **FR-009** When the machine restarted while the incident was open and the kernel logged a fault
  of the same flag after that restart, the reason says so in place of that sentence: "it came
  back after the restart of {when}: the fault happens at every boot, and a restart does not clear
  it". It is read from the host events each time the incident is worded; nothing new is stored,
  and no second notification is sent (one problem, one notification).
- **FR-010** Every sentence in `en` and `pt-BR`; the guide and the changelog say it.

## Not in this spec

- A list of every acceptance of the installation, and acceptances in the configuration export.
  An acceptance is reached from its incident; one that no longer holds does nothing.
- Accepting other kinds of incident. The evaluator's question is general (who accepted what a
  series says); only the kernel fault threshold of the Linux package answers it.

## Success criteria

- **SC-001** With that warning accepted, three restarts on the same kernel open no
  incident; a restart on another kernel that logs it opens one.
- **SC-002** A second, different warning in the same boot opens the incident although the first
  was accepted.
- **SC-003** An incident that lived through a restart followed by the same fault says that it
  came back after that restart.
