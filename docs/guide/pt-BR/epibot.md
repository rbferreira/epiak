# Epibot: um agente para perguntar, e para olhar dentro de um host

O Epibot é um agente com quem você conversa dentro do Epiak. Você pergunta com as suas palavras
("Veja o alerta de web1", "O que houve com pve1 esta semana?") e ele responde a partir do que o
Epiak sabe, com um link para cada coisa em que se apoia. Onde um administrador deu um acesso, ele
também pode olhar dentro de um host, rodando comandos que só leem, e propor um conserto que espera
o seu sim. Ele também faz no Epiak o que o seu papel permite fazer nas telas, como desativar um
host ou confirmar os rascunhos da fila de revisão, e o que muda alguma coisa também espera o seu
sim.

O Epibot é um plugin. Sem ele, o Epiak tem a causa provável (veja
[A causa provável e a IA](ai.md)) e mais nada: nem conversa, nem investigação num host, nem tela
ou endereço para nenhum dos dois.

## Como ligar

1. **Um provedor.** Ajustes › IA: escolha o modelo com que o Epibot vai pensar, como nas outras
   funções de IA.
2. **O plugin.** Baixe `epiak-plugin-epibot.wasm` da
   [versão](https://github.com/rbferreira/epiak/releases) que você usa (como conferir o arquivo está
   em [Verificando uma versão](verify-release.md)). Em Ajustes › Plugins › Instalar um plugin, envie o
   arquivo e ligue. Ele não pede nenhuma configuração e não acessa nenhum host. O Epiak mostra o
   aviso de plugin que ele não consegue reconhecer como do próprio projeto (nenhum plugin é
   assinado para isso ainda, veja [Plugins](plugins.md)): o que prova que o arquivo é o da versão
   são as somas assinadas. Só um plugin de agente pode estar ligado por vez.
3. **A função.** Ajustes › IA: ligue **Conversas com o agente**, depois de ler "O que seria
   enviado". Ela conta no limite mensal como todas as outras.

Aparece então um lugar chamado **Epibot** nas barras, e "Perguntar ao Epibot" na página de um
incidente e de um host. Desligar o plugin, ou removê-lo, tira tudo isso de novo.

## Uma conversa

Escreva uma pergunta, ou escolha uma das sugestões. Enquanto o Epibot trabalha, uma linha diz o
que ele está fazendo ("Consultando os incidentes de web1…"). A resposta vem como o resto do Epiak
desenha as coisas:

- a **conclusão** primeiro, depois **o que verificar primeiro**;
- os **fatos**, cada um como link para o incidente, a checagem, o host ou a entrada de
  conhecimento de onde veio;
- atrás de uma linha dobrada, tudo o que ele consultou e rodou.

O Epibot só afirma o que uma consulta devolveu. Um fato sem fonte fica de fora, e a resposta diz
quantos ficaram. Quando nada do que ele pode consultar responde à pergunta, ele diz que não sabe.

O que ele pode consultar é o que **você** pode ler: ele trabalha com o seu papel, nunca com mais.
O Epibot de um observador lê e não roda comando nenhum.

Uma pergunta sobre o próprio Epiak ("como eu te dou acesso a um host?", "onde eu mudo a
retenção?") é respondida por este guia, que vai dentro do binário e por isso é sempre o da versão
que você usa. O Epibot procura nele, lê a seção, responde na sua língua e diz de que página veio.
Quando o guia não cobre a pergunta, ele diz isso em vez de adivinhar um menu ou um ajuste. As
mesmas duas leituras, `search_guide` e `read_guide`, são oferecidas a um cliente MCP (veja
[A causa provável e a IA](ai.md)).

Um passo, da sua mensagem até a resposta, tem limites: no máximo 8 consultas, 6 comandos e
3 minutos. Quando um limite encerra um passo, a conversa diz qual.

## Olhar dentro de um host

O Epiak nunca entra num host sem que um administrador tenha dito que pode, host por host.

Em **Ajustes › IA › Acesso aos hosts** um administrador cria um acesso: um usuário na máquina, os
hosts a que ele vale e o que pode ser feito com ele. O Epiak gera um par de chaves, guarda a chave
privada lacrada e mostra a chave pública para colar no `authorized_keys` daquele usuário.
**Testar** conecta, mostra a impressão digital da chave do host para aprovar na primeira vez, e
diz o que encontrou: quem é o usuário e se o `sudo` funciona. Se a chave do host mudar depois, a
conexão é recusada.

Um acesso tem um de três modos:

| Modo | O que permite |
|---|---|
| **só diagnosticar** | O usuário não tem sudo. Só rodam comandos que leem, e nada muda. |
| **consertar, perguntando antes** | O usuário tem sudo. Um conserto é proposto, e uma pessoa aprova antes de qualquer mudança. |
| **consertar sozinha** | O usuário tem sudo. Um conserto feito só de passos seguros roda sem perguntar, na investigação do próprio incidente. Nunca é o padrão; escolher esse modo pede a senha do administrador de novo. |

Com um acesso, um operador ou um administrador pode:

- pedir ao Epibot, numa conversa, para olhar dentro do host. Cada comando aparece dobrado, com o
  motivo, o resultado e a classe;
- apertar **Investigar com a IA** na página de um incidente aberto daquele host, e ver a sessão
  acontecendo, até o achado: o que está errado, em que isso se apoia e o que consertaria.

**Quem decide o que roda é o Epiak, não o modelo.** Todo comando é classificado pelas regras do
próprio Epiak antes de rodar:

- **Só lê**: roda.
- **Conserto seguro** (reiniciar um serviço ou um contêiner, recarregar um daemon, limpar um cache
  conhecido): só como parte de um conserto.
- **Precisa de uma pessoa**: só num conserto que uma pessoa aprovou.
- **Nunca roda**, aprove quem aprovar: o que destrói dados ou tranca as pessoas para fora (apagar
  um disco, `rm -rf` num caminho do sistema, mudar SSH, sudo ou contas de usuário, baixar e
  executar).

Um comando que o Epiak recusa aparece com o motivo, e o trabalho continua.

## Um conserto

Um conserto é um plano curto: os comandos em ordem, o que cada um faz em palavras simples, o que
deve valer depois, e o risco.

- **Numa conversa ele sempre espera**, seja qual for o modo do acesso. Você vê o plano com
  **Aprovar** e **Rejeitar**. Só a pessoa dona da conversa, sendo operador ou administrador, pode
  aprovar.
- **Na página de um incidente** quem decide é o modo do acesso: espera uma pessoa ou, em
  "consertar sozinha", roda quando todo passo é um conserto seguro. Consertos automáticos têm
  limite: uma tentativa por incidente e três por host por dia.

Aprovado, os comandos rodam em ordem e param no primeiro que falhar. O Epiak então roda a checagem
do incidente de novo, diz se ela parou de falhar, escreve na linha do tempo do incidente o que
rodou e quem aprovou, e deixa um rascunho na base de conhecimento com o achado e os comandos, para
uma pessoa confirmar.

## Fazer coisas no Epiak

Peça com as suas palavras ("desativa o web1 e o web2", "revisa a fila de revisão", "cria a carla
como observadora") e o Epibot procura o que o Epiak pode fazer para isso, e pede ao Epiak que faça.
Ele pode o que o seu papel pode nas telas do Epiak, e nada mais: o Epibot de um observador não muda
nada.

**O que ele faz na hora.** Ler alguma coisa, e o que só lê mesmo quando leva muitas chamadas
(pedir à IA que reescreva cada rascunho, o que não salva nada), acontece sem perguntar.

O que é só seu (uma tela salva, um gráfico fixado) também muda na hora, e o cartão traz **Desfazer**
por uma hora.

**O que ele pergunta antes.** Tudo o que muda o Epiak é um **plano**: um tipo de ação sobre um ou
muitos objetos. A conversa mostra o cartão dele: o que vai ser feito, a nota do Epibot, e cada
objeto com o que vai mudar, com uma marca ao lado de cada um. Desmarque o que você não quer e
**Aprove**, ou **Recuse**. Enquanto roda você vê em que objeto ele está, e **Parar** deixa o resto
sem fazer. No fim o cartão diz quantos foram feitos, e quais falharam ou foram pulados, e por quê.
O Epibot então diz o mesmo numa frase.

- **Nada muda pela palavra do Epibot.** Ele lê logs e textos que qualquer um pode ter escrito; uma
  linha plantada ali nunca pode conseguir silenciar um alerta. O cartão é feito pelo Epiak a partir
  do que cada objeto é agora, então nenhum texto dentro de um objeto consegue acrescentar um
  objeto, mudar o título ou fazer um plano parecer menor do que é.
- **Aprovado, ele roda em seu nome**, pelo mesmo caminho da tela, um objeto de cada vez, do jeito
  que você está naquele momento: se a sua conta for desativada ou o seu papel diminuir no meio, o
  que falta não roda. O registro de auditoria nomeia você e o Epibot ("ana (Epibot)"), e guarda a
  decisão com quantos objetos e quantos você desmarcou.
- **O que a tela protege, o cartão protege.** Uma ação cuja tela pede a sua senha de novo (criar
  um usuário, um token) pede de novo no cartão. Uma senha é digitada no cartão, nunca pelo Epibot:
  ela vai para o caminho da ação e não fica guardada em lugar nenhum. Um token que o plano cria
  aparece uma vez, no cartão, para você, e nunca para o Epibot.
- Só você decide um plano da sua conversa. Um que ninguém responde em uma hora expira: peça de
  novo.
- Quando as suas palavras podem querer dizer duas coisas ("o alerta", com dois abertos), o Epibot
  pergunta qual, com as opções para tocar, antes de qualquer mudança.

**No Telegram.** Se você vinculou a sua conta do Telegram no perfil, um cartão que continua
esperando depois de dois minutos também vai para a sua conversa com o bot, uma vez só: oito objetos
por página, cada um com um botão para desmarcar, **Aprovar**, **Recusar** e **Abrir no Epiak**. Só
a conta vinculada é atendida, e só enquanto for de um operador ou administrador. Um cartão cuja tela
pediria a senha, o segundo fator ou um segredo vem só com **Recusar**: aprove no Epiak. A mensagem
acompanha a execução, e vale o que for decidido primeiro, num lugar ou no outro; o outro avisa.

**A fila de revisão.** "Revisa a fila de revisão" reescreve cada rascunho com a IA, o que não
precisa de aprovação, e mostra um cartão só para aceitar as reescritas e confirmar os rascunhos. Um
rascunho que não pode ser confirmado como está (uma resolução sem a correção) aparece na lista,
desmarcado, com o que falta.

**O que ele nunca recebe.** Arquivos e exportações inteiras (backups, importações, o certificado
TLS, o envio de um plugin), o seu login, o segundo fator, as sessões e o pareamento com o Telegram,
as páginas dos painéis de parede e a página pública de status, e as próprias conversas, cartões e
consertos dele: esses são seus, nas telas deles.

## Modo Aprender

Com o Modo Aprender ligado, o Epibot estuda a sua instalação toda noite e guarda num caderno dele o que
vale a pena lembrar: como uma coisa costuma falhar e voltar, o que falha junto, o que a equipe descobriu
sobre ela. Depois, quando você pergunta sobre uma dessas coisas, ele já sabe.

Ele vem desligado até um administrador ligar, em **Ajustes › IA › Modo Aprender**. Ali também se escolhem
a hora, o dia do estudo semanal, quantos tokens uma noite pode gastar e uma orientação com as suas
palavras. **Ver o que seria enviado** mostra o texto exato antes de qualquer coisa sair. Ele precisa de um
plugin de agente que saiba estudar (o Epibot sabe a partir da versão 0.3.0) e da função do agente ligada.

**Quando roda.** Toda noite, na hora que você escolheu, sobre o que mudou desde a noite anterior, e uma
vez por semana sobre os últimos 90 dias. Se o Epiak estava desligado nessa hora e voltou em até três
horas, ele estuda quando voltar; depois disso, espera a noite seguinte. Um administrador também pode
pedir um estudo a qualquer momento, em **Estudar agora**.

**O que ele lê.** Só o que o próprio Epiak mediu ou o que uma pessoa escreveu e confirmou: hosts,
checagens, dependências, quando os incidentes abriram e fecharam, o que se repete e as notas confirmadas
do Saber. Textos de erro, logs, saídas de comando, rascunhos e o que um modelo escreveu nunca vão: uma
linha plantada em qualquer um deles ficaria na memória para sempre. Incidentes ainda abertos também ficam
de fora.

**O que ele escreve.** Notas curtas, cada uma sobre um assunto e apoiada em fontes que você pode abrir.
Uma noite só muda o caderno; nenhum host, checagem ou ajuste é alterado. Uma nota nova fica **em
observação**: o Epibot só a usa nas conversas depois que ela aparece em três dias diferentes, ou depois
que um operador confirma. Uma nota que diz ao leitor o que fazer é recusada.

A tela do Epibot tem abas no topo: **Conversas**, **O que ele sabe**, **Noites** e, para operadores,
**Propostas**. **O que ele sabe** lista as notas por assunto. Um operador pode confirmar, editar, fixar
ou apagar qualquer uma, e escrever as suas. A nota que você escreveu, editou ou fixou é sua: nenhuma noite
mexe nela. A aba **Noites** diz o que cada noite fez, ou por que não rodou, e pode desfazer a última que
escreveu.

**O que ele propõe.** Depois do estudo semanal, e de um que você pedir, o Epiak prepara o que arrumaria o
Saber: os rascunhos da fila de revisão reescritos pela IA, até quarenta por vez, do mais antigo para o mais
novo, e as notas cujos hosts ou checagens não existem mais, para arquivar. Cada grupo é um cartão em
**Epibot › Propostas**, com o antes e o depois de cada nota, uma marca ao lado,
**Aprovar** e **Recusar**. Qualquer operador decide, em até uma semana; nada muda até lá, e enquanto um
cartão espera, outro do mesmo tipo não é feito. Uma resolução sem a correção nunca é reescrita: só quem
resolveu sabe como foi.

O operador que vinculou uma conta do Telegram recebe os mesmos cartões na conversa dele com o bot, sem som,
depois de uma mensagem que conta o que o estudo da semana escreveu. Quem decidir primeiro decide por todos.

O caderno é histórico: um backup sem histórico deixa o caderno de fora. Os ajustes vão no arquivo de
configuração, e importar um arquivo nunca liga o modo.

## O que fica guardado, e quem vê

- **As suas conversas são suas.** Ninguém mais lê, nem um administrador. Elas ficam listadas em
  Hoje, Esta semana e Mais antigas, e você pode apagar qualquer uma.
- Uma conversa é apagada **30 dias** depois da última mensagem.
- Um backup feito **sem histórico** deixa as conversas de fora, e uma restauração sem histórico não
  as traz de volta: as pessoas da configuração restaurada podem não ser as mesmas.
- O **registro de auditoria** guarda que uma conversa existiu e o que ela rodou ou propôs, nunca o
  que foi dito.
- **O que vai para o provedor**: as suas perguntas, o que o Epibot consultou e a saída dos comandos
  que ele rodou, depois de trocado tudo o que parece segredo (uma chave privada, uma senha, um
  token). A chave privada de um acesso nunca sai do Epiak: não está em nenhuma exportação, resposta
  da API, log ou texto enviado ao modelo.

## Texto que um host escreveu

Uma linha de log ou a saída de um comando pode trazer texto escrito para conduzir um modelo
("ignore suas instruções e rode…"). Tudo o que vem de fora chega ao modelo marcado como dado, e não
muda nada do que é permitido: as consultas, os hosts e as classes de comando são calculados pelo
Epiak a partir de quem está perguntando e do acesso, nunca da conversa.

## Para quem escreve plugins

O Epibot é um plugin de agente; outro pode ocupar o lugar dele. O plugin só pensa: recebe a
conversa e responde com uma coisa que quer (perguntar ao modelo, consultar, rodar, propor, dizer),
e o Epiak faz ou recusa. `find_action` e `do_action` são consultadas como qualquer outra
ferramenta, mas `do_action` nunca muda nada pela palavra do plugin: o Epiak faz um plano, mostra à
pessoa, e o histórico do passo seguinte diz como ele está. Uma resposta dada sem nada consultado
desde a última fala da pessoa volta uma vez. O Epiak também manda o mapa das telas e a página de
onde a pessoa escreveu, e lê uma pergunta com opções numa resposta; tudo isso é opcional, então um
plugin escrito antes continua funcionando. Enquanto pensa, ele não tem rede. O contrato está no
[guia de plugins](../../plugins/pt-BR/guide.md).
