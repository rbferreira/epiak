# Verifying a release

Every release publishes its files and a container image, and signs both without a key to guard:
the signature is made by the release workflow of this repository, with a short-lived certificate
tied to that workflow's identity ([cosign](https://docs.sigstore.dev/cosign/overview/) keyless
signing). Checking takes a minute and tells you the files came from this repository's workflow, at
the tag you asked for, and were not changed since.

You need [`cosign`](https://docs.sigstore.dev/cosign/system_config/installation/) 2.x or later and
`sha256sum` (or `shasum -a 256` on macOS). The examples use `v0.1.0`; replace it with your version.

## The release files

A release has, in [GitHub Releases](https://github.com/rbferreira/epiak/releases):

| File | What it is |
|---|---|
| `epiak-linux-amd64`, `epiak-linux-arm64` | the server, with the web interface inside |
| `epiak-agent-linux-amd64`, `epiak-agent-linux-arm64` | the agents |
| `epiak-plugin-<name>.wasm` | the project's plugins, one module each (for example `epiak-plugin-epibot.wasm`), to install in Settings › Plugins |
| `SHA256SUMS` | the SHA-256 of every file above |
| `SHA256SUMS.sig`, `SHA256SUMS.pem` | the signature of `SHA256SUMS` and the certificate that made it |

Download what you need together with the last three:

```sh
VERSION=v0.1.0
BASE=https://github.com/rbferreira/epiak/releases/download/$VERSION
curl -fsSLO $BASE/epiak-linux-amd64
curl -fsSLO $BASE/SHA256SUMS
curl -fsSLO $BASE/SHA256SUMS.sig
curl -fsSLO $BASE/SHA256SUMS.pem
```

### 1. Check the signature of the checksums

```sh
cosign verify-blob SHA256SUMS \
  --signature SHA256SUMS.sig --certificate SHA256SUMS.pem \
  --certificate-identity "https://github.com/rbferreira/epiak/.github/workflows/release.yml@refs/tags/$VERSION" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

`Verified OK` means `SHA256SUMS` was signed by this repository's `release.yml` workflow, run for
the tag `$VERSION`. If the command fails, do not use the files. The identity names the tag, so a
signature from another tag, another workflow or another repository does not pass.

### 2. Check the files against the checksums

```sh
sha256sum --check --ignore-missing SHA256SUMS
```

Each file you downloaded must say `OK`. `--ignore-missing` skips the files you did not download.

A running server does the same for the agents: it downloads the agents of its own version from the
release and keeps them only if they match the checksums built into it.

## The container image

Images are in `ghcr.io/rbferreira/epiak`, tagged with the exact version and, for releases that are
not pre-releases, `latest`. A tag can be moved; a digest cannot. Find the digest, then verify it:

```sh
docker buildx imagetools inspect ghcr.io/rbferreira/epiak:$VERSION   # the Digest: line

cosign verify ghcr.io/rbferreira/epiak:$VERSION \
  --certificate-identity "https://github.com/rbferreira/epiak/.github/workflows/release.yml@refs/tags/$VERSION" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Cosign prints the digest it verified. For production, pin it in your compose file or manifest as
`ghcr.io/rbferreira/epiak@sha256:...`, so what runs is exactly what you checked.

The image was built with build provenance and an SBOM, stored next to it in the registry:

```sh
docker buildx imagetools inspect ghcr.io/rbferreira/epiak:$VERSION --format '{{ json .Provenance }}'
docker buildx imagetools inspect ghcr.io/rbferreira/epiak:$VERSION --format '{{ json .SBOM }}'
```

## What this proves, and what it does not

- It proves that the files and the image were produced by the release workflow in
  `rbferreira/epiak` for that tag, and that they were not altered afterwards. The signing
  certificate is recorded in a public transparency log.
- It does not prove the code is free of bugs or vulnerabilities, and it does not make the
  builds bit-for-bit reproducible. If you need more than the signature, build from the tagged source
  (`make ui && make release VERSION=$VERSION`) and read it.
- If someone gained control of the repository's workflows, they could sign a malicious release.
  The identity you check is the workflow's, so watch for changes to `.github/workflows/`.

Found something that does not verify, or a signature you cannot explain? Report it privately as
described in [SECURITY.md](../../SECURITY.md).
