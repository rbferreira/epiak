# Feature Specification: A host's services, and leaving one out

**Feature Branch**: `host-services`

**Created**: 2026-12-24

**Status**: Draft

**Input**: Issue #833. The maintainer, 2026-12-24, after a scheduled service he did not care about
alarmed five times in a day (#831): "eu acho que a gente deveria ter, sim, uma lista de serviços no
host em que a gente pode simplesmente desabilitar o monitoramento daquele serviço. Isso deveria ser
básico, né? O Zabbix faz isso." And earlier the same day: "pelo menos pelo celular, essa opção não
existe".

**Builds on**: spec 003 (the agent, the failed units), spec 087 (what the agent reports apart from
series: the ports and firewall, the model for this), spec 099 (plain messages, FR-026 and FR-027:
failed services and failed scheduled tasks), spec 005 (the limits of a package and a host's own
values), `docs/design/DESIGN.md`, `docs/design/MESSAGES.md`.

## The problem

Epiak alarms when any service of a host fails. The only way to say "not this one" is to switch the
whole limit off for the host, which also silences every other service of it; nothing lists the
services a host has; and nothing on the incident of a failed service offers a way out. A person who
does not care about one service is left with an alarm they cannot stop without losing the others.

## User stories

1. As an operator looking at a host, I see its services, which run, which failed and which a timer
   starts, and I switch off the monitoring of one in one gesture, on a desktop or on a phone.
2. As an operator who just got "The backup service failed on the host nas1" and does not care, I
   stop the monitoring of that service from the incident's page, and the incident closes.
3. As an operator, I see which services of a host are left out and I can bring one back.

## Requirements

### A. What the agent reports

- **FR-001** The agent reports the host's services apart from the series, as it reports the sockets
  it listens on (spec 087): a `ServiceReport` in its results, sent when it changes and after every
  connection, read every 60 seconds. No series is added (ADR-0011's budget is untouched).
- **FR-002** A report lists the loaded units of type `.service`: the unit's name, its state
  (`active`, `inactive`, `failed`, `activating`, `deactivating`, or what systemd says) and whether a
  timer starts it (`scheduled`). It carries nothing else of the unit: no description, no command
  line, no environment. The transient units Podman runs a healthcheck in are left out, as in
  spec 003.
- **FR-003** At most 512 units go in a report, the failed ones first and then by name; `omitted`
  says how many were left out.
- **FR-004** On a host that OpenRC booted, the report lists the services OpenRC knows as started or
  failed, none of them scheduled. A host with neither systemd nor OpenRC sends no report.

### B. What the server keeps

- **FR-005** The server keeps the last report of each host, replacing the one before. A unit's name
  is what a host says, so it is checked on the way in (the lesson of issue #828): a name with
  anything but letters, digits and `:-_.\@`, or longer than 255 characters, is not stored, and a
  state is kept only as lowercase letters and hyphens, at most 32. A report with more than 512
  units is refused.
- **FR-006** The choice to leave a service out belongs to the host and the unit's name, and it is
  kept apart from the report: it stays when the unit is gone from a report and applies again when
  it is back. It records who made it and when. It goes away with the host, and follows a host that
  is renamed.

### C. Leaving a service out

- **FR-007** A service left out raises nothing: the limits `unit_failed` and `task_failed` of the
  linux package do not watch the series of that unit on that host. An incident open on it closes at
  the next evaluation, as a limit switched off for a host does (`removed`: "Epiak no longer monitors
  the backup service on the host nas1").
- **FR-008** Bringing a service back makes it watched again from the next evaluation; if it is
  failed then, its incident opens after the limit's usual time.
- **FR-009** The choice is made by an operator or an administrator, and each change is in the audit
  log (`service.unwatch`, `service.watch`) with the host and the unit. A read-write API token of an
  operator can make it too.
- **FR-010** It works for a host whose agent sends no report (an agent from before this spec): the
  choice can still be made from the incident's page, and the list says the agent is too old to list
  the services.

### D. The screens

- **FR-011** The host's page has a **Services** section, next to the ports: one row per service
  with its name, its state in words and a small mark only on what differs (failed), "Scheduled" for
  one a timer starts, and a switch "Monitored" (the sliding toggle the other lists use). A row whose
  service has an open incident links to it.
- **FR-012** The list is filtered by a search box and by four views: all, failed, scheduled and not
  monitored, each with its count. The services left out that are no longer in the report stay
  listed in "not monitored", so that the choice can be undone.
- **FR-013** Above the list one line says the count and the age of the report ("84 services, read 2
  minutes ago"), and, when some were left out of the report, how many.
- **FR-014** It works at 390 pixels with no sideways scroll: a row wraps, and the switch stays
  reachable with one thumb.
- **FR-015** The page of an incident of a failed service or of a failed scheduled task offers
  **Stop monitoring this service** to an operator, with one confirmation that says what will happen
  ("Epiak will no longer alarm when backup fails on nas1. You can bring it back on the host's
  page."). It is offered on a phone as on a desktop.
- **FR-016** The reason of a failed service's message ends by saying where the way out is, as the
  exposed port's does: "...; if you do not use this service, stop monitoring it on the host's page".
- **FR-017** A reader (no operate permission) sees the list and the choices, and cannot change them.

### E. Everything a person does, the Epibot does

- **FR-018** The Epibot can list a host's services and leave one out or bring it back, under the
  same approval rules as the other changes to the monitoring (spec 114): a change to what is
  monitored waits for a person's approval.

## Out of scope

- Starting, stopping or restarting a service from Epiak.
- A rule that leaves out services by pattern, or for every host at once.
- Services of Windows hosts.
- A tool of the MCP server for the list (the API serves it).

## Success criteria

- **SC-001** On a host with a failed service, switching its monitoring off closes the incident
  within one evaluation and no new one opens while it stays failed; switching it on again opens one
  after the limit's time.
- **SC-002** Leaving one service out leaves the alarm of every other service of the host as it was
  (a test fails one of two services, leaves the other out, and gets exactly one incident).
- **SC-003** A report whose unit names carry a sentence stores none of those names.
- **SC-004** The section is usable at 390 pixels: a browser test switches a service off there.
- **SC-005** No new series: the agent's series count on a host is the same before and after.

## Tasks

- [x] T001 `internal/agentproto`: `ServiceReport` and its version; the agent's results carry it
- [x] T002 `internal/agent`: read the units (systemd, OpenRC), send the report when it changes and
  after every connection; tests
- [x] T003 migration: `host_services` (the last report) and `host_unwatched_services` (the choice);
  host rename and removal
- [x] T004 the store: save a report with the checks of FR-005, read a host's list, set the choice;
  tests, with SC-003
- [x] T005 `internal/thresholds`: the evaluator leaves out the series of an unwatched unit and closes
  its incident; tests, with SC-001 and SC-002
- [x] T006 API: `GET /hosts/{name}/services`, `PUT /hosts/{name}/services/{unit}/watched`; contract;
  audit; error messages; tests
- [x] T007 the host page's Services section, its model and its tests; the incident page's action
- [x] T008 the Epibot's tools (FR-018)
- [x] T009 the demo's hosts have services, so the section shows in the demonstration
- [x] T010 the catalogs in both languages; FR-016's sentence
- [x] T011 the guides in both languages (`docs/guide/packages.md`, `agent.md`, `ui.md`), CHANGELOG
- [x] T012 a browser test of the section at 390 pixels and at desktop width (`web/app/e2e/services.spec.ts`;
  written, run by the full gate)
