# Pacotes de monitoramento e Proxmox VE

Um pacote de monitoramento define, para um tipo de máquina, quais séries vale a pena manter, quais gráficos a página de um host exibe e quais limites abrem incidentes. O Epiak fornece quatro:

- **Linux**: um host com o agente do Epiak ou um alvo node_exporter. Cerca de 90 a 120 séries por host em vez das 350 ou mais que um node_exporter padrão envia; os gráficos de CPU, memória, sistema de arquivos, disco, rede e carga; os limites abaixo.
- **Windows**: um host com um alvo windows_exporter; cerca de 80 séries em vez de 4.000, os gráficos de CPU, memória, unidade, disco, rede e tempo ligado, e limites de espaço, memória, CPU e serviços parados; veja [Windows](windows.md).
- **Coolify**: os servidores, aplicações, serviços e bancos de uma instância do Coolify, lidos pela API dela; veja [Coolify](coolify.md).
- **Proxmox VE**: os nós e guests de um cluster que o Epiak lê através da API do cluster. Ele adiciona os gráficos de guest e armazenamento e os próprios limites do cluster a esses hosts. Um nó ou guest que também roda o agente continua com o pacote Linux.

As regras de manutenção do pacote valem de onde quer que as séries venham. O agente as aplica sozinho; para um alvo de coleta ligado ao host, o servidor as aplica às séries node_* ou windows_* do exportador antes de gravá-las, depois do filtro do próprio alvo, então um host Windows grava cerca de 80 séries e não 4.000, com ou sem agente. Trocar o pacote de um host, à mão ou pela escolha automática do Epiak, vale para os alvos dele a partir da próxima coleta, e as séries que deixam de ser mantidas terminam de forma limpa. Um alvo sem host, e o do próprio Epiak, mantêm tudo.

Cada operação abaixo é uma chamada REST; um token de API para scripts vem de `POST /api/v1/tokens` e é exibido apenas uma vez. Tudo também está disponível nas telas.

## Pacote de um host

O Epiak escolhe o pacote Linux para um host cujo agente ou node_exporter relata uma máquina Linux. A página do host diz "Pacote: Linux (escolhido pelo Epiak)"; um administrador pode escolher outro, ou nenhum, o que mantém todas as séries que o agente envia.

Antes que uma alteração seja aplicada, a página mostra seu custo: as séries do host agora e depois, e o disco que elas ocupam ao longo dos cinco anos de histórico. Uma alteração que adiciona séries solicita confirmação. Os mesmos números vêm da API:

```sh
curl -H "Authorization: Bearer $TOKEN" \
  'https://epiak.example.com:8443/api/v1/hosts/web-01/package-preview?package=none'
# {"series_now": 104, "series_after": 362, "disk_now_bytes": 15888888, "disk_after_bytes": 55311108, "asks_confirmation": true}
```

Para alterar, envie a versão do host em `If-Match` (o `ETag` de `GET /api/v1/hosts/web-01`):

```sh
curl -X PATCH https://epiak.example.com:8443/api/v1/hosts/web-01 -H "Authorization: Bearer $TOKEN" \
  -H 'If-Match: 7' -H 'Content-Type: application/json' -d '{"package": null}'
```

`"package"` aceita um id de pacote (`"linux"`), `null` para nenhum, ou `"auto"` para devolver a escolha ao Epiak. O agente aplica a alteração dentro de um minuto; as séries que ele parar de enviar ficam obsoletas, e seu histórico é mantido.

## Os gráficos do host e todas as suas métricas

A página de um host desenha os gráficos do pacote em seções: **Visão geral**, **Armazenamento**, **Rede** e **Pressão e processos**. Um gráfico de algo que o host não tem (swap numa máquina sem swap, SMART num disco virtual, pressão num kernel sem ela: na família Red Hat e no Alpine o PSI vem compilado, mas desligado, e `psi=1` na linha de comando do kernel o liga) não tem dados e não é desenhado, e uma seção sem gráfico também não.

| Pacote | Visão geral | Armazenamento | Rede | Pressão e processos |
|---|---|---|---|---|
| Linux | CPU, CPU por modo (usuário, sistema, espera de E/S, roubado), memória, memória por uso (programas, cache, buffers, livre), swap, carga, tempo ligado, temperatura | Sistemas de arquivos, inodes, E/S de disco, operações de disco, tempo ocupado do disco, temperatura dos discos, saúde dos discos (setores realocados, erros de CRC) | Tráfego, erros, descartes | Pressão de CPU, de E/S e de memória (PSI: a fração do tempo em que algo esperou e em que tudo parou), processos rodando e bloqueados |
| Windows | CPU, CPU por modo (usuário, sistema), memória, tempo ligado, serviços parados | Unidades, E/S de disco, tempo ocupado do disco | Tráfego, erros, descartes | Fila do processador |
| Proxmox VE | CPU, memória, tempo ligado, estado | Disco do guest, E/S de disco do guest, idade do backup, pools de armazenamento | Tráfego do guest | nenhum |

Gráficos de taxa são desenhados por segundo e as proporções de 0 a 100%; uma proporção calculada a partir de um contador é limitada, então um contador reiniciado ou uma coleta irregular não desenha um pico acima de 100%.

A opção **Todas as métricas**, ao lado do período, lista todo nome de métrica que o host teve no último dia, por família (`node_disk`, `node_network`, `epiak`...), com o número de séries, o valor de agora quando tem quatro séries ou menos, um gráfico miniatura da última hora (um contador é desenhado pela velocidade com que cresce) e um link que abre a métrica daquele host no Explorar. É a forma de ver o que o pacote mantém e não tem gráfico, como a velocidade de rotação do SMART, o sucesso de cada coletor ou as métricas de textfile do próprio host. Ela lê a API de consulta (`/prometheus/api/v1/series` e duas consultas), no máximo 5.000 séries, e a lista tem um filtro pelo nome.

## Temperatura

O pacote Linux guarda os sensores de hardware que o kernel expõe (`coretemp`, `k10temp`, `nvme`, `cpu_thermal` num Raspberry Pi e assim por diante) e os desenha na página do host, uma linha por tipo de chip, com o sensor válido mais quente de cada um. Junto dos fatos do host a página mostra um número: a temperatura do processador quando a máquina a informa, senão o sensor mais quente. Uma máquina sem sensores não mostra nada.

- **Só a máquina física informa sensores.** Um contêiner enxerga os sensores do seu nó, então o agente dentro de um contêiner os deixa de fora: senão cada contêiner de um nó quente informaria a temperatura do nó como se fosse sua, e um nó quente abriria um incidente por contêiner. O agente do próprio nó os informa uma vez. Uma máquina virtual não tem sensores de verdade.
- **Um guest mostra a temperatura do host.** Na página de um guest do Proxmox VE (e de qualquer coisa que rode sobre um guest), a linha de temperatura diz "Temperatura do host", nomeia a máquina de onde vem, leva até ela e dá a leitura. O Epiak sobe a partir do guest (seu nó, depois o host do nó se ele também for um guest) até a primeira máquina com sensores. É só informação: o guest não tem limite de temperatura e não abre incidente por ela.
- **Um nó do Proxmox VE precisa de um agente.** A API do Proxmox não expõe temperaturas. Instale um agente do Epiak no nó (um nó é um host físico) para ter seus sensores, seu gráfico, seus limites e, com isso, a temperatura em cada guest que ele hospeda.
- **Onde ler os números.** A API de consulta os tem como `node_hwmon_temp_celsius` (rótulos `host`, `chip`, `sensor`) e `node_hwmon_chip_names` (`chip` para `chip_name`).

## Sinais do sistema

Desde a versão 6 do pacote Linux, o agente também lê o que a máquina diz sobre a própria saúde e o node_exporter não diz (spec 087). Nada é instalado ou configurado, e nada é alterado ou executado para descobrir, exceto como dito abaixo. Um host cujo agente é mais antigo que esta versão continua funcionando: o pacote dele apenas não tem esses coletores, os limites novos ficam calados e as verificações de saúde do host dizem "o agente é mais antigo que esta verificação".

- **Falta de memória.** O contador `oom_kill` do kernel (`node_vmstat_oom_kill`). Quando o log do kernel (`/dev/kmsg`) pode ser lido, o que não exige mais do que o agente já tem como root, cada encerramento também é uma marca nos gráficos do host, com o nome do programa que o kernel encerrou e se foi o limite de memória de um contêiner ou a máquina toda. Só esse nome sai do log; o resto de cada linha nunca é lido nem enviado. Onde o log não pode ser lido, o encerramento é anotado sem nome.
- **Relógio.** `node_timex_sync_status`: se o kernel acredita que o relógio está sincronizado.
- **Falhas do kernel.** `epiak_kernel_taint{flag}`, uma série por flag de falha ligada em `/proc/sys/kernel/tainted`: `machine_check`, `bad_page`, `oops`, `warning`, `soft_lockup`. Um host saudável não tem nenhuma. As flags que só dizem como a máquina está configurada (módulo proprietário ou fora da árvore, como o ZFS num nó Proxmox) nunca são enviadas. Quando o log do kernel pode ser lido, o agente também lê nele qual foi cada falha: uma vez desde o início do boot, quando o agente inicia (uma falha do começo do boot é registrada antes de o agente rodar), e depois à medida que o log cresce. Para cada falha ele envia o arquivo e a linha do código, a função, a versão do kernel e até 64 caracteres da frase do próprio kernel, reduzida a caracteres simples; uma linha que um processo escreveu no log nunca é tomada por uma do kernel. O incidente então diz o que o kernel registrou e, quando a máquina reiniciou e o kernel registrou a falha de novo, que reiniciar não resolve. Onde o log não pode ser lido, o incidente diz só qual flag. Uma falha inofensiva que uma versão do kernel registra em todo boot mantém o incidente aberto até outro kernel ser instalado. Um administrador pode aceitá-la na página do incidente ("Aceitar para este kernel"): o incidente é fechado e o Epiak não fala mais dessa falha até o kernel registrar outra falha desse tipo ou outro kernel ser instalado, quando ela volta a ser avaliada. "Deixar de aceitar", na mesma página, desfaz.
- **Reinício necessário.** `epiak_reboot_required` vale 1 quando existe `/run/reboot-required` (Debian e Ubuntu) ou quando há um kernel mais novo, do mesmo tipo do que está rodando, instalado; 0 quando nenhum dos dois; e fica **ausente** quando o host não consegue dizer. Só o kernel é comparado: ao contrário de `needs-restarting -r` na família Red Hat, uma biblioteca ou um serviço atualizado e não reiniciado não conta. As verificações de saúde então dizem isso ("este sistema não tem marcador de reinício necessário nem arquivos de kernel para comparar"), não "não".
- **Desligamento limpo ou não.** O agente grava um marcador quando o sistema o para. Depois que a máquina liga de novo, um marcador do boot anterior significa desligamento limpo (`epiak_last_shutdown_clean 1`); sem ele, não foi limpo (`0`). A primeira partida numa máquina é uma linha de base e não diz nada. Um reinício planejado é só uma marca nos gráficos; apenas o não limpo abre um incidente, por uma hora. Uma fraqueza: um agente que você parou à mão e não religou antes de um travamento aparece como limpo.
- **Atualizações pendentes.** `epiak_updates_pending{kind="all"|"security"}` de `apt`, `dnf` (ou `yum`) e `apk`, lidas das listas que a máquina já tem; o Epiak nunca as atualiza (informa a idade delas, `epiak_updates_lists_timestamp_seconds`). A contagem é feita por simulação (`apt-get -s`, `dnf --cacheonly check-update`, `apk version -l '<'`) com argumentos fixos, sem shell e na menor prioridade, em segundo plano, só quando os pacotes instalados ou as listas mudam no disco, no máximo a cada 30 minutos. As de segurança são contadas à parte onde o sistema diz quais são (apt e dnf); no Alpine só se sabe o total. Outros gerenciadores de pacotes não são lidos.
- **Em um contêiner** (um LXC do Proxmox, por exemplo), o kernel é o do nó: o agente não envia contador de OOM, relógio, flags de falha nem veredito de desligamento, e diz isso; o agente do próprio nó os informa. O marcador de reinício e as atualizações do contêiner são enviados.

Cerca de cinco séries num host saudável. Cada uma das sete regras acima é um limite como os outros: pode ser desligada, ter outro valor ou severidade, ou ser alterada para um host.

### Portas em escuta e o firewall

Dois coletores, `listeners` e `firewall`, mandam os dados ao servidor, não como séries. O agente lê
`/proc/net/tcp{,6}` e `udp{,6}` e, **só para uma porta nova**, qual programa a mantém (uma volta por
`/proc/<pid>/fd`; só o nome do programa, nunca a linha de comando). Lê o estado de `ufw`, `nftables`,
`firewalld`, `iptables`, `ip6tables` e `pve-firewall` pelo systemd (no OpenRC, por `/run/openrc`: iniciado, com falha ou nenhum dos dois), e um hash e a contagem de regras de
`/etc/ufw/*.rules` e `ufw.conf`, `/etc/default/ufw`, `/etc/nftables.conf`, o `/etc/nftables.nft` do Alpine e `/etc/sysconfig/nftables.conf`, com os arquivos que as linhas `include` deles nomeiam, direta ou por outros arquivos incluídos (um nome relativo é procurado em `/etc`, como o `nft` faz; curinga só no nome do arquivo; só arquivos comuns sob `/etc`, sem nenhum link no caminho; no máximo 64, e um arquivo com caracteres incomuns no nome (um espaço, um `#`) não é lido; os exemplos que a família Red Hat instala em `/etc/nftables` não são lidos enquanto nenhum `include` os nomeia), `/etc/iptables/rules.v4` e
`rules.v6` (no Alpine: `rules-save` e `rules6-save`, ignorando os contadores que o `iptables-save -c` escreve), `/etc/sysconfig/iptables` e `ip6tables`, `/etc/firewalld/firewalld.conf`, `direct.xml`,
`zones/*.xml` e `ipsets/*.xml`, e `/etc/pve/firewall/*.fw`: nunca o conteúdo, e não executa nada (nem
`iptables`, nem `nft`). Uma política padrão que recusa (`policy drop`, `:INPUT DROP`,
`DEFAULT_INPUT_POLICY="DROP"`) conta como uma regra, então afrouxá-la para aceitar é "regras removidas".
Um socket UDP na faixa de portas de saída (o 51820 do WireGuard) entra na lista depois de ficar por três
rodadas, marcado assim, e nunca gera alerta. O primeiro relatório de um host é a linha de base: nada nele
é "novo".

**O que é visto, e quando.** O Epiak lê o estado do serviço do firewall e seus arquivos de configuração, nunca o
conjunto de regras em memória. Uma mudança feita só em tempo de execução (`nft flush ruleset`, `iptables -F`,
`firewall-cmd` sem `--permanent`) não é vista até ser salva na configuração. Se uma porta nova pode ser
alcançada é testado de novo quando a configuração muda e uma vez por dia, não quando as regras em memória mudam.

Para que um instante não vire alerta: o agente só manda um firewall que perdeu algo (um serviço parado ou
removido, um arquivo sumido, menos regras) quando a rodada seguinte lê o mesmo; um arquivo lido enquanto
quem o escrevia o tinha esvaziado, ou o `/etc/pve` ausente enquanto o serviço do cluster reinicia, não
dizem nada. Uma perda termina assim que os arquivos e as contagens de regras voltam ao que eram, não só um
dia depois. Uma porta que some de um relatório para de gerar alerta depois de 15 minutos, então uma porta
que você fecha se recupera nesse prazo, e um serviço que volta a escutar dentro dele não muda nada. Ela é
guardada por um dia: se voltar, é a mesma porta (nada é dito, a primeira vez em que foi vista se mantém),
mas o servidor conecta a ela de novo, e ela só volta a gerar alerta se responder e ninguém a tiver
desativado; desative uma porta que vai e volta para silenciá-la. *Porta fechada* é registrada, com a hora em
que a porta sumiu, quando o dia acaba. O arquivo `.fw` de um
convidado do Proxmox que some junto com o convidado é uma mudança, não uma perda. Passando de 64
arquivos, o relatório guarda inteiros os arquivos do próprio host e corta os dos convidados, e um arquivo
de um diretório cortado nunca conta como sumido.

O **servidor** observa se uma porta nova é alcançável: uma conexão TCP, a partir do servidor, ao
endereço que o Epiak já tem do host, uma vez quando a porta é nova, de novo quando o firewall do host
muda, e uma vez por dia; nunca depois que você desativa a porta. Nunca conecta a portas UDP (uma conexão
não as prova alcançáveis), a portas que só a própria máquina alcança, nem a endereço que o agente
indique. A resposta vale para as escutas curinga da porta (`0.0.0.0`, `::`) e para aquele endereço só:
uma porta presa a outro endereço específico do host aparece como não verificada. Desligue
em Configurações > Servidor (*Verificar a partir deste servidor se uma porta nova é alcançável*);
desligada, nenhuma porta gera alerta como alcançável. Na página do host, **Portas e firewall** lista as
portas (uma porta publicada pelo Docker é marcada: as regras do firewall do host não valem para ela), e um
operador pode **Desativar** qualquer uma delas, nova ou não, inclusive uma que só esta máquina alcança:
uma porta desativada nunca gera o alerta e o servidor nunca conecta a ela, até alguém **Ativar** de
novo. Vale por protocolo e porta e não expira, então ela continua desativada quando a porta fecha e
volta, ou quando uma porta que só esta máquina alcançava abre para outras máquinas.

| Limite | Abre um incidente quando | Por | Gravidade |
|---|---|---|---|
| Porta nova alcançável por outras máquinas | uma porta TCP aberta na última semana respondeu à conexão do servidor e ninguém a desativou; fecha ao ser desativada, ou 15 minutos depois de a porta fechar | nenhum | média |
| Proteção do firewall reduzida | o serviço do firewall parou ou foi removido (ou o ufw foi desligado), ou por um dia depois de regras ou de um arquivo de configuração se perderem, até voltarem | nenhum | média |
| Configuração do firewall mudou | um arquivo do firewall mudou de outra forma; por uma hora | nenhum | informação |

### Os serviços de um host

O agente também envia a lista dos serviços do host, fora das séries (não acrescenta nenhuma), a cada 60
segundos quando ela mudou e depois de cada conexão: toda unidade systemd carregada do tipo `.service`,
com o estado dela e se um timer a inicia, ou, no OpenRC, os serviços iniciados ou com falha. Nada mais
da unidade sai do host: nem descrição, nem linha de comando, nem ambiente. Uma lista tem no máximo 512,
primeiro os que falharam; o servidor guarda só o que parece nome de unidade. Um agente anterior à
versão 0.7.5 não envia a lista.

Na página do host, **Serviços** lista todos eles, com as visões todos, com falha, agendados e não
monitorados, cada uma com a sua contagem, e uma busca. Um operador desliga o monitoramento de um serviço
num gesto só, e liga de novo: um serviço deixado de fora nunca abre *Um serviço falhou* nem *Uma tarefa
agendada falhou* naquele host, e um incidente aberto nele é encerrado na avaliação seguinte ("O Epiak
não monitora mais o serviço backup no host nas1"); os outros serviços do host continuam monitorados.
Ligado de novo, um serviço que ainda está com falha abre o incidente dele depois do tempo do limite. A
escolha vale por host e unidade, separada da lista: continua valendo enquanto a unidade some de um
relatório e volta a valer quando ela reaparece, acompanha o host quando ele é renomeado e vai embora
com ele. O incidente de um serviço ou de uma tarefa agendada com falha também oferece **Deixar de
monitorar este serviço**, mesmo num host cujo agente não envia a lista. Cada mudança fica no registro de
auditoria (`service.unwatch`, `service.watch`).

### Checagens de saúde na página do host

Sob o cabeçalho do host, **Checagens de saúde** lista, em palavras: há quanto tempo ligou e se o desligamento anterior foi limpo, encerramentos por falta de memória nas últimas 24 horas, falhas do kernel, o relógio, as atualizações pendentes (e quantas são de segurança), se um reinício é necessário, a versão e a conexão do agente e o swap. Uma linha no alto diz "Tudo certo" ou "2 pedem atenção"; o que não se sabe é contado ao lado, nunca como certo. O que precisa de alguém aparece em cor, com a severidade e um link para o incidente; o resto é cinza. A lista é feita pelo servidor a partir dos mesmos incidentes e séries de todo o resto (`GET /api/v1/hosts/{name}/health`), então não pode discordar deles. Um host sem agente mostra só o que as outras fontes dele dão.

## Limites

Cada limite tem um valor, um tempo durante o qual a condição deve persistir antes que um incidente seja aberto e uma severidade. O pacote Linux:

| Limite | Abre um incidente quando | Por | Severidade |
|---|---|---|---|
| Uso do sistema de arquivos | um sistema de arquivos está mais de 90% cheio | 5 min | média |
| Inodes usados | um sistema de arquivos usou mais de 90% de seus inodes | 10 min | média |
| Memória disponível | menos de 5% da memória está disponível | 10 min | alta |
| Uso de swap | mais de 80% do swap está em uso | 15 min | média |
| CPU ocupada | a CPU está mais de 95% ocupada | 15 min | média |
| Um serviço falhou | um serviço do host falhou (uma unidade systemd ou um serviço do OpenRC) e não voltou: enquanto ele está só tentando subir de novo, continua contando como falho, até uma execução terminar bem | 1 min | alta |
| Uma tarefa agendada falhou | um serviço que um timer do systemd inicia terminou a última execução com erro. O timer roda de novo sozinho, então fica registrado sem mensagem | 1 min | info |
| Erro no sistema de arquivos | um sistema de arquivos relata erro de dispositivo, ou `/` está somente leitura | 1 min | alta |
| Temperatura alta | o sensor mais quente da máquina passa de 85 °C | 5 min | alta |
| Temperatura crítica | o sensor mais quente da máquina passa de 95 °C | 1 min | crítica |
| Falta de memória | o kernel encerrou um programa por falta de memória nos últimos 30 minutos | nenhum | média |
| Falta de memória, repetidamente | o kernel fez isso três vezes ou mais nos últimos 30 minutos | nenhum | crítica |
| Reiniciou sem desligar direito | a máquina reiniciou e o agente não foi parado pelo sistema antes (um travamento, por exemplo); por uma hora. Em uma possível queda de energia não abre nada: veja [Incidentes](incidents.md) | nenhum | crítica |
| Falha do kernel sinalizada | o kernel sinalizou erro de máquina, página de memória com defeito, oops, aviso ou soft lockup; até um boot sem a falha | nenhum | média |
| Relógio fora de sincronia | o relógio do kernel não está sincronizado há 15 minutos | 15 min | média |
| Reinício necessário há uma semana | um reinício é necessário há mais de 7 dias | nenhum | info |
| Atualizações de segurança esperando há uma semana | há atualizações de segurança pendentes há mais de 7 dias | nenhum | info |

A temperatura vem dos sensores de hardware da máquina. Um host sem sensores (máquina virtual, contêiner) não tem limite a vigiar; um sensor que marca 0 ou mais de 150 °C é um chip sem sensor de verdade e é ignorado. Veja [Temperatura](#temperatura).

Antes de manter um valor novo, o formulário do limite mostra quantos incidentes esse valor teria aberto nos últimos 30 dias, e quantos o limite realmente abriu nesse período. É uma estimativa a partir das séries guardadas, com resolução de 5 minutos; por isso uma quebra de poucos minutos pode ser contada de outro jeito pela verificação ao vivo. A estimativa não salva nada.

Limites de espaço ignoram sistemas de arquivos de rede (NFS, SMB, 9p, Ceph, Gluster): a máquina que serve o volume o monitora, então um volume cheio gera um incidente, não um por cliente.

O pacote Proxmox VE:

| Limite | Abre um incidente quando | Por | Severidade |
|---|---|---|---|
| Nó offline | o cluster vê um nó offline, mesmo que ele ainda responda a ping | 1 min | crítica |
| Uso de armazenamento | um pool de armazenamento está mais de 85% cheio | 10 min | média |
| Idade do backup | o último backup de um guest tem mais de 48 horas | 1 min | média |
| Parado embora inicie no boot | um guest configurado para iniciar no boot está parado | 5 min | alta |

Um guest que nenhum job de backup cobre é mostrado como um fato de sua configuração, não como um incidente.

Um guest que rodava e parou abre um incidente, mesmo que não inicie no boot: um desligamento por engano precisa ser ouvido. Se foi de propósito, reconheça o incidente ou ponha o host em manutenção. Um guest que já estava parado quando o Epiak o conheceu, não rodou desde então e não inicia no boot (um modelo, uma máquina de teste) está em manutenção, assim como tudo que depende dele: sem incidente e sem tempo contado contra sua disponibilidade.

Uma máquina que liga sob demanda roda, então vai parar "por engano" toda vez. Marque **Sob demanda** na página do host dela: enquanto o guest está parado nada alerta e ele aparece em manutenção; enquanto roda, é monitorado como de costume. Para parar de vigiar um guest de vez, **Desativar host**: o leitor o mantém desativado, enquanto um host que você remove é criado de novo na próxima leitura.

### Valor de um limite para um host

Um host pode ter seu próprio valor, tempo, margem ou severidade para um limite, ou tê-lo desativado. Os outros hosts mantêm os valores do limite.

```sh
# o id do limite
curl -H "Authorization: Bearer $TOKEN" https://epiak.example.com:8443/api/v1/thresholds
# valor próprio do db-01: sistemas de arquivos até 97% são aceitáveis lá
curl -X PUT https://epiak.example.com:8443/api/v1/thresholds/3/hosts/db-01 -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"value": 97, "enabled": true}'
# volta aos valores do limite
curl -X DELETE https://epiak.example.com:8443/api/v1/thresholds/3/hosts/db-01 -H "Authorization: Bearer $TOKEN"
```

Campos omitidos mantêm o valor do limite; `"enabled": false` desativa o limite apenas para aquele host.

## Adicionando um cluster Proxmox VE

O Epiak lê um cluster através de sua API com um token que só pode ler. Em qualquer nó, como root:

```sh
pveum user add epiak@pve --comment 'Epiak, read only'
pveum acl modify / --users epiak@pve --roles PVEAuditor
pveum user token add epiak@pve monitor --privsep 0
```

O último comando imprime o segredo do token apenas uma vez. `PVEAuditor` concede apenas privilégios `*.Audit`; o Epiak testa o token quando o cluster é adicionado e recusa qualquer um que possa alterar algo.

Depois **Hosts › Adicionar cluster Proxmox VE**, com o endereço de qualquer nó (`https://192.0.2.10:8006`), o id do token (`epiak@pve!monitor`) e o segredo:

1. **O certificado.** No primeiro contato, o Epiak mostra a impressão digital do certificado que o nó apresentou. Compare-a com a do próprio nó (`pvenode cert info`, linha `pveproxy-ssl.pem` ou `pve-ssl.pem`) e confirme. O Epiak o mantém e recusa qualquer outro certificado posteriormente. Um certificado de sua própria autoridade pode ser fornecido como CA.
2. **O teste.** O Epiak lê o cluster uma vez e informa o que fará: os hosts que adicionará, os que adotará e os guests parados que ficarão em manutenção.
3. **Salvar.** O cluster passa a ser lido a cada minuto a partir de então.

Pela API, `POST /api/v1/proxmox/test` com o mesmo corpo responde `422 tls_unknown` com a impressão digital em `params.fingerprint` no primeiro contato; envie-a de volta como `tls_fingerprint`, depois `POST /api/v1/proxmox/clusters`:

```sh
curl -X POST https://epiak.example.com:8443/api/v1/proxmox/clusters -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{
    "name": "homelab", "url": "https://192.0.2.10:8006",
    "token_id": "epiak@pve!monitor", "secret": "…",
    "tls_fingerprint": "6C:1A:…"
  }'
```

`GET /api/v1/proxmox/clusters/homelab` mostra o estado do leitor: a última leitura e quanto tempo levou, o último erro e os nós, guests, pools de armazenamento e séries lidos.

O endereço não leva usuário nem senha (a credencial é o token). Um cluster salvo com eles por uma
versão antiga aparece sem eles, com `"url_has_credentials": true` e um aviso na página; salve o
cluster para guardar o endereço limpo. O Epiak também registra um aviso na partida até lá.

### O que se torna um host

- Cada nó e cada guest é um host. Um host que já existe com o mesmo nome ou endereço é adotado, não duplicado: ele mantém suas verificações, rótulos e dependências.
- Um guest depende de seu nó. Quando migra, a dependência o segue dentro de um minuto; dependências que você adicionou manualmente permanecem.
- Um guest recebe ping no endereço que seu agente ou configuração fornece, enquanto está em execução. Um guest sem endereço obtém seu estado do cluster: ativo enquanto executa, inativo quando para depois de rodar ou embora inicie no boot, em manutenção quando nunca rodou aqui.
- Um guest que sai do cluster leva consigo o host que o Epiak criou para ele; um host adotado permanece, desvinculado.
- Toda alteração fica no log de auditoria, por `proxmox:homelab`.

Quando a API do cluster para de responder, os hosts cujo estado vem do cluster são impactados por um único incidente no cluster, e uma única mensagem é enviada; suas séries param em vez de mostrar os últimos valores.

### O que é lido

A cada minuto: o quorum do cluster e o uso de cada nó, guest e pool de armazenamento. A cada 15 minutos: a configuração de cada guest (se inicia no boot, seu endereço) e os backups em cada armazenamento de backup. As séries têm os nomes que o [prometheus-pve-exporter](https://github.com/prometheus-pve/prometheus-pve-exporter) lhes dá (`pve_up`, `pve_cpu_usage_ratio`, `pve_memory_usage_bytes`, …), com rótulos `cluster` e `host`, para que dashboards do Grafana construídos para ele continuem funcionando. O Epiak adiciona `pve_guest_last_backup_timestamp_seconds`.

## Arquivos de configuração

A exportação inclui o pacote de um host quando um administrador o escolheu, os valores por host de cada limite sob `hosts` e os clusters, com seu token como placeholder:

```yaml
proxmox_clusters:
  homelab:
    url: https://192.0.2.10:8006
    token_id: epiak@pve!monitor
    secret: proxmox/homelab/token
    tls_fingerprint: 6C:1A:…
```

Importado no mesmo servidor, o placeholder mantém o segredo armazenado; em um novo servidor, a importação o solicita. Veja [Arquivos de configuração](configuration-files.md).

## Suas próprias regras, em PromQL

Os limites dos pacotes cobrem os casos comuns. Para qualquer outro, escreva uma regra: **Configurações >
Limites**, no fim da página, **Avançado: regras em PromQL** (fechada até você abrir, e aberta quando
existe alguma regra).

Uma regra tem nome, expressão, duração, severidade e rótulos. A expressão retorna as séries **em
violação**, então a comparação faz parte dela: `node_load1 > 8`, `up == 0`,
`rate(http_errors_total[5m]) > 1`. **Verificar agora** executa a expressão e diz quantas séries ela
retorna neste momento, com algumas delas; ao salvar ela também é verificada, e uma que não
interpreta ou não roda dentro dos limites de consulta é recusada.

- Uma série que permanece na resposta pela duração abre um incidente, no host indicado pelo rótulo
  `host` (como num limite de pacote, retido enquanto o host está fora). Uma série sem host abre um
  incidente próprio, com o nome da instância.
- Uma série que sai da resposta fecha o incidente na hora. Se a própria consulta falha, os
  incidentes abertos ficam como estão.
- Uma regra pode ser desligada, editada e excluída; desligada ou excluída, seus incidentes abertos
  são fechados. Regras não pertencem a um pacote, então um host não pode ter valores próprios para ela.
- Os rótulos são notas guardadas com a regra; aparecem no nome do incidente.

As regras fazem parte do arquivo de configuração (`rules:`, por nome), e toda alteração fica no log de auditoria.
