<div align="center">

<img src="docs/images/banner.svg" alt="Epiak" width="720">

**Monitoramento de servidores, redes e serviços que explica o que quebrou, em um binário que cabe num Raspberry Pi.**

[![Licença: Apache-2.0](https://img.shields.io/badge/licen%C3%A7a-Apache--2.0-blue.svg)](LICENSE)
[![Versão](https://img.shields.io/github/v/release/rbferreira/epiak)](https://github.com/rbferreira/epiak/releases)
[![Go](https://img.shields.io/badge/go-1.27-00ADD8.svg)](go.mod)

[English](README.md) | Português (Brasil)

</div>

![Visão geral do Epiak: hosts, checagens e incidentes abertos numa tela](docs/images/overview.png)

Epiak (do tupi antigo *epîak*, "ver, olhar") observa hosts, serviços e a rede, abre um incidente por
queda em vez de um alerta por sintoma, e lembra como a última foi resolvida. Ele busca o meio-termo
entre os sistemas grandes (Zabbix, Prometheus, Checkmk) e os pequenos (Beszel, Uptime Kuma): a
profundidade dos primeiros, o peso e a simplicidade dos segundos.

## Por que o Epiak

**Um binário, seguro desde o primeiro start.** O servidor é um único binário Linux estático, com a
interface web, o banco de séries temporais e o banco de configuração dentro. Ele serve HTTPS desde o
primeiro start (certificado autoassinado até você dar outro), e o perfil de referência para 50 hosts
é 1 vCPU e 512 MB de memória.

**Lê o que você já tem.** Leitores nativos, somente leitura, para Proxmox VE e Coolify; Windows pelo
`windows_exporter`; qualquer exporter no formato Prometheus; e plugins WebAssembly em sandbox para
outras fontes (o UniFi é um deles). A API de consulta é compatível com o Prometheus: o Grafana conecta
sem plugin.

**Descobre e desenha o mapa.** Descoberta de rede nas faixas que você registra, mapa de rede por
sub-rede, dependências derivadas sozinhas (convidados dependem do nó, serviços do host) e um incidente
por queda, listando tudo o que ela derrubou.

**Lembra.** Quando um incidente se resolve, o Epiak escreve um rascunho do que aconteceu; uma pessoa
acrescenta a causa e a correção, e na próxima falha daquele objeto aparece "da última vez, isto
resolveu". A causa provável é proposta por regras, sem IA. Opcionalmente, um modelo à sua escolha (um
local, pelo Ollama, serve) escreve resumos e uma segunda causa provável, cujas afirmações citam os
fatos em que se apoiam, e um servidor MCP deixa assistentes lerem o mesmo contexto. Com o plugin
Epibot você também pergunta com as suas palavras e deixa um agente olhar dentro de um host a que
você deu acesso: ele só roda o que as regras do próprio Epiak chamam de leitura, e um conserto é um
plano que espera o seu sim ([Epibot](docs/guide/pt-BR/epibot.md)).

**Cinco anos de histórico em pouco disco.** O detalhe some em degraus conforme os dados envelhecem;
mínimos, máximos e contagens de disponibilidade continuam exatos. No benchmark da
[ADR-0011](docs/decisions/0011-set-the-resource-budget.md), 500 hosts com o pacote Essencial ocupam
cerca de 16,5 GB em cinco anos. A interface é em inglês e português do Brasil.

## O que ele não é

- **Contêineres são observados, não gerenciados.** O agente lê os contêineres Docker do host
  (estado, reinícios, saídas, uso, com tela, gráficos e incidentes), mas o Epiak não inicia, para nem
  reinicia nenhum, não guarda logs de contêiner, e lê o Podman com root com limites conhecidos e os
  motores sem root não lê ([contêineres Docker](docs/guide/pt-BR/docker.md)).
- **Não é um coletor de logs.** Guarda métricas, resultados de checagens e incidentes, não logs.
- **O agente é só para Linux e roda como root.** Máquinas Windows são lidas pelo `windows_exporter`,
  sem agente e sem ações. Um agente sem privilégios está planejado.
- **As checagens saem do servidor e dos agentes que você permitir.** Uma checagem de rede também
  pode rodar a partir dos agentes dos hosts cujo `/etc/epiak/vantage.yaml` permita, combinada por
  uma regra (fora do ar quando todos falham, ou quando qualquer um falha). Não há uma frota de
  sondas pelo mundo: os pontos de vista são os seus próprios hosts. (Hosts que você nomeia podem
  representar "a rede está boa", e assim uma queda de rede não abre um incidente por serviço.)
- **Não é um serviço hospedado.** Você o executa, na sua máquina.
- **Não é alta disponibilidade.** Um servidor, com backups e um jeito de restaurar ou mudar de máquina.

## Experimente em dois minutos

`epiak demo` sobe o servidor de verdade sobre um homelab inventado, com meses de histórico. Nada é
instalado e nada sai da máquina ([detalhes](docs/guide/pt-BR/demo.md)).

```sh
# Baixe epiak-linux-amd64 (ou -arm64) da última versão e então:
chmod +x epiak-linux-amd64
./epiak-linux-amd64 demo          # mostra http://127.0.0.1:8080 e uma senha, uma vez
```

## Instalação

Os arquivos prontos estão na [página de versões](https://github.com/rbferreira/epiak/releases): o
servidor e os agentes para Linux (amd64 e arm64), com `SHA256SUMS`. Também há uma imagem de contêiner.

```sh
# Contêiner: defina as duas senhas (12+ caracteres). Os dados ficam no volume.
docker run -d --name epiak --restart unless-stopped -p 8443:8443 \
  -e EPIAK_ADMIN_PASSWORD='escolha-uma-senha-longa' \
  -e EPIAK_BACKUP_PASSWORD='outra-senha-longa' \
  -v epiak-data:/var/lib/epiak \
  --sysctl net.ipv4.ping_group_range="0 65534" --cap-drop ALL --cap-add NET_RAW \
  ghcr.io/rbferreira/epiak:v0.2.3
# depois abra https://<esta máquina>:8443 e entre como admin
```

```sh
# Binário: servidor e agentes da arquitetura da máquina, da versão v0.2.3
sudo install -d /var/lib/epiak/agents
sudo cp epiak-agent-linux-* /var/lib/epiak/agents/
sudo env EPIAK_ADMIN_PASSWORD='…' EPIAK_BACKUP_PASSWORD='…' ./epiak-linux-amd64 --data-dir /var/lib/epiak
```

Para compilar do código-fonte (Go 1.27.4 e Node 22): `make ui && make release VERSION=v0.1.0`, ou
`docker compose up -d --build` depois de `cp .env.example .env`.

O [guia de instalação](docs/guide/pt-BR/install.md) cobre máquina física, VM, LXC, Docker e Coolify, a
unidade de serviço, o primeiro acesso, a instalação dos agentes e a atualização. Para um assistente de
IA fazer tudo, entregue a ele o [INSTALL-WITH-AI.md](INSTALL-WITH-AI.md) (em inglês).

## O que você recebe

### Incidentes que dizem o que houve e o que funcionou da última vez

Um incidente por queda, uma conversa por incidente (Telegram, e-mail, ntfy, Discord, Slack ou
webhook assinado), oscilação reunida num único incidente "instável", lembretes até alguém dizer
"Atuar", janelas de manutenção, escalonamento, roteamento e escalas de plantão. O horário de silêncio
de um canal segura à noite os avisos menos urgentes. Cada incidente mostra a linha do tempo, a causa
provável e a correção que funcionou antes; assumi-lo inicia um acompanhamento, sem modelo, que diz se
a correção se manteve.

![Um incidente aberto com a causa provável e a última correção](docs/images/incident.png)

### Hosts, com o histórico que você quiser guardar

Páginas de host com gráficos de um minuto a cinco anos, as métricas que os pacotes guardam, histórico
de presença, latência e previsão de disco cheio, mostrada só quando o problema está perto. Fixe
gráficos, escreva PromQL no Explore, ou deixe o Epiak transformar uma pergunta em consulta para você
revisar.

O agente também lê os contêineres Docker ou Podman do host (estado, reinícios, saídas, uso, com tela e
incidentes próprios), uma lista de saúde (atualizações e reinício pendentes, swap, relógio, como o
último desligamento terminou, falhas do kernel) e as portas em escuta e o firewall: uma porta nova
que o servidor consegue alcançar abre um incidente até alguém aceitá-la.

![Contêineres, uma visão de Hosts: todos os contêineres de todos os hosts, o que precisa de alguém primeiro](docs/images/containers.png)

![A página de um host: verificações de saúde, portas em escuta e firewall, contêineres e gráficos](docs/images/host.png)

### Descoberta e mapa de rede

Registre uma faixa e o Epiak a varre sem root (ICMP, TCP, mDNS, NetBIOS, DNS reverso), também de forma
passiva e a partir de agentes em outros segmentos. A lista de Encontrados identifica dispositivos
(fabricante, tipo, nome), sugere checagens e um pacote, e junta num só objeto o que várias fontes
viram. O mapa mostra hosts e dispositivos encontrados por sub-rede, em árvore e radial.

![O mapa de rede de uma sub-rede](docs/images/network-map.png)

![A lista de Encontrados: dispositivos para monitorar, com o que o Epiak sugere](docs/images/discovery.png)

### Uma lista para tudo

Hosts, checagens e objetos numa lista que você busca, filtra por rótulo, salva como visão e sobre a
qual age em vários de uma vez (desativar, remover).

![A lista de hosts](docs/images/hosts.png)

### Insights

Como os incidentes se comportaram em relação ao período anterior: tempo para recuperar, tempo para
assumir, com que frequência uma correção não segurou, ruído evitado e sugestões de ajuste tiradas do
seu próprio histórico. Um relatório de saúde e uma verificação semanal podem ser enviados em horário
marcado.

![A tela de Insights](docs/images/insights.png)

### Uma base de conhecimento presa ao que é monitorado

Notas, runbooks e links ficam presos a objetos, rótulos e ao grafo de dependências, de modo que o
runbook de todo host `role=db` chega aos incidentes certos. Os rascunhos são escritos por você; o
conhecimento confirmado é sempre escrito por uma pessoa.

![A base de conhecimento](docs/images/knowledge.png)

### Páginas de status, o celular e a parede

Uma página de status pública mostra só os objetos escolhidos, com os nomes que você digitou e uma
faixa de 90 dias. O fluxo de incidente foi desenhado para o celular e instala como aplicativo; o modo
painel serve uma TV.

![Uma página de status pública](docs/images/status-page.png)

![Um incidente no celular](docs/images/phone-incident.png)

### E também

Checagens de ping, TCP, DNS, HTTP(S) (com expectativa sobre um valor JSON), certificado e velocidade
da internet, experimentadas com **Testar** antes de salvar e, se você permitir, executadas também
pelos agentes; checagens locais e ações
nos hosts (com verificação após a ação e diagnósticos somente leitura); regras de alerta em PromQL e
teste retroativo de limites; backups cifrados, destinos externos (compatíveis com S3 e SFTP),
restauração e mudança para outra máquina; toda a configuração em YAML; usuários, papéis, tokens de
API e log de auditoria; remote-write do Prometheus; um sinal de vida externo.

## Arquitetura

```mermaid
flowchart LR
  subgraph Server["epiak (um binário estático)"]
    UI["Interface web"]
    API["REST, API de consulta compatível com Prometheus, MCP"]
    TSDB[("Banco de séries temporais")]
    SQL[("SQLite: configuração, incidentes, conhecimento")]
    Eng["Checagens, motor de incidentes, descoberta"]
    Host["Host de plugins (sandbox wazero)"]
  end
  Agents["Agentes Linux"] -- "mTLS, só saída" --> Server
  Exp["Exporters Prometheus, windows_exporter"] --> Server
  Rd["Leitores Proxmox VE, Coolify"] --> Server
  Plug["Plugins WebAssembly, como o UniFi"] --> Host
  Server --> Notif["Telegram, e-mail, ntfy, Discord, Slack, webhooks"]
  Graf["Grafana, clientes PromQL"] --> API
  Ast["Assistentes de IA (MCP)"] --> API
```

## Orçamento de recursos

Medido a cada versão e publicado na [ADR-0011](docs/decisions/0011-set-the-resource-budget.md). Os dois
perfis usam os padrões: checagens a cada 30 s, coleta a cada 60 s, dados brutos por 15 dias, cinco anos
no total.

| Perfil | Monitorado | Máquina do servidor | Limite de memória (pico) | Disco em cinco anos (com backups) |
|---|---|---|---|---|
| Pequeno | 50 hosts, pacote Essencial | 1 vCPU, 512 MB, 8 GB de disco | 384 MiB | 6 GB |
| Padrão | 500 hosts, pacote Essencial | 2 vCPUs, 2 GB, 40 GB de disco | 1,5 GiB | 30 GB |

O agente Linux usa cerca de 19 MB de memória e seu binário tem 14,7 MB.

## Segurança em resumo

- HTTPS desde o primeiro start; os agentes se autenticam com TLS mútuo e só abrem conexões de saída.
- Senhas guardadas com Argon2; papéis e tokens de API; log de auditoria de acessos e mudanças.
- Segredos (senhas de canais, tokens) ficam cifrados e nunca são mostrados de novo; os backups são
  cifrados.
- Plugins rodam em sandbox WebAssembly e precisam de aprovação para os hosts que acessam.
- O texto que vem dos hosts monitorados é cercado como dado antes de chegar a um modelo ou cliente MCP.
  A IA fica desligada até um administrador escolher um provedor.
- Login em duas etapas com app autenticador (exigido dos administradores numa instalação nova),
  lista de sessões, e a senha pedida de novo antes de mudanças sensíveis.
- O agente roda como root nesta versão (veja [O que ele não é](#o-que-ele-não-é)).

Para relatar uma vulnerabilidade, siga o [SECURITY.md](SECURITY.md).

## Documentação

| Tema | English | Português (Brasil) |
|---|---|---|
| Índice de todos os guias | [docs/README.md](docs/README.md) | [docs/README.md](docs/README.md) |
| A interface web | [ui](docs/guide/ui.md) | [ui](docs/guide/pt-BR/ui.md) |
| Instalar e iniciar | [install](docs/guide/install.md) | [instalação](docs/guide/pt-BR/install.md) |
| Contas, duas etapas e sessões | [accounts](docs/guide/accounts.md) | [contas](docs/guide/pt-BR/accounts.md) |
| Coleta de métricas, Grafana | [collecting](docs/guide/collecting.md) | [coleta](docs/guide/pt-BR/collecting.md) |
| Checagens | [checks](docs/guide/checks.md) | [checagens](docs/guide/pt-BR/checks.md) |
| Incidentes e notificações | [incidents](docs/guide/incidents.md) | [incidentes](docs/guide/pt-BR/incidents.md) |
| Proxmox VE e pacotes | [packages](docs/guide/packages.md) | [pacotes](docs/guide/pt-BR/packages.md) |
| Coolify | [coolify](docs/guide/coolify.md) | [coolify](docs/guide/pt-BR/coolify.md) |
| Contêineres Docker | [docker](docs/guide/docker.md) | [contêineres](docs/guide/pt-BR/docker.md) |
| Windows | [windows](docs/guide/windows.md) | [windows](docs/guide/pt-BR/windows.md) |
| Descoberta de rede | [discovery](docs/guide/discovery.md) | [descoberta](docs/guide/pt-BR/discovery.md) |
| Plugins | [plugins](docs/guide/plugins.md), [writing one](docs/plugins/guide.md) | [plugins](docs/guide/pt-BR/plugins.md), [escrever um](docs/plugins/pt-BR/guide.md) |
| Causa provável, IA e MCP | [ai](docs/guide/ai.md) | [ia](docs/guide/pt-BR/ai.md) |
| Backups e mudança de máquina | [backups](docs/guide/backups.md) | [backups](docs/guide/pt-BR/backups.md) |
| Decisões de arquitetura | [docs/decisions](docs/decisions/) (inglês) | |
| Linguagem visual | [DESIGN.md](docs/design/DESIGN.md) (inglês) | |

## Como é feito

Nada é construído antes de ser escrito: uma [constituição](.specify/memory/constitution.md) com
princípios que nenhuma decisão pode violar, [registros de decisão de arquitetura](docs/decisions/) para
cada escolha estrutural e uma [especificação](specs/) para cada funcionalidade, escrita antes do
código. As [ideias que distinguem o Epiak](docs/what-makes-epiak-different.md) e o que ainda está em
aberto são acompanhadas às claras.

## Licença

Apache License 2.0. Veja [LICENSE](LICENSE) e [NOTICE](NOTICE).
