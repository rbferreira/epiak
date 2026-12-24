# O agente Linux

O `epiak-agent` é executado em um host Linux (amd64 ou arm64, com systemd ou OpenRC) e envia ao Epiak o que apenas o próprio host pode ver: CPU, memória, discos e sistemas de arquivos, rede, carga, tempo de atividade, pressão, as unidades do systemd que falharam (no OpenRC, os serviços que ele marcou como falhos ou cujo daemon sumiu) e os sinais de uma máquina em apuros: programas que o kernel encerrou por falta de memória, falhas do kernel, um reinício sem desligamento limpo, relógio fora de sincronia, reinício necessário e atualizações esperando ([Sinais do sistema](packages.md#sinais-do-sistema)). Ele também executa as [checagens locais e ações](actions-and-local-checks.md) escritas no host.

O agente apenas se conecta para fora, à porta HTTPS do próprio Epiak. Ele não abre nenhuma porta no host, e nada na rede consegue acessá-lo.

## Instalação

O host deve existir primeiro no Epiak. Na página dele, como administrador, use **Obter o comando de instalação** (`POST /api/v1/hosts/web1/agent/install`; exige uma sessão conectada, nunca um token de API, pois o comando dá root no host a quem o executar). É uma linha, válida por uma hora e para um único uso:

```sh
curl -fsSLk --pinnedpubkey 'sha256//…' https://epiak.example.com:8443/install.sh \
  | EPIAK_URL=https://epiak.example.com:8443 EPIAK_TOKEN=… EPIAK_PIN='sha256//…' sh
```

Execute-o como root no host. São necessários apenas `sh`, `curl` e um init que ele conhece: systemd ou OpenRC (Alpine Linux:
rode `apk add curl` antes, pois a linha começa por ele; o `ash` do BusyBox basta e o `bash` não é
necessário). Sem `curl` a linha imprime `sh: curl: not found` e não altera nada. Qualquer outro init
(runit, s6, SysV) é recusado com `systemd or OpenRC is required`. Ele não usa o gerenciador de
pacotes do sistema e não precisa de política SELinux: num host da família Red Hat com SELinux em modo
enforcing o serviço roda sem confinamento (`unconfined_service_t`) e nada é negado. O script executa, em ordem:

1. verifica o certificado do Epiak contra o pin, garantindo que o script e o agente venham do seu Epiak mesmo com certificado autoassinado;
2. baixa o agente para a arquitetura do host e valida sua soma de verificação;
3. faz o registro: o agente gera sua própria chave no host, que nunca sai dele, e o Epiak assina um certificado para ele. Se o Epiak recusar (comando usado ou expirado), o script para aqui e nada é alterado no host;
4. instala os arquivos e inicia o serviço `epiak-agent`: uma unidade systemd ou, no OpenRC, um script de init (`/etc/init.d/epiak-agent`, executado pelo `supervise-daemon`, que sobe o agente de novo cinco segundos depois de ele sair) no runlevel `default`, para iniciar no boot.

Um registro recusado fica no log de auditoria como `agent.enroll_refused`, no máximo uma vez por minuto para cada endereço, por mais tentativas que faça.

Em até um minuto, `GET /api/v1/hosts/web1/agent` mostra `"connected": true`, e as métricas do host podem ser consultadas com os mesmos nomes e labels que um node_exporter forneceria, por exemplo `node_memory_MemAvailable_bytes{host="web1"}`.

O Epiak deve ser acessado em sua própria porta TLS: o agente e o Epiak se autenticam mutuamente com certificados, o que seria interrompido por um proxy reverso que termina TLS. Um proxy que repassa TLS funciona normalmente.

O endereço do comando é, nesta ordem, o **endereço dos agentes** (`agent_url`), o endereço público (`public_url`) ou o endereço pelo qual você pediu o comando. Se as pessoas acessam o Epiak por um proxy que encerra o TLS, defina o endereço dos agentes como o do próprio Epiak, em *Configurações → Servidor* ou com `PATCH /api/v1/settings` (`{"agent_url": "https://10.0.0.5:8443"}`). Sem isso, o comando falha na hora com:

```text
curl: (90) SSL: public key does not match pinned public key
```

porque o proxy mostra o próprio certificado, e não o do Epiak. Agentes já instalados mantêm o endereço com que se registraram; para mudar um deles, instale-o de novo com um comando novo.

### Binários do agente no servidor

Uma versão do Epiak baixa os agentes da mesma versão do projeto ao iniciar e os mantém apenas se corresponderem às somas de verificação embutidas. Um servidor sem acesso à internet pode obtê-los manualmente: coloque `epiak-agent-linux-amd64` e `epiak-agent-linux-arm64` da mesma versão em `<data>/agents/` (`/var/lib/epiak/agents/` por padrão). Eles passam pela mesma verificação. Enquanto algum estiver ausente, a solicitação de um comando de instalação retorna `agent_binaries_missing`, informando o diretório e os arquivos.

## O que é enviado

| O quê | Frequência |
|---|---|
| Métricas do conjunto Essential | a cada 60 s |
| Heartbeat (versão, relógio, buffer) | a cada 15 s |
| Resultados de checagens locais | no intervalo de cada checagem |
| Os arquivos de `/etc/epiak/actions.d/` | na inicialização e sempre que forem alterados |
| Identidade: `machine-id`, hostname e endereços MAC das interfaces de rede | na inicialização e a cada hora, junto com os serviços |
| Os serviços do host: o nome, o estado e se um timer inicia cada um ([detalhes](packages.md#os-serviços-de-um-host)) | a cada 60 s quando mudaram, e depois de cada conexão |

`GET /api/v1/hosts/web1/agent` mostra a versão do agente, arquitetura, último contato, expiração do certificado, a diferença entre o relógio dele e o do Epiak, o estado do buffer, os arquivos lidos (e por que algum foi ignorado) e as últimas lacunas nos dados.

A identidade só serve para achar a mesma máquina conhecida por outra fonte (um plugin, um host
adicionado à mão): veja [Uma máquina, várias fontes](plugins.md#uma-máquina-várias-fontes). Um agente
anterior que não a envia continua funcionando.

Se o relógio de um host estiver mais de 10 minutos adiantado em relação ao Epiak, as amostras futuras serão recusadas em vez de armazenadas com horário incorreto; mantenha os hosts sincronizados via NTP.

## Quando o servidor está indisponível

Se não for possível acessar o Epiak, o agente mantém suas métricas em disco, em `/var/lib/epiak-agent/buffer/`, por até 2 horas ou 64 MB, e as envia, começando pelas mais antigas, quando o Epiak voltar. Assim, os gráficos não ficam com lacunas.

Ao ultrapassar qualquer um desses limites, os dados mais antigos são descartados. O agente relata a lacuna (início, fim e quantidade de amostras) e o Epiak a exibe no agente e a contabiliza em `epiak_agent_dropped_samples_total`. Se o disco estiver cheio, o agente continua enviando dados em tempo real e relata seu buffer como `unavailable`.

## Agente parado ou host indisponível

Cada host com um agente recebe um objeto "agent is not reporting", filho do host. Quando nada chega do agente por 60 s e o host ainda responde à sua própria checagem, um incidente é aberto e você recebe uma mensagem. Quando o próprio host está indisponível, o incidente do host cobre a situação: o agente é listado entre os impactados e nenhuma segunda mensagem é enviada.

### Quando a máquina está desligando

Quando o sistema em que o agente roda está desligando (um reinício, um desligamento), o agente avisa o Epiak um instante antes de sair, para que um reinício não vire uma enxurrada de alertas. O desligamento aparece na linha do tempo do host. Parar ou reiniciar apenas o serviço do agente não avisa nada. Não há nada a configurar.

## Atualizações

`POST /api/v1/hosts/web1/agent/update` atualiza um agente para a versão do Epiak.
`POST /api/v1/agents/update` atualiza todos os agentes desatualizados em duas ondas: cerca de um décimo deles primeiro (no mínimo 1, no máximo 10), e o restante só depois que todos da primeira onda retornarem na nova versão. Se qualquer agente da primeira onda falhar ou não retornar dentro de 5 minutos, a segunda onda não inicia. Com a configuração `agent_auto_update` ativada, o Epiak faz isso automaticamente após ser atualizado. As duas rotas exigem um administrador conectado (a tela **Agentes**); um token de API é recusado.

O reinício após uma atualização é do gerenciador de serviços: o `Restart=always` do systemd ou o `supervise-daemon` no OpenRC. Uma atualização nunca deixa um host sem um agente. O agente em execução baixa o novo binário, verifica seu checksum e o inicia como teste. Somente se o teste se conectar ao Epiak dentro de 60 s ele se substitui e reinicia. Caso contrário, o novo arquivo é excluído, o agente antigo continua em execução e a atualização aparece como falha, com o motivo, em `GET /api/v1/agent-updates`. O binário anterior permanece como `/usr/local/bin/epiak-agent.prev`.

O Epiak aceita agentes de sua própria versão e da versão menor anterior. Um agente mais antigo é recusado ao se conectar; instale-o novamente com um novo comando.

## Reparar, remover, desinstalar

- **Reparar**: solicite um novo comando de instalação para o mesmo host e execute-o. A nova chave substitui a antiga imediatamente; o histórico do host é mantido.
- **Remover**: excluir o host no Epiak revoga seu agente imediatamente. A próxima conexão é recusada e o agente registra isso em seu log.
- **Remover o agente** pela página do host (administradores; spec 059). O Epiak pede ao agente que se desinstale pela conexão aberta. Quando o agente responde que a remoção foi agendada, o Epiak revoga o certificado dele. O host mantém o histórico e as próprias verificações. Pela API: `POST /api/v1/hosts/web1/agent/uninstall`, com `{"revoke_only": true}` para só revogar sem perguntar ao agente. O Epiak espera até um minuto pela resposta. Se o agente estiver desconectado, ou for antigo demais para se remover, a página diz isso e mostra o comando abaixo, com "Só revogar".
- **Desinstalar** à mão no host, como root. O diretório `/etc/epiak/actions.d/` é preservado:

```sh
systemctl disable --now epiak-agent; rm -rf /usr/local/bin/epiak-agent /usr/local/bin/epiak-agent.prev /etc/epiak/agent.yaml /var/lib/epiak-agent /etc/systemd/system/epiak-agent.service; systemctl daemon-reload
```

No OpenRC (Alpine):

```sh
rc-service epiak-agent stop; rc-update del epiak-agent default; rm -rf /usr/local/bin/epiak-agent /usr/local/bin/epiak-agent.prev /etc/epiak/agent.yaml /var/lib/epiak-agent /etc/init.d/epiak-agent
```

## Deixando o servidor rodar checagens a partir deste host

Por padrão um agente não roda nenhuma checagem para o servidor. O host aceita com um arquivo,
**escrito pelo root nesse host**: `/etc/epiak/vantage.yaml`. Enquanto ele não existe, o agente não é
oferecido como lugar de onde rodar checagens e o servidor não consegue fazê-lo conectar em nada.
Editar uma checagem no Epiak nunca edita esse arquivo; as telas só mostram o que ele diz.

Atualize o agente antes: um agente anterior a este recurso nunca informa o arquivo.

```yaml
# /etc/epiak/vantage.yaml: deixa o servidor Epiak rodar suas checagens a partir deste host.
targets:                # obrigatório: o que pode ser checado daqui
  - 192.0.2.0/24        # uma faixa de endereços (CIDR), ou um endereço só
  - db.example.test     # um nome exato: esse nome, qualquer que seja o endereço dele
ports: [80, 443, 5432]  # opcional: só estas portas. Ausente: qualquer porta
kinds: [ping, tcp, http, tls]   # opcional. Ausente: ping, tcp, dns, http e tls
allow:                  # toda chave fica desligada, a menos que escrita
  secrets: false        # checagens que levam senha ou token
  requests: false       # métodos HTTP além de GET e HEAD, cabeçalhos próprios, corpo
  content: false        # checagens HTTP que procuram um texto na resposta
  loopback: false       # 127.0.0.0/8 e ::1
  link_local: false     # 169.254.0.0/16 e fe80::/10
  metadata: false       # endereços de metadados de nuvem (169.254.169.254, 169.254.170.2, 192.0.0.192, ...)
runs_per_minute: 30     # opcional, de 1 a 600 (padrão 30), somando todas as checagens
```

Cada chave:

| Chave | Significado |
|---|---|
| `targets` | **Obrigatória.** Faixas de endereços (CIDR ou um endereço) e nomes exatos. O alvo de uma checagem é permitido quando o nome está na lista, ou quando o endereço para o qual ele resolve **neste host** está numa faixa. `0.0.0.0/0` é aceito quando você o escreve (um servidor que vigia sites públicos precisa dele). Sem curingas, no máximo 64 itens. |
| `ports` | Só estas portas. Ausente ou vazio: qualquer porta. |
| `kinds` | Quais checagens podem rodar: `ping`, `tcp`, `dns`, `http`, `tls`. `speed` nunca é permitido, nem listado: o arquivo é ignorado se você o escrever. |
| `allow.secrets` | Aceitar checagem que leva senha ou token. Desligado: o servidor recusa salvar uma checagem assim neste host. |
| `allow.requests` | Aceitar métodos HTTP além de GET e HEAD, cabeçalhos próprios e corpo. |
| `allow.content` | Aceitar checagens HTTP que procuram um texto na resposta (o corpo é lido, até 64 KiB). |
| `allow.loopback`, `allow.link_local`, `allow.metadata` | Aceitar os endereços do próprio host, os de link local e os de metadados de nuvem. Deixe desligados, a menos que seja de propósito. |
| `runs_per_minute` | No máximo esta quantidade de execuções por minuto, somando todas as checagens; uma execução além disso é recusada, não enfileirada. |

**Permissões.** O arquivo deve ser regular, do root, sem escrita para o grupo nem para outros, num
diretório que só o root escreve, e **não pode ser um link simbólico**. Caso contrário o agente o
**ignora**, como se não existisse, e diz por quê. Um arquivo que não é válido (chave desconhecida,
faixa errada, `targets` vazio, `runs_per_minute` fora de 1 a 600) é ignorado do mesmo jeito. O
arquivo é lido na partida e de novo quando muda; não precisa reiniciar.

```sh
install -m 0644 -o root -g root vantage.yaml /etc/epiak/vantage.yaml
```

**O que um agente nunca faz, diga o arquivo o que disser:** conectar no endereço não especificado
(`0.0.0.0`, `::`), em multicast ou broadcast; usar proxy do ambiente; seguir mais de 3
redirecionamentos, nem um para fora de `targets`; rodar por mais de 30 s; rodar mais de 4 checagens ao
mesmo tempo. Ele confere cada endereço que resolve contra o arquivo, **conecta no endereço que
conferiu** (um nome que muda de resposta não consegue desviar a requisição) e devolve só: no ar, fora
do ar ou recusado, o tempo gasto, um código curto de motivo e, para um certificado, a validade. Nunca
o corpo de uma resposta, uma resposta de DNS ou o texto de erro do sistema. Uma recusa é registrada
com o número da checagem e o motivo, nunca com os parâmetros nem o segredo.

**Como saber se o agente leu o arquivo.** Abra o editor de checagem ou a página do host: o host lista
o que permite ("Permite ping, tcp para 192.0.2.0/24 ...") ou diz que não permite, ou que o arquivo
está sendo ignorado e por quê. No host, um arquivo ignorado vai para o log:

```sh
journalctl -u epiak-agent | grep -i "vantage file"
```

### Por que isto mora no host

A linha da ADR-0008 é que um servidor comprometido não pode virar um jeito de fazer todos os hosts
agirem: o servidor só envia ao agente o nome de uma ação que o root escreveu no host. Escolher a que o
agente **se conecta** é um poder menor, mas é o que um invasor quer depois de entrar no servidor: uma
requisição de dentro de uma rede que o servidor não alcança, uma varredura de portas com outro nome,
uma leitura de `127.0.0.1` ou do endereço de metadados da nuvem. Uma chave nas telas do próprio Epiak
seria virada por esse invasor, em todos os agentes de uma vez. Por isso o escopo, os tipos e os limites
são escritos no host, pelo root; o servidor só escolhe **dentro** deles e só fica sabendo se o alvo
respondeu e em quanto tempo. Mesmo dentro do escopo, um servidor comprometido pode sondar as portas
listadas no ritmo listado: mantenha `targets` estreito. A decisão e as alternativas estão na
[ADR-0021](../../decisions/0021-run-checks-from-agents-that-allow-it-on-the-host.md).

## Arquivos no host

| Caminho | Conteúdo |
|---|---|
| `/usr/local/bin/epiak-agent` | o binário (`.prev` após uma atualização) |
| `/etc/epiak/agent.yaml` | o endereço do Epiak e o nome do host |
| `/var/lib/epiak-agent/` | a chave, o certificado e o buffer (somente root) |
| `/etc/epiak/actions.d/` | checagens locais e ações, escritas pelo root |
| `/etc/epiak/vantage.yaml` | deixa o servidor rodar suas checagens a partir deste host (opcional, escrito pelo root) |
| `/etc/systemd/system/epiak-agent.service` | o serviço (systemd) |
| `/etc/init.d/epiak-agent` | o serviço (OpenRC) |

O agente é executado como root nesta versão. Os logs estão em `journalctl -u epiak-agent` ou, no OpenRC, no log do sistema com a etiqueta `epiak-agent` (`grep epiak-agent /var/log/messages` no Alpine).

### O que muda no OpenRC

O agente, as métricas, as atualizações, os itens de reinício e relógio, as portas em escuta, os contêineres e os arquivos do firewall funcionam como no systemd (o estado do serviço de firewall vem de `/run/openrc`). A item de **serviços com falha** e seu alerta ("Um serviço falhou") vêm de `/run/openrc`: um serviço que o OpenRC marcou como falho, ou que ele mantém como iniciado mas cujo daemon (o pidfile que registrou) sumiu, é informado pelo nome, sem executar nada. A lista de **serviços** do host traz os serviços que o OpenRC mantém como iniciados ou com falha, nenhum agendado: o OpenRC não tem timers. O diagnóstico de **processos mais ativos** executa o `top` do BusyBox, num instantâneo em lote, onde o `ps` é o do BusyBox, que não tem `--sort`. O diagnóstico de **estado do serviço** executa `rc-service <nome> status`. As atualizações pendentes no Alpine são contadas com `apk` a partir das listas de pacotes que o host já tem (o `apk update` é seu, o agente nunca o executa) e não dizem quantas são de segurança, porque o `apk` não distingue.

## Contêineres

O agente roda num contêiner (um LXC do Proxmox, Docker) como em qualquer host. Ali, o `/proc/stat` mostra os processadores do host trabalhando, não os do contêiner: dois contêineres parados num nó ocupado mostrariam a carga do nó. O agente percebe que está num contêiner e passa a ler a CPU do cgroup do próprio contêiner, na mesma série (`node_cpu_seconds_total`), como parte das CPUs que o contêiner pode usar. Memória e sistemas de arquivos já são os do contêiner; um disco compartilhado com o host mostra o uso do host.
