# Versioning

Epiak follows [Semantic Versioning](https://semver.org/): `MAJOR.MINOR.PATCH`. This page says what
counts as a breaking change for Epiak, what each kind of release may contain, and how releases are
named and published.

## Before and after 1.0

- **Before 1.0** (the 0.x versions, which includes 0.1.0), the public interface below may change in
  a minor release. A patch release (`0.1.1`) fixes bugs and security problems and breaks nothing.
  Each minor release's notes in the [changelog](../CHANGELOG.md) say what changed and how to
  upgrade.
- **From 1.0**, a breaking change to the public interface waits for a major release, and a
  minor release only adds. Anything that is going to be removed is announced in the changelog at
  least one minor release before it goes.

The private pre-releases v0.0.1 to v0.0.47 had no guarantees and are not covered.

## What the version number promises

SemVer needs a defined public interface. For Epiak it is what an administrator, a script or a
plugin author relies on:

- **The REST API under `/api/v1`**, as described in the `contracts/rest-api.yaml` of each spec.
  Removing or renaming a path, a field or an error code, changing a field's type or meaning, or
  requiring something new, is breaking. Adding a path, an optional field or a new error code is not,
  so a client must ignore fields it does not know. The Prometheus-compatible query API under
  `/prometheus` follows Prometheus' own API and changes only to follow it.
- **The configuration file format** (`apiVersion: epiak/v1`, [guide](guide/configuration-files.md)).
  A file that imported before must import after, until a major release changes `apiVersion`.
  Adding a key is not breaking; an unknown key in an imported file is refused, so a file written by
  a newer minor version may not import into an older one.
- **Settings by environment variable and flag** (`EPIAK_LISTEN`, `EPIAK_DATA_DIR`, and the others
  `epiak --help` lists), and the layout of the data directory that a backup and a restore rely on.
- **The agent and the server.** A server accepts an agent of **its own version or the previous
  minor version**; an older agent is refused when it connects and must be installed again. The
  agent protocol (`internal/agentproto`) is internal and may change between minors, which is why
  that window exists. Agents update themselves from the server they are enrolled with, in waves,
  so upgrade the server first and then its agents; with `agent_auto_update` on, the server does
  the second step itself.
- **The plugin interface.** A plugin is built for the ABI `epiak.plugin/v1`
  ([schema](plugins/epiak.plugin.v1.schema.json), [guide](plugins/guide.md)). Epiak keeps loading
  `v1` modules for as long as it ships `v1`. A change a `v1` module could not survive is a new ABI
  (`v2`), served alongside `v1` for at least one minor release. The Go kit
  (`github.com/rbferreira/epiak/pluginkit`) is a separate Go module with its own version tags; it
  follows the same rules for its exported Go API.

Not part of the interface: the database tables and their columns, the metrics storage layout,
internal Go packages (everything under `internal/`), log formats, the web interface's routes and
markup, Epiak's own `epiak_*` metrics beyond the ones the guides document, and the text of
messages (translations change).

## Upgrading, and what cannot be undone

- **Database migrations only go forward.** Epiak applies the numbered migrations it has not yet
  applied, each in a transaction, when it starts. Before it changes the structure of an existing
  database, it saves a copy encrypted with the automatic backup password, as
  `epiak-pre-migration-<time>.epiak-backup`, and stops if that copy cannot be made.
- **There is no downgrade.** A binary refuses to open a database written by a newer version, and
  a restore refuses a backup from a newer version. To go back, install the older version and restore
  the pre-migration backup (or a backup from before the upgrade).

## One version for everything

The server, its web interface and both agents are built from one commit and carry one version,
set at build time from the tag. A release can change little in one of them; the version still
moves for all, so "which version is this?" has one answer. The container image carries the
agents of its own version.

## How releases are named and where they are published

- A release is a git tag `vMAJOR.MINOR.PATCH`, for example `v0.1.0`. A tag with a suffix
  (`v0.2.0-rc.1`) is a pre-release.
- A small fix of the release just made may carry a fourth number (`v0.7.6.1`): newer than `v0.7.6`,
  older than `v0.7.7`. It only fixes, and the agents update to it like to any other release.
- Pushing the tag runs the release workflow, which publishes, in the repository's
  [GitHub Releases](https://github.com/rbferreira/epiak/releases):
  - `epiak-linux-amd64`, `epiak-linux-arm64`: the server, with the web interface inside;
  - `epiak-agent-linux-amd64`, `epiak-agent-linux-arm64`: the agents;
  - `SHA256SUMS` and its cosign signature (`SHA256SUMS.sig`, `SHA256SUMS.pem`).
- The same workflow pushes a multi-architecture container image to
  `ghcr.io/rbferreira/epiak`, tagged `vMAJOR.MINOR.PATCH` and, for a release that is not a
  pre-release, `latest`. The image is signed and carries provenance and an SBOM.
  Pin an exact version in production; `latest` moves.
- [docs/guide/verify-release.md](guide/verify-release.md) says how to check all of it.
- The changelog is [CHANGELOG.md](../CHANGELOG.md), in Keep a Changelog format; every release
  has an entry.
