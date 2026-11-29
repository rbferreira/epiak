# Checagens locais e ações

Algumas coisas só o host pode informar: o tamanho da fila de e-mails, se um arquivo de backup está atualizado ou se uma aplicação responde em um socket que apenas ele alcança. Outras vezes, você quer agir no host a partir de um incidente, como reiniciar um serviço. O [agente](agent.md) faz ambos, usando arquivos que somente o root no host pode escrever.

O Epiak nunca decide o que é executado em um host. Ele só pode solicitar ao agente que execute uma ação **pelo nome**; o comando é aquele escrito no arquivo do host.

## Os arquivos

Coloque arquivos YAML em `/etc/epiak/actions.d/` no host. Cada um pode definir ações, checagens ou ambos:

```yaml
actions:
  restart-nginx:
    run: systemctl restart nginx
    timeout: 30s        # 1s to 1h; 60s if left out

checks:
  mail-queue:
    run: /usr/local/bin/count-mail-queue.sh
    every: 60s          # 10s to 1h
    timeout: 20s        # at most every; every if left out
  backup-fresh:
    run: test "$(find /srv/backup -name '*.tar' -mmin -1500 | head -1)"
    every: 10m
```

- Nomes usam letras minúsculas, dígitos, pontos, hifens e underscores, começando com uma letra ou dígito, até 63 caracteres. Um nome pode aparecer em apenas um arquivo.
- `run` é passado para `/bin/sh -c`, no diretório `/`, com um ambiente mínimo (`PATH`, `LANG`, `HOME`). Comandos executam em seu próprio grupo de processos: ao atingir o tempo limite, o comando e tudo que ele iniciou são terminados.
- Chaves desconhecidas invalidam o arquivo, então erros de digitação são reportados em vez de ignorados.

O agente lê o diretório na inicialização, detecta alterações em até um segundo e o relê a cada 5 minutos de qualquer forma.

## Apenas o root decide

Um arquivo é usado apenas se:

- for um arquivo regular, não um link simbólico;
- ele e todos os diretórios acima dele até `/etc` (`/etc/epiak/actions.d`, `/etc/epiak`, `/etc`) forem de propriedade do root;
- nenhum deles puder ser escrito pelo grupo ou por outros usuários.

Um arquivo que viole qualquer regra ou tenha qualquer erro é ignorado por completo.
`GET /api/v1/hosts/web1/agent` lista todos os arquivos com `loaded` ou `ignored` e o motivo, por exemplo "can be written by its group". A correção usual:

```sh
chown root:root /etc/epiak/actions.d/*.yaml && chmod 644 /etc/epiak/actions.d/*.yaml
```

## Checagens locais

Uma checagem local aparece no Epiak sob seu host, com o tipo `local`, e funciona como qualquer checagem: tempo de confirmação, flapping, micro-interrupções, lembretes, janelas de manutenção e disponibilidade.

- O código de saída 0 significa up; qualquer outro valor significa down. A primeira linha da saída, com até 200 caracteres, torna-se o motivo do incidente.
- Quando o comando imprime um único número, o Epiak o mantém como a série `epiak_local_check_value{host="web1",check="mail-queue"}`.

O comando, o intervalo e o timeout vêm do arquivo e só podem ser alterados nele. Severidade (alta por padrão), tempo de confirmação, flapping, micro-interrupções, lembretes e `enabled` são definidos no Epiak, assim como em outras checagens, e não são afetados por alterações no arquivo. Remover uma checagem do arquivo a remove do Epiak e encerra seu incidente aberto como removido.

Checagens locais não fazem parte de uma exportação de configuração, e uma importação as deixa intactas: elas pertencem aos seus hosts.

## Ações

`GET /api/v1/hosts/web1/actions` lista as ações que o agente do host declarou: nome, timeout e
arquivo. O comando em si permanece no host.

Um operador ou administrador executa uma ação pelo nome. Nenhum corpo é enviado:

```sh
curl -X POST https://epiak.example.com:8443/api/v1/hosts/web1/actions/restart-nginx/run \
  -H "Authorization: Bearer $TOKEN"
```

A resposta, `202`, é a execução, e `GET /api/v1/action-runs/<id>` a acompanha:

| Estado | Significado |
|---|---|
| `sent` | a caminho do agente |
| `running` | o agente a iniciou |
| `done` | concluída; `exit_code` e os primeiros 4 KiB de `output` são mantidos |
| `timed_out` | encerrada ao atingir o timeout |
| `refused` | o agente não conhece esse nome: nada foi executado |
| `agent_offline` | o agente não estava conectado ou nunca respondeu |

Um nome que o host não declara é recusado pelo Epiak (`404 unknown_action`), e o agente também o recusa
em seu lado. Toda solicitação, recusa e resultado ficam no log de auditoria (`action.run`,
`action.refused`, `action.finished`), com quem solicitou. Um visualizador não pode executar ações.

## Resolveu?

Quando uma ação termina (`done` ou `timed_out`), o Epiak executa de novo, na hora, as verificações
do host que estão falhando, sem esperar o intervalo, e escreve uma linha na linha do tempo de cada
incidente a que elas pertencem: "Verificado de novo depois de restart-nginx: 2 verificações passam",
ou "ainda falhando: loja". Só são repetidas as verificações que o próprio Epiak executa (ping, TCP,
HTTP, TLS...); as verificações locais do host reportam no seu próprio intervalo. A linha não fecha o
incidente: ele fecha pelas regras de sempre, quando as verificações passarem.

## Diagnosticar a partir de um incidente

Em um incidente aberto cujo objeto é um host, quem opera vê **Diagnosticar**. Três diagnósticos
somente de leitura já vêm dentro do agente, sem precisar escrever arquivo:

| Diagnóstico | O que mostra |
|---|---|
| Uso de disco | `df -P -h` |
| Estado de um serviço | `systemctl status` da unidade informada |
| Processos que mais consomem | os 15 mais ocupados por CPU |

O agente executa um comando fixo para cada um, sem shell; a única coisa que se digita é o nome de uma
unidade (letras, dígitos e `. _ : @ -`, até 120 caracteres, nunca começando com `-`). A saída (no
máximo 4 KiB) aparece sob o botão e entra na linha do tempo do incidente e no contexto entregue à IA,
onde é marcada como dado reportado pelo host. Exige a mesma permissão de executar uma ação (operador).
Um agente anterior a esta versão não os executa: o painel avisa, e atualizar o agente os traz.

```sh
curl -X POST https://epiak.example.com:8443/api/v1/hosts/web1/diagnostics/service/run   -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json"   -d '{"param": "nginx.service", "incident": 42}'
```

A resposta é uma execução como a de qualquer ação, acompanhada em `GET /api/v1/action-runs/<id>`. As
solicitações ficam no log de auditoria como `diagnostic.run` (ou `diagnostic.refused`).
