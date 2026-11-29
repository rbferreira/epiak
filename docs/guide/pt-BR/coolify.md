# Coolify

O Epiak pode ler uma instância do [Coolify](https://coolify.io) pela API dela: os servidores em que o Coolify faz deploy e as aplicações, serviços (stacks compose) e bancos de dados standalone que rodam neles, cada um com seu estado e o servidor em que roda. Eles viram hosts, com dependências, gráficos e incidentes, como os nós e guests de um cluster Proxmox VE (veja [Pacotes de monitoramento e Proxmox VE](packages.md)).

O leitor só envia requisições `GET`. Nunca faz deploy, reinicia, para ou altera nada no Coolify.

## O token

No Coolify: **Keys & Tokens › API tokens**, dê o nome `Epiak`, marque **read** e mais nada, e crie. O token aparece uma vez, como `1|abc…`.

- **`read` é a única permissão de que o Epiak precisa.** `write`, `deploy` e `*` não são necessárias e não devem ser dadas.
- **`read:sensitive` não é necessária.** O Epiak nunca pede segredos ao Coolify e decodifica só os poucos campos que usa (nomes, ids, status, servidor); credenciais de git, senhas de bancos e segredos de webhook que apareçam numa resposta nunca chegam ao armazenamento nem aos logs do Epiak.
- Se a API estiver desativada, ative-a antes no Coolify, em **Settings › Advanced › API**.

O Coolify não diz ao cliente o que um token pode fazer; por isso, ao contrário de um token do Proxmox VE, o Epiak não consegue recusar um token poderoso demais. Dê o token estreito; o leitor é somente leitura qualquer que seja o token.

## Adicionando uma instância

**Configurações › Coolify › Adicionar uma instância do Coolify**, com um nome, o endereço em que você abre o Coolify (`http://192.0.2.10:8000`, `https://coolify.exemplo.com`; um IP sozinho vira `http` na porta 8000) e o token. **Testar** lê uma vez e diz quantos servidores e recursos encontrou, quais hosts adicionaria e quais hosts existentes adotaria; nada é salvo até **Adicionar**.

Um certificado em que o seu sistema não confia aparece com a impressão digital: se for o seu, confirme e o Epiak confiará só nele. Atrás de um proxy com certificado público (Let's Encrypt) não há o que confirmar.

O token fica selado, nunca é mostrado de novo, nunca aparece numa resposta da API, é exportado como um marcador (`secret: coolify/<nome>/token`) e entra no backup junto com o banco. Trocar o endereço para outro host pede o token de novo, para que o guardado nunca seja enviado a um lugar novo.

O endereço não leva usuário nem senha. Um salvo com eles por uma versão antiga aparece sem eles, com
`"url_has_credentials": true` e um aviso na página da instância; o lugar das credenciais são os
campos do token. Salve a instância para guardar o endereço limpo (até lá, um aviso também é
registrado na partida).

O intervalo de leitura é de 60 segundos por padrão (de 30 a 600).

## O que vira o quê

- **Um servidor** é um host. Se você já tem um host com o mesmo nome, ou o mesmo endereço, ele é esse host: mantém verificações, agente e histórico e ganha a visão do Coolify, e remover a instância só o desvincula. Senão o Epiak cria um, com verificação de ping quando o Coolify dá um endereço. O servidor em que o próprio Coolify roda costuma informar `host.docker.internal` ou `localhost`: isso não é um endereço que outros alcancem, então ele só é casado pelo nome.
- **Uma aplicação, um serviço ou um banco** é um host que depende do servidor. O Epiak o cria e o remove quando é apagado no Coolify, mantendo o histórico. Um recurso nunca é adotado: uma aplicação chamada `n8n` não é o seu host `n8n`; ela vira `n8n-application`. As sub-aplicações e bancos de um serviço não são lidos em separado.
- Um tipo que o Epiak não conhece é ignorado e contado, nunca um erro.

## Estados e incidentes

O Coolify escreve um status como `running:healthy`.

| Status | Epiak |
|---|---|
| `running:healthy`, `running:unknown` | no ar (sem health check configurado é saudável) |
| `running:unhealthy`, `degraded:*`, `restarting`, `starting`, `exited`, `exited:unhealthy` | fora |

- Um recurso que **estava rodando** e para ou degrada abre um incidente, com o status que o Coolify informa. Se você o parou de propósito, reconheça o incidente ou ponha o host em manutenção. A falha precisa durar um minuto antes, para que o reinício de um deploy não seja um incidente.
- Um recurso que o Epiak **nunca viu rodando** fica quieto: uma aplicação `exited` quando o Epiak a conheceu não é um incidente.
- Um **servidor** que o Coolify marca como inalcançável ou inutilizável está fora (quando nenhum ping decide o estado dele; e um limite, *Servidor inalcançável no Coolify*, o levanta a partir das séries de qualquer forma). Os recursos nele não são reportados um a um: uma queda, um incidente.
- Um Coolify que **não responde** (fora do ar, token errado, certificado trocado) é um incidente próprio, `coolify:<nome>`, com o motivo; as séries dele terminam ("sem dados") em vez de repetir valores antigos.

## Séries

Escritas pelo leitor, com o rótulo `coolify="<nome>"` e, para servidor ou recurso, `id` (`server/<uuid>`, `application/<uuid>`, `service/<uuid>`, `database/<uuid>`) e `host`:

`coolify_up`, `coolify_server_info`, `coolify_server_resources`, `coolify_resource_info` (nome, tipo, servidor, estado, saúde), `coolify_resources` (contagem por tipo e estado) e `coolify_version_info`.

## O arquivo de configuração

As instâncias estão na exportação em `coolify_instances`:

```yaml
coolify_instances:
  homelab:
    url: http://192.0.2.10:8000
    secret:
      secret: coolify/homelab/token
```

Importar o arquivo mantém o token guardado; uma instância nova, ou movida para outro host, precisa do token como `secret: 1|abc…` no arquivo.

## Pela API

`POST /api/v1/coolify/test` (mesmo corpo de `POST /api/v1/coolify/instances`: `name`, `url`, `secret`, opcionalmente `tls_fingerprint`) responde `422 coolify_tls_unknown` com a impressão digital a confirmar, `422 coolify_token_refused` ou `422 coolify_unreachable`. `GET /api/v1/coolify/instances/homelab` mostra o estado do leitor. Toda alteração está no registro de auditoria, por `coolify:homelab`.

## Testando sem um Coolify

`go run ./bench/coolifysim -listen 127.0.0.1:18000 -control 127.0.0.1:18001` serve um Coolify simulado (ele imprime o token). `POST /scenario?name=app-exits` no endereço de controle muda o que ele informa: `healthy`, `app-exits`, `server-unreachable`, `api-down`, `unauthorized`. Aceita só `GET` e recusa qualquer outro método.
