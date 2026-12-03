# Public status pages

A status page shows a few services you choose to people who have no Epiak login: a family, a team,
a customer. **Nothing is public by default.** A page exists only after an administrator publishes it
in **Charts → Status pages** (the third tab of Charts, beside *My charts* and *Panels*; the old
`/settings/status-pages` address goes there); publishing, changing, renewing the link and revoking are all in the
audit log.

## What a page shows

For each object you pick (a host, a check, or a label), the page shows only:

- the **name you typed for it**, never the host name, address, labels or check name;
- its **state**: operational, degraded, down, in maintenance, or unknown;
- its **uptime over the last 90 days** as a strip of daily blocks (UTC days) with the percentage.
  Time in maintenance is left out, as in the availability report;
- the **open incidents**: a title built from the name you typed, and when each started.

A label is one row for all the hosts that carry it: all down is down, some down is degraded; the
hosts are never named. A page holds up to 30 rows; there can be 20 live pages.

## The link

The page is at `<public address>/status/<secret>`. The secret is 256 random bits, shown **once**
when you publish (or press *New link*) and kept only as a hash. Anyone who has the link can read the
page, as often as they like, until you press *New link* (the old one stops at once) or *Revoke*
(the link stops on the next request). Set Epiak's public address in the server settings so the link
uses it.

## Open without a secret

A page can also be served at `<public address>/status` with no secret, but only if you turn on
*Also open at /status*. Only one page can be. Anyone who can reach Epiak can then read it.

## Limits

The public routes allow 30 requests per minute per address (the next gets `429` with
`Retry-After`), answer with `Cache-Control: no-store` and `X-Robots-Tag: noindex`, set no cookie, and
compute a page at most once a minute. A page that does not exist, was revoked or has a wrong secret
answers the same `404`.

## In the configuration file

Pages are in the file under `status_pages`, keyed by name, with `open` and `entries`. The link's
secret is never in the file: a page created by an import has no link until you press *New link*.
