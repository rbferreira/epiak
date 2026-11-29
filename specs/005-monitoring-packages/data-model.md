# Data model: Monitoring Packages

SQLite, migration `0006_packages.sql` (renumbered from 0005 after the knowledge base took it). The TSDB gains the series of [research.md](research.md) R9.

## hosts (changed)

| Column | Type | Notes |
|---|---|---|
| `package` | TEXT NULL | `linux`, or NULL for none |
| `package_chosen_by` | TEXT NOT NULL DEFAULT 'auto' | `auto` or `admin` (FR-003) |
| `proxmox_cluster_id` | INTEGER NULL | the cluster that reads this host, when one does |
| `proxmox_id` | TEXT NULL | `node/pve2`, `qemu/104`, `lxc/102` |
| `proxmox_created` | INTEGER NOT NULL DEFAULT 0 | 1 when the reader created it; 0 when it adopted it (R10) |
| `proxmox_parent` | TEXT NULL | the node the reader made a parent (R10) |

`UNIQUE (proxmox_cluster_id, proxmox_id)`.

`depends_on` stays the host's list of parents. The reader keeps one more column, `proxmox_parent`
(TEXT NULL): the node it put in that list, so that a migration replaces that one parent and leaves
the ones an administrator added (R10).

## threshold_overrides (new)

| Column | Type | Notes |
|---|---|---|
| `threshold_id` | INTEGER NOT NULL | → thresholds, ON DELETE CASCADE |
| `host_id` | INTEGER NOT NULL | → hosts, ON DELETE CASCADE |
| `value` | REAL NULL | NULL keeps the package's |
| `for_s` | INTEGER NULL | |
| `margin` | REAL NULL | |
| `severity` | TEXT NULL | critical, high, medium, info |
| `enabled` | INTEGER NOT NULL DEFAULT 1 | 0 disables it for this host |
| `version` | INTEGER NOT NULL DEFAULT 1 | optimistic concurrency, as every object |

`PRIMARY KEY (threshold_id, host_id)`.

## proxmox_clusters (new)

| Column | Type | Notes |
|---|---|---|
| `id` | INTEGER PRIMARY KEY | |
| `name` | TEXT NOT NULL UNIQUE | a slug, as channel names |
| `url` | TEXT NOT NULL | `https://192.0.2.10:8006` |
| `token_id` | TEXT NOT NULL | `epiak@pve!monitor` |
| `secret` | BLOB NOT NULL | the token's secret, sealed (Principle VI) |
| `tls_fingerprint` | TEXT NULL | SHA-256 pinned at first contact, or |
| `tls_ca_pem` | TEXT NULL | a certificate authority |
| `interval_s` | INTEGER NOT NULL DEFAULT 60 | 30 to 600 |
| `enabled` | INTEGER NOT NULL DEFAULT 1 | |
| `version` | INTEGER NOT NULL DEFAULT 1 | |
| `created_at`, `updated_at` | TEXT NOT NULL | |

The reader's state (last read, last error, nodes, guests and pools counted) is kept in memory and
answered by the API; it is not configuration.

## Agent state (on the host)

`/var/lib/epiak-agent/package.json`: the last `package` request, applied at start before the server
answers (R4).

## Objects of the incident engine

- `host:<name>` for nodes and guests, as any host.
- `proxmox:<cluster>` for the reader itself: down when the API stops answering. The guests whose
  state comes only from the cluster depend on it, so a dead API on a live cluster is one incident,
  not one per guest; guests with a ping check keep their own state.
- Threshold objects as in spec 002 (`threshold:<id>:<labels>`), now one per host series.
