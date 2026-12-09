# Epibot: um agente para perguntar, e para olhar dentro de um host

O Epibot é um agente com quem você conversa dentro do Epiak. Você pergunta com as suas palavras
("Veja o alerta de web1", "O que houve com pve1 esta semana?") e ele responde a partir do que o
Epiak sabe, com um link para cada coisa em que se apoia. Onde um administrador deu um acesso, ele
também pode olhar dentro de um host, rodando comandos que só leem, e propor um conserto que espera
o seu sim. Ele também muda o Epiak para você, como colocar um host em manutenção ou marcá-lo Sob
demanda, e isso também espera o seu sim.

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

## Uma mudança no Epiak

Peça com as suas palavras ("coloca o gpu1 em manutenção por duas horas", "marca o gpu1 como
Sob demanda", "assume o incidente 15") e o Epibot pede a mudança ao Epiak. Nada muda ainda: a
conversa mostra um cartão, **Mudança no Epiak**, com o que vai acontecer nas palavras do próprio
Epiak ("Marcar gpu1 como Sob demanda: quando parar de responder, não abre incidente, e o
incidente aberto sobre ele fecha"), e **Aprovar** e **Rejeitar**.

| Mudança | Quem pode pedir |
|---|---|
| Colocar um host ou uma verificação em manutenção por até 7 dias, a partir de agora | operador, administrador |
| Encerrar agora uma manutenção em curso; ela fica registrada, como quando a tela a encerra (uma janela recorrente se muda na tela Manutenção) | operador, administrador |
| Assumir um incidente aberto ("estou vendo"), o que para os lembretes | operador, administrador |
| Marcar um host como Sob demanda, ou tirar a marca | administrador, como na página do host |

- **Nada acontece pela palavra do Epibot.** Ele lê logs e saídas de comando que qualquer um pode
  ter escrito; uma linha plantada ali nunca pode conseguir silenciar um alerta. Por isso toda
  mudança espera o seu clique, seja quem for que pediu.
- **Aprovada, ela é feita em seu nome**, pelo mesmo caminho da tela, com o papel que você tem
  naquele momento. O registro de auditoria nomeia você e o Epibot ("ana (Epibot)").
- Uma mudança que o Epiak não consegue fazer como pedida (um host que não existe, mais de 7 dias,
  um incidente já resolvido, um host que já está Sob demanda) não aparece: o Epibot fica sabendo
  o motivo e diz.
- Só a pessoa dona da conversa, sendo operador ou administrador, pode aprovar. Um cartão sem
  resposta por uma hora expira e não pode mais ser aprovado: peça de novo.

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
e o Epiak faz ou recusa. Uma ferramenta marcada `changes` é consultada como qualquer outra, mas
nunca roda pela palavra do plugin: o Epiak mostra a mudança à pessoa, e o histórico do passo
seguinte diz como foi. Enquanto pensa, ele não tem rede. O contrato está no
[guia de plugins](../../plugins/pt-BR/guide.md).
