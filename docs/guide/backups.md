# Backups, restore and moving to another machine

Every backup file is encrypted with a password, in the open
[age](https://age-encryption.org) format: you can open one without Epiak.

## Automatic backups

On by default: every day, Epiak backs up its configuration and history (not the metrics, so the
disk never fills) to `backups/` in the data directory, and keeps the last 7. Frequency (`hourly`,
`daily`, `weekly`), copies kept, directory and on/off are settings.

They use the **automatic backup password**, shown once at the first start. An administrator can set
a new one (`PUT /api/v1/settings/backup-password`); it is never shown again. Later backups use the
new password; earlier ones still need the old one.

A failed automatic backup (a full disk, a directory that cannot be written) shows in
`GET /api/v1/status` until the next success.

Automatic backups live on the same disk as Epiak: they protect against mistakes and corruption,
not against losing the disk. For that, turn on an off-site copy.

## Off-site copy

In Settings › Backups › Off-site copy, Epiak sends a copy of each automatic and manual backup to one
S3-compatible bucket (AWS S3, MinIO, Backblaze B2, Cloudflare R2, Garage) or SFTP directory, right
after it is written here. The file is the same encrypted backup, so the target never sees your data
in the clear. Automatic copies there are kept to the same number as here; manual ones stay until you
remove them. A copy that fails never touches the local backup: the screen shows the last outcome and
Epiak opens an incident about itself. **Test** writes a small file there and removes it.

- **S3:** endpoint, region (empty: `us-east-1`), bucket, optional key prefix, access key and secret
  key. Keep path-style addresses on for MinIO, Garage and most self-hosted services. One copy is a
  single upload, up to 5 GiB.
- **SFTP:** host, port, user name, a password or an unencrypted private key, the remote directory,
  and the server's host key fingerprint. There is no trust on first use: leave the fingerprint
  empty, press **Test** to read it, check it against the server (`ssh-keygen -lf
  /etc/ssh/ssh_host_ed25519_key.pub`), then use it.

The secret (the secret key, the password or the private key) is kept encrypted, never shown again,
and left out of configuration exports.

Where the copies go is set under **Settings → Backups**, signed in as an administrator: an API
token cannot change it (nor download or restore a backup), since that alone would let the whole
database leave the machine. For a MinIO bucket, create it first (`mc mb local/epiak-backups`).

To restore from the target, download the file (`mc cp`, `aws s3 cp`, `sftp`) and restore it as
below.

## Manual backups

Choose the parts (the configuration is always included) and a password for this file:

```sh
curl -X POST https://epiak.example.com:8443/api/v1/backups/estimate -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"parts": ["config", "history", "metrics"]}'
curl -X POST https://epiak.example.com:8443/api/v1/backups -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"parts": ["config", "history", "metrics"], "password": "a long password"}'
```

The backup runs in the background while Epiak keeps working; `GET /api/v1/backups/<id>` shows its
state. The file is downloaded under **Settings → Backups** (`GET /api/v1/backups/<id>/download`
needs a signed-in session, not a token).

## Restoring, and moving to a new machine

On the new machine, start Epiak, log in as `admin` with the one-time password from its log (or
`EPIAK_ADMIN_PASSWORD`), choose your password, then restore under **Settings → Backups**. A
restore is refused until the first password is changed, and never accepted from an API token. With
a signed-in session's cookie and CSRF token:

```sh
curl -X POST https://new.example.com:8443/api/v1/restore -b cookies -H "X-Epiak-CSRF: $CSRF" \
  -F password='the backup password' -F confirm=true -F file=@epiak-manual-20261014T053010Z-12.epiak-backup
```

Epiak checks the password, every file's checksum and the version before changing anything, then
restarts and comes up with the restored data. Log in with the restored accounts.

A restore needs `-F confirm=true`; Epiak first backs up its current state, and keeps the replaced
files in `pre-restore-<time>/` in the data directory.
A backup without history keeps the installation's own history; one without metrics keeps its
metrics.

A backup from a newer version of Epiak is refused: upgrade first.

## Opening a backup without Epiak

```sh
age -d -o backup.tar epiak-manual-20261014T053010Z-12.epiak-backup   # asks for the password
tar -tf backup.tar
```

The archive holds `epiak.db` (SQLite), `secret.key`, the metrics if they were selected, and
`manifest.json`.

## Before an upgrade changes the database

When a new version changes the database's structure, it first saves the database, encrypted with
the automatic backup password, as `epiak-pre-migration-<time>.epiak-backup`. There is no undo
other than restoring that file.
