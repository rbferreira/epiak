<div align="center">

<img src="docs/images/banner.pt-BR.svg" alt="Epiak: monitoramento que explica o que quebrou" width="720">

**Ele diz o que quebrou, o que caiu junto e o que resolveu da última vez.**<br>
Um binário só, na sua própria máquina. Cabe num Raspberry Pi.

[![Licença: Apache-2.0](https://img.shields.io/badge/licen%C3%A7a-Apache--2.0-blue.svg)](LICENSE)
[![Versão](https://img.shields.io/github/v/release/rbferreira/epiak?label=vers%C3%A3o)](https://github.com/rbferreira/epiak/releases)
[![Go](https://img.shields.io/badge/go-1.27-00ADD8.svg)](go.mod)

[English](README.md) · **Português** · [Site](https://epiak-project.rafalab.dev/pt/) · [Docs](docs/README.md)

</div>

![Visão geral do Epiak: hosts, checagens e incidentes abertos numa tela](docs/images/overview.png)

O Epiak (do tupi antigo *epîak*, "ver, olhar") é um monitoramento de código aberto para um homelab
ou uma infraestrutura de médio porte. Ele monitora máquinas Linux e Windows, Proxmox VE, Docker,
Coolify, a sua rede e tudo o que fala Prometheus, e parte de uma ideia: **um incidente por queda, e
não um alerta por sintoma**. Ele busca o meio-termo entre os sistemas grandes (Zabbix, Prometheus,
Checkmk) e os pequenos (Beszel, Uptime Kuma): a profundidade dos primeiros, com a leveza e a
simplicidade dos segundos.

## Uma queda, uma mensagem

Um hipervisor reinicia de madrugada. Na maioria dos monitoramentos, o seu celular recebe um alerta
para cada VM que roda nele, para cada serviço dessas VMs e para cada certificado atrás deles, e fica
por sua conta descobrir qual alerta é a causa e quais são só eco.

O Epiak sabe o que depende do quê. O agente dele no nó avisa que a máquina vai reiniciar, e você
recebe uma linha:

> 🔄 O host pve1 reiniciou: ficou fora das 10:21 às 10:25 (4 min). Com ele, reiniciaram web1, db1, cache1, app1, app2 e mais 3.

Quando o nó não volta, um incidente só diz o que está fora do ar e o que foi junto:

> 🔴 O host pve1 está fora do ar · +2 afetados<br>
> sem resposta ao ping<br>
> Também afetados: guest-a, guest-b

E quando o Epiak já viu aquele problema, a mensagem chega com a resposta:

> 🟠 A checagem http de web-01 está falhando<br>
> HTTP 503, esperado 200-299<br>
> Causa provável: db-01, de que ele depende, abriu o incidente #41 2 min antes (conexão recusada)<br>
> Da última vez: reiniciou o nginx

A causa vem de regras, sem IA. A correção é a que uma pessoa confirmou da última vez.

## Experimente em dois minutos

Um comando sobe o servidor de verdade num homelab inventado, com três meses de histórico (Linux,
amd64 ou arm64):

```sh
curl -fsSL https://epiak-project.rafalab.dev/demo.sh | sh
```

O [script](https://epiak-project.rafalab.dev/demo.sh) baixa a última versão, confere o arquivo com
o `SHA256SUMS` dela e roda `epiak demo`, que mostra um endereço em `127.0.0.1` e uma senha, uma vez
só. Nada é instalado: Ctrl+C encerra a demonstração e apaga a pasta dela
([detalhes](docs/guide/pt-BR/demo.md)).

## O que você recebe

Na ordem em que você vai encontrar: ligar o que você já tem, ser avisado quando quebra, descobrir
por quê, olhar para trás e manter tudo seguro.

### Ele lê o que você já tem

- **Agente Linux** (amd64 e arm64, systemd ou OpenRC): métricas, serviços com falha, contêineres
  Docker e Podman, portas abertas e firewall, atualizações e reinícios pendentes. Ele só faz
  conexões de saída, com TLS mútuo.
- **Proxmox VE e Coolify**, lidos de forma nativa e somente leitura. Windows pelo
  `windows_exporter`, e qualquer exporter do Prometheus ou remote write.
- **Checagens** feitas pelo servidor ou pelos seus próprios agentes: ping, TCP, DNS, HTTP(S) com um
  valor esperado num JSON, certificados e velocidade da internet.
- **Descoberta de rede e mapa.** Cadastre uma faixa de IPs e o Epiak varre sem precisar de root, dá
  nome ao que encontra, sugere checagens e desenha a rede como árvore de dependências ou por
  sub-rede.
- **Dependências que ele descobre sozinho.** Convidados dependem do nó, serviços dependem do host,
  uma checagem depende da máquina em que a conexão dela chega.
- **Plugins** numa sandbox WebAssembly para todo o resto (o do UniFi vem em toda versão), e uma API
  de consulta compatível com o Prometheus: o Grafana se conecta sem plugin.

<p align="center">
<img src="docs/images/network-map.png" alt="O mapa de rede: o que depende do quê e os dispositivos encontrados na rede"><br>
<sub>O mapa de rede: o que depende do quê, e o que foi encontrado na rede</sub>
</p>

### Alertas com os quais dá para conviver

- **Um incidente por queda**, com tudo o que ela derrubou listado nele, numa conversa só no
  Telegram, e-mail, ntfy, Discord, Slack ou num webhook assinado.
- **Um reinício é uma linha, não uma enxurrada**, quando o agente da máquina avisa. Uma máquina que
  passa a maior parte do tempo desligada (marcada como Sob demanda) não avisa nada.
- **Menos ruído.** Um vaivém vira um incidente "instável" só, e os lembretes param quando alguém
  clica em Atuar.
- **A pessoa certa, na hora certa.** Regras de roteamento, escala de plantão, escalonamento, horário
  de silêncio e janelas de manutenção (agora, uma vez, toda semana, todo mês ou por cron).

### Uma resposta, não só um alarme

- **Causa provável, por regras** que leem a linha do tempo e as dependências: uma mudança feita
  pouco antes, um host de que ele depende, uma métrica fora do normal. Quando as regras não acham
  nada, o Epiak não diz nada em vez de chutar.
- **"Da última vez, isto resolveu."** Quando um incidente importante termina, o Epiak escreve um
  rascunho do que aconteceu. Você completa a causa e a correção uma vez, e elas voltam na próxima
  falha daquele host ou daquela checagem.
- **Runbooks que acham o incidente certo.** Notas e runbooks ficam presos a hosts, rótulos e
  dependências: a nota sobre toda máquina `role=db` aparece na queda certa.
- **A correção segurou?** Assuma um incidente e o Epiak acompanha a mesma condição até ela se
  manter por um tempo, e avisa se quebrar de novo antes disso.

<p align="center">
<img src="docs/images/incident.png" alt="Um incidente: a causa provável pelas regras, a resposta de um modelo com as evidências e o acompanhamento da correção"><br>
<sub>Um incidente: a causa pelas regras, a segunda opinião de um modelo com as evidências e o acompanhamento da correção</sub>
</p>

### Histórico, relatórios e a TV da parede

- **Cinco anos de histórico em pouco disco.** Os dados perdem detalhe aos poucos conforme
  envelhecem; mínimos, máximos e contagens de disponibilidade continuam exatos, e um relatório do
  ano passado é tão exato quanto o de ontem.
- **Só o que vale guardar.** Um pacote por tipo de máquina coleta cerca de 100 séries por host
  Linux em vez de 350 ou mais, e mostra o disco que vai ocupar antes de você aplicar.
- **Relatórios de disponibilidade e SLA** por host ou por rótulo, em CSV ou PDF. O tempo em que o
  próprio Epiak ficou fora aparece como não medido, nunca como tempo no ar.
- **Insights tirados do seu histórico**: tempo para recuperar, correções que não seguraram, ruído
  evitado, e "disco cheio em uns 6 dias" só quando está perto.
- **Página de status, celular e TV.** Uma página de status pública com os nomes que você escolher,
  um fluxo de incidentes que instala como aplicativo no celular e um modo painel para a tela da
  parede.

### É seu, e você opera

- **Tudo se edita na tela**, e a configuração inteira também é um arquivo YAML.
- **Backups criptografados** com cópia externa (compatível com S3 ou SFTP), restauração e mudança de
  máquina.
- **Usuários, papéis, login em duas etapas, tokens de API e registro de auditoria.**
- **Português do Brasil e inglês**, três aparências, tema claro e escuro.

<p align="center"><a href="https://epiak-project.rafalab.dev/pt/#screens">Todas as telas, no tema claro e no escuro, estão no site</a></p>

## IA, se você quiser, e nunca pelas suas costas

O Epiak funciona sem IA nenhuma. Se você ligar, um modelo à sua escolha (pode ser um local, pelo
Ollama) escreve resumos e uma segunda causa provável, cujas afirmações citam os fatos em que se
apoiam; um servidor MCP deixa o seu assistente ler o mesmo contexto; e o plugin **Epibot** responde
perguntas, olha dentro de um host e propõe consertos ([Epibot](docs/guide/pt-BR/epibot.md)).

Uma ferramenta de monitoramento lê texto que qualquer pessoa numa máquina monitorada consegue
escrever: uma mensagem de erro, uma linha de log, um rótulo. Por isso o projeto parte do princípio
de que um modelo pode ser enganado, e põe as regras do próprio Epiak ou uma pessoa entre o modelo e
qualquer mudança:

- **O que o host diz é dado.** Motivo de falha, saída de checagem e de comando e rótulos de host são
  marcados como dado antes de um modelo ou um cliente MCP ler.
- **O modelo propõe, o Epiak decide.** O que o Epibot mudaria no seu monitoramento espera o seu sim
  num cartão que o Epiak monta a partir dos próprios objetos. Num host, as regras do Epiak
  classificam cada comando: o que só lê roda, um conserto espera uma pessoa, e o que destrói dados
  ou tranca alguém para fora não roda nunca, mesmo que alguém aprove.
- **Desligada até você mandar.** A IA fica desligada até um administrador escolher um provedor, e o
  Epibot só entra num host a que um administrador deu acesso, host por host.

Duas ressalvas, e as duas são escolha sua: um administrador pode deixar consertos seguros (reiniciar
um serviço, por exemplo) rodarem sozinhos num host, o que nunca é o padrão, e um assistente de fora
escreve pelo MCP se você der a ele um token liberado para escrita. Plantamos instruções num host
monitorado e rodamos quatro modelos contra elas, e nenhum obedeceu:
[o teste e os limites dele](docs/planted-text-test.md) (em inglês).

## Pequeno de propósito

O servidor é um binário estático só, com a interface web, o banco de séries temporais e o banco de
configuração dentro. Ele serve HTTPS desde a primeira execução.

| Perfil | Máquina do servidor | Limite de disco em cinco anos, com backups |
|---|---|---|
| **Pequeno**: 50 hosts | 1 vCPU, 512 MB, disco de 8 GB | 6 GB |
| **Padrão**: 500 hosts | 2 vCPUs, 2 GB, disco de 40 GB | 30 GB |

Os dois perfis usam o pacote Essencial e os padrões: checagens a cada 30 s, coleta a cada 60 s,
dados brutos por 15 dias, cinco anos no total. Os limites estão na
[ADR-0011](docs/decisions/0011-set-the-resource-budget.md), e um benchmark roda os dois perfis
contra eles a cada versão. O agente Linux é um arquivo de 17 MB que usa cerca de 20 MB de memória.

## O que ele não é

- **Não é um coletor de logs.** Guarda métricas, resultados de checagens e incidentes, não logs.
- **Não gerencia contêineres.** Ele monitora contêineres Docker e Podman (só com root), e não
  inicia, não para e não reinicia nenhum ([contêineres Docker](docs/guide/pt-BR/docker.md)).
- **Não é um serviço hospedado nem alta disponibilidade.** É um servidor que você roda, com backups
  e um jeito de restaurar ou mudar de máquina.
- **Não tem sondas pelo mundo.** As checagens rodam no servidor e nos agentes que você permitir:
  elas partem dos seus próprios hosts.
- **O agente é só para Linux e roda como root.** O Windows é lido pelo `windows_exporter`, sem
  agente e sem ações. Um agente sem privilégios está planejado.

## Instalação

```sh
# Contêiner: defina as duas senhas (12 caracteres ou mais). Os dados ficam no volume.
docker run -d --name epiak --restart unless-stopped -p 8443:8443 \
  -e EPIAK_ADMIN_PASSWORD='escolha-uma-senha-longa' \
  -e EPIAK_BACKUP_PASSWORD='outra-senha-longa' \
  -v epiak-data:/var/lib/epiak \
  --sysctl net.ipv4.ping_group_range="0 65534" --cap-drop ALL --cap-add NET_RAW \
  ghcr.io/rbferreira/epiak:latest
```

Depois abra `https://<esta máquina>:8443` e entre como `admin`; no primeiro acesso você configura o
login em duas etapas. O [guia de instalação](docs/guide/pt-BR/install.md) cobre máquina física, VM,
LXC, Docker Compose e Coolify, como rodar como serviço, a instalação dos agentes e a atualização.
Para um assistente de IA fazer tudo, entregue a ele o [INSTALL-WITH-AI.md](INSTALL-WITH-AI.md).

<details>
<summary>Pelo binário, ou a partir do código</summary>

Os arquivos prontos estão na [página de versões](https://github.com/rbferreira/epiak/releases): o
servidor e os agentes para Linux (amd64 e arm64), com o `SHA256SUMS` assinado
([como conferir uma versão](docs/guide/pt-BR/verify-release.md)).

```sh
# Depois de baixar o servidor e os agentes da arquitetura da máquina
chmod +x epiak-linux-amd64
sudo install -d /var/lib/epiak/agents
sudo cp epiak-agent-linux-* /var/lib/epiak/agents/
sudo env EPIAK_ADMIN_PASSWORD='…' EPIAK_BACKUP_PASSWORD='…' ./epiak-linux-amd64 --data-dir /var/lib/epiak
```

Esse é o começo mais rápido; o [guia de instalação](docs/guide/pt-BR/install.md) monta como serviço,
com usuário próprio. A partir do código (Go 1.27.5 e Node 22):
`make ui && make release VERSION=v0.0.0-local`, ou `docker compose up -d --build` depois de
`cp .env.example .env`.

</details>

## Segurança, em resumo

- HTTPS desde a primeira execução; os agentes se autenticam com TLS mútuo e só fazem conexões de
  saída.
- Login em duas etapas com aplicativo autenticador (exigido dos administradores numa instalação
  nova), lista de sessões e a senha pedida de novo antes de mudanças sensíveis.
- Senhas com hash Argon2; papéis e tokens de API; registro de auditoria de logins e mudanças.
- Segredos (senhas de canais, tokens) ficam criptografados e nunca são mostrados de novo; os backups
  são criptografados.
- Plugins rodam numa sandbox WebAssembly e precisam de aprovação para cada host que acessam.
- A IA fica desligada até um administrador escolher um provedor.
- O agente roda como root nesta versão.

Para relatar uma vulnerabilidade, siga o [SECURITY.md](SECURITY.md).

## Documentação

Todos os guias existem em português e em inglês; o [índice](docs/README.md) lista todos.

| Para fazer isto | Leia |
|---|---|
| Instalar, entrar, atualizar | [Instalação](docs/guide/pt-BR/install.md) · [Contas e duas etapas](docs/guide/pt-BR/accounts.md) |
| Se localizar nas telas | [Interface web](docs/guide/pt-BR/ui.md) |
| Monitorar máquinas | [Agente Linux](docs/guide/pt-BR/agent.md) · [Pacotes e Proxmox VE](docs/guide/pt-BR/packages.md) · [Coolify](docs/guide/pt-BR/coolify.md) · [Docker](docs/guide/pt-BR/docker.md) · [Windows](docs/guide/pt-BR/windows.md) |
| Monitorar serviços e a rede | [Checagens](docs/guide/pt-BR/checks.md) · [Descoberta de rede](docs/guide/pt-BR/discovery.md) · [Plugins](docs/guide/pt-BR/plugins.md) |
| Ser avisado, e só quando importa | [Incidentes e notificações](docs/guide/pt-BR/incidents.md) · [Manutenção e disponibilidade](docs/guide/pt-BR/maintenance-and-availability.md) |
| Usar IA | [Causa provável, IA e MCP](docs/guide/pt-BR/ai.md) · [Epibot](docs/guide/pt-BR/epibot.md) |
| Relatórios e páginas públicas | [Relatório de saúde](docs/guide/pt-BR/health-report.md) · [Páginas de status](docs/guide/pt-BR/status-pages.md) · [Coleta e Grafana](docs/guide/pt-BR/collecting.md) |
| Manter seguro | [Backups, restauração e mudança](docs/guide/pt-BR/backups.md) · [Configuração em arquivo](docs/guide/pt-BR/configuration-files.md) · [Retenção](docs/guide/pt-BR/history.md) |

## Como ele é construído

Nada é construído antes de ser escrito: uma [constituição](.specify/memory/constitution.md) de
princípios que nenhuma decisão pode violar, um
[registro de decisão de arquitetura](docs/decisions/) para cada escolha estrutural e uma
[especificação](specs/) para cada funcionalidade, escrita antes do código. As
[ideias que diferenciam o Epiak](docs/what-makes-epiak-different.md) e o
[backlog](docs/backlog.md) são públicos (em inglês).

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
  Agents["Agentes Linux"] -- "mTLS, só de saída" --> Server
  Exp["Exporters do Prometheus, windows_exporter"] --> Server
  Rd["Leitores de Proxmox VE e Coolify"] --> Server
  Plug["Plugins WebAssembly, como o do UniFi"] --> Host
  Server --> Notif["Telegram, e-mail, ntfy, Discord, Slack, webhooks"]
  Graf["Grafana, clientes PromQL"] --> API
  Ast["Assistentes de IA (MCP)"] --> API
```

## Licença

Licença Apache 2.0. Veja [LICENSE](LICENSE) e [NOTICE](NOTICE).
