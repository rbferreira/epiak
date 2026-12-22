# Feature Specification: Health Report and Weekly Check-up

**Feature Branch**: `health-report`

**Created**: 2026-11-15

**Status**: Implemented

**Input**: GitHub issues #109 (*Health report on a schedule*) and #121 (*Weekly check-up*). Epiak
shows what happened on its screens, but nobody reads them every day. A report that arrives by
itself, and a Monday note about what is about to become a problem, are the two things a person
looks for first.

**Decisions this spec builds on**: spec 008 (Insights: the counting rules), spec 002 and spec 022
(incidents, availability, maintenance windows), spec 037 (notification channels), spec 010 and
ADR-0016 (AI is opt-in, per feature, never required), spec 006 (every write has a screen,
configuration is exported), spec 018 (Epiak's own data). No new ADR: nothing here changes a
decision.

## User Stories

### User Story 1 - A report of the period, by itself (P1)

An administrator switches on **Health report** in Settings, picks daily, weekly or monthly, the
time of day (and the weekday or day of the month), and a notification channel. At each scheduled
time Epiak builds the report of the period that just ended, sends it to the channel and keeps it
as a page under **Reports**. Off by default. The report holds:

- what happened: incidents opened and resolved, time down (summed over the objects, planned maintenance left out), the objects that failed most, and who
  took the incidents;
- what is still open now;
- intermittence: objects that failed again after a fix, and unstable incidents;
- availability of each host over the period (maintenance left out, as everywhere);
- the check-up (User Story 2) as its last section.

Scope: the administrator can leave out hosts and labels, for example the test environment.

### User Story 2 - The weekly check-up (P1)

Every Monday at a chosen time, one message about what is about to become a problem. Off by
default, to its own channel (or the report's). Each item appears only when Epiak already has the
data for it:

- TLS certificates (the *TLS* checks) that expire within 30 days;
- filesystems above 90 % used, or that the last seven days predict full within 30 days;
- Proxmox guests whose last backup is older than eight days;
- checks that are disabled;
- maintenance with no end (a switch) that has been on for more than seven days;
- agents behind the server's version.

An empty section is left out; with nothing at all, the message says so in one line. The same
content is kept as a page under **Reports**.

### User Story 3 - A summary by a model, only when wanted (P2)

When an AI provider is set and the feature **Health report summary** (Settings › AI) is on, the
model writes a short summary on top of the report, from the same numbers. Without it nothing
changes and nothing is sent anywhere. The request is previewed like every AI feature's.

### User Story 4 - On demand (P2)

On the Reports page an administrator can build the report or the check-up now, for the last full
period, to see what it looks like; it is kept like the others and is not sent unless asked.

## Requirements

- **FR-001** Settings `GET/PUT /settings/health-report` (admin, `If-Match`): for the report
  `enabled`, `period` (daily, weekly, monthly), `time` (HH:MM, Epiak's time zone), `weekday`,
  `month_day` (1 to 28), `channel`, `exclude_hosts`, `exclude_labels` (`key=value`),
  `include_checkup`; for the check-up `enabled`, `time`, `channel`. Audited
  (`settings.health_report`), exported and imported by the configuration file, backed up with the
  database. A channel is chosen by name; none chosen means kept as a page only.
- **FR-002** The schedule is by slots. The latest slot at or before now, later than the last one
  handled, is built once, even after Epiak was down (no backfill of older slots). Switching on
  never builds the past, and neither does a change of the time zone setting: it moves the last
  slot handled to the latest one in the new zone, as moving the schedule does. Tested with the
  fake clock.
- **FR-003** A report covers `(previous slot, slot]`. Numbers come from `internal/insights`
  (per-object rows, then the exclusions), `internal/incident` and `internal/sla`; the model is
  never a source of a figure.
- **FR-004** Reports are kept as rows (`health_reports`), listed and read with `GET /health-reports`
  and `GET /health-reports/{id}`, and removed with the history retention (ADR-0007). A page shows
  the structured content in the reader's language.
- **FR-005** The message is a short text built from the same content, in the channel's language, sent
  through the channel's queue (retries, health), with a link to the page when the public address is
  set. Every kind of channel carries it.
- **FR-006** `POST /health-reports` builds one now (`kind` report or checkup, optional `send`).
- **FR-007** The AI summary is a fourth AI feature, `health_summary`, off by default, with its own
  switch, model and preview in Settings › AI. When off or without a provider no call is made. When
  the call fails or is skipped the report goes out without it. Names written by people are fenced
  as data (spec 034).
- **FR-008** The settings screen is Settings › Health report (administrators). The kept pages are at
  `/reports` (the list) and `/reports/{id}` (one), for every signed-in reader, linked from that
  screen (a link in Insights is left for a later pass); no new item in the main navigation. Texts in `en` and `pt-BR`.

## Assumptions

Choices made for the maintainer, who could not be asked:

- **One settings row** for both the report and the check-up (`health_report_settings`, id 1):
  they share a screen and the check-up is a section of the report.
- **The check-up is also the last section of the report** (issue #121 says so), switched by
  `include_checkup` (default on). The Monday message is the check-up alone.
- **Monthly runs on a day of the month from 1 to 28**, so every month has it.
- **Time of day is in Epiak's configured time zone**; the weekday of the weekly report defaults to
  Monday, the check-up is always Monday (the issue says Mondays).
- **Thresholds are fixed**: 30 days for certificates, 90 % or full within 30 days for disks, 8 days
  for a backup, 7 days for a forgotten maintenance. Fixed numbers are easier to read in a message
  than six more fields; they can become settings if someone asks.
- **"Failing Proxmox backups" is "no backup in 8 days"**, because the reader stores the time of the
  last backup of each guest and nothing about failed tasks.
- **The report's availability** uses each host's own host check.
- **The AI summary is a new feature** of the existing provider, not a new setting outside Settings
  › AI, so the switch, preview, spending cap and usage table work the same. The provider layer
  itself (fallback and the like) is untouched.
- **Exclusions are by host and by label** of the object's host; an object with no host (Epiak's
  own) is always kept.
- **Retention**: reports are pruned with the history retention.

## What the issues list that this spec leaves out

- **Metrics that have been spiking against their usual range** (issue #109): Epiak keeps no
  baseline of a metric's usual range yet (*Baseline band*, #113). Left out until it does.
- **A fully customizable report** (sections, objects, period of its own): the issue says "later".
- **Who took the incidents beyond the person's name**: the share of incidents taken and the time
  to take are not repeated; only the names and counts.
- **Failed Proxmox backup tasks, certificates of agents and of Epiak's own server, and a Coolify or
  Proxmox reader that cannot reach its system**: the first has no data stored; the others are
  already incidents of their own.
- **Disabled hosts and On-demand guests** in the "disabled" item: only disabled checks are listed
  (a disabled host is a decision, listed on its own screen).
- **A choice of sections**: every section with data is shown.
