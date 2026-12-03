# Verificando uma versão

Cada versão publica seus arquivos e uma imagem de contêiner, e assina os dois sem chave para
guardar: a assinatura é feita pelo fluxo de lançamento deste repositório, com um certificado de
vida curta preso à identidade desse fluxo (assinatura "keyless" do
[cosign](https://docs.sigstore.dev/cosign/overview/)). Conferir leva um minuto e mostra que os
arquivos vieram do fluxo deste repositório, na tag que você pediu, e não foram alterados depois.

Você precisa do [`cosign`](https://docs.sigstore.dev/cosign/system_config/installation/) 2.x ou
mais novo e de `sha256sum` (ou `shasum -a 256` no macOS). Os exemplos usam `v0.1.0`; troque pela
sua versão.

## Os arquivos da versão

Uma versão tem, em [GitHub Releases](https://github.com/rbferreira/epiak/releases):

| Arquivo | O que é |
|---|---|
| `epiak-linux-amd64`, `epiak-linux-arm64` | o servidor, com a interface web dentro |
| `epiak-agent-linux-amd64`, `epiak-agent-linux-arm64` | os agentes |
| `epiak-plugin-<nome>.wasm` | os plugins do projeto, um módulo cada (por exemplo `epiak-plugin-epibot.wasm`), para instalar em Ajustes › Plugins |
| `SHA256SUMS` | o SHA-256 de todos os arquivos acima |
| `SHA256SUMS.sig`, `SHA256SUMS.pem` | a assinatura de `SHA256SUMS` e o certificado que a fez |

Baixe o que você precisa junto com os três últimos:

```sh
VERSION=v0.1.0
BASE=https://github.com/rbferreira/epiak/releases/download/$VERSION
curl -fsSLO $BASE/epiak-linux-amd64
curl -fsSLO $BASE/SHA256SUMS
curl -fsSLO $BASE/SHA256SUMS.sig
curl -fsSLO $BASE/SHA256SUMS.pem
```

### 1. Confira a assinatura dos checksums

```sh
cosign verify-blob SHA256SUMS \
  --signature SHA256SUMS.sig --certificate SHA256SUMS.pem \
  --certificate-identity "https://github.com/rbferreira/epiak/.github/workflows/release.yml@refs/tags/$VERSION" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

`Verified OK` significa que `SHA256SUMS` foi assinado pelo fluxo `release.yml` deste repositório,
executado para a tag `$VERSION`. Se o comando falhar, não use os arquivos. A identidade nomeia a
tag, então uma assinatura de outra tag, de outro fluxo ou de outro repositório não passa.

### 2. Confira os arquivos contra os checksums

```sh
sha256sum --check --ignore-missing SHA256SUMS
```

Cada arquivo baixado deve dizer `OK`. `--ignore-missing` pula os que você não baixou.

Um servidor em execução faz o mesmo com os agentes: baixa os agentes da sua própria versão da
release e só os mantém se baterem com os checksums embutidos nele.

## A imagem de contêiner

As imagens ficam em `ghcr.io/rbferreira/epiak`, com a tag da versão exata e, nas versões que não
são pré-lançamentos, `latest`. Uma tag pode ser movida; um digest não. Ache o digest e verifique:

```sh
docker buildx imagetools inspect ghcr.io/rbferreira/epiak:$VERSION   # a linha Digest:

cosign verify ghcr.io/rbferreira/epiak:$VERSION \
  --certificate-identity "https://github.com/rbferreira/epiak/.github/workflows/release.yml@refs/tags/$VERSION" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

O cosign imprime o digest que verificou. Em produção, fixe-o no seu compose ou manifesto como
`ghcr.io/rbferreira/epiak@sha256:...`, para que rode exatamente o que você conferiu.

A imagem foi construída com atestado de proveniência e um SBOM, guardados junto dela no registro:

```sh
docker buildx imagetools inspect ghcr.io/rbferreira/epiak:$VERSION --format '{{ json .Provenance }}'
docker buildx imagetools inspect ghcr.io/rbferreira/epiak:$VERSION --format '{{ json .SBOM }}'
```

## O que isso prova, e o que não prova

- Prova que os arquivos e a imagem foram produzidos pelo fluxo de lançamento de `rbferreira/epiak`
  para aquela tag, e que não foram alterados depois. O certificado de assinatura fica registrado
  num log de transparência público.
- Não prova que o código está livre de defeitos ou vulnerabilidades, e não torna as compilações
  idênticas byte a byte. Se você precisa de mais que a assinatura, compile a partir do código da
  tag (`make ui && make release VERSION=$VERSION`) e leia-o.
- Se alguém tomasse o controle dos fluxos do repositório, poderia assinar uma versão maliciosa. A
  identidade que você confere é a do fluxo; fique atento a mudanças em `.github/workflows/`.

Achou algo que não verifica, ou uma assinatura que não consegue explicar? Relate em privado, como
descrito em [SECURITY.md](../../../SECURITY.md).
