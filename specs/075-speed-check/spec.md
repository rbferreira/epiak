# Feature Specification: Internet Speed Check

**Feature Branch**: `speed-check`

**Created**: 2026-11-20

**Status**: Draft

**Input**: Issue #261. Maintainer: two ISP links, and he wants the history of what each one really
delivers and an alert when it delivers less than what is paid for.

**Decisions this spec builds on**: spec 002 (checks the server runs, with their series), spec 006
(every write has a screen). No new ADR: it is one more check type.

## User Scenarios & Testing

### User Story 1 - Throughput against the plan (P1)

1. **Given** a `speed` check with `plan_down_mbps` 500 and the default `min_percent` (70), **When**
   it runs against a server answering as speed.cloudflare.com does (`GET /__down?bytes=N`,
   `POST /__up`) and the download measures 400 Mbit/s, **Then** the check is up; at 300 Mbit/s it
   is down with the reason "download 300.0 Mbit/s, below the 350.0 Mbit/s the plan calls for
   (500 Mbit/s contracted)".
2. **Given** `plan_up_mbps` set, **Then** the upload is judged the same way, after the download.
   **Given** `plan_up_mbps` 0, **Then** the upload is measured and stored but never makes the check
   fail, including when the server has no upload endpoint.
3. **Given** a server that answers a status other than 200 (2xx for the upload), **Then** the check
   is down with the reason "the speed server answered HTTP N". An unreachable server gives the
   usual network reasons (timeout, refused, ...).
4. **Given** a direction runs by the clock (8 s), **Then** the rate is what moved after the first
   second divided by the time after it, however the streams were doing when the phase was cut;
   fewer than 1 MiB counted after the warm-up fails the check ("the download moved too little
   data to measure the speed"). The check's own timeout ending a run is a timeout.
5. **Given** a server that ends a download cleanly with less than the chunk asked (a captive
   portal's page), or answers an upload 2xx without having read it all, **Then** that direction
   fails with "moved too little data": it never reads as a fast link. Upload bytes count only
   once the server has answered having read the whole chunk.
6. **Given** the 4 streams, **Then** each has a TCP connection of its own (HTTP/2 is off for this
   probe), because one connection is not what a link is sold on.

### User Story 2 - The measure over time (P1)

**Given** a speed check that ran, **Then** each scheduled run writes
`epiak_check_download_bits_per_second` and `epiak_check_upload_bits_per_second` (labels `host`,
`check`, `type`), besides `epiak_check_up` and `epiak_check_latency_seconds` (the time to the
first byte of the download). The series are marked stale when the check stops, as the others. The
check's status carries `download_mbps` and `upload_mbps`, and its page shows them where it shows
the latency. A failing check whose result was below the plan carries `below_plan: true`; its state then reads **Below plan**, not **Down**, which stays for a test that could not run (#276).

### User Story 3 - Configuring it (P1)

1. **Given** the check form, **When** the type is "Internet speed", **Then** it asks for the server
   (default `https://speed.cloudflare.com`), the contracted download and upload in Mbit/s and the
   percentage of the plan below which it fails (default 70); every field is also in the API and in
   configuration files (`plan_down_mbps`, `plan_up_mbps`, `min_percent`, `url`).
2. **Given** a speed check, **Then** its interval is 10 min to 24 h (6 h by default) and its
   timeout 20 s to 120 s (40 s by default), never above the interval; other types keep 10 s to
   1 h and 10 s. The server must be https and carry no credentials. The download plan is 1 to
   1,000,000 Mbit/s and the upload plan 0 to 1,000,000 (NaN is refused); `min_percent` is 1 to 100.
3. **Given** an installation from before this spec, **Then** the migration only widens what the
   `checks` table accepts; no check changes.

### User Story 4 - Not a six-hour wait (P2)

1. **Given** a speed check that starts, restarts or is edited, **Then** it first runs within 5
   minutes, not within a whole interval.
2. **Given** a speed check that fails, **Then** it is re-tested past its confirmation time at 5,
   10, 20, 40 minutes... after the failures (not every `check_retry_s`), up to its interval; a
   pass resets the waits. A brief congestion does not stay an incident until the next scheduled
   run, and a server that refuses the test is not asked 288 times a day.
3. **Given** a retry, **Then** it writes the download and upload series too, so a passing retry
   replaces the bad figure on the chart; only a scheduled run adds to `epiak_check_seconds`.
4. **Given** two speed checks due at once, **Then** their runs go one after the other.
5. **Given** the check's page, **Then** the speed chart holds each sample for the interval plus the
   timeout (`last_over_time`), because one sample per 6 hours is invisible to a plain selector's
   5-minute lookback and a run that comes a little late would leave a gap in an exact interval.

### User Story 5 - On the host's page (P1)

Added 2026-11-21, issue #266. Maintainer: "when I register a speedtest on a host, a speedtest chart
with download and upload should appear automatically".

1. **Given** a host with an enabled speed check, **When** its page shows Charts, **Then** a Speed
   section, above the package's charts, has one chart per such check, titled with the check's name:
   download and upload in Mbit/s over the page's period, with the query of the check's page (4.5).
2. **Given** a speed check saved from the host's page, **Then** the chart is there without a reload
   or any other step. Until the first run (4.1) it says it has no data.
3. **Given** a host with no package charts and a speed check, **Then** "No metrics for this host"
   is not shown.
4. **Given** a speed check that is disabled, **Then** the host's page has no chart for it; its own
   page keeps the history.

## Requirements

- **FR-001**: type `speed`; parameters `url`, `plan_down_mbps` (required, > 0), `plan_up_mbps`
  (>= 0), `min_percent` (1-100, default 70). Errors keep the existing codes: `invalid_url`,
  `out_of_range` with `min` and `max`.
- **FR-002**: each direction runs 8 s over 4 connections that keep requesting chunks (8 MiB down,
  2 MiB up) until the time is up or a cap is reached (250 MiB down, 60 MiB up), but not before 3 s have been
  counted after the first second, which is not counted. Twice the cap is a hard one that ends the
  phase whatever was counted: a run moves at most about 620 MiB (500 down, 120 up, plus what is
  in flight), whatever the link. Download bytes are counted as they arrive and upload bytes as the
  body hands them to the connection, each stamped, so the rate is not quantized by chunks (a
  15 Mbit/s upload over 2 MiB chunks read 9.6 when counted on completion). The answer is only the
  validity gate of an upload. Measured on the real speed.cloudflare.com, a fixed 25 MiB gave 350 then 229
  Mbit/s on the same link, because TCP slow start dominated a run of 2 s.
- **FR-003**: reasons are coded (`speed_down_below`, `speed_up_below`, `speed_http`,
  `speed_too_little`) and translated in English and Portuguese.
- **FR-004**: tests use local servers, never the internet.

## Out of scope

- Running at the quietest hour of the day: it runs on its interval. A later spec may pick the
  hour from the link's own traffic.
- Choosing a server by proximity, or other protocols (iperf, Ookla).
- A bandwidth budget beyond the byte caps: a run moves at most about 620 MiB.

## Acceptance tests

- `internal/probe/speed_test.go`: scenarios 1.1 to 1.4 against `httptest` servers.
- `internal/inventory/speed_test.go`: 3.2 and the defaults, and a stored check surviving the
  migration (3.3).
- `internal/checks/speed_test.go`: story 2, the series and the status.
- `internal/checks/speed_test.go` also: story 4.1 to 4.4. `internal/query/speed_series_test.go`: 4.5.
- `web/app/src/routes/CheckForm.test.ts`: the type, its defaults and its payload (3.1).
- `web/app/src/charts/speed.test.ts`: the query both pages share (4.5, 5.1).
- `web/app/e2e/screens.spec.ts`: 5.1 to 5.3.
