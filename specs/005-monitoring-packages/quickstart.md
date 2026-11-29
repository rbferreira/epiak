# Quickstart: checking spec 005 on the lab

1. **A Linux host with no choice.** Install the agent on a new VM. Within 2 minutes its page says
   "Package: Linux (chosen by Epiak)" and shows the package's charts; `count by (host)
   ({host="<vm>"})` is about 90.
2. **Thresholds that fire.** On that VM, fill a filesystem past 90% (`fallocate`), and
   `systemctl start` a unit that fails. Two incidents: medium, naming the mount point; high, naming
   the unit. Free the space and fix the unit: both resolve.
3. **Per-host value.** `PUT /thresholds/{id}/hosts/<vm>` with `value: 99` for the filesystem
   threshold: the same fill no longer opens an incident on that VM only.
4. **A Proxmox cluster.** On a node, `pveum user token add` a token with the `PVEAuditor` role. Add
   the cluster with its URL and token: the form shows the certificate's fingerprint to confirm, then
   its nodes and guests appear as hosts, the ones already added by hand adopted, not duplicated.
5. **A migration.** Migrate a guest: within a minute its host depends on the new node.
6. **A node down.** Block the node and its guests from the server, as in the 2026-10-17 test: one
   incident on the node, its guests impacted, one message.
7. **Backups and storage.** A guest whose last backup is older than 48 hours, and a pool past 85%,
   each open a medium incident naming the guest or the pool.
8. **Budget.** `make bench-small` on the Pi and `make bench-standard` on VM 109: inside ADR-0011
   with the packages' series and the simulated cluster.
