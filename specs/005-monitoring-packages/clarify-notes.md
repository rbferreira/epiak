# Notes for the clarify session of spec 005

Facts gathered for the three open questions, and a recommendation for each. The maintainer decides.

## Q1. Which packages ship in v1?

- The constitution puts hypervisor awareness, Proxmox VE first, in the v1 scope. Databases and
  containers are not named there.
- Each package is curated series, charts and thresholds that must be tested on real systems; the
  lab has Linux hosts and a Proxmox cluster, not production databases.

**Recommendation:** Linux and Proxmox VE in this spec. PostgreSQL, MySQL and Docker in a later spec
(v1.x), once these two prove the package model.

## Q2. How does a host get its package?

- The agent knows it runs on Linux; Proxmox nodes and guests come from the cluster reader; an
  exporter's series say what it is (node_exporter series mean Linux).
- A wrong automatic choice is cheap to fix with an override; a manual choice for every host is the
  friction Principle V asks to avoid.

**Recommendation:** automatic, with a manual override per host. Agent hosts and node_exporter
targets get Linux; Proxmox nodes and guests get their packages; anything else gets none.

## Q3. Proxmox: read the API, or use the community exporter?

Measured on the lab cluster (Proxmox VE 9.2, 3 nodes, 24 guests, 7 storage pools), read-only:

- One request, `GET /cluster/resources`, returns every node (status, CPU, memory, disk, uptime),
  every guest with the node it runs on (status, CPU, memory, disk and network counters) and every
  storage pool (usage, shared or not). One request a minute covers state, metrics and the
  guest-to-node placement that dependencies need.
- `GET /cluster/backup-info/not-backed-up` lists the guests in no backup job; the age of each
  guest's last backup comes from the backup storage's content listing, read every 15 minutes.
- A token with the built-in read-only role (`PVEAuditor`) can read all of it.
- The community exporter (pve-exporter) is a separate Python service the user would have to run,
  and Epiak would still need the API for the placement.

**Recommendation:** Epiak reads the Proxmox API itself: one request a minute, a few more every 15
minutes for backups, a read-only token, no extra service (Principle II). The same series names as
the exporter where they exist, so dashboards built for it keep working (Principle IV).
