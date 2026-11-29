# Keeping the configuration in a file

The database is where Epiak's configuration lives, and the API is how it changes. A YAML file is an
optional snapshot, for version control or for setting up another installation.

Exporting and importing need an administrator signed in: the file is the whole configuration, so an
API token is refused (`403 session_required`). In the browser that is **Settings → Advanced**; with
`curl`, use a session's cookie and CSRF token (from `POST /api/v1/auth/login`), as below.

## Export

```sh
curl -b cookies https://epiak.example.com:8443/api/v1/config/export > epiak.yaml
```

```yaml
apiVersion: epiak/v1
kind: Configuration
settings:
  raw_retention_days: 15
  total_retention_days: 1825
  …
targets:
  web-01:
    url: http://192.0.2.10:9100/metrics
    interval_s: 60
    timeout_s: 10
    filter:
      mode: drop
      patterns: [node_systemd_*]
    auth:
      kind: bearer
      secret:
        secret: targets/web-01/auth
```

The file has no users, no history, no backup directory and no secret values: a secret appears as a
placeholder that keeps the stored value on import.

## Import

First see what would change; nothing is applied yet:

```sh
curl -X POST -b cookies -H "X-Epiak-CSRF: $CSRF" -H 'Content-Type: application/yaml' \
  --data-binary @epiak.yaml https://epiak.example.com:8443/api/v1/config/import/preview
```

The answer lists the objects `added`, `changed` (with the fields that differ) and `removed`, the
secrets a new target still needs, and a `diff_hash`. Apply with that hash; if anything changed in
between, the apply is refused and you preview again:

```sh
curl -X POST -b cookies -H "X-Epiak-CSRF: $CSRF" -H 'Content-Type: application/yaml' \
  --data-binary @epiak.yaml \
  "https://epiak.example.com:8443/api/v1/config/import/apply?diff_hash=<hash>"
```

- Targets absent from the file are kept, unless you add `remove_missing=true` to both calls.
- A new target that needs a secret takes the value in place of its placeholder:
  `secret: the-token`.
- Everything is applied in one transaction: an invalid object, or any failure, changes nothing.

## Editing it in the browser

Administrators also find the whole configuration under **Settings → Advanced → Configuration as
YAML**. The page holds the same document as the export, in an editor. **Preview** shows what the text
would add, change and remove, and the same secrets note applies; **Apply** imports exactly the text
you previewed, with the same all-or-nothing rule. Edit the text and the preview is cleared, so Apply
is offered only for a text that has been previewed. A syntax error or an unknown field names its
line. Leaving the page drops text that was not applied.
