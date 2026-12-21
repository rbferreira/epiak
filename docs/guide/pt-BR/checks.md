# Verificando hosts e serviços

Um **host** é uma máquina com um endereço. Adicionar um é suficiente para monitorá-lo: o Epiak cria imediatamente uma checagem de ping para ele, que determina se o host está ativo.

```sh
curl -X POST https://epiak.example.com:8443/api/v1/hosts -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name": "web1", "address": "192.0.2.10"}'
```

`"ping": false` cria o host sem sua checagem de ping, para uma máquina que não responde a ping por projeto. Esse host não tem estado próprio; suas checagens abrem seus próprios incidentes.

Em um arquivo de configuração, um novo host listado sem `checks` recebe a mesma checagem de ping; `checks: {}` o cria sem nenhuma.

## Checagens

Uma **checagem** é uma sondagem que o Epiak executa a partir do servidor: nenhum agente é necessário. Ela pertence a um host ou fica avulsa (um site externo, um nome DNS público).

| Tipo | O que faz | Principais parâmetros |
|---|---|---|
| `ping` | Eco ICMP | `address` (o do host por padrão) |
| `tcp` | Conecta a uma porta | `address`, `port` |
| `dns` | Resolve um nome | `name`, `record_type` (A, AAAA, CNAME, MX, NS, TXT, PTR, SRV), `server`, `expected` |
| `http` | Requisita uma URL | `url`, `method`, `headers`, `body`, `expected_status` (`200-299`), `expected_content`, `content_match` (`contains` ou `regex`), `json_path`, `json_op`, `json_value`, `follow_redirects`, `auth_kind` (`basic` ou `bearer`, com `secret`), `tls_ca_pem`, `tls_skip_verify` |
| `tls` | Lê a expiração do certificado | `address`, `port` (443), `server_name`, `notice_days` (30), `alert_days` (14) |
| `speed` | Mede o download e o upload da internet contra um servidor compatível com `speed.cloudflare.com` e falha abaixo de uma fração do plano contratado | `url` (`https://speed.cloudflare.com`), `plan_down_mbps`, `plan_up_mbps` (0 = medido, não julgado), `min_percent` (70) |

```sh
curl -X POST https://epiak.example.com:8443/api/v1/checks -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"host": "web1", "name": "site", "type": "http",
  "params": {"url": "https://web1.example.com/health", "expected_content": "ok"}}'
```

Uma checagem HTTP também pode esperar **um valor dentro de uma resposta JSON**, para serviços que
respondem 200 com a verdade no corpo (`{"status": "degraded"}`). Defina `json_path` com onde o valor
está, `json_op` com como ele é julgado e `json_value` com aquilo contra o que é julgado:

| `json_op` | Vale quando o valor no caminho... | `json_value` |
|---|---|---|
| `exists` (padrão) | existe, mesmo `null` | nenhum |
| `equals` / `not_equals` | é / não é o valor: texto como está, números como números exatos (`3` é igual a `3.0`, e `9007199254740993` não é `9007199254740992`), `true`, `false` e `null` pelo nome, lista ou objeto pelo que contém (o texto escrito é lido como JSON; a ordem das chaves de um objeto não importa) | obrigatório |
| `contains` | é um texto com o valor dentro, uma lista com um elemento igual a ele, ou um objeto com essa chave | obrigatório |
| `greater_than` / `less_than` | é um número acima / abaixo do valor | um número |

O caminho são chaves separadas por pontos e índices de lista entre colchetes: `status`,
`data.items[0].state`, `[0].id` para uma resposta que é uma lista. Uma chave com ponto, colchete ou
espaço vai entre aspas duplas: `"build.number"`, `meta."a.b".c` (`\"` e `\\` são os únicos escapes).
Não há filtros, curingas nem expressões regulares.

Todas as expectativas de uma checagem precisam valer, e são julgadas nesta ordem: status, texto,
JSON. A primeira que falha é o motivo, e ele diz o que encontrou: "status é degraded, esperado ok",
"queue.depth é 120, esperado menor que 100", "data.items[0] não está na resposta JSON" ou "a resposta
não é um JSON válido". O que foi encontrado é cortado em 100 caracteres, então um motivo nunca carrega
o corpo. Vale o mesmo limite da busca de texto (lê-se o primeiro 1 MiB; um documento cortado não é
JSON), um documento aninhado a mais de 64 níveis é recusado como não-JSON, e um caminho tem no máximo
16 passos. Os três campos também estão no arquivo de configuração exportado (`json_path`, `json_op`,
`json_value` dentro de `params`).

```sh
curl -X POST https://epiak.example.com:8443/api/v1/checks -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"host": "web1", "name": "fila", "type": "http",
  "params": {"url": "https://web1.example.com/health", "json_path": "queue.depth",
  "json_op": "less_than", "json_value": "100"}}'
```

**Testar** executa a checagem uma vez, agora, com os valores do formulário e sem salvar nada. O
botão ao lado de **Salvar** no editor mostra "No ar em 42 ms", ou "Fora do ar:" com o motivo em
palavras, e "Valor encontrado: degraded" quando há uma expectativa JSON. Nenhuma checagem, incidente
ou série é gravada, e uma checagem em edição mantém sua agenda e seu último resultado. Os valores são
validados exatamente como ao salvar, e uma execução dura no máximo o timeout da checagem, nunca mais
de 15 segundos. Quando a checagem em edição tem senha ou token guardados, o teste só os usa enquanto
o endereço é o guardado: mude o endereço e o segredo precisa ser digitado de novo. Testar exige o
mesmo papel de editar uma checagem. Uma checagem `speed` não pode ser testada (a medição precisa
de mais tempo do que um teste pode durar). O teste envia uma requisição real a partir do servidor
Epiak, por isso é limitado a um por vez por usuário e doze por minuto, e o registro de auditoria
anota quem testou qual endereço (sem a query string nem credenciais, e nunca a resposta).

```sh
curl -X POST https://epiak.example.com:8443/api/v1/checks/test -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name": "fila", "type": "http",
  "params": {"url": "https://web1.example.com/health", "json_path": "queue.depth",
  "json_op": "less_than", "json_value": "100"}}'
```

Cada checagem possui:

- um **intervalo** (30 s por padrão, de 10 s a 1 h) e um **timeout** (10 s, no máximo igual ao intervalo). Uma checagem `speed` move dezenas de megabytes por execução, então o intervalo dela vai de 10 min a 24 h (6 h por padrão) e o timeout de 20 s a 120 s (40 s por padrão);
- um **tempo de confirmação** (60 s): uma falha só abre um incidente após durar esse tempo. Após a primeira falha, o Epiak reexecuta a checagem a cada 10 s (configuração `check_retry_s`), então uma indisponibilidade é detectada em cerca de um minuto, independentemente do intervalo;
- um **tempo de recuperação** ("De volta por", `recover_s`, desligado por padrão): o espelho do tempo de confirmação. Com 0, o primeiro resultado bom fecha o incidente. Com um valor, o incidente continua aberto até a checagem passar por esse tempo; uma falha dentro da janela reinicia a contagem e não envia nada, e a linha do tempo do incidente diz que foi resolvido após tantos segundos passando. O "Resolvido" é enviado uma única vez, quando o incidente realmente fecha. A janela não é guardada: após reiniciar o Epiak ela recomeça no primeiro resultado bom;
- uma **severidade**: `critical` (indisponibilidade total), `high` (indisponibilidade parcial), `medium` (degradado) ou `info` (registrado, nunca notificado). O ping de um host é crítico; outras checagens são altas;
- três opções, ativadas por padrão: detecção de oscilação, detecção de micro-indisponibilidade e lembretes.

Quando uma checagem de um host começa a falhar, o Epiak executa imediatamente o ping do host para saber se ele está totalmente indisponível antes de reportar qualquer problema no serviço.

Uma checagem TLS fica indisponível dentro do seu período de alerta ou quando o certificado é inválido. Dentro do período de aviso, ela também registra um incidente Info, que é apenas exibido, nunca notificado.

Uma checagem de velocidade fica indisponível quando o download está abaixo de `plan_down_mbps` x `min_percent`% ou, havendo `plan_up_mbps`, o upload está abaixo de `plan_up_mbps` x `min_percent`%. Ela mede por tempo: cada direção roda por 8 s em 4 conexões que pedem blocos aos endpoints `/__down` e `/__up` do servidor, o primeiro segundo é descartado (o TCP ainda está acelerando) e a taxa é o que passou depois dele. Os bytes do upload são contados quando entregues à conexão, então um upload lento mostra a taxa verdadeira. Cada direção para antes em 250 MB (download) ou 60 MB (upload), mas nunca antes de 3 s contados depois do aquecimento (num link rápido ela move o que o link carrega em cerca de 4 s) e nunca depois do dobro desses limites, 500 MB e 120 MB. O pior caso de uma execução é cerca de 620 MB (mais o que estiver em trânsito), qualquer que seja o link. Duas checagens de velocidade nunca testam ao mesmo tempo. Um servidor que responde com menos do que foi pedido, ou um upload que ele não lê, não é um servidor de velocidade: a checagem falha em vez de informar um número. Ela mede o link por onde o servidor do Epiak sai, não o host a que pertence. Roda pela primeira vez até 5 minutos depois de iniciar ou ser editada e, enquanto falha, testa de novo mesmo depois do tempo de confirmação, 5 minutos depois da primeira falha e depois 10, 20, 40 minutos e assim por diante até o intervalo (uma passada recomeça a contagem), para que um servidor que recusa o teste não seja consultado o dia todo. Toda execução, inclusive uma nova tentativa, grava as séries de download e upload, então uma nova tentativa que passa substitui no gráfico o número ruim. Agendar para um horário calmo não é feito. Quando falha por medir menos que o plano, o estado dela aparece como **Abaixo do plano**, não **Fora do ar**: o link está de pé, só lento. Se o teste nem consegue rodar (servidor recusou, sem resposta), aparece **Fora do ar**. Na página da checagem de velocidade não há gráfico de tempo de resposta (seriam alguns pontos por dia); o de velocidade ocupa o lugar dele.

## Checando a partir de mais de um lugar

Uma checagem roda a partir do servidor, a menos que você diga outra coisa. Ela também pode rodar a
partir do **agente** de um host, ou de vários ao mesmo tempo: cada lugar de onde uma checagem roda é
um **ponto de vista** (*vantage*). Isso distingue um serviço parado de um caminho quebrado (o serviço
caiu, ou só o caminho do servidor até ele), checa um serviço interno de dentro do segmento em que ele
vive e checa um site público de casa e de um servidor pequeno em outro lugar.

Um host só participa se **o dono dele permite** com um arquivo nesse host (veja
[o guia do agente](agent.md#deixando-o-servidor-rodar-checagens-a-partir-deste-host)). Nada muda no
que já existe: toda checagem continua rodando só a partir do servidor, com as mesmas séries e os
mesmos incidentes.

- **No editor**, abaixo dos campos da checagem, *Executar a partir de* lista o servidor Epiak e todo
  host com agente, cada um com o que o host permite (tipos, alvos, portas, se aceita senhas e
  tokens). Um host que não permite aparece com o motivo e não pode ser escolhido. Um agente escolhido
  que não pode rodar esta checagem avisa antes de salvar: um tipo, uma senha, uma requisição
  personalizada ou uma busca de texto que ele não permite é **recusado ao salvar**; um alvo fora do
  que ele permite é um **aviso** (um nome é resolvido no agente, então o Epiak nem sempre sabe), e o
  agente recusa essas execuções.
- **Na API e no arquivo de configuração**, `vantages` é uma lista de `"server"` e `"agent:<host>"`
  (pelo menos um) e `vantage_rule` é `all` ou `any`:

```yaml
checks:
  - name: loja
    type: http
    params: { url: https://shop.example.test/ }
    vantages: [server, "agent:edge"]
    vantage_rule: all
```

Um teste de velocidade e uma checagem local nunca rodam a partir de um agente.

### A regra

Com dois ou mais pontos de vista, a regra diz quando a checagem está fora do ar:

- **`all`** (o padrão): fora do ar só quando **todos** os pontos que sabem dizem que está fora. Se o
  servidor não alcança a loja mas o `edge` alcança, a checagem continua no ar e a linha do servidor
  mostra a falha: o caminho está quebrado, não a loja. Quando os dois falham, a loja está fora.
- **`any`**: fora do ar assim que **um** ponto diz que está fora. Use quando cada lugar importa por
  si, por exemplo um serviço que precisa responder em todas as unidades.

### Desconhecido não é fora do ar

Um ponto de vista fica **desconhecido**, e não falhando, quando o agente não está conectado, é
antigo demais, **recusou** a execução (o alvo está fora do que o host permite) ou não respondeu a
tempo. A regra é aplicada aos pontos que sabem. Quando nenhum sabe, a checagem fica desconhecida:
nada é contado naquela rodada e um incidente aberto continua aberto, porque o silêncio nunca resolve
nada. A linha de cada ponto diz qual é o caso.

### Como o incidente é escrito

Há **um incidente na checagem**, como antes, não um por ponto de vista. O motivo nomeia os pontos que
falham: *fora a partir de Epiak, edge (2 de 3)*, onde 3 conta os pontos que souberam dizer. O
tempo de confirmação, o de recuperação, a oscilação, os lembretes, a manutenção e a disponibilidade
seguem o estado combinado da checagem. Uma checagem que inclui o servidor ainda espera o veredito da
própria rede (`vantage_hosts`, veja [incidentes](incidents.md)); uma que roda só a partir de agentes
não espera.

A página da checagem mostra o estado que a regra faz ("Fora do ar quando todos falham: 1 de 3
falhando") e uma linha por ponto: estado, tempo de resposta, o motivo quando está fora ou
desconhecido e uma faixa com os últimos resultados. Cada ponto tem a própria série,
`epiak_check_vantage_up` e `epiak_check_vantage_latency_seconds`, com o rótulo `vantage` (`server` ou
o nome do host do agente).

## Uma checagem que testa outro host

Quando o endereço a que uma checagem tcp, http ou tls se conecta é o endereço de outro host, o Epiak
percebe e passa a contar a checagem como dependente desse host também: quando ele cai ou reinicia, a
checagem entra na queda dele em vez de alertar sozinha. A página da checagem diz qual é o host. Não há
nada a configurar. O Epiak precisa de três execuções seguidas que chegaram ao mesmo endereço para ter
certeza, mantém a dependência enquanto a checagem falha e acompanha o endereço se ele mudar para outro
host. Um endereço que dois hosts reivindicam, um endereço de loopback e uma dependência que formaria
um ciclo ficam de fora.

## Ping sem root

O Epiak nunca precisa ser executado como root. O ping usa sockets ICMP não privilegiados, ou sockets raw como alternativa. Basta um destes:

- **O sysctl:** libere o grupo sob o qual o Epiak roda com `sysctl -w net.ipv4.ping_group_range="0 65534"` e grave-o em `/etc/sysctl.d/`. Num contêiner LXC, defina dentro do contêiner; um CT sem privilégios recusa faixas acima de 65535 (`0 2147483647` falha ali) e costuma começar com `65534 65534`, que não permite ninguém.
- **A capability:** `setcap cap_net_raw+ep /usr/local/bin/epiak`, ou `AmbientCapabilities=CAP_NET_RAW` na unit do systemd.
- **No Docker:** o `docker-compose.yaml` do repositório define os dois (`sysctls` e `cap_add: NET_RAW`), e o binário da imagem ativa o NET_RAW quando precisa. Se uma plataforma ignorar `sysctls`, `cap_add: NET_RAW` sozinho basta. Com `docker run`: `--sysctl net.ipv4.ping_group_range="0 65534"` ou `--cap-add NET_RAW`.

Sem nenhum deles, a checagem de ping falha com um motivo que diz isso.

## Resultados de checagem como métricas

Cada execução agendada escreve séries que você pode consultar e gerar gráficos como qualquer métrica:

- `epiak_check_up{host, check, type}`: 1 ou 0;
- `epiak_check_latency_seconds{host, check, type}`;
- `epiak_check_seconds{host, check, type, state, maintenance}`: o intervalo, na série do estado atual; os relatórios de disponibilidade são gerados a partir dela.
- checagens de velocidade também escrevem `epiak_check_download_bits_per_second` e `epiak_check_upload_bits_per_second`. Com uma amostra por intervalo, desenhe-as com `last_over_time(...[<intervalo + timeout>s])`, como fazem a página da checagem e a do host: um seletor simples só olha 5 minutos para trás.

## Alvos de coleta

Um alvo de coleta (um exporter) pode ser vinculado a um host com `"host": "web1"`. Um alvo que não pode ser coletado durante seu tempo de confirmação (`confirm_s`, 60 s) abre um incidente Alto: sem suas métricas, os limites desse host ficam cegos. Enquanto o host estiver fora do ar, o alvo permanece silencioso e não é listado entre os objetos afetados.
