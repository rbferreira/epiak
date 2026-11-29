# Monitoring Windows machines

Epiak has no agent for Windows yet (a native one needs its own decision, see the backlog). What
works today is the community exporter, [windows_exporter](https://github.com/prometheus-community/windows_exporter):
it listens on port 9182, Epiak collects from it as it does from any exporter, and the **Windows**
monitoring package gives the host its charts and thresholds.

A Windows host gets: CPU, memory, drives, disk and network traffic, services that should be running
and are not, uptime and time since boot. It
stores about 80 series instead of the 4,000 or so the exporter offers.

## 1. Install windows_exporter

Use release **0.32 or later**: the package reads the names that release sends (the CPU's
`windows_cpu_time_seconds_total`, the boot time `windows_system_boot_time_timestamp`), which
earlier ones spelled differently.

Download the `.msi` for your architecture from the exporter's releases page and install it from an
elevated prompt, naming the collectors:

```powershell
msiexec /i windows_exporter-0.32.1-amd64.msi ENABLED_COLLECTORS="cpu,logical_disk,memory,net,os,service,system" LISTEN_PORT=9182 /qn
```

| Collector | What the package reads |
|---|---|
| `cpu` | CPU time per core |
| `memory` | physical memory total and available |
| `logical_disk` | drive size, free space, bytes read and written |
| `net` | bytes in and out per adapter |
| `service` | which services are stopped, and how they start |
| `system` | boot time, processor queue |
| `os` | the Windows version |

The exporter sends a state and a start mode for every service (about 13 series each, 245 services
on a Windows 11 machine), and a stopped service costs the same as a running one. The package keeps
the ones that matter on a server: the event log, the print spooler, time, WinRM, DNS client, DHCP
client, file sharing, the firewall, task scheduler, remote desktop, IIS, SQL Server, MySQL,
PostgreSQL, Docker, Hyper-V, domain services, SSH and windows_exporter itself. Other services are
not kept, so they open no incident; the list is part of the package and grows with it.

### The firewall

The MSI opens the port to everyone on the network by default. Close that and let in Epiak's
address only:

```powershell
Get-NetFirewallRule -DisplayName "windows_exporter*" | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName "windows_exporter (Epiak)" -Direction Inbound -Protocol TCP `
  -LocalPort 9182 -RemoteAddress 192.0.2.5 -Action Allow
```

Use the address Epiak reaches the machine from (the server's address, not the browser's).
windows_exporter speaks plain HTTP and has no login by default; keep it behind that rule.

## 2. Add the target in Epiak

In the **Collection targets** screen of the settings, add a target for
`http://<the machine's address>:9182/metrics`, **attached to the host**. Create the host first if it
is not there. Or by the API:

```sh
curl -X POST https://epiak.example.com:8443/api/v1/targets -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{
    "name": "srv-app01-windows",
    "url": "http://192.0.2.20:9182/metrics",
    "host": "srv-app01",
    "interval_s": 60
  }'
```

## 3. What appears

Within a minute or two the host's page says **Package: Windows (chosen by Epiak)**, and the host
gets the charts and thresholds below. The overview's CPU, memory and fullest-drive numbers work
as for any host.

- **Charts**: CPU busy, memory in use, drives (space used), disk read and written, network in and
  out, and time since boot.
- **Thresholds**, adjustable on the host's page like Linux's:

| Threshold | Opens an incident when | For | Severity |
|---|---|---|---|
| Filesystem used | a drive is more than 90% full | 5 min | medium |
| Memory available | less than 5% of the memory is available | 10 min | high |
| CPU busy | the CPU is more than 95% busy | 15 min | medium |
| Service stopped | a service set to start automatically is stopped | 5 min | high |

windows_exporter has no temperature collector, so the Windows package has no temperature chart or
threshold. A virtual machine shows the temperature of the machine it runs on (the hosting chain,
as for Linux guests). A host with Epiak's
agent or node_exporter series keeps the Linux package; an administrator can pick Windows by hand on
the host's page.

## Limits

- Epiak reads what the exporter offers every minute; there is no push, and no actions on the host.
- No pagefile, load or inode thresholds: Windows has no load average or inodes.
- The package's names were checked against windows_exporter 0.32.1 on a real machine. If a collector's metric names
  change in a later release, the charts stay empty until the package is updated; the **Explore**
  screen shows what the exporter sends.
