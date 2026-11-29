# Descoberta de rede

O Epiak pode procurar dispositivos nas redes que você registrar e listar o que responde, para que
adicionar um host seja um clique em vez de digitar um endereço. Fica **desligada até você registrar
uma faixa e pedir uma varredura**: nada é varrido por conta própria, e só as faixas registradas por
você são varridas.

A descoberta não precisa de nada além do que a checagem de ping já precisa: nenhuma capability
extra, nenhum socket raw. Uma varredura envia um eco ICMP como a checagem de ping envia (socket sem
privilégio, ou raw só se o processo já tiver `CAP_NET_RAW`) e abre conexões TCP comuns; um dispositivo que
respondeu é então perguntado pelos seus nomes com duas perguntas UDP comuns (veja *Quem é o
dispositivo*). Nada mais. Um dispositivo que não responde nem ao eco nem a nenhuma porta tentada não é
encontrado.

## Faixas

**Ajustes › Descoberta › Adicionar faixa**: um nome e a faixa em CIDR (`192.168.1.0/24`). Só IPv4 é
varrido, e uma faixa maior que /16 é recusada. Antes de salvar, o formulário diz quantos endereços
há e quanto tempo uma varredura leva no ritmo atual.

Registrar uma faixa não varre nada. Para varrer, clique em **Varrer agora**. Uma varredura roda por
vez; as outras esperam na fila, e a tela mostra a que está rodando e as que esperam.

Cada faixa também pode ter uma **agenda**, desligada por padrão. Ligada, a faixa é varrida de novo a
cada intervalo, uma hora no início e alterável de 10 minutos a 7 dias. Uma varredura que começaria
com a anterior da mesma faixa ainda rodando ou na fila é pulada e registrada no log.

## Ritmo e portas

Valem para todas as faixas.

| Ritmo | Sondagens por segundo | Espera por conexão | Uma /24, lista curta |
|---|---:|---:|---|
| Silencioso | 20 | 2 s | cerca de 6 min |
| **Normal** (padrão) | 50 | 1 s | cerca de 2 min |
| Rápido | 100 | 1 s | cerca de 1 min |

Uma varredura nunca passa do ritmo, por mais endereços que sonde ao mesmo tempo. O Normal é baixo o
bastante para não alarmar a maioria dos sistemas de detecção de intrusão; o Silencioso serve para um
link lento ou um IPS rígido.

A **lista curta** (padrão) tem cerca de 25 portas, cada uma sugerindo uma checagem; a **lista
longa** tem as 100 portas TCP mais comuns (cerca de 9 minutos para uma /24 no Normal). As **portas
extras** que você adicionar são tentadas em todas as faixas.

## A lista de encontrados

**Dispositivos encontrados** (a partir de Ajustes › Descoberta) lista, para cada dispositivo: o
endereço, os nomes que o DNS reverso dá, o endereço MAC, as portas abertas, quando foi visto pela
primeira e pela última vez, e as checagens e o pacote que as portas sugerem.

- O **endereço MAC** vem da tabela de vizinhos do próprio servidor, então só dispositivos no mesmo
  segmento de rede do servidor têm um. Outras VLANs mostram endereço, nomes e portas.
- Um dispositivo que um host já monitora (o host tem o endereço dele) aparece assim.
- Um dispositivo não visto por **90 dias** sai da lista, a menos que esteja marcado como conhecido,
  ignorado, ou tenha virado host.

### Adicionar hosts

**Adicionar como host** numa linha, ou marque várias e use **Adicionar como hosts**: cada
dispositivo vira um host com o nome do primeiro rótulo do nome DNS (ou `ip-192-0-2-7`), com uma
checagem de ping e as checagens que as portas abertas sugerem: uma checagem TCP com o nome do
serviço (`ssh` para 22, `smb` para 445, ...), e para a 443 também uma checagem de validade do
certificado. As checagens sugeridas têm severidade Média. Se um dispositivo falhar, os outros são
adicionados do mesmo jeito, e a tela diz qual falhou.

O pacote que uma porta sugere (22 ou 9100 Linux, 3389 ou 9182 Windows, 8006 Proxmox VE por um
cluster) é mostrado, não aplicado: um pacote Linux num host sem agente nem exporter mostraria
gráficos vazios. Escolha-o na página do host quando ele tiver um agente.

### Conhecido e ignorado

- **Conhecido**: esperado, nada a fazer. Continua na lista.
- **Ignorar**: esconde o dispositivo e nunca mais o lista. **Mostrar › Ignorados** os traz de volta,
  e **Listar de novo** desfaz.

## O mapa da rede

O **Mapa da rede** (botão nesta tela, e **Mapa** ao lado de Lista e Árvore na tela de Hosts; o
endereço é `/network-map`) desenha o que o Epiak sabe da rede: os hosts monitorados e os
dispositivos encontrados que ainda não são hosts, um painel por sub-rede IPv4. A sub-rede é a faixa
registrada que contém o endereço (a mais específica, se várias contêm) ou a /24 em volta dele; um
host cujo endereço é um nome ou um endereço IPv6 fica em **Outros**. Um host e um dispositivo com o
mesmo endereço são um só nó.

- **A forma é o tipo.** Um losango é o que conecta (roteador, switch, ponto de acesso), um quadrado
  é uma máquina (nó Proxmox, servidor Coolify, servidor, NAS, estação), um círculo é um convidado ou
  uma aplicação (uma VM, um contêiner, um recurso do Coolify, tudo que roda em outro host), um
  triângulo é um dispositivo de ponta (impressora, câmera, celular, TV, IoT) e um hexágono é um
  dispositivo de tipo desconhecido. O tipo também está escrito na dica do nó e para leitores de tela.
- **Cor é só incidente aberto.** Um host com incidente aberto leva a cor da severidade, e o estado
  fica escrito sob o nome; um host impactado é médio. Todo o resto, inclusive um host saudável, é
  neutro. Um dispositivo encontrado que ninguém monitora é um **contorno tracejado**: não é um
  problema.
- **Árvore** (o padrão) põe a sub-rede na raiz, o gateway dela (o roteador de menor endereço, quando
  há um) embaixo, e os dispositivos sob ele, com um convidado abaixo da máquina em que roda. Muitos
  dispositivos sob o mesmo pai formam uma grade em vez de uma coluna alta. **Radial** põe a sub-rede
  no centro e cada nível num anel. A escolha fica guardada neste navegador.
- **Zoom** pelos botões, e role o desenho dentro do painel. A busca mantém os nós que combinam e os
  que estão acima deles.
- **Clique** num host para abrir a página dele; clique num dispositivo para abrir a lista de
  encontrados no endereço dele.

Só administradores leem a descoberta, então os demais veem apenas os hosts. A forma de um dispositivo
segue o tipo mostrado na lista de encontrados (palpite, ou escrito por uma pessoa).
## Quem é o dispositivo

Um dispositivo na lista também mostra um **tipo**, um **fabricante**, um **nome** e um **sistema**
aproximado. Nenhum deles é um fato; a tela diz de onde cada um vem.

- Os **nomes** vêm do DNS reverso e, para um dispositivo que respondeu, de mDNS (uma pergunta unicast
  à porta 5353 dele) e NetBIOS (UDP 137). São UDP comum, não exigem privilégio, esperam no máximo
  um segundo e ocupam um espaço do ritmo da varredura, como qualquer sonda, então contam para a
  taxa.
- O **fabricante** vem do registro do IEEE de prefixos de endereços MAC, por uma chave que fica
  **desligada por padrão**: *Ajustes › Descoberta › Fabricantes e descoberta passiva*. Ligada, o
  Epiak baixa o `oui.csv` de `standards-oui.ieee.org` para o diretório de dados e atualiza todo mês.
  Ele nunca vai junto com o Epiak. Desligada, o Epiak não faz nenhuma requisição ao IEEE e os
  dispositivos ficam sem fabricante. Se um download falhar, o motivo e a hora aparecem nessa tela, o
  Epiak tenta de novo mais tarde e mantém a tabela que já tem. O registro **pode estar errado ou
  faltar** (um endereço aleatório não tem fabricante), e onde quer que um fabricante apareça a tela
  diz isso.
- O **tipo** (`router`, `switch`, `access-point`, `printer`, `camera`, `nas`, `server`,
  `workstation`, `phone`, `tv`, `iot`, `unknown`) e o **sistema** (Windows, Linux ou tipo Unix,
  macOS, firmware) são palpites a partir das portas abertas, do fabricante e do nome, e aparecem
  marcados como palpites. O eco sem privilégio que o Epiak envia não devolve o TTL, então o palpite
  não o usa.

### Corrigir um dispositivo

**Detalhes** numa linha abre o que o Epiak sabe e deixa você escrever o nome, o fabricante e o tipo.
O que você escrever **vale mais** que o registro e os palpites e **é mantido** quando o dispositivo
for varrido de novo; a linha diz *editado*. Deixe um campo vazio para devolvê-lo a eles. As edições
ficam no log de auditoria (quais campos, não o que você escreveu), e o nome que você escreveu é o
que um host criado a partir do dispositivo recebe.

## Dispositivos novos

Um endereço MAC, ou um endereço sem MAC, nunca visto antes numa faixa é um **dispositivo novo**.
Ele aparece uma vez na linha do tempo das **últimas 24 horas** da visão geral como *dispositivo
novo* (um losango vazado: só informação; não é um incidente e ninguém é notificado) e continua em
destaque como **Dispositivo novo** na lista de encontrados até você abri-lo (**Detalhes**), marcá-lo
como conhecido ou ignorado, editá-lo ou adicioná-lo como host. O mesmo MAC em outro endereço (um
dispositivo que recebeu outro IP) não é novo; um MAC nunca visto num endereço já conhecido é.

## Regras

*Ajustes › Descoberta › Regras* (opcional). Uma regra casa por **faixa**, **portas abertas** (todas)
e uma palavra do **fabricante**, e sua ação é criar o host: com o **pacote** e os **rótulos** que
você escolher, do jeito que o *Adicionar como host* faz. É preciso casar pelo menos uma coisa.

As regras rodam depois de cada varredura e depois de uma sonda passiva, para dispositivos que nada
monitora e que você não marcou como conhecido ou ignorado. A primeira regra por nome que casar vale,
e um dispositivo ganha host de uma regra **uma vez**: não de novo numa varredura seguinte, nem se
você remover o host. O host leva o rótulo `discovered_by` com o nome da regra, e a lista de
encontrados cita a regra. Remover uma regra mantém os hosts dela; remover uma faixa remove as regras
que valem só para ela. As regras são auditadas e estão no arquivo de configuração.

## Descoberta passiva

*Ajustes › Descoberta › Fabricantes e descoberta passiva*, desligada por padrão, só no Linux. O
Epiak escuta as notificações de vizinhos da pilha de rede do próprio servidor (`RTM_NEWNEIGH`): não
exige privilégio e não envia nada. Um vizinho dentro de uma faixa registrada é **sondado sozinho**
(eco e a lista de portas, no ritmo) e entra na lista de encontrados, mesmo que não responda a
nenhuma sonda, já que o kernel resolveu o MAC dele; um vizinho fora de todas as faixas é
**ignorado**. Só vê dispositivos que falam com este servidor ou passam pelo seu segmento, e o mesmo
vizinho não é sondado de novo por dez minutos.

**IPv6**: os endereços da tabela de vizinhos IPv6 do kernel são ligados ao dispositivo de mesmo MAC
e aparecem nos detalhes dele. Nenhuma faixa é varrida em IPv6, e um vizinho IPv6 sem dispositivo
com aquele MAC não é listado.

## Varredura por um agente

O servidor só vê os endereços MAC do próprio segmento de rede. Uma faixa em outra VLAN pode ser
varrida **por um agente que esteja nela**: em **Ajustes › Descoberta**, o formulário da faixa tem
**Varrer a partir de**, com *O servidor* (o padrão) ou um agente. Um agente só é oferecido se o host
dele tem um endereço **dentro da faixa**; um agente que tem um, mas é antigo demais para saber a
tarefa, aparece sob o campo com o motivo, e passa a ser oferecido quando for atualizado.

Uma faixa varrida por um agente **nunca é varrida pelo servidor**: nem por Varrer agora, nem pela
agenda, nem por uma importação. O agente faz as mesmas sondas do servidor (o eco, as conexões TCP, o
MAC da própria tabela de vizinhos e os nomes), no mesmo ritmo e com a mesma lista de portas, que são
as configurações do servidor, enviadas junto com a tarefa. Ele não abre porta: o pedido chega, e os
dispositivos voltam, pela conexão que ele já tem. O agente também recusa uma faixa em que nenhum
endereço dele esteja, então um servidor não consegue apontar os agentes para uma rede à escolha.

O que ele encontra entra na mesma lista de encontrados, e os detalhes do dispositivo dizem **qual
agente o varreu por último**. O fabricante, as regras e os avisos de *Dispositivo novo* funcionam
como em qualquer varredura, no servidor.

As varreduras entram em fila **por agente**: uma de cada vez em cada agente, ao lado da varredura do
próprio servidor. Se o agente está **offline** quando uma varredura é pedida ou vence, ela é **pulada
e mostrada** na faixa ("última varredura pulada: o agente em edge estava offline"), nunca deixada
esperando; o próximo intervalo da agenda, ou o próximo clique, tenta de novo. Uma varredura que
estava em andamento quando o agente sumiu termina como falha, com o motivo.

Remover o host do agente de uma faixa deixa a faixa sem responsável, e a tela diz isso: ela não volta
para o servidor sozinha.

## Tudo é auditado e exportado

Registrar, alterar e remover uma faixa, iniciar uma varredura, ligar uma agenda, mudar o ritmo e
as duas chaves, escolher quem varre uma faixa, marcar e editar um dispositivo, escrever e remover uma regra e adicionar hosts (à mão
ou por uma regra) ficam no log de auditoria. As configurações, as faixas e as regras estão no
[arquivo de configuração](configuration-files.md) (`discovery:`, com `vendor_registry`, `passive` e
`rules`; uma faixa varrida por um agente tem `agent: <host>`); o que as varreduras encontraram é dado,
não configuração, e não está.

## O que vem depois

Varredura por controladoras de rede. Veja a
[ADR-0018](../../decisions/0018-discover-devices-by-unprivileged-scans-of-registered-ranges.md).
