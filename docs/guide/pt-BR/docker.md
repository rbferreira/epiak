# Contêineres Docker

Num host com o [agente Linux](agent.md), o Epiak lê os contêineres do Docker do host: nome, imagem,
estado, saúde, reinícios, saídas, CPU, memória, rede. Nada é instalado nem configurado: o coletor
`docker` faz parte do pacote linux, e o agente acha sozinho o socket do Docker. Um host sem Docker
não custa nada a mais. A decisão por trás disso é a
[ADR-0019](../../decisions/0019-collect-docker-containers-through-the-agent-as-sub-objects-of-their-host.md).

## O que é lido

- **O Docker**, pelo socket, `/var/run/docker.sock` (ou o `/run/podman/podman.sock` do Podman como
  root), com requisições `GET` a um conjunto fixo de caminhos apenas: a versão, a lista de contêineres, os
  detalhes de um contêiner, os eventos de contêineres desde o último minuto e, só no Podman, os
  detalhes de um contêiner que acabou de parar, para saber se uma pessoa o parou. Uma vez por
  minuto; só os contêineres que mudaram são lidos em detalhe.
- **O uso**, dos arquivos cgroup v2 do kernel de cada contêiner em execução (tempo e limite de CPU,
  memória sem o cache de arquivos, limite de memória, swap, processos) e os bytes de rede dele. A
  chamada `stats` do Docker nunca é usada.
- **Dos labels de um contêiner, só** `com.docker.compose.project`, `com.docker.compose.service` e os
  do Coolify: `coolify.managed`, `coolify.type`, `coolify.applicationUuid`, `coolify.serviceUuid`,
  `coolify.databaseUuid` e `coolify.pullRequestId`.

Cada contêiner tem cerca de 15 séries enquanto roda e 6 parado: `epiak_container_running`,
`epiak_container_exits_total`, `epiak_container_cpu_seconds_total`,
`epiak_container_memory_working_set_bytes` e assim por diante, com o nome do contêiner como label; a
imagem fica só em `epiak_container_info`. `epiak_docker_up` diz se o Docker respondeu. Um host mostra
no máximo 150 contêineres, primeiro os que rodam; os demais aparecem contados como "mais não
mostrados".

Um contêiner mantém o nome, e o histórico, quando o Compose o recria com outro id. Uma aplicação do
Coolify mantém um nome só entre deploys (o Coolify acrescenta uma data ao nome do contêiner a cada
deploy, e o Epiak a deixa de fora). Uma saída depois de um `docker stop` ou `docker kill` é
distinguida de uma saída que ninguém pediu.

## Onde você os vê

- **A página do host** tem uma seção **Contêineres** quando o host tem Docker ou Podman (e nenhuma
  quando não tem). O cabeçalho diz o motor e a versão, quantos contêineres estão em execução e
  quantos parados, e quantos mais o agente deixou de fora ("3 a mais não mostrados"). Uma linha é o
  nome do contêiner, uma etiqueta só quando algo precisa de alguém (*Incidente*, *Healthcheck falhando*,
  *Reiniciando*, *Saiu*, *Sem memória*, *Sumiu*) e o estado em palavras: "em execução há 3 d", "saiu
  há 2 h com código 137", "parado há 5 h". Uma segunda linha só aparece quando há o que dizer: a
  imagem como `repositório:tag`, o projeto Compose, a saúde, os reinícios das últimas 24 horas e o
  recurso do Coolify, como link, quando o contêiner pertence a um. CPU e memória ficam à direita, lidas
  para o host inteiro numa consulta só. O que precisa de alguém vem primeiro, depois o que está em
  execução, por nome, depois o que está parado. Acima de dez contêineres há um campo de filtro; acima de
  trinta a seção recolhe para os que precisam de alguém, com **Mostrar todos**.
- **Contêineres**, a quarta escolha de **Hosts** (ao lado de *Lista*, *Árvore* e *Mapa*), lista todos
  os contêineres de todos os hosts: os contadores são as visões (*Pedem atenção*, em que ela abre
  quando conta algo, *Em execução*, *Parados*, *Todos*), a busca acha um nome, uma imagem, um host ou
  um projeto Compose, e as linhas ficam agrupadas sob o host. A visão e a busca ficam no endereço
  (`/hosts?view=containers&show=all&q=web`); o endereço antigo `/containers` ainda abre esta tela.
- **A página própria de um contêiner** (o nome numa linha, ou **Gráficos** no menu dela) tem os
  gráficos: CPU em núcleos, memória com o limite desenhado como linha tracejada, rede, e as saídas e
  mortes por falta de memória.
- **As últimas 24 horas da visão geral** têm uma linha para o que os contêineres fizeram: uma saída que
  ninguém pediu, uma imagem nova atrás de um nome, uma morte por falta de memória, um sumiço. São
  informação, não incidentes; uma linha vale por um host, um tipo e uma hora, então um contêiner que
  reinicia repetidamente é uma linha só.
- **O servidor MCP** tem `list_containers` (só leitura). Ele devolve host, nome, imagem, estado, saúde,
  projeto Compose e incidente aberto de cada contêiner, e nunca rótulos, portas, ids ou ambiente.

Operadores e administradores também veem a ação da linha e o menu **···**; quem só vê, vê os
contêineres e os gráficos e nada para apertar.

## O que abre um incidente

| Regra | Abre quando | Fecha quando | Padrão |
|---|---|---|---|
| Saiu | um contêiner para sozinho com erro (uma saída que ninguém pediu) e fica parado por um minuto | ele roda de novo | alta |
| Reinícios repetidos | sai sem ser pedido pelo menos quatro vezes em 30 minutos | fica 30 minutos quieto | alta |
| Sem memória | o kernel matou um processo dele por falta de memória (nos últimos 15 minutos) | 15 minutos quieto | média |
| Healthcheck falhando | o teste de saúde falha por dois minutos | fica saudável, ou some (*Saiu* assume) | alta |
| Imagem trocada | a imagem atrás de um nome mudou (na última hora) | uma hora depois | info |
| Docker inacessível | o motor não responde | volta a responder | alta |
| Sumiu | um contêiner que você **espera** some da lista do motor | volta, ou você o esquece | alta |

Um `docker stop` (ou um `podman stop`) não abre nada. Enquanto o Docker não responde, os contêineres dele estão *desconhecidos*,
não falhos: nenhum incidente de contêiner abre ou fecha por causa disso. Quando o host cai, só o
incidente do host abre, e quando uma aplicação do Coolify é parada, só o do Coolify. Os limites ficam na
seção **Limites** do host como os de qualquer pacote, e podem ser mudados por host.

O primeiro relatório de um host é uma linha de base silenciosa: contêineres já parados ou em execução
quando o agente os lê pela primeira vez não são eventos, e as saídas são contadas a partir daí.

### Contêineres esperados

Um contêiner que simplesmente some de uma lista pode ser um deploy que você quis. Marcar um com
**Esperar** diz o contrário: ele deve estar sempre ali, e se o motor deixar de listá-lo o Epiak abre
*Sumiu*. **Deixar de esperar** tira a marca. Um contêiner que sumiu e é esperado mantém a linha até
voltar ou você o esquecer; um que não é esperado deixa uma linha na linha do tempo da visão geral e a
linha dele some depois de 30 dias. **Esquecer**, no menu de um contêiner que sumiu, o remove agora, depois
de uma confirmação; fecha o incidente que ele abriu. Um contêiner que o agente ainda lista não pode ser
esquecido.

Marcar e esquecer ficam no registro de auditoria (`container.update`, `container.forget`).

## O que nunca é lido

- Variáveis de ambiente, montagens e volumes, logs, a saída do healthcheck, mensagens de erro e todos
  os outros labels. Labels costumam guardar segredos (as senhas de um proxy reverso, por exemplo):
  são descartados no momento em que a resposta é lida, antes que qualquer outra parte os veja.
- O Epiak **não consegue iniciar, parar, reiniciar, executar comandos, baixar imagens nem alterar**
  um contêiner. O agente não tem código que envie nada além dessas requisições `GET`, e o
  servidor não tem como pedir isso a ele.

## Podman, Docker sem root, sistemas antigos

- **Podman como root** (`/run/podman/podman.sock`, do `podman.socket`) é lido pela API compatível com
  o Docker. O socket **não vem ligado** (nem na família Red Hat, nem no Ubuntu): rode
  `systemctl enable --now podman.socket`. Sem ele o agente não tem socket para ler e o host não mostra
  contêineres, sem nenhuma mensagem. O Podman 5 no AlmaLinux 9 é lido do mesmo jeito que o 4.9. Cada conexão inicia um processo curto `podman system service`, então espere um por minuto.
  - **`podman stop` não é uma falha.** O Podman não registra um stop, então o agente consulta o
    registro do próprio Podman sobre se uma pessoa parou o contêiner (`podman stop`, `kill`,
    `pod stop` ou parar a unidade systemd dele). `podman restart` e uma política de reinício são
    distinguidos pela ordem dos eventos do Podman. Isso exige **Podman 4.7 ou mais novo** (o Ubuntu
    24.04 tem o 4.9). Num Podman mais antigo, uma saída que termina com 0, 137 ou 143 (o que um stop
    deixa) aparece como desconhecida e não é contada, e qualquer outro código de saída é contado
    como falha.
  - **Contêineres removidos ao sair** (`--rm`, que as unidades Quadlet usam) já sumiram quando se
    poderia perguntar: parar a unidade deles só é distinguido de uma falha quando o programa termina
    com 0, 137 ou 143.
  - **O contêiner infra de um pod** (chamado `<12 hex>-infra`) aparece como qualquer contêiner; ele
    guarda as portas publicadas do pod.
  - Healthchecks, CPU, memória e rede funcionam com os gerenciadores de cgroup systemd e cgroupfs do
    Podman. Um contêiner cujo processo principal é morto por falta de memória não deixa contagem de
    OOM (o Podman não registra isso); a saída dele, que ninguém pediu, continua aparecendo.
- **Docker e Podman no mesmo host.** Lê-se um motor só, nunca os dois: o primeiro, Docker depois
  Podman, que responde e tem contêineres. Um Docker instalado mas parado, ou sem contêineres, não
  esconde o Podman; com contêineres nos dois, o Docker é lido e os do Podman não. A série
  `epiak_container_engine_up{engine="docker"|"podman"}` diz se cada socket respondeu (só num host
  com os dois sockets), e `epiak_docker_up` se o motor lido respondeu.
- **Limite conhecido, uma morte por memória num piscar:** um contêiner cujo processo filho é morto por
  falta de memória e que sai em cerca de 0,3 segundo pode aparecer como queda sem a morte por memória
  contada.
- **Docker e Podman sem root** (um socket em `/run/user/<uid>/`) **não são lidos**. Os contêineres
  deles não aparecem.
- **cgroup v1** (Ubuntu 20.04, Debian 10, layouts híbridos): estados, saúde, saídas e imagens são
  lidos; CPU, memória e rede não, e a tela diz "uso indisponível".
- **Docker anterior ao 20.10** (API 1.41) não é lido.
- Se o `docker.service` foi parado de propósito, o agente não toca no socket, porque o systemd
  iniciaria o Docker de novo por causa dele; o Docker aparece como fora do ar.
- **Docker dentro de um contêiner LXC** é lido por um agente instalado nesse LXC, não pelo agente do
  nó Proxmox.

## O custo

Cada contêiner tem cerca de 11 séries em média (15 enquanto roda com limites, 6 parado), e a lista tem
cerca de 440 bytes por contêiner. Antes de um pacote ser aplicado, a escolha de **pacote** do host mostra
as séries que ele vai manter, e quantas delas são dos contêineres: elas são contadas como são, sem
escala. No máximo 150 contêineres por host são lidos.
