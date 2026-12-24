# A interface web

A interface do Epiak faz parte do servidor: abra seu endereço em um navegador, na mesma porta da
API. Não há nada mais para instalar. Ela também funciona em um celular; as telas de incidentes são feitas para
um.

## Instalar no seu celular

O Epiak pode ser instalado como um aplicativo: ganha ícone próprio, abre sem a barra de endereço do navegador e não precisa de loja de aplicativos. É a mesma interface web, servida pelo seu Epiak.

- **Android (Chrome):** abra o endereço do Epiak, depois o menu (os três pontos) e **Instalar app** (ou **Adicionar à tela inicial**).
- **iPhone e iPad (Safari):** abra o endereço, depois **Compartilhar** e **Adicionar à Tela de Início**.
- **Computador (Chrome ou Edge):** o ícone de instalação à direita da barra de endereço.

O navegador só oferece a instalação por HTTPS, o endereço que o Epiak serve por padrão. Quando o servidor não responde, o aplicativo abre a última cópia das telas, mas não consegue mostrar dados novos: a barra superior avisa, como no navegador.

## Primeira execução

Faça login como `admin` com a senha de uso único que o Epiak escreveu no log na primeira execução (veja [install.md](install.md); uma instalação não supervisionada usa `EPIAK_ADMIN_PASSWORD`). A única coisa que você pode fazer então é escolher uma nova senha. O Epiak mostra, uma única vez, a senha de seus backups automáticos: copie-a para algum lugar fora do servidor, pois ela nunca será exibida novamente. Se você estiver migrando o Epiak de outra máquina, restaure o backup em **Configurações → Backups** depois de definir sua senha.

Sem nada monitorado ainda, a visão geral mostra os dois primeiros passos: adicionar um host e adicionar um canal do Telegram e enviar um teste para ele.

## A visão geral

A primeira linha conta o que está aberto por gravidade, quantos hosts estão no ar e quantas checagens passam. Uma gravidade com algo aberto mostra seu número em cor; todo o resto permanece cinza, para que uma tela onde tudo está bem seja tranquila.

Abaixo dela, lado a lado:

- **Alertas abertos**, do mais grave ao menos grave. Cada um diz o que está errado, há quanto tempo está aberto, quantos dependentes afeta e quem está atuando, ou que ninguém está ainda. **Atuar** assume o alerta dali mesmo.
- **As últimas 24 horas**: o que abriu, quem atuou e o que foi resolvido, do mais recente ao mais antigo. Toda linha do tempo no Epiak usa os mesmos símbolos: um losango na cor da gravidade quando um incidente abre ou muda, um losango vazado para informação, um quadrado quando alguém começa a atuar, uma bolinha verde quando é resolvido.

Quando hosts enviam métricas (através do agente ou de um exporter), medidores resumem sua CPU, memória e disco mais cheio, e um gráfico mostra a CPU dos hosts mais ocupados com os valores atual, mínimo, médio e máximo de cada um.

A tela se atualiza sozinha. A barra superior diz **Ao vivo** enquanto acompanha as mudanças conforme acontecem; quando a conexão com o Epiak cai, ela avisa e atualiza a cada 30 segundos até voltar ao vivo. No máximo 16 telas de uma mesma conta (ou de um mesmo token de API) acompanham as mudanças ao mesmo tempo, e 32 em um mesmo acesso de painel; a seguinte avisa que está offline e atualiza a cada 30 segundos. O botão vermelho ao lado conta os alertas abertos e abre a lista de incidentes.

## Hosts

**Hosts**, na barra lateral, começa com quantos estão no ar, quantos estão fora do ar, quantos estão em manutenção, quantos estão desativados, quantos enviam métricas pelo agente e quantos apenas respondem a ping. Ao lado de *Lista*, *Árvore* e *Mapa* há uma quarta escolha, **Contêineres**, que troca os contadores dos hosts pelos dos contêineres de todos os hosts (veja o guia *Docker*); Contêineres deixou de ser um lugar próprio na barra lateral. Abaixo dos contadores, cada host e checagem avulsa aparecem, com problemas primeiro:

- sob cada nome, como ele é monitorado (agente ou só ping) ou quantos dependem dele;
- seus **rótulos**, como pequenas etiquetas com o valor (a chave aparece ao passar o mouse), e **Roda em**: a máquina em que ele roda, como link, quando um leitor de Proxmox VE ou de Coolify a encontrou (um traço, caso contrário);
- CPU, memória e disco mais cheio de cada host, com o limite marcado em cada barra; um valor acima do limite fica âmbar;
- o último dado: há quanto tempo o host enviou algo válido pela última vez, em vermelho quando está fora do ar.

Pesquise por nome ou filtre por um rótulo (`site: office`). Clique num cabeçalho para ordenar; **Roda em** agrupa os convidados de cada nó. **Ordenar por rótulo**, na barra de ferramentas, lista as chaves de rótulo: escolha uma e as linhas ficam agrupadas pelo valor dessa chave, as que não a têm por último; a escolha fica no endereço, então um link a mantém. No telefone cada host é um cartão, e as etiquetas e onde ele roda ficam numa linha abaixo dos números. O contador "Hosts no ar" da visão geral abre esta tela.

**Árvore** na barra de ferramentas mostra os mesmos objetos em forma de árvore: cada host com os convidados que rodam nele e as checagens do seu host logo abaixo, e os hosts que dependem dele embaixo. Um objeto que depende de vários aparece sob cada um. Use a seta de um nó para recolher o ramo. A pesquisa, o filtro por rótulo e "Só problemas" funcionam como na lista; um resultado mostra os nós acima dele, e nada abaixo dele a menos que também corresponda. A árvore só mostra, não ordena por coluna nem tem seleção em massa, e lembra a escolha neste navegador. **Mapa** abre o [mapa da rede](discovery.md#o-mapa-da-rede).

### Filtros salvos

A busca e o rótulo da lista de objetos e do Insights podem ficar guardados com um nome: abra **Filtros salvos** (ele aparece quando há uma busca ou um rótulo definido, ou já existe um filtro salvo), escreva um nome e salve. Escolher um filtro define os dois campos de novo, nesta lista ou no Insights; o nome é só seu, e ninguém mais o vê. Dá para renomear ou excluir pelo mesmo menu; excluir não altera nada do que o filtro selecionava. São no máximo vinte. Período, ordenação e a chave de problemas não fazem parte do filtro salvo.

### Rótulos

Um rótulo é `chave=valor`, como `projeto=shop`. A chave usa só letras, dígitos e `_` (sem espaços nem hifens), não começa com dígito nem com `__`, e não é uma das que o próprio Epiak define (`host`, `check`, `type`, `state` e `maintenance`; num alvo de coleta também `job` e `instance`). O valor é qualquer texto. A regra está escrita sob todo campo de rótulo, e uma chave que a viola é recusada enquanto você digita, com a regra repetida.

Onde quer que rótulos sejam editados (a página de um host, adicionar um host, um alvo de coleta e *Adicionar um rótulo* para vários hosts), a chave e o valor são listas que se abrem e em que se pode digitar. A chave oferece as chaves já em uso, as mais usadas primeiro; escolhida uma chave, o valor oferece os valores dela. Qualquer outra coisa pode ser digitada: uma chave nova ou um valor novo é aceito. O teclado basta: Para baixo e Para cima percorrem a lista, Enter toma o destacado, Esc fecha.

**Ajustes > Rótulos** (administradores) lista cada `chave=valor` em uso e quantos hosts o têm, e dá a cada um uma cor de uma paleta de dez (azul, ciano, verde-azulado, índigo, violeta, ameixa, magenta, malva, marrom ou ardósia), ou nenhuma, escolhida em amostras e gravada com Salvar (Descartar joga as mudanças fora). A cor é um quadradinho antes do valor em cada etiqueta, na lista de Hosts e na página de um host, para que `env=prod` e `env=dev` se distingam de relance. Ela nunca colore o texto e nunca é verde, vermelha ou âmbar, que significam um estado. As cores viajam no arquivo de configuração (`label_colors`, com a chave `chave=valor`).

## Indo diretamente a um host ou incidente

Pressione `Ctrl K` (ou `/`), ou clique no campo à direita da barra superior, e digite parte de um nome:
o Epiak lista os hosts, checagens, incidentes abertos e telas correspondentes. Enter abre o primeiro; as
setas do teclado selecionam outro. Ele leva você a algum lugar; nunca filtra a tela em que você está.

## Um incidente, pelo telefone

O botão "Open in Epiak" de uma mensagem do Telegram abre o incidente; se o telefone não tiver sessão, o login ocorre primeiro e depois o incidente, não a visão geral. A página conta a história do incidente:

- no topo, o que falhou e a gravidade, quando foi aberto, há quanto tempo dura, quem está atuando e quantos objetos afeta;
- **O que aconteceu**, uma linha por entrada: a abertura, cada notificação com os canais para onde foi enviada (uma falha em vermelho), quem atuou, a resolução. Uma sequência de lembretes fica em uma linha;
- ao lado, o ping do host durante o incidente, com o período do incidente sombreado, e os objetos que dependem dele.

- **Atuar** avisa que você está cuidando do incidente: os lembretes param e todos veem quem está cuidando dele, no Epiak e no Telegram. Operadores e administradores podem usar.
- **Colocar em manutenção**, de 30 minutos a 4 horas, silencia o objeto e o que depende dele enquanto você trabalha. Quando outros objetos dependem dele, o Epiak pergunta antes.
- **Deixar de monitorar este serviço**, no incidente de um serviço ou de uma tarefa agendada com falha, pergunta uma vez e então deixa o serviço fora do monitoramento no host dele: o incidente é encerrado em até um minuto. Para voltar a monitorar, use a página do host.

Visualizadores veem a mesma página, sem os botões.

## Um host

A página de um host mostra seu estado, endereço, dependências, labels e agente, suas checagens, seus incidentes recentes e seis gráficos: CPU, memória, sistemas de arquivos, taxa de transferência de disco e rede, e carga. Eles precisam do agente ou de um node_exporter vinculado ao host; um host verificado apenas por ping indica como obtê-los.

Um host com checagem de ping habilitada mostra também **Presença**, acima dos gráficos: sete dias, uma célula por hora, no ar (pelo menos metade dos pings respondeu naquela hora) ou fora, cada volta ao ar marcada, e a contagem de horas no ar, fora, sem dados e de voltas. Abaixo, o tempo de ida e volta dos pings que responderam e o jitter (o desvio padrão do tempo de ida e volta, incluindo os pings que falharam, já que o tempo deles é o que levaram para desistir), no período selecionado na página. Nada a mais é coletado: são as séries da própria checagem de ping. O Epiak não mostra tendência de TTL, porque a checagem de ping não a armazena.

Um host com checagem de velocidade da internet habilitada mostra também **Velocidade**, acima dos gráficos do pacote: um gráfico por checagem, com download e upload em Mbit/s no período selecionado. Ele aparece assim que a checagem é salva e tem dados depois da primeira execução, em até 5 minutos.

- Os períodos variam de 1 hora a 5 anos. Abaixo de cada gráfico, o Epiak informa a resolução exibida (dados brutos ou um resumo, como 1 hora) e avisa quando valores antigos são aproximados.
- Todos os gráficos de uma grade têm o mesmo tamanho. A legenda mostra o nome e o valor atual de cada linha, e o menor e o maior à direita; passando de três linhas, ela rola.
- Arraste sobre um gráfico para ampliar; clique duas vezes para voltar.
- **Fixar** adiciona um gráfico a "Meus gráficos".
- **Eventos** (na linha do título de cada gráfico, desligado até você ligar; a escolha fica guardada no seu navegador) marca o que aconteceu com o host dentro do período: uma linha vermelha onde um incidente abriu, uma verde onde foi resolvido, uma cinza para uma ação executada, uma atualização do agente ou, para administradores, uma alteração da configuração do host, e uma faixa sombreada para uma janela de manutenção. Aponte para uma marca para ver o que foi e quando. A página de uma checagem tem o mesmo nos seus gráficos. A manutenção de uma janela recorrente é desenhada a partir da janela como ela está agora, então uma janela que você editou ou apagou não aparece como era.
- **Linha de base** (num gráfico de até três linhas, em períodos de até 14 dias, desligada por padrão, por gráfico) sombreia atrás de cada linha a faixa habitual daquela hora da semana: da média dos menores valores à média dos maiores, nas quatro semanas antes do período. Uma hora só é sombreada com pelo menos duas semanas de histórico; com menos, o gráfico avisa. Ela é calculada a partir dos rollups, que guardam o menor e o maior valor de cada intervalo.
- Administradores têm **Desativar host** no cabeçalho (e **Ativar host** num host desativado). Um host desativado continua no inventário, com o histórico e os incidentes passados, marcado como *Desativado* na visão geral, na lista de Hosts e na página dele, e contado à parte: nem no ar, nem fora do ar. Nada dele é monitorado: as checagens param, e nenhum limite das métricas, silêncio do agente ou estado lido do Proxmox VE ou do Coolify abre incidente. Os incidentes abertos dele se encerram, e a linha do tempo diz que foi desativado e por quem. Um leitor de Proxmox VE ou Coolify que lê o host de novo nunca o ativa e nunca cria um segundo. É a chave para uma máquina que você quer manter na lista sem vigiar; remover um host que o leitor lê só faz ele voltar.
- Administradores têm **Renomear** no cabeçalho. O diálogo pede o nome novo e diz, a partir do servidor, o que vai junto: os hosts e checagens que dependem dele, as janelas de manutenção, os incidentes, as registros de conhecimento e os gráficos fixados e de painel. Depois a página abre no endereço novo. O histórico de métricas vira uma linha só com o nome novo, e um gráfico ou consulta escrito à mão com o nome antigo (`host="antigo"`) continua funcionando; o diálogo lista os gráficos e limites cujo texto ainda cita o nome antigo. O agente mantém o certificado e o renova com o nome novo. Um nome que já foi de outro host continua ocupado, para que um histórico nunca se misture ao de outra máquina; renomear de volta desfaz a troca. Um host que um leitor de Proxmox VE ou Coolify lê recebe o nome de lá: renomeie na origem. Uma consulta da frota sem host nela (`sum by (host)`) mostra o nome antigo como um host à parte até essas amostras envelhecerem.
- Em qualquer host, **Sob demanda** serve a uma máquina que liga sob demanda: enquanto ela está desligada nada alerta, nem o ping, nem as checagens, nem o estado "parado" de um leitor, e ela aparece em manutenção; enquanto está ligada, tudo é monitorado como de costume, então um serviço que falha numa máquina em execução é ouvido. Num host que nenhum leitor lê (uma máquina física ou adicionada à mão), "desligada" significa apenas que a checagem do host não responde, então uma falha real da máquina também não é avisada; um host sem checagem de host e sem leitor não pode usar Sob demanda até ter uma.
- **Serviços**, abaixo das portas, lista os serviços do host: primeiro os que falharam, o estado de cada um, *Agendado* para o que um timer inicia, e uma chave. Operadores desligam um serviço para parar os alarmes dele (o incidente aberto é encerrado) e ligam de novo; visualizadores veem a lista e as escolhas e não mudam nada. Veja [Os serviços de um host](packages.md#os-serviços-de-um-host).
- Operadores executam as ações do host aqui (veja [checagens locais e ações](actions-and-local-checks.md)); administradores obtêm o comando de instalação do agente.

## Meus gráficos e Explorar

**Gráficos** tem duas abas, e três para um administrador: **Painéis** e **Páginas de status** (as páginas
públicas do guia *Páginas de status públicas*) ficam ao lado dela. "Meus gráficos" exibe os gráficos que você fixou, em uma grade. Arraste-os para a ordem desejada ou use os botões de seta. Eles são mantidos no servidor, então todos os dispositivos nos quais você faz login mostram o mesmo conteúdo.

**Explorar**, no menu **Avançado**, executa qualquer consulta PromQL sobre os dados do Epiak, com sugestões de nomes de métricas, labels e valores enquanto você digita. Nada mais no Epiak requer PromQL. Uma consulta que ultrapasse os limites do servidor é interrompida com um erro indicando qual limite foi atingido. Acima da consulta, um operador com um provedor de IA ligado pode descrever o que quer em linguagem simples e receber uma consulta para usar, editar ou descartar; veja [o guia de IA](ai.md#promql-a-partir-de-uma-pergunta).

## A lista de incidentes

**Incidentes** mostra os abertos como na visão geral e, em seguida, os resolvidos em um período, cada um com uma faixa verde: voltou. O período padrão é os últimos 7 dias até que você escolha outro: clique nele para usar os atalhos (de uma hora a 3 meses) ou definir início e fim. A chave no alto, *Lista | Timeline*, muda o formato: a timeline traz uma linha no meio com as aberturas, atuações e resoluções do período alternando nos dois lados, do mais recente ao mais antigo, com os mesmos filtros de busca e severidade; `?view=timeline` no endereço abre direto nela (o "Ver timeline completa" da visão geral vai para lá).

## Conhecimento

O que a equipe aprendeu sobre o ambiente, guardado junto daquilo de que fala. Funciona sem IA e
sem nada para configurar.

- **Quando um incidente que importou se resolve**, o Epiak escreve um rascunho a partir do que
  aconteceu: o objeto, quanto tempo ficou fora, o que derrubou, quem atuou, as ações do agente
  rodadas no meio. Incidentes curtos em que ninguém atuou, microquedas, manutenção e incidentes
  mesclados não geram rascunho, e cada objeto tem um rascunho por vez. A visão geral mostra quantos
  esperam, para operadores e administradores.
- **Na página do incidente**, o rascunho pergunta *O que resolveu?*: escreva a causa e a correção
  e confirme. Na próxima vez que esse objeto falhar, a página e a mensagem do Telegram começam com
  **Da última vez** e essa correção.
- **Na página de um host, check ou incidente**, *O que sabemos* lista o que se aplica, cada item
  com o porquê: sobre este objeto, para todo host com um rótulo (`role=db`), sobre um vizinho do
  qual depende, ou porque as palavras batem com a falha. **Registrar** escreve uma resolução, um
  runbook (os passos, ou um link para a sua wiki), um problema conhecido (com data de fim), um
  postmortem ou uma nota, sobre este objeto, o host dele, um rótulo ou a instalação inteira.
- **Copiar contexto** põe na área de transferência tudo o que o Epiak sabe sobre o incidente ou
  objeto, num documento Markdown: cole em qualquer chat de IA ou num chamado. Ele nunca contém um
  segredo. O mesmo documento é `GET /api/v1/context/incidents/{id}` (ou `/objects/{key}`), em JSON
  ou Markdown.
- **Conhecimento**, na barra lateral, tem dois lugares. A **Biblioteca** é o que a equipe sabe:
  registros confirmados, com busca que ignora acentos e filtro por tipo (*Como foi resolvido*,
  *Runbook*, *Problema conhecido*, *Relatório do incidente*, *Nota*), cada um mostrando de que fala
  e quando (uma busca com mais de 1.000 resultados conta "1.000+" e continua listando os melhores
  primeiro); operadores **escrevem um registro** ali, e os arquivados estão a uma escolha de
  distância. A **Fila de revisão** são os rascunhos que o Epiak escreveu, agrupados pelo assunto e
  dos mais antigos para os mais novos, com a contagem na aba (e na Biblioteca, quando algo espera).
  Abra um rascunho: a página diz que é um rascunho e oferece **Confirmar**, **Editar** e
  **Descartar** (que pergunta antes). Uma resolução precisa de *Correção* para ser confirmada;
  então Confirmar abre o formulário e diz o que falta. Na página de um registro o conteúdo vem
  primeiro; ao lado ficam de que ele fala, seus incidentes e quem escreveu e confirmou.
  **Exportar** (em *Arquivos*, fechado até você abrir) gera um arquivo Markdown por registro, para
  Git ou uma ferramenta de notas; administradores **importam** um arquivo desses depois de ver o
  que ele mudaria.

Um rascunho também pode vir pela API, de um script ou de um modelo, com um token: ele espera em
*Fila de revisão* como qualquer outro, e só uma pessoa o confirma. O quão curto um incidente pode ser
e ainda gerar rascunho é a configuração `knowledge_draft_threshold_s` (5 minutos; 0 gera sempre).

## Disponibilidade

Uma barra define o que o relatório cobre: o período (como na lista de incidentes, além deste mês e do mês passado), os objetos (todos os hosts até você escolher; a lista possui busca) e se a manutenção conta como queda. O relatório atualiza imediatamente após cada escolha:

- um resumo: a média, o pior objeto, o tempo fora do ar somado de todos e as quedas;
- cada objeto, do pior para o melhor, com sua disponibilidade, seu tempo fora do ar e a manutenção que ficou de fora, além do período representado por uma barra com cada queda em vermelho; cada item abre seu incidente.

Para relatar sobre um grupo de hosts, use a linha **Cobre**: ao lado da lista de objetos há um controle por chave de etiqueta em uso (por exemplo `papel`, `projeto`). Abra um para ver os valores com quantos hosts têm cada um e marque os que quiser; os chips aparecem ao lado na cor da etiqueta, e o `×` do chip, ou **Limpar etiquetas**, os retira. Um host com qualquer etiqueta escolhida entra no relatório. Sem nenhuma etiqueta, todos os hosts entram. As etiquetas ficam no endereço, então um relatório por etiqueta pode ser salvo nos favoritos; o período e a escolha de manutenção não ficam. Hosts adicionados por uma etiqueta não podem ser desmarcados na lista de objetos; remova a etiqueta para alterá-los.

**Baixar** fornece os dados como arquivo CSV ou o relatório como PDF através da impressão do navegador (escolha Salvar como PDF). O PDF é um documento próprio: uma capa com o período, os objetos cobertos e as etiquetas escolhidas; o resumo; a tabela; depois as quedas de cada objeto, com números de página.

## Previsões: quando um disco vai encher

O Epiak acompanha como cada sistema de arquivos Linux ou Windows se enche nas últimas 24 horas.
Quando a tendência indica que um sistema de arquivos atinge o limite de alerta (90 % por padrão)
nos próximos 7 dias, a página do host mostra isso no cabeçalho ("Disco / chega a 90 % em cerca de
4 dias"), e a visão geral lista sob os alertas. A previsão é só uma afirmação sobre o futuro: não
abre incidente, não altera nenhum e não envia notificação. Ela aparece só quando a tendência é
reta e estável; um disco que oscila, ou quase não cresce, não recebe data.

## Insights

Como os incidentes se comportaram num período, comparado ao período anterior de mesmo tamanho. O período é os últimos 30 dias até você escolher outro (de um dia a 12 meses, ou um início e um fim); a busca e o filtro por rótulo funcionam como na visão geral. O período, o filtro e a visão ficam no link: salve nos favoritos ou envie. Quatro visões:

- **Visão geral**: incidentes abertos e resolvidos, abertos agora e por dia, cada um com a variação em relação ao período anterior; os incidentes ao longo do tempo, por hora do dia e por dia da semana (no fuso em que você vê os horários); os objetos, rótulos e severidades com mais incidentes; e o que o agrupamento do Epiak impediu de virar mensagem, ao lado das mensagens que ele de fato enviou.
- **Confiabilidade**: tempo até resolver, tempo até atuar (até alguém apertar "Atuar") e tempo entre falhas, cada um como média com mediana e percentil 90; com que frequência a correção não durou (o objeto voltou a falhar em até 24 horas); a fração dos incidentes notificados em que alguém atuou; a tendência dos dois tempos; o mesmo por severidade.
- **Por objeto** e **Por rótulo**: uma tabela para ordenar, cada uma com download em CSV. Por rótulo divide os números pelos valores de uma chave de rótulo, como `site`.

Abaixo da visão geral, **Sugestões de ajuste** propõe mudanças a partir dos últimos 30 dias de incidentes, sem IA. Uma verificação ou host cujas falhas oscilaram, ou que caiu e voltou em minutos três vezes ou mais, ganha um tempo de confirmação maior, com o número de incidentes que ela teria evitado. Um limiar com incidentes curtos ganha uma espera maior antes de abrir ou, quando já espera 15 minutos ou mais, um valor 10% mais distante da violação (o efeito não é contado). Nada é alterado por você: cada sugestão leva à verificação ou aos limiares, onde você decide. Um objeto sem problemas não recebe sugestão, e quando nada se qualifica a seção diz isso.

Cada número diz na tela como é medido. Um incidente mesclado em outro conta uma vez, e incidentes encerrados porque o objeto foi removido ou parou de enviar dados ficam fora dos tempos. Nada é gravado para esta tela: ela lê o histórico de incidentes, então cobre o que a retenção do histórico guarda.

## Um painel na parede

Um painel mostra a visão geral, um quadro de gráficos, ou os dois, em uma tela ligada, como uma TV, sem login e com texto grande. Os painéis ficam na aba **Painéis** de **Gráficos** (somente administradores).

1. Como administrador, abra **Gráficos → Painéis** e clique em **Novo painel**: dê um nome, escolha o que ele mostra e crie. O passo seguinte mostra o link com um botão **Copiar**.
2. Abra o link no navegador da tela dentro de 10 minutos. Ele funciona apenas uma vez: um segundo dispositivo que tentar abri-lo será recusado. O link não é mostrado de novo; se for perdido, revogue o painel e crie outro.
3. A tela permanece ativa enquanto o acesso existir. Se perder a conexão, ela informará isso, exibindo o horário da última atualização.

O que um painel **mostra** é uma destas opções:

- **Visão geral**: cada host e verificação como um bloco, problemas primeiro, e os incidentes abertos. É o que todo painel mostrava antes dos gráficos, e o que um painel novo mostra a menos que você escolha outra coisa.
- **Gráficos**: os gráficos do seu quadro, cada um com os valores atuais em letras grandes (sem precisar de hover) e o gráfico abaixo, atualizado a cada minuto. Sem alertas.
- **Gráficos com alertas**: o veredito da visão geral e os incidentes abertos no alto, o quadro abaixo.

### Colocando um gráfico em um painel

Ao lado de **Fixar**, em qualquer gráfico (a página de um host, Explorar), há **Mostrar em um painel**; na aba **Meus gráficos** há um para cada gráfico fixado e **Mostrar todos em um painel** para o conjunto. Escolha um painel novo, que é criado mostrando gráficos e dá seu link de uso único, ou um que já existe. O gráfico é **copiado** para o quadro desse painel: desafixá-lo depois não muda a parede. Um gráfico de host acompanha o pacote de monitoramento, então uma atualização do pacote chega à parede.

Adicionar gráficos a um painel que mostra a visão geral não muda o que ele mostra; mude para **Gráficos** ou **Ambos** na aba Painéis.

### A aba Painéis

Cada painel ativo é um cartão: o nome, o estado (**em uso**, **aguardando o dispositivo**, **link expirado**), o que ele mostra em um controle deslizante (**Visão geral**, **Gráficos**, **Ambos**), uma miniatura do que a tela desenha, o quadro e o último contato. **Adicionar gráficos** abre uma lista dos seus gráficos e de todos os gráficos de todos os hosts, com busca por digitação; os que já estão no quadro vêm marcados. No quadro, cada gráfico tem botões para subir e descer e um botão **Remover**. Um quadro comporta até 24 gráficos. Os painéis revogados ficam recolhidos em **Revogados (N)**.

Um painel lê apenas o que mostra: a visão geral, se o conteúdo a inclui, e os dados dos gráficos do próprio quadro, nunca outra consulta, host, configuração ou o quadro de outro painel. Para interrompê-lo, revogue-o na mesma página: a tela exibirá "acesso revogado" em até um minuto. Criação, primeiro uso, mudanças do que ele mostra, gráficos adicionados ou removidos e revogação ficam registrados no log de auditoria. O quadro de um painel fica no banco de dados, então volta com um backup; ele não faz parte do arquivo de configuração, assim como os acessos de painel.

Se o endereço público do Epiak não estiver definido nas configurações, o link usará o endereço do navegador a partir do qual você o criou.

## Suas configurações

Toda tela de Ajustes tem o mesmo desenho: um link de volta para **Ajustes** (e para a lista, numa página de detalhe), o título e uma linha dizendo para que serve a tela, e a ação principal (Adicionar, Atualizar todos...) à direita do título. O que você muda, você muda e depois **Salva**: uma barra só, no pé da tela, fica à vista, diz quantas mudanças esperam e quais ("2 mudanças não salvas: Backups automáticos, Backups guardados") e tem **Salvar** e **Descartar**, que joga as mudanças fora. Os dois ficam desligados até algo mudar, nada vale antes do Salvar, e sair com mudanças não salvas pergunta antes. Um formulário que cria algo (um host, um canal, um token) termina com um botão com o nome do que cria e **Cancelar**; uma ação que acontece na hora (Fazer backup, Enviar um teste) fica ao lado daquilo em que ela age. Editar uma linha de uma lista (um cluster, uma instância do Coolify, um usuário, uma janela) abre o formulário logo abaixo dela. Idioma e horários em Minhas configurações são gravados do mesmo jeito; a aparência é uma escolha deste dispositivo e vale na hora.

**Ajustes**, na barra lateral, abre a lista de tudo o que o Epiak permite mudar; **Minhas configurações** é a primeira entrada (também no menu do seu usuário, na parte inferior da barra lateral):

- **Idioma**: inglês ou português do Brasil; até você escolher, o do navegador.
- **Horários**: no fuso horário do navegador ou em UTC, em todos os dispositivos. A página do host e a do incidente terminam com uma linha que diz o fuso (*Horários em UTC · alterar*); *alterar* abre Minhas configurações.
- **Aparência**, apenas neste dispositivo:
  - **Tema**: claro, escuro ou igual ao do sistema.
  - **Aparência**: **Instrumento** (a padrão: painéis sólidos, cantos retos, o corte da moldura), **Vidro A** (as mesmas formas retas e o corte; painéis e barras de vidro com um leve desfoque sobre um fundo suave de cor) ou **Vidro B** (painéis arredondados que flutuam, barras redondas, selos em pílula). Cada uma tem uma pequena amostra ao vivo. Em todas, a cor continua dizendo só o que está aberto. O vidro fica sólido quando o sistema pede menos transparência ou o navegador não desfoca, e um painel numa televisão é sempre Instrumento.
  - **Barra**: vidro, que permite ver o conteúdo através dela enquanto ele rola por baixo, ou sólida, mais leve para televisões e máquinas lentas. A barra fica sólida de qualquer forma quando o sistema solicita menos transparência.
  - **Fundo**: liso ou com uma grade sutil. Barra e Fundo valem para o Instrumento: nas aparências de vidro a barra é sempre de vidro e o fundo é o da própria aparência.
- Sua **senha**. Alterá-la encerra suas outras sessões.

## Configuração

Tudo o que o Epiak permite mudar está na interface; a API e o arquivo de configuração servem a scripts e ao git, nunca como o único caminho. As configurações de um objeto ficam na página dele; o resto fica em **Ajustes**. Todos veem as próprias configurações e tokens de API, operadores também a manutenção, e administradores todas as seções.

- **Rótulos**: a cor de cada rótulo em uso (veja *Rótulos* acima).
- **Um host**: *Editar* na página dele muda o endereço, os rótulos, a checagem que diz se ele está no ar e do que ele depende. *Remover host* diz o que vai junto (as checagens, o agente) e o que fica (o histórico). Num host que um cluster Proxmox VE lê, *Remover host* fica desativado com o motivo ao lado: ele vem do cluster e é removido com ele. O servidor também recusa a remoção (409), como a remoção em massa o pula, porque a próxima leitura o criaria de novo. Os limites do pacote dele aparecem com o valor que este host usa, e *Alterar* dá a ele um valor próprio.
- **Checagens**: *Criar checagem* na página de um host. Escolha o que checar (ping, uma porta TCP, DNS, HTTP(S), um certificado TLS, a velocidade da internet) e só os campos desse tipo aparecem, com os padrões do Epiak; tempos, severidade e oscilação ficam em *Mais*. Uma checagem escrita num arquivo no host (`actions.d`) é alterada lá.
- **Canais de notificação**: chats do Telegram e webhooks. Num canal do Telegram, as mensagens de cada evento são editadas com a mensagem, como será enviada, ao lado, gerada pelo servidor para um incidente de exemplo no idioma do canal. Nomes entre chaves, como `{target}`, são preenchidos no envio; um nome errado é apontado antes de salvar. Um webhook recebe JSON; o segredo de assinatura dele aparece uma vez, quando é gerado.
- **Limites**: os limites dos pacotes para todos os hosts: valor, por quanto tempo, severidade, ligado ou desligado, ou de volta aos valores do pacote.
- **Manutenção**: janelas uma vez, toda semana, todo mês, por cron, ou *agora, até eu encerrar*. As próximas execuções aparecem enquanto você digita, antes de salvar, e um calendário mostra os próximos 30 dias.
- **Vários de uma vez**: marque hosts na lista *Hosts*, ou checagens na página de um host, e escolha *Adicionar um rótulo*, *Remover um rótulo* ou *Manutenção…*. Cada objeto é alterado por conta própria; no fim, os que falharam aparecem com o motivo.
  Administradores também têm *Desativar…*, *Ativar…* e *Remover…*, para hosts, checagens e alvos.
  São uma única requisição, aplicada por inteiro ou nada. Antes de rodar, uma janela lista cada
  objeto pelo nome e o que vai junto: numa remoção, suas checagens, os hosts e checagens que
  dependem dele e perdem essa dependência, seus incidentes abertos (que se encerram), a
  inscrição do agente e as janelas de manutenção (o histórico e os registros de conhecimento são
  mantidos). Desativar um host liga a mesma chave de *Desativar host* na página dele (as
  checagens dele mantêm a configuração própria), e a janela lista os incidentes que se encerram. O
  que não pode ser alterado aparece à parte, com o motivo (o alvo interno, um host lido do
  Proxmox VE ao remover, uma checagem definida por um agente ao remover, algo que já está no
  estado pedido), e o resto só segue quando você confirma. No máximo 200 objetos por vez; cada
  objeto tem a própria entrada na auditoria. A lista vem do servidor, que a monta com o mesmo
  código que faz a mudança (`POST /api/v1/bulk`, com `dry_run` só para a lista).
- **Usuários** e **tokens de API**: o valor de um token aparece uma vez, quando ele é criado.
- **Servidor**: o endereço público, o endereço dos agentes, o fuso horário, por quanto tempo os dados ficam guardados, como falhas viram incidentes, quais hosts são o caminho do próprio Epiak até a rede, limites de consulta e com qual perfil de referência o uso do próprio Epiak é comparado. Encurtar uma retenção diz o que será apagado, com a data, antes de salvar.
- **Certificado TLS**: um certificado e a chave são conferidos (abrem, combinam e valem agora) e descritos antes de o Epiak trocar para eles.
- **Backups**: fazer backup agora com uma senha sua, a agenda e a senha dos backups automáticos, baixar e restaurar, que faz antes um backup de agora.
- **Arquivo de configuração**: exporte a configuração em YAML; importe uma alterada depois de ler o que ela adicionaria, mudaria e removeria. Nada muda antes de *Aplicar*.
- **Clusters Proxmox VE**, **alvos de coleta**, **agentes** (os mais antigos primeiro, *Atualizar todos* em ondas) e a **auditoria** (por pessoa, ação e período; cada ação aparece em palavras, com o código embaixo, que é o que o filtro aceita).
- **O próprio Epiak** (administradores): memória, CPU, séries ativas, atraso do agendador de verificações, latência das consultas, tamanho do armazenamento e agentes conectados do próprio Epiak. Cada um mostra o valor de agora e, onde o orçamento de recursos (ADR-0011) define um limite, um medidor com o limite marcado. O medidor é cinza enquanto o valor está dentro do limite e só ganha a cor média, com as palavras "acima do orçamento", quando passa dele. Abaixo de cada um fica o histórico no período que você escolher. A página compara com o perfil de referência definido em *Configurações → Servidor → O próprio Epiak* (`self_profile`): **Padrão** (500 hosts, 2 vCPUs, 2 GB), o padrão de fábrica, ou **Pequeno** (50 hosts, 1 vCPU, 512 MB; escolha-o em uma máquina como um Raspberry Pi), e a página diz qual vale. O atraso do agendador e os agentes não têm limite no orçamento, então não mostram medidor. Os mesmos números estão em `GET /api/v1/status/inside`, para qualquer papel que leia o status.

### Um batimento externo

*Configurações → Servidor → Batimento externo* (desligado por padrão) faz o Epiak pingar um endereço à sua escolha, como um URL de ping do healthchecks.io, a cada intervalo (60 segundos por padrão, de 30 segundos a 24 horas). O Epiak envia um GET simples somente enquanto o laço do motor roda; se o Epiak parar ou travar, os pings param, e o serviço externo avisa você. A tela mostra o último ping, o resultado e o motivo quando falhou, e **Enviar agora** envia um na hora, com o batimento ligado ou desligado. Um endereço que falha nunca abre um incidente. O endereço é um segredo: quem o tiver poderia continuar pingando depois que o Epiak parasse. Ele fica criptografado, nunca é mostrado de novo (a tela diz só para onde pinga, o esquema e o host) e fica fora das exportações de configuração; o Epiak registra só o esquema e o host. Um endereço com usuário ou senha é recusado.

Se alguém salvar a mesma coisa enquanto você edita, o Epiak mostra o que mudou e deixa você ficar com o salvo ou manter o seu; sair de uma tela com mudanças não salvas pergunta antes.
