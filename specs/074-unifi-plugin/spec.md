# Feature Specification: UniFi Network Equipment through a Plugin

**Feature Branch**: `unifi-reader`

**Created**: 2026-11-17

**Status**: Draft

**Input**: Issue #127 (discovery through controllers, UniFi first) and #233 (monitor network
equipment as devices). Maintainer, 2026-11-16: "como eu monitoro um equipamento de rede hoje? Um
switch ou AP", then option A of the proposal: the plugin, the host writing plugin series, and a
monitoring package; clients as hosts kept as an option, off by default.

**Decisions this spec builds on**: ADR-0017 (controllers are read by plugins; `metrics` in the
Prometheus exposition format), ADR-0018 (SNMP waits; a controller API needs none), spec 067 (the
plugin host and kit), spec 069 (one object, several sources: matching by MAC and address), spec 071
(official plugins built from `plugins/`), spec 005 and spec 012 (series written by a reader, charts
and thresholds in a package), ADR-0011 (budget). No new ADR: a device keeps being a host; the
device screen of #233 is the ADR of #225.

## Two deliveries

- **Part 1 — the plugin.** `plugins/unifi` reads a UniFi OS console (UCG, UDM, Cloud Key) with an
  API key and returns its access points, switches and gateways as `device` objects, each with its
  uplink as parent, and their measures in `metrics`. Installed as any plugin; no server change.
- **Part 2 — series and package.** The plugin host writes the `metrics` of every plugin as series
  (ending spec 067's assumption 9), and a `unifi` package charts them on each device's page and
  carries thresholds for what a network device does wrong.

## User Scenarios & Testing

### User Story 1 - The network equipment becomes hosts (P1, part 1)

1. **Given** a console (URL, API key, site, optional certificate fingerprint), **When** the plugin
   discovers, **Then** every adopted device is a `device` object with id `<type>/<mac>` (`ap/…`,
   `switch/…`, `gateway/…`, `device/…` for any other type), its name (the model and the last
   octets of the MAC when it has none), its address (a gateway's LAN address, not its WAN one), its
   MAC as the `mac` identifier, its model and firmware as labels, and its state: connected is `up`,
   disconnected or heartbeat missed is `down`, anything in between (upgrading, provisioning,
   adopting) is `unknown`.
2. **Given** a device whose uplink is another device of the console (wired or wireless), **Then**
   its `parent` is that device, so the host depends on it and an outage of a switch reports the
   access points behind it as impacted, not as incidents of their own (Principle VII).
3. **Given** a device that is not adopted, or an entry that is not an object, **Then** it is
   skipped.
4. **Given** a refused key, a site that does not exist, or a certificate that is not the pinned
   one, **Then** `test` and `discover` fail with a code and a message (`key_refused`,
   `no_site`, the host's TLS code). The plugin sends only GET.
5. **Given** a key whose administrator can change the network, **Then** `test` says so as an
   information line ("this key can change the network: a View Only administrator's key is
   enough"). It does not refuse: UniFi gives a key its administrator's role, and the maintainer
   chose to start with the key the homelab has.

### User Story 2 - Clients, only when asked (P3, part 1)

**Given** the setting *Also report clients* on (off by default), **Then** every connected client
is a `device` object `client/<mac>`, named by its name, hostname or MAC, with its address, VLAN,
the switch and port it hangs from (wired) and the device it hangs from as parent (the access point
or the switch). Off, the plugin does not read the clients at all.

### User Story 3 - The measures (P1, part 1 returns them, part 2 stores them)

Each device's `metrics`, every name prefixed `unifi_`, no `host` label (the host adds it):

- device: `unifi_device_up`, `unifi_device_uptime_seconds`, `unifi_device_cpu_percent`,
  `unifi_device_memory_percent`, `unifi_device_temperature_celsius` (when it has a sensor),
  `unifi_device_clients`, `unifi_device_upgradable`;
- uplink: `unifi_uplink_speed_mbps`, `unifi_uplink_wireless`;
- each port (`port`, `name` labels): `unifi_port_up`, `unifi_port_speed_mbps`,
  `unifi_port_receive_bytes_total`, `unifi_port_transmit_bytes_total`,
  `unifi_port_receive_errors_total`, `unifi_port_transmit_errors_total`,
  `unifi_port_receive_dropped_total`, `unifi_port_poe_watts` (PoE ports),
  `unifi_port_link_down_total` (when the device counts it);
- each radio (`radio` label: `ng`, `na`, `6e`): `unifi_radio_clients`, `unifi_radio_channel`,
  `unifi_radio_utilization_percent`;
- each WAN of a gateway (`wan` label): `unifi_wan_up`, `unifi_wan_latency_ms`,
  `unifi_wan_availability_percent`, `unifi_wan_speed_mbps`.

### User Story 4 - Series from plugins (P1, part 2)

1. **Given** an active plugin whose objects carry `metrics`, **When** it is read, **Then** every
   sample is written at the read's time with the labels the plugin gave plus `host` (the object's
   host), `plugin` and `id` (the object's id), which replace any the plugin sent.
2. A metric whose name does not start with the plugin's name and `_` is dropped, so no plugin
   writes `node_*`, `up` or another source's series; an object whose metrics stop parsing keeps the
   samples read before the bad line (the exposition parser does not resume after an error).
3. A plugin writes at most 20 000 series per read; past that the rest are dropped and the status
   says how many.
4. When the plugin fails, is stopped or an object leaves it, its series end (stale), as the
   built-in readers' do: "no data", not old values.

### User Story 5 - The UniFi package (P1, part 2)

1. **Given** a host a `unifi` plugin reads, **Then** its page shows the package's charts for its
   kind (the prefix of its object id): CPU and memory, clients, uplink speed, and per port traffic
   and errors for a switch or gateway; clients and channel utilisation per radio for an access
   point; latency and availability per WAN for a gateway.
2. Thresholds, each opening an incident on the device's host:
   - **uplink slower than it was**: the uplink's speed is below its highest of the last day, for
     10 minutes (a port renegotiating at 100 Mb/s);
   - **wired uplink lost**: an access point uplinked by wireless that was wired in the last day;
   - **port flapping**: a port went down more than 3 times in an hour;
   - **port errors**: receive or transmit errors grow faster than 1 per second over 10 minutes;
   - **CPU high**: above 90 % for 15 minutes (severity `info`, the lowest a package threshold has).

### Edge Cases

- A device appears under two names across reads: the id is the MAC, so the host follows.
- The console itself is a device (UCG): it is a gateway like any other; its WAN address is not its
  address.
- Two consoles: two plugin instances are not possible (one per module); a second site of the same
  console is out of scope.
- A UniFi Network application outside UniFi OS (self-hosted controller) does not take an API key
  the same way: out of scope, the test says the console did not answer as UniFi OS.

## Requirements

- **FR-001** The plugin only sends GET requests to the console, with the `X-API-KEY` header; the
  key is a `secret` setting and never appears in objects, logs or errors.
- **FR-002** Settings: `url` (https), `api_key` (secret), `site` (default `default`),
  `fingerprint` (optional), `clients` (bool, default off).
- **FR-003** Part 1 changes no server code; part 2 changes the plugin host and the packages only.
- **FR-004** Plugin series obey the limits of spec 067 and User Story 4's prefix and cap.
- **FR-005** Every visible text in English and Brazilian Portuguese (Principle IX).

## Success Criteria

- **SC-001** Against the maintainer's console: five hosts (three access points, the switch, the
  gateway) with the dependencies AP-Office → AP-Lobby → SW-US8 → the gateway, AP-Bedroom → SW-US8.
- **SC-002** The plugin's tests run it through the host (wazero, the kit's harness) against a fake
  console and fail on a request that is not GET or a key that reaches the output.
- **SC-003** After part 2, the switch's page in production shows traffic per port and the access
  points' pages clients per radio.

## Assumptions

Written while building part 2:

4. The exposition text is parsed in `internal/collect` (`ParseText`): ADR-0004 and ADR-0010 keep the
   Prometheus library out of every other package, `internal/plugin` included.
5. The `Sync` hook returns each object's host (the inventory's sync already knows it), so the
   series need no second look-up.
6. A plugin package says `source: plugin` and `plugin: <name>`; a chart's `for` is the prefix of the
   object's id. The charts appear on every host the plugin reads, after the host's own package's.

From part 1:

1. The legacy Network API (`/proxy/network/api/s/<site>/stat/device`, `stat/sta`, `self`) is read,
   not the Integration API v1: only the legacy one carries ports, radios, uplinks and WANs. Both
   accept the API key on UniFi OS.
2. A port's top speed is not compared with the link's: an access point with a 2.5 Gb/s port on a
   1 Gb/s switch is normal. "Slower than it was" compares the uplink with itself.
3. Clients that disconnect leave the plugin, so their hosts go too: the reason clients are off by
   default.
