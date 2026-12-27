# Incidentes e notificações

Um problema gera um incidente e uma conversa no seu chat. O Epiak rastreia as dependências, então uma falha de host é uma única mensagem listando o que foi afetado, não uma mensagem por serviço.

## Dependências

- Uma checagem, um alvo de coleta e um limite em um host dependem desse host. Isso é automático.
- Qualquer host ou checagem pode depender de qualquer outro host, checagem ou alvo: `"depends_on": ["switch1"]` para um host, `"check:12"` para uma checagem (pelo id), `"target:node-exporter"` para um alvo. Um switch pode depender do roteador, um servidor do switch, e a checagem de uma aplicação da checagem do banco de dados, mesmo em outro host. Nos formulários do host e da checagem, digite para buscar entre todos. Uma checagem de um host continua dependendo desse host também. Uma dependência que criaria um ciclo, por qualquer caminho, é recusada, e o erro indica o ciclo. Remover um objeto remove as dependências dele. Depender da checagem "está no ar" de outro host é o mesmo que depender do host.

### Sugeridas pelo tráfego

Um host com agente também diz ao Epiak com quais máquinas ele abre conexões: a cada minuto o agente lê `/proc/net/tcp` e `tcp6` (sem privilégio extra), guarda as conexões estabelecidas para uma porta em que ele não escuta e reporta o agregado por endereço e porta remotos a cada dez minutos. Quando esse endereço é o *endereço* de outro host, a página do primeiro mostra "web-01 fala com db-01 na porta 5432: adicionar a dependência?" com **Adicionar dependência** (um admin; fica no registro de auditoria como alteração do host, com `source: traffic`) e **Dispensar** (esse par não é sugerido de novo). Nada é adicionado sem o clique.

Só hosts cujo endereço é um IP são reconhecidos, e só o que o agente vê na leitura de uma vez por minuto. Não se sugere uma dependência que você já tem, uma que criaria um ciclo, nem um endereço que dois hosts compartilham. Agentes de versões anteriores não reportam nada.

Quando um host tem um incidente aberto, as falhas do que depende dele entram nesse incidente como **afetados**. Quando o host volta, o que depende dele tem **três minutos** para voltar também (ou o seu próprio tempo de confirmação, se for maior) antes de a falha contar. Assim, uma máquina virtual que ainda está ligando depois que o nó voltou não vira um problema à parte. Cada nível conta a partir da volta daquilo de que depende: a máquina a partir do nó, o serviço a partir da máquina. O mesmo vale quando o pai falhou por tão pouco tempo que nem abriu incidente, como um nó que reinicia em menos de um minuto.

Uma máquina cujo agente avisa que ela está sendo desligada aparece como **Reiniciando** (ou **Desligado por comando**, quando foi desligada) e a Visão geral diz isso em uma linha. Nada alerta por ela, nem pelo que depende dela, até que volte, ou por 10 minutos, 3 quando foi desligada. Depois, uma mensagem diz o reinício. O que não volta nesse tempo é um incidente, como qualquer outro.

## Quando o problema é a rede: o caminho do próprio Epiak

O Epiak executa suas checagens de um único lugar. Quando o gateway ou a Internet oscila, todas as checagens que saem do servidor falham ao mesmo tempo, e cada uma abriria um incidente e enviaria uma mensagem própria. Informe os hosts que são a saída do próprio Epiak em *Configurações → Servidor → Alertas → Caminho do Epiak até a rede* (`vantage_hosts` na API e no arquivo de configuração), por exemplo o seu gateway e um host que pinga um endereço público como `8.8.8.8`:

```sh
curl -X PATCH https://epiak.example.com:8443/api/v1/settings -H "Authorization: Bearer $TOKEN"   -H 'If-Match: 1' -H 'Content-Type: application/json' -d '{"vantage_hosts": ["gateway", "internet"]}'
```

A partir daí, tudo o que o Epiak testa **a partir do servidor** (checagens de ping, TCP, DNS, HTTP, TLS e de velocidade, e as checagens de host desses tipos) depende desses hosts, como se você tivesse declarado a dependência:

- Enquanto um deles estiver fora, o que falha entra no incidente dele como **afetado**: fica registrado no histórico e listado na mensagem única, sem ser anunciado um a um. Os incidentes dos próprios hosts são anunciados normalmente.
- Quando um deles está fora mas ainda não confirmado, uma checagem que falha espera o veredito dele.
- Uma checagem que falha não abre incidente próprio até que cada um desses hosts tenha sido ouvido de novo depois da falha (o Epiak executa as checagens deles na hora, por você), no máximo 30 segundos. Um serviço que falha sozinho, com a rede boa, é portanto anunciado alguns segundos depois do seu tempo de confirmação, não no instante da falha.
- Uma checagem que falha até um minuto depois da última falha de um desses hosts ainda é tratada como falha da rede: se ela voltar nesse intervalo, não deixa incidente próprio. Se continuar falhando depois disso, abre o incidente próprio e notifica como qualquer outra.

Um cluster Proxmox ou uma instância Coolify cuja API o Epiak não alcança também conta como testado a partir do servidor: o incidente dele entra no incidente dos hosts do caminho como **afetado**, em vez de ser anunciado por cima, com as mesmas esperas (o tempo de confirmação dele é maior que 30 segundos, então ele não espera o caminho reportar, mas fica retido enquanto um host do caminho tem incidente ou falhou no último minuto).

Não são afetados: o que um agente reporta, limites, alvos de coleta, as checagens dos próprios hosts informados e os hosts acima deles (um switch do qual o gateway depende). Dê às checagens dos hosts informados um tempo de confirmação curto (menor que o das checagens que dependem deles), ou elas só serão vistas depois das outras. Nomes que não são hosts são ignorados. Vazio, o padrão, não muda nada.

## O que você recebe

Canais são chats do Telegram, webhooks, e-mail, ntfy, Discord e Slack (veja adiante). Por padrão todo canal recebe todos os eventos notificados; as [regras de roteamento](#roteamento-e-plantão-quem-é-avisado) podem enviar cada evento só a alguns deles.

| Severidade | Abertura e resolução | Lembretes enquanto aberto |
|---|---|---|
| 🔴 Crítica | sim | a cada 30 min |
| 🟠 Alta | sim | a cada 2 h |
| 🟡 Média | sim | não |
| 🔵 Info | não (mostrado apenas no Epiak) | não |

A primeira linha de cada mensagem informa a gravidade, o problema e a quantidade afetada, então apenas a prévia no celular é suficiente: `🔴 O host pve1 está fora do ar · +10 afetados`. No Telegram, lembretes e a resolução são respostas à primeira mensagem, e a primeira mensagem é editada para mostrar a resolução e sua duração.

**"Atuar"** interrompe os lembretes e mostra quem está atuando no incidente. Operadores e administradores usam isso no Epiak; no Telegram, só operadores e administradores que vincularam a conta do Telegram (veja Telegram abaixo) podem pressioná-lo, e o incidente e o log de auditoria registram o usuário do Epiak. Uma instalação atualizada de uma versão anterior continua deixando qualquer pessoa em um chat configurado pressionar, com o nome do Telegram, até um administrador ligar a chave. Em qualquer caso, um clique só reconhece um incidente cuja mensagem foi para aquele chat. A resolução ainda é notificada.

**Um incidente de informação é visto, não atuado.** O que só informa (um contêiner recebeu uma imagem nova, há atualizações pendentes) não tem ninguém para atuar: o botão diz **"Ciente"**, na visão geral, na página do incidente e na notificação. Ao clicar, a linha passa a dizer "Ciente: …"; um minuto depois o aviso sai sozinho dos alertas ativos, da contagem e do painel, para todos, e a lista de incidentes continua mostrando o incidente como aberto, com quem ficou ciente. Ele não é encerrado: termina sozinho, como antes. As outras severidades mantêm "Atuar".

## Acompanhando a correção

Quando alguém atua em um incidente ("Estou atuando", na página, pelo Telegram ou pelo MCP), o Epiak
acompanha se a correção se sustenta, sem IA e sem mandar nada para lugar nenhum. A condição vem da
própria regra do incidente:

- **a série de um limite** fica do lado da recuperação (o limite menos a margem, então 83% para um
  limite de disco de 85%) por 15 minutos;
- **uma checagem** (ou o ping de um host) fica N vezes seguidas sem falhar, N cobrindo pelo menos 15 minutos e pelo
  menos o "Estável por" do check, nunca menos de 3.

A página do incidente diz isso em palavras, com até onde chegou: "Ela se sustenta quando disco usado
em nas1 fica abaixo de 83% por 15 min. Sustentou 9 de 15 min." Um operador pode mudar (outro valor,
uma duração de 5 minutos a um dia, outro check que o incidente afetou ou de que depende), escrever o
que fez, ou parar. Uma regra PromQL, um agente ou um alvo de coleta não dão condição sozinhos.

A cada minuto o Epiak lê os dados guardados: a própria série do limite, ou os resultados do check
como foram gravados. Só conta o que foi medido desde o início do acompanhamento, dado com mais de
cinco minutos nunca conta (a página diz "Sem dados recentes desde 10:12"), e uma lacuna quebra a
sequência. O acompanhamento termina:

- **sustentou**: a linha do tempo diz "A correção se sustentou", a conversa recebe uma resposta, a
  auditoria registra `incident.watch_held`, e o rascunho de conhecimento do incidente diz o que foi
  feito e por quanto tempo se sustentou; o que a pessoa escreveu vira a *correção* do rascunho;
- **quebrou**: estava se sustentando e o valor voltou a passar do limite (ou o check falhou de
  novo); a página, a linha do tempo e a conversa dizem quando e com que valor;
- **expirou** depois de 24 horas sem se sustentar, ou foi **interrompido** por uma pessoa.

**Um acompanhamento nunca fecha um incidente.** O incidente fecha pela própria regra, como antes (um
check na primeira passagem ou depois do "Estável por", um limite depois da margem), em geral antes
de a correção se sustentar por 15 minutos; o acompanhamento continua depois. O que ele acrescenta é
evidência: o "da última vez, isto resolveu" da base de conhecimento passa a dizer quanto a correção
durou.

As mensagens usam o evento de modelo **Acompanhando a correção** (`{watch}`); um canal com conversas
recebe como respostas à abertura.

## Oscilação e micro-quedas

- Uma checagem cujo incidente abre e fecha 4 vezes em 30 minutos torna-se **instável**: a quarta mudança é notificada como "instável", e as mudanças seguintes são apenas registradas. Após 30 minutos sem mudança, o incidente fecha com um resumo ("mudou de estado 11 vezes") ou, se a checagem ainda estiver fora do ar, continua como queda ("instabilidade evoluiu para incidente: fora do ar").
- Falhas curtas que nunca atingem o tempo de confirmação não abrem incidentes por si só. Quando ocorrem 15 delas em 30 minutos, um incidente Médio de **micro-quedas** é aberto para investigação. Ele fecha após 30 minutos sem novas ocorrências.

As contagens e os tempos são configurações; cada checagem pode desativar qualquer um dos comportamentos.

## Escalonamento: uma falha que se repete é levada mais a sério

Desligado por padrão. Em Configurações > Servidor > Alertas, "Subir a severidade a partir de quantos
incidentes de um objeto" (2 a 50; 0 desliga) e "Incidentes contados em" (padrão 24 horas) ligam. Quando
um objeto abre o N-ésimo incidente dentro da janela, esse incidente abre um nível acima: médio vira
alto, alto vira crítico; crítico continua crítico, e info continua info (só no Epiak). Só o incidente novo sobe, nunca um
que já está aberto. Incidentes mesclados e os encerrados porque o objeto foi removido, desativado ou
estava em manutenção não contam. A linha do tempo do incidente diz: "Severidade elevada de alto para
crítico: incidente número 3 deste objeto em 1d", e as notificações levam a severidade elevada. Mudar
a configuração fica no registro de auditoria, como qualquer outra, e entra na configuração exportada.

## Roteamento e plantão: quem é avisado

Configurações > Roteamento e plantão. Sem regras (o padrão), todos os canais recebem todos os
incidentes. Uma **regra** diz quais incidentes ela pega, por severidade (nenhuma marcada: qualquer) e
por rótulos que o host ou alvo precisa ter (`env=prod`, ou só `env` para qualquer valor), e quais
canais os recebem. As regras são lidas em ordem e **a primeira que combina decide**: "crítico com
env=prod vai para Telegram e ntfy; médio só por e-mail" são duas regras, e uma regra sem severidade
nem rótulo é o padrão, por último. Um incidente que nenhuma regra combina, ou cuja regra não tem
ninguém a avisar (canais desligados ou apagados, ninguém de plantão), vai para todos os canais, e o
servidor registra no log: uma notificação nunca vai para lugar nenhum em silêncio.

Uma **escala de plantão** é um rodízio semanal: um nome, um fuso horário, o dia e horário da troca, o
dia em que o rodízio começa e as pessoas em ordem, cada uma com os canais que a alcançam (e, se
quiser, seu usuário do Epiak). A primeira pessoa fica de plantão a partir da primeira troca no dia
de início ou depois; a cada semana a próxima assume, no fuso da própria escala, inclusive na
mudança de horário de verão. Uma regra pode avisar "quem estiver de plantão em" uma escala. A tela
mostra quem está de plantão agora e quem é o próximo.

Os destinatários são escolhidos **uma vez, quando o incidente notifica pela primeira vez**, e
mantidos: lembretes, reconhecimento, recuperação e a edição que acrescenta a causa provável vão para
os mesmos canais, mesmo que uma troca de plantão ou uma mudança de regra aconteça nesse meio tempo.
As mensagens do próprio Epiak (iniciado, parando) vão sempre para todos os canais. Regras e escalas
são auditadas (`routing.update`), exportadas e importadas com o arquivo de configuração
(`routing:`), e lidas ou substituídas por `GET` e `PUT /api/v1/routing`. Os rótulos são procurados
no host do incidente (para host, agente ou verificação) ou no alvo.

## Horário de silêncio: segurar os avisos menos graves à noite

Um canal pode ficar **em silêncio** numa janela diária (Configurações > Canais de notificação > o
canal > Horário de silêncio): um horário de início e um de fim, que podem cruzar a meia-noite (`23:00`
até `07:00`), os dias em que a janela começa (nenhum marcado é todo dia) e a menor gravidade que ainda
passa (`critical`, o padrão, ou `high`). Os horários estão no fuso do Epiak (a configuração `timezone`;
o fuso da máquina quando vazia), pelo relógio de parede, então na noite em que o relógio muda a janela
fica uma hora maior ou menor e ainda termina em `to`. Na API e no arquivo exportado é
`quiet_hours: {from, to, days, always_from}`, com `days` contando de 0 para domingo.

Enquanto a janela dura, as mensagens de incidente desse canal **abaixo da linha são retidas, não
perdidas**: aberturas, lembretes, escalonamentos que continuam abaixo da linha, reconhecimentos e
recuperações. Uma mensagem na linha ou acima dela é enviada na hora, com os próprios lembretes e a
recuperação. Quando a janela termina, o canal recebe **um único resumo**: o que continua aberto
(gravidade, objeto, motivo, desde quando, link) e o que abriu e resolveu nesse meio tempo, numa linha
curta cada ("resolvido durante o silêncio", com quanto tempo ficou fora), para que um serviço que
oscila toda noite continue visível. O resumo é cortado em 15 linhas, com "e mais N". A recuperação de
um incidente cuja abertura foi retida nunca é enviada sozinha às 3 da manhã; ela vai no resumo. As
mensagens do próprio Epiak (iniciado, parando, o relatório de saúde) e a mensagem de teste nunca são
retidas, e um canal sem horário de silêncio não muda. Um resumo que venceu enquanto o Epiak estava
parado sai quando ele volta, e um também sai na hora se o horário de silêncio for removido, ou mudado de modo que o canal
deixe de estar em silêncio, enquanto retém avisos.

Dá para ver onde age: a linha do tempo do incidente diz, ao lado do canal, que um aviso foi "retido
pelo silêncio" ou está "no resumo"; o registro de auditoria tem uma entrada `notify.digest` para cada
resumo (o canal, quantos avisos foram retidos, quantos incidentes ele cobre); a página do canal diz em
palavras o que o horário faz e quantos avisos ele retém agora (`status.held`), e
`GET /deliveries?state=held` (ou `digested`) os lista. O horário de silêncio fica no canal, não numa
regra de roteamento: a regra decide uma vez quais canais um incidente alcança, enquanto a hora em que
uma mensagem sai muda durante a vida do incidente, e o silêncio é de quem está por trás do canal.

## Telegram

1. Crie um bot com o [@BotFather](https://t.me/BotFather) apenas para o Epiak: outro programa lendo as atualizações do mesmo bot capturaria os cliques nos botões.
2. Adicione o bot ao seu grupo e encontre o ID do chat (um número negativo para grupos).
3. Adicione o canal e envie um teste:

```sh
curl -X POST https://epiak.example.com:8443/api/v1/channels -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name": "ops", "kind": "telegram", "chat_id": "-1001234567890",
  "secret": "<bot token>", "language": "en"}'
curl -X POST https://epiak.example.com:8443/api/v1/channels/1/test -H "Authorization: Bearer $TOKEN"
```

O Epiak acessa o Telegram, nunca o contrário: nada na Internet precisa acessar seu servidor para que os botões funcionem. Defina a configuração `public_url` com o endereço do seu Epiak para obter um botão "Abrir no Epiak".

**Vinculando sua conta do Telegram.** No seu perfil (*Minhas configurações*), aperte **Vincular Telegram**. O Epiak mostra um link para o bot, válido por 15 minutos e para um uso só. Abra-o no Telegram e aperte Start: o bot confirma, e o perfil mostra a sua conta. Desvincule pelo mesmo lugar. Uma conta do Telegram pertence a um usuário do Epiak por vez.

**Quem pode usar "Atuar".** *Configurações → Servidor → Telegram* tem a chave "Só operadores e administradores vinculados podem usar Atuar no Telegram". Ela vem ligada numa instalação nova; uma instalação atualizada mantém o valor que tinha (desligada, a não ser que alguém a tenha ligado) e deve ligá-la assim que as pessoas vincularem as contas: um clique silencia os lembretes e a escalação do incidente, e qualquer um adicionado ao chat poderia pressionar. Ligada, um clique de uma conta não vinculada, de um visualizador ou de um usuário desativado não muda nada, e o bot diz o motivo.

## Webhooks

Um webhook recebe uma requisição JSON assinada por evento (`opened`, `reminder`, `unstable`,
`still_down`, `acknowledged`, `resolved`, `merged` e os próprios do Epiak: `started`, `restarted`,
`stopping`). O Epiak gera o segredo e o exibe apenas uma vez, quando o canal é criado; para ver um
novo, regenere-o (`"regenerate_secret": true`). Verifique o cabeçalho `X-Epiak-Signature`,
`sha256=` e o HMAC-SHA256 do corpo com o segredo, e descarte duplicatas pelo
`X-Epiak-Delivery`. O formato completo está em `specs/002-checks-incidents/contracts/webhook.md`.

O endereço de um webhook não leva usuário nem senha: o Epiak recusa um que leve. Se um salvo por uma
versão antiga ainda os tiver, a API o mostra com `"url_has_credentials": true`, o endereço sem eles,
e a página do canal avisa. Passe as credenciais para o segredo de assinatura ou para um cabeçalho
que o seu receptor aceite e salve o canal: salvar guarda o endereço sem elas. Até lá, a notificação
continua saindo com o endereço guardado, e o Epiak registra um aviso na partida com o nome do canal.

## E-mail, ntfy, Discord e Slack

Esses quatro escrevem as mesmas mensagens do Telegram, com os mesmos modelos, no idioma do canal. Adicione em Configurações › Canais de notificação › Adicionar canal, ou pela API; cada um tem o botão **Enviar um teste**. O segredo deles (uma senha, um token, o endereço de um webhook) fica criptografado, nunca é mostrado de novo e só é exportado como marcador.

- **E-mail** encadeia as mensagens de um incidente (`Message-ID`, `In-Reply-To`, `References`), para que o programa de e-mail mostre cada incidente como uma conversa. A segurança é STARTTLS (porta 587 por padrão), TLS (465) ou nenhuma (25); usuário e senha exigem STARTTLS ou TLS. Até 20 destinatários.
- **ntfy** envia um push para um tópico, no [ntfy.sh](https://ntfy.sh) ou num servidor seu, com a prioridade conforme a severidade: Crítica 5, Alta 4, Média 3, Info 2; uma recuperação é 3 e um reconhecimento, 2. No servidor público qualquer um que saiba o tópico pode lê-lo: escolha um difícil de adivinhar, ou proteja-o com um token de acesso.
- **Discord** publica por um webhook do canal, com a cor da severidade, e edita a mensagem de abertura conforme o incidente muda, como o Telegram.
- **Slack** publica uma mensagem por evento, por um incoming webhook.

```sh
curl -X POST https://epiak.example.com:8443/api/v1/channels -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name": "mail", "kind": "email", "host": "smtp.example.com",
  "security": "starttls", "username": "epiak@example.com", "secret": "<senha>",
  "from": "epiak@example.com", "to": ["ops@example.com"], "language": "pt-BR"}'
curl -X POST https://epiak.example.com:8443/api/v1/channels -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name": "celular", "kind": "ntfy", "topic": "homelab-x7k2"}'
```

## Modelos de mensagem

Cada evento de um canal do Telegram, e-mail, ntfy, Discord ou Slack tem um modelo composto por variáveis, como `{severity_marker}`, `{target}`,
`{event}`, `{impacted_count}`, `{duration}`. Altere o modelo de um canal com `templates`, teste-o com
`POST /channels/{id}/preview` e liste todos os eventos, variáveis e padrões com `GET /templates`.
Remover uma substituição restaura o padrão. A primeira linha é mantida na pré-visualização do celular: a
contagem de impactos é removida primeiro e o nome do alvo nunca é cortado.

## Entrega

Uma mensagem que não pode ser entregue é tentada novamente, com atrasos crescentes, por até uma hora, e então marcada como falha; `GET /deliveries` lista essas mensagens. Um canal que continua falhando por 10 minutos abre um incidente Médio sobre o próprio Epiak, enviado pelos seus outros canais.

## O próprio Epiak

O Epiak informa quando inicia, quando é parado intencionalmente e quando inicia após uma parada sem encerramento limpo ("reiniciado inesperadamente"). O aviso de início diz quanto tempo o Epiak ficou fora: "Ficou 9s parado" ou, depois de uma queda, "Ficou fora do ar por cerca de 2m", contado a partir da última vez em que se sabia que ele estava rodando (ele anota isso a cada 30 segundos). Uma falha no backup automático ou no resumo abre um incidente Medium, assim como qualquer outro problema.

Depois de uma queda, o Epiak avisa uma vez só. Quando ele volta de uma parada que não foi limpa, de dois minutos ou mais fora, ou com a máquina onde ele roda tendo reiniciado nesse meio-tempo (por mais rápido que seja), tudo em volta também está ligando: por até dez minutos ele não abre alerta, e então uma mensagem diz o que voltou e o que não voltou. Reiniciar para trocar de versão, sem reiniciar a máquina, não espera.

Quando duas ou mais máquinas independentes caem junto com o Epiak, sem desligar direito, isso é uma **possível queda de energia**, e vira uma coisa só: um card no topo da Visão geral e das listas de Incidentes por um dia, e na linha do tempo de Incidentes enquanto o Epiak guardar o registro. O card diz quantos hosts caíram e voltaram e quais não voltaram; **Mostrar** lista cada um embaixo da máquina em que ele roda. Esses reinícios não abrem incidente, nem o de uma máquina ligada horas depois. O que não voltou tem o próprio incidente, e uma máquina que reinicia de novo mais tarde abre um, como em qualquer dia. Um hipervisor que trava com tudo o que roda nele é uma máquina só: o incidente dele abre e ninguém culpa a luz. O Epiak só percebe isso quando também caiu: com ele em um nobreak, cada máquina abre o próprio incidente.

O motivo de um incidente aparece no idioma de quem lê. O que só o sistema sabe dizer, um endereço ou um erro da rede, fica como veio, entre parênteses: "o ping não pôde ser enviado (sendto: invalid argument)".
