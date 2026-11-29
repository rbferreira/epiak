# Research notes: the Linux package's series

Measured on the lab VM with the agent of spec 003 (Essential collectors, fixed set): **349 series**
for one host, against the about 150 ADR-0003 assumes for the default package.

| Family | Series | Why so many |
|---|---|---|
| network | 119 | 17 counters for each of 7 interfaces, 5 of them virtual (docker0 and veths of containers) |
| disk | 75 | 17 counters for each of 4 devices |
| memory | 49 | every line of `/proc/meminfo` |
| filesystem | 45 | 9 values for each of 5 filesystems |
| cpu | 20 | per core and mode |
| collector self-metrics | 16 | success and duration of each collector |
| the rest | 25 | pressure, load, processes, boot time, Epiak's own |

A curated set reaches about 150 without losing what a person reads or alerts on:

- **Network:** physical interfaces only (drop `lo`, `veth*`, `docker*`, `br-*` and other virtual
  ones by name and by `/sys/class/net/*/device`). Keep received and sent bytes, errors and drops:
  8 per interface, so 16 for two interfaces.
- **Disk:** whole disks, not partitions or device-mapper children. Keep read and written bytes,
  reads and writes completed, and I/O time: 5 per disk.
- **Memory:** total, available, free, buffers, cached, swap total and swap free: 7.
- **Filesystem:** real filesystems only (as the charts of spec 004 already filter). Keep size,
  available, inodes total and free, read-only, and device error: 6 per filesystem.
- **CPU:** keep the per-core counters, which make the CPU chart; or aggregate to per-mode with the
  per-core count kept for load per core (open for the plan).
- **Collector self-metrics:** keep success only (one per collector), to tell "no data" from "zero".

On the lab VM this gives about 120 series, leaving room for hosts with more disks or interfaces. (Measured with the package's rules once written: 92, research R3.)
These are plan decisions, not product ones; recorded here so the plan starts from measurements.

## CPU inside a Proxmox container (measured in the lab, 2026-10-17)

The agent inside an LXC container reads `/proc/stat`, which lxcfs does not virtualize by default:
two containers on the same node reported the same CPU as each other and close to the node's.
Memory and filesystems inside the container are the container's own. So the Proxmox package takes
each guest's CPU from the Proxmox API (FR-008), even when the guest also runs the agent, and the
host page of a container says where its CPU comes from.
