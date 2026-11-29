# Package format

A package is one YAML file in `internal/packages/defs/`, embedded in the binary (research R2). It
is read at start; an invalid package stops the server's tests, never a running server.

```yaml
id: linux                 # stable: hosts and overrides refer to it
version: 1                # raised when the package changes; shown on the host page
source: host              # host: a host's agent or exporter; proxmox: a cluster's reader

collectors: [cpu, meminfo, filesystem, diskstats, netdev, loadavg, stat, pressure, systemd_failed]

keep:                     # a series is kept when one rule matches; the rest is dropped
  - name: node_cpu_seconds_total
    match: { mode: "idle|user|system|iowait|steal" }
  - name: "node_memory_(MemTotal|MemAvailable|MemFree|Buffers|Cached|SwapTotal|SwapFree)_bytes"
  - name: "node_filesystem_(size|avail|files|files_free|readonly|device_error)(_bytes)?"
    drop: { fstype: "tmpfs|devtmpfs|overlay|squashfs|ramfs|nsfs|tracefs" }
  - name: "node_disk_(read_bytes|written_bytes|reads_completed|writes_completed|io_time_seconds)_total"
    drop: { device: "dm-.*|loop.*|sr.*|[a-z]+[0-9]+|nvme[0-9]+n[0-9]+p[0-9]+" }
  - name: "node_network_(receive|transmit)_(bytes|errs|drop)_total"
    drop: { device: "lo|veth.*|docker.*|br-.*|virbr.*|vmbr.*|tap.*|fwbr.*|fwln.*|fwpr.*|cali.*|flannel.*|cni.*" }
  - name: "node_(load1|load5|load15|boot_time_seconds|procs_running|procs_blocked)"
  - name: "node_pressure_.*"
  - name: node_scrape_collector_success
  - name: "epiak_.*"

charts:                   # in this order on the host page
  - id: cpu
    unit: ratio
    series:
      - expr: '1 - avg by (host) (rate(node_cpu_seconds_total{host="$host",mode="idle"}[$window]))'
        label: cpu
  # memory, filesystems, disk, network, load: as spec 004's host page

thresholds:
  - name: filesystem_used
    expr: '100 * (1 - node_filesystem_avail_bytes{fstype!~"tmpfs|overlay"} / node_filesystem_size_bytes)'
    op: ">"
    unit: percent
    value: 90
    for_s: 300
    severity: medium
    labels: [mountpoint]  # what names the incident: "web1 / filesystem used / /var"
```

## Rules

- `name` is a regular expression over the whole metric name; `match` keeps only series whose labels
  match, `drop` removes those whose labels match. Both are whole-value regular expressions.
- A chart's `expr` is PromQL with two placeholders: `$host`, filled by the server with the host's
  name quoted for a label matcher, and `$window`, filled by the UI with the rate window that suits
  the step. `label` is a key of the UI's catalog (`chart.series.<label>`); the chart's title is
  `chart.pkg.<id>`.
- A threshold's `expr` returns one series per object to watch, with the `host` label. Its values
  are the package's defaults; the user's adjustments are kept by `thresholds.Store` (spec 002) and
  per host by `threshold_overrides` (data model).
- `source: proxmox` packages have no `collectors` or `keep`: the reader writes only what the package
  names.
- A package test loads every file, checks every regular expression and every PromQL expression
  with the query engine's parser, and counts the series the keep rules leave from the lab VM's
  recorded set (`testdata/lab-vm.prom`).
