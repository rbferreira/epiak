# Instalando e iniciando o Epiak

O Epiak é um binário estático único para Linux (amd64 ou arm64). Ele não requer servidor de banco de dados, broker nem cache: tudo fica no seu diretório de dados, e ele escuta na porta 8443 com HTTPS desde a primeira execução (com um certificado autoassinado até você dar outro).

Escolha o cenário que corresponde à sua máquina:

| Cenário | Vá para |
|---|---|
| Uma máquina Linux física ou uma máquina virtual | [Bare metal ou VM](#bare-metal-ou-vm) |
| Um contêiner Linux, por exemplo um CT do Proxmox | [LXC](#lxc) |
| Docker | [Docker e Compose](#docker-e-compose) |
| Um Coolify que você já tem, para testar o Epiak | [Coolify](#coolify) |

Qualquer que seja a escolha, o [primeiro login](#primeiro-login) e a [instalação do primeiro agente](#instalando-agentes) são iguais. Quer que um assistente de IA faça tudo isso por você? Entregue a ele o [INSTALL-WITH-AI.md](../../../INSTALL-WITH-AI.md).

## Obtendo o binário

Cada versão publica o servidor e os agentes para Linux (amd64 e arm64), com um arquivo `SHA256SUMS`, em <https://github.com/rbferreira/epiak/releases>. Baixe o servidor da sua máquina e confira com o `SHA256SUMS`. Para compilar a partir do código-fonte, você precisa de Go 1.27.4 e Node 22, em qualquer máquina (a compilação não precisa rodar onde o Epiak ficará):

```sh
git clone https://github.com/rbferreira/epiak.git && cd epiak
make ui
make release VERSION=v0.1.0
```

`make ui` compila a interface web para dentro do servidor; `make release` compila, para amd64 e arm64, o servidor (`bin/epiak-linux-amd64`, `bin/epiak-linux-arm64`) e os agentes (`bin/epiak-agent-linux-amd64`, `bin/epiak-agent-linux-arm64`), e embute no servidor os checksums dos agentes, de modo que um servidor entrega apenas os agentes da sua própria versão. Use o `VERSION` que preferir.

O servidor entrega o agente aos seus hosts a partir do **diretório de agentes**, `<data-dir>/agents` por padrão (`--agents-dir` o altera). Uma versão compilada tenta baixar os agentes que faltam das versões do projeto no GitHub, que ainda não existem; por isso, numa instalação a partir do código-fonte, **copie os dois arquivos de agente para o diretório de agentes** (os passos abaixo fazem isso). Enquanto um deles faltar, pedir um comando de instalação responde `agent_binaries_missing`. O Docker faz isso por você: a imagem já traz os agentes.

## Bare metal ou VM

Igual numa máquina física e numa máquina virtual: o binário mais um serviço systemd. Execute como root ou com `sudo`:

```sh
# o binário da arquitetura desta máquina (amd64 no exemplo), copiado de onde você compilou
install -m 0755 bin/epiak-linux-amd64 /usr/local/bin/epiak

useradd --system --home-dir /var/lib/epiak --shell /usr/sbin/nologin epiak
install -d -o epiak -g epiak /var/lib/epiak /var/lib/epiak/agents
install -m 0755 bin/epiak-agent-linux-amd64 bin/epiak-agent-linux-arm64 /var/lib/epiak/agents/

install -m 0600 /dev/null /etc/epiak.env
cat > /etc/epiak.env <<'EOF'
EPIAK_ADMIN_PASSWORD=escolha-pelo-menos-12-caracteres
EPIAK_BACKUP_PASSWORD=outra-com-pelo-menos-12-caracteres
EOF
```

Edite `/etc/epiak.env` e defina as duas senhas (veja [instalação não supervisionada](#instalação-não-supervisionada)); depois, a unit:

```ini
# /etc/systemd/system/epiak.service
[Unit]
Description=Epiak monitoring
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/epiak --data-dir /var/lib/epiak
EnvironmentFile=/etc/epiak.env
Restart=on-failure
User=epiak
# Permite que as checagens de ping abram sockets ICMP (veja as observações do LXC)
AmbientCapabilities=CAP_NET_RAW

[Install]
WantedBy=multi-user.target
```

```sh
systemctl daemon-reload
systemctl enable --now epiak
journalctl -u epiak -n 20          # o log mostra a impressão digital do certificado
curl -sk -o /dev/null -w '%{http_code}\n' https://localhost:8443/   # 200
```

O Epiak para de forma limpa ao receber `SIGTERM` e registra se a parada anterior foi limpa; `GET
/api/v1/status` informa esse status. Libere a porta 8443 no firewall da máquina para as pessoas e os hosts que precisam dela.

## LXC

Um contêiner (um CT do Proxmox, LXD...) executa o mesmo binário e a mesma unit de uma máquina virtual: siga [Bare metal ou VM](#bare-metal-ou-vm) dentro do contêiner. Um CT pequeno basta; dê a ele o disco que o histórico exige (veja [history.md](history.md)). Observações:

- **Checagens de ping.** O Epiak usa sockets ICMP sem privilégio, que exigem o grupo do contêiner em `net.ipv4.ping_group_range` do kernel, ou um socket raw (root, ou `CAP_NET_RAW` como na unit acima). A maioria dos templates permite uma das duas. Se as checagens de ping responderem "ping is not allowed for this user", defina `sysctl -w net.ipv4.ping_group_range="0 65534"` dentro do contêiner (privilegiado ou não: o valor é do namespace de rede do contêiner) e grave-o em `/etc/sysctl.d/`. Um CT do Proxmox costuma começar com `65534 65534`, que não permite ninguém.
- **O agente num LXC enxerga o contêiner**, não o host: CPU, memória e disco são a visão do contêiner. Para observar o host Proxmox e seus convidados, use o [leitor do Proxmox](packages.md) em vez de um agente dentro de cada CT.
- Faça o backup do CT como de costume, além dos [backups](backups.md) do próprio Epiak.
- Os outros hosts alcançam o Epiak no endereço do CT, na porta 8443; o firewall do CT e a rede precisam permitir.

## Docker e Compose

O repositório tem um `Dockerfile` e um `docker-compose.yaml`. A imagem compila a interface web, o servidor e os dois agentes a partir do código-fonte e executa o servidor como usuário não root, sem shell dentro.

```sh
git clone https://github.com/rbferreira/epiak.git && cd epiak
cp .env.example .env        # defina EPIAK_ADMIN_PASSWORD e EPIAK_BACKUP_PASSWORD, 12+ caracteres cada
docker compose up -d --build
docker compose logs epiak   # a impressão digital do certificado
```

Abra `https://<esta máquina>:8443/` e faça login como `admin` com `EPIAK_ADMIN_PASSWORD`. Sem os valores no `.env`, o Compose se recusa a iniciar: não existe senha padrão.

- Os dados ficam no volume nomeado `epiak-data` (em `/var/lib/epiak` no contêiner). Faça backup dele como de qualquer volume e mantenha também os [backups](backups.md) do Epiak. Se você montar um diretório do host, ele precisa ser gravável pelo usuário de id 65532.
- A imagem traz os agentes em `/usr/share/epiak/agents` (`EPIAK_AGENTS_DIR`), então os comandos de instalação funcionam de imediato.
- O `docker-compose.yaml` publica a 8443 e define `net.ipv4.ping_group_range` para que as checagens de ping funcionem sem privilégios extras.
- Para informar uma versão: `docker build --build-arg VERSION=v0.1.0 -t epiak:v0.1.0 .`
- A imagem não tem shell, `curl` nem `wget`; o health check dela é o próprio binário (`epiak healthcheck`, declarado no Dockerfile e no compose), e o `docker ps` mostra o resultado. Ele pergunta `GET /healthz`, que responde `200 ok` só enquanto o motor de incidentes roda e o banco lê, e `503` com o motivo do contrário (o `docker inspect` mostra). Qualquer outra sonda pode perguntar o mesmo caminho, sem login: `curl -sk https://<host>:8443/healthz` imprime `ok`.
- O ping funciona pelo `sysctls` do compose ou pelo `cap_add: NET_RAW`; basta um dos dois.
- O compose limita o log do contêiner a três arquivos de 10 MB (`logging`); sem isso o Docker guarda todas as linhas até o contêiner ser removido.
- O contêiner mantém só a `NET_RAW` das capacidades padrão do Docker (`cap_drop: ALL`) e a imagem dele é somente leitura (`read_only: true`): o Epiak escreve no volume, e em `/tmp`, em memória, onde o SQLite põe o que não cabe mais no cache dele. Sem esse `tmpfs`, um backup sem histórico falha com `db: vacuum: disk I/O error`.
- A rede do Docker fica entre o Epiak e seus hosts: os agentes alcançam a porta 8443 publicada no host Docker, então use o endereço desse host como [endereço do agente](#instalando-agentes). As checagens que o Epiak faz a partir do servidor (ping, TCP, HTTP) saem de dentro da rede do contêiner, que alcança a sua LAN pelo NAT do host.

## Coolify

> **Para testar o Epiak.** Esta receita foi escrita a partir do comportamento documentado do Coolify e ainda não foi executada de ponta a ponta: se algum passo for diferente na sua versão, confie nas telas do Coolify mais do que neste texto.

O Epiak precisa que a porta 8443 seja alcançável **diretamente**: os hosts com o agente falam TLS mútuo com ela, com chave fixada, e o proxy do Coolify (Traefik) termina o TLS, o que cortaria o certificado do agente. Por isso, para um teste, não dê um domínio ao serviço: publique a porta e use o endereço do servidor do Coolify.

1. No Coolify, **Project → New resource → Public/Private Repository** (um repositório privado precisa de um GitHub App ou de uma deploy key). Escolha a branch `main` e o build pack **Docker Compose**, com o arquivo `/docker-compose.yaml`.
2. Em **Environment variables**, defina `EPIAK_ADMIN_PASSWORD` e `EPIAK_BACKUP_PASSWORD` (12+ caracteres cada; marque como secretas).
3. Deixe o **domínio** do serviço `epiak` vazio. O `ports: "8443:8443"` do `docker-compose.yaml` publica a porta no servidor do Coolify.
4. O compose declara o **health check** (`epiak healthcheck`), e o Coolify o mostra. Deixe desligado o health check HTTP do próprio Coolify: ele exige `curl` na imagem, que não tem.
5. Libere a porta 8443 no firewall do servidor do Coolify, faça o deploy e abra `https://<endereço do servidor do Coolify>:8443/`. Aceite o certificado autoassinado uma vez.
6. Em **Ajustes → Servidor**, defina o endereço do agente como `https://<endereço do servidor do Coolify>:8443` antes de [instalar agentes](#instalando-agentes).

Os dados ficam no volume `epiak-data` do compose; mantenha os backups de volume do Coolify e os [backups](backups.md) do Epiak, se você ficar com esta instalação. Um domínio próprio com certificado do Coolify exigiria TLS passthrough para a porta 8443 no Traefik (para que o certificado do agente chegue); o mais simples `EPIAK_INSECURE_HTTP=true` atrás do proxy serve só a interface web e deixa os agentes sem porta, então não serve a esta receita. Nenhum dos dois foi verificado.

## Primeiro login

Abra `https://<server>:8443/`. O navegador alertará uma vez sobre o certificado autoassinado; compare a impressão digital exibida com a do log e continue. O log mostra o certificado em uso:

```json
{"msg":"serving HTTPS","listen":":8443","self_signed":true,"fingerprint_sha256":"3F:A1:…","public_key_pin":"sha256//…"}
```

Sem as senhas da [instalação não supervisionada](#instalação-não-supervisionada), o Epiak cria uma **senha de uso único** aleatória para `admin` e a escreve uma vez no log, numa linha como `first start: log in as admin with the one-time password XXXXXXXXXXXXXXXXXXXXXXXXXX and choose your own` (`journalctl -u epiak`, ou `docker compose logs epiak`). Não existe senha padrão: ninguém que chegue à porta antes de você consegue tomar a instalação. Faça login com ela; o Epiak não permite nenhuma outra ação, nem restaurar um backup, até você escolher uma nova senha, com pelo menos 12 caracteres. Se o log se perder, reinicie o Epiak: enquanto a senha não for trocada, cada inicialização escreve uma nova senha de uso único e a anterior deixa de valer. Em seguida, ele mostra a **senha de backup automático uma única vez**: salve-a em algum local fora deste servidor. Sem ela, os backups automáticos não poderão ser abertos se o servidor for perdido. Consulte [backups.md](backups.md).

A senha de uso único vai para o próprio log do Epiak de propósito (no Docker e no Coolify é o único lugar onde você consegue lê-la); então, até você trocá-la, **quem consegue ler esse log consegue tomar a instalação**: o grupo `adm` ou `systemd-journal` no journald, o grupo `docker`, ou um coletor que copia o log para outro lugar. Se o log sai da máquina, ou pessoas em quem você não confia conseguem lê-lo, use a [instalação não supervisionada](#instalação-não-supervisionada), ou entre e troque a senha antes de o log ser enviado a qualquer lugar.

**Login em duas etapas.** Uma instalação nova exige dos administradores: logo depois da senha (e da troca dela), o Epiak pede para configurar com um app autenticador no celular, e mostra códigos de recuperação uma única vez. Tenha o celular à mão. Instalações não supervisionadas pedem o mesmo no primeiro login pelo navegador. Para começar sem a exigência (uma instalação de teste por script), defina `EPIAK_TWO_FACTOR=off` antes da primeira inicialização; ela é lida só quando o banco é criado. Veja [accounts.md](accounts.md), que também explica como recuperar um celular perdido (`epiak reset-two-factor`).

## Instalação não supervisionada

Passe as senhas via variáveis de ambiente; nenhuma alteração forçada é aplicada e nenhuma senha de uso único é criada:

```sh
EPIAK_ADMIN_PASSWORD='…' EPIAK_BACKUP_PASSWORD='…' ./epiak --data-dir /var/lib/epiak
```

As duas precisam de pelo menos 12 caracteres. Prefira variáveis de ambiente às flags `--admin-password` e `--backup-password`: outros usuários da máquina podem ler as flags de um processo. Guarde a senha de backup fora da máquina.

## Instalando agentes

Na página do host, **Obter comando de instalação** dá um comando de uma linha para colar no host monitorado (veja [agent.md](agent.md)). O agente fala com a porta 8443 do Epiak diretamente, com TLS mútuo, então o endereço desse comando precisa ser alcançável pelo host e mostrar o certificado do próprio Epiak:

- Se as pessoas abrem o Epiak nesse mesmo endereço (`https://<server>:8443`), não há nada a fazer.
- Se o Epiak está atrás de um proxy que termina TLS, ou se o Docker ou o Coolify escondem o endereço real, defina o **endereço do agente** (`agent_url`) em *Ajustes → Servidor*, ou:

  ```sh
  curl -k -X PATCH https://<server>:8443/api/v1/settings \
    -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
    -d '{"agent_url": "https://<endereço que os agentes alcançam>:8443"}'
  ```

  O endereço público (`public_url`) serve só para os links das notificações. Veja [agent.md](agent.md) para o sintoma `curl: (90)`.

## Atualizando

1. Copie o diretório de dados (ou faça um [backup manual](backups.md)) antes de começar. No Docker: `docker run --rm -v epiak_epiak-data:/d -v "$PWD":/b busybox tar czf /b/epiak-data.tgz -C /d .` (o volume leva o nome do projeto do Compose; `docker volume ls` mostra qual é).
2. Troque o binário (ou recompile a imagem: `git pull && docker compose up -d --build`; no caso do binário, compile a nova versão, substitua `/usr/local/bin/epiak` e os arquivos em `<data-dir>/agents`) e reinicie.
3. Na primeira execução de uma versão mais nova, o Epiak migra o banco de dados e, antes, guarda uma cópia dele (`epiak-pre-migration-…` em `backups/`, criptografada com a senha de backup). Um binário iniciado sobre um banco de uma versão mais nova se recusa a iniciar; volte à cópia que você fez.
4. Os agentes já instalados continuam funcionando; para atualizar um, instale-o de novo com um novo comando.

## Executando como um serviço

A unit do systemd está em [Bare metal ou VM](#bare-metal-ou-vm). Parar o serviço envia `SIGTERM`; o Epiak termina o que está gravando e sai.

## Configurações iniciais

Estas são as únicas configurações fora do banco de dados (todo o restante está na API):

| Flag | Ambiente | Padrão |
|---|---|---|
| `--data-dir` | `EPIAK_DATA_DIR` | `/var/lib/epiak` |
| `--listen` | `EPIAK_LISTEN` | `:8443` |
| `--admin-password` | `EPIAK_ADMIN_PASSWORD` | nenhum: uma senha de uso único no log, a trocar no primeiro login |
| `--backup-password` | `EPIAK_BACKUP_PASSWORD` | gerado, exibido uma vez |
| `--two-factor` | `EPIAK_TWO_FACTOR` | `admins`; `everyone` ou `off`, lida só quando o banco é criado ([accounts.md](accounts.md)) |
| `--reauth-window` | `EPIAK_REAUTH_WINDOW` | `10m`; só menor, no mínimo `10s` ([accounts.md](accounts.md)) |
| `--insecure-http` | `EPIAK_INSECURE_HTTP=true` | desativado |
| `--agents-dir` | `EPIAK_AGENTS_DIR` | `<data-dir>/agents` |
| `--trusted-proxies` | `EPIAK_TRUSTED_PROXIES` | nenhum: veja [Atrás de um proxy reverso](#atrás-de-um-proxy-reverso) |

## Certificados

Para usar seu próprio certificado, envie-o em **Ajustes → Certificado TLS**, conectado como administrador; a alteração entra em vigor sem reinicialização. Um par inválido, expirado ou incompatível é recusado e o certificado atual permanece em uso. Um token de API não pode trocar o certificado: isso bastaria para se passar pelo servidor.

Enquanto o Epiak serve um certificado que você instalou, as respostas levam `Strict-Transport-Security: max-age=604800` (7 dias, renovado a cada resposta): os navegadores passam a recusar HTTP simples e avisos de certificado para esse nome. Com o certificado autoassinado o cabeçalho nunca é enviado, para que o navegador ainda possa aceitá-lo.

Se esse nome voltar a um certificado autoassinado (um diretório de dados novo, o servidor mudou de máquina), um navegador que o usou nos últimos 7 dias o recusa sem deixar seguir adiante. Instale de novo um certificado confiável em *Configurações → TLS* a partir de um navegador que não o anotou (ou com `curl -k`), ou tire o nome da lista do navegador: no Chrome e no Edge, `chrome://net-internals/#hsts` › *Delete domain security policies*; no Firefox, *Histórico* › clique com o botão direito no site › *Esquecer este site*. Senão, passa sozinho depois de 7 dias.

## Atrás de um proxy reverso

Atrás de um proxy reverso que termina TLS, inicie o Epiak com `--insecure-http`. Ele registra um aviso a cada inicialização enquanto serve HTTP simples; nunca exponha essa porta diretamente. Os agentes não podem usar essa porta: defina o [endereço do agente](#instalando-agentes) como uma porta em que o Epiak sirva HTTPS.

Defina `EPIAK_TRUSTED_PROXIES` com o endereço do proxy (ou endereços e CIDRs, separados por vírgula). Só uma requisição vinda de um deles tem o cliente lido do `X-Forwarded-For`; o log de auditoria, o limite de tentativas de login e o limite da página de status passam a ver cada cliente em separado. Sem isso, toda requisição vem do proxy, e os logins errados de um estranho atrasam todos. *Ajustes → Servidor* mostra a lista em uso.

## O diretório de dados

| Caminho | Descrição |
|---|---|
| `epiak.db` | configuração e histórico (SQLite) |
| `secret.key` | a chave que criptografa os segredos armazenados; mantenha-a junto ao banco de dados |
| `tsdb/` | amostras recentes |
| `rollups/` | amostras mais antigas, resumidas (veja [history.md](history.md)) |
| `tls/` | o certificado em uso |
| `backups/` | backups automáticos, salvo se configurado em outro local |
| `agents/` | os binários do agente entregues aos hosts, salvo se `--agents-dir` apontar para outro local |
