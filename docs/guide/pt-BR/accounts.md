# Contas e segurança do login

Quem entra no Epiak, como, e o que protege uma conta quando uma senha ou uma sessão é roubada. A
decisão por trás está no [ADR-0020](../../decisions/0020-require-a-second-factor-with-totp-and-re-authentication.md).

## Papéis

Três papéis, definidos em **Configurações → Usuários**: *observadores* olham; *operadores* também
atuam em incidentes e põem coisas em manutenção; *administradores* mudam tudo. Tokens de API agem
como o dono, nunca além do papel do dono (*Configurações → Tokens de API*).

## Login em duas etapas

Depois da senha, um código de seis dígitos de um app autenticador no celular (qualquer app que leia
TOTP: Aegis, 2FAS, Google Authenticator, 1Password, Bitwarden e outros). Uma senha roubada ou
reaproveitada sozinha não entra mais.

**Configure** em **Minhas configurações → Login em duas etapas → Configurar duas etapas**:

1. Leia o QR code com o app, ou digite o segredo mostrado embaixo (no próprio celular, *abra-o no
   app*). O QR code é desenhado pela página; nada é enviado a outro site. A tela mostra a hora do
   servidor: se o relógio do celular estiver mais de um minuto errado, os códigos falham.
2. Digite o código que o app mostra e aperte **Ativar**.
3. Guarde os **10 códigos de recuperação**, mostrados uma única vez (baixe ou copie). Guarde-os
   fora do celular. Cada um faz login uma vez sem o app.

Ativar encerra as suas outras sessões. Até um código confirmar, nada muda.

**Desativar** fica no mesmo lugar. Quando a instalação exige das duas etapas de você, a linha
**Desativar** continua lá, com o botão desabilitado e o motivo: quem exige e, para um
administrador, um link para mudar isso (abaixo). Um administrador que entra só com a senha vê um
aviso fixo, em Minhas configurações e na página de Configurações: só a senha abre tudo. Ele só some
quando as duas etapas são ativadas.

**No login**: a senha, depois o código (um campo; colar com espaços funciona). **Usar um código de
recuperação** troca o campo. Depois de cinco códigos errados, ou de cinco minutos, o login recomeça
pela senha. Um código vale uma vez: os mesmos seis dígitos são recusados na segunda.

**Espera depois de tentativas erradas.** A senha e o código são contados à parte. Depois de cinco
senhas erradas o Epiak faz esperar, um pouco mais a cada vez (até 15 minutos); a senha certa zera a
contagem da senha. Os códigos errados têm uma contagem própria, que só um login completo (o código
certo) zera: digitar a senha certa de novo não zera. Do contrário, quem sabe a senha poderia tentar
quatro códigos, digitar a senha de novo para recomeçar, e repetir para sempre. Um navegador que já
entrou na sua conta tem contagens próprias, e as tentativas de outra pessoa não fazem você esperar.

**Códigos de recuperação**: *Minhas configurações* diz quantos restam; **Novos códigos de
recuperação** gera dez novos e o conjunto antigo deixa de valer. Depois de um login com código de
recuperação, o Epiak diz quantos restam e oferece novos.

**Desativar** fica no mesmo lugar, a menos que a instalação exija de você.

## Quem precisa ter: a regra

**Configurações → Servidor → Login em duas etapas**: *Ninguém*, *Administradores* ou *Todos*.

- Uma **instalação nova** começa em *Administradores*: o primeiro administrador configura no
  primeiro login, logo depois da senha (e depois de trocar a senha de uso único). Até ativar, essa
  sessão não alcança mais nada; *Sair* fica disponível.
- Uma **instalação atualizada** fica em *Ninguém*: nada muda no login. A página de Configurações
  avisa o administrador que entra só com senha, com o link para configurar.
- Para desativar as suas como administrador com a regra em *Administradores*, escolha *Ninguém*
  aqui, salve, e então desative em *Minhas configurações*. Salvar a regra não desativa as de
  ninguém.
- Para exigir, a sua própria conta precisa ter antes. A mudança vale na hora: quem passa a ser
  obrigado e não configurou é levado à configuração na próxima requisição.
- Painéis (televisões) e páginas de status públicas ficam fora do login. Tokens de API, e portanto
  o servidor MCP, não têm segunda etapa; são recusados em toda rota de conta e em toda ação da
  lista abaixo.

Uma instalação por script que não deve perguntar pode começar com `EPIAK_TWO_FACTOR=off` (ou
`everyone`). Ela é lida só quando o banco é criado: numa instalação que já tem usuários, a variável
não muda nada, então ninguém consegue baixar a exigência pelo ambiente.

## Confirmar que é você antes de ações sensíveis

Algumas mudanças pedem a senha de novo (e um código, com duas etapas) quando o seu login tem mais
de 10 minutos. Um diálogo pergunta, e a mudança continua; *Cancelar* a deixa por fazer. A janela
dura então 10 minutos para aquela sessão.

- trocar uma senha (a sua ou de outra pessoa), criar um usuário, mudar um papel, desativar,
  reativar ou remover um usuário;
- criar um token de API;
- ativar ou desativar as duas etapas, novos códigos de recuperação, redefinir as de alguém, a regra;
- baixar ou restaurar um backup, a senha de backup, a cópia externa;
- importar a configuração;
- enviar um plugin ou mudar os hosts que ele pode alcançar;
- o provedor de IA, o certificado TLS;
- desinstalar um agente, atualizar agentes em lote.

Cada tentativa conta: depois de algumas erradas, o Epiak faz esperar, e senha certa com código
errado conta como errada. `EPIAK_REAUTH_WINDOW` (por exemplo `5m`) encurta a janela; não a deixa
passar de 10 minutos.

## Sessões

**Minhas configurações → Sessões** lista onde a sua conta está conectada: o navegador e o sistema,
o endereço, quando começou e quando foi usada pela última vez, e *Esta sessão*. **Encerrar** para
uma na hora (uma tela ao vivo aberta percebe em até um minuto); **Encerrar as outras sessões**
deixa só a sua. Um administrador vê e encerra as de qualquer pessoa pelo menu da linha em
*Configurações → Usuários*.

Trocar a senha, ativar ou desativar as duas etapas e uma redefinição encerram as outras sessões do
usuário. Uma sessão termina sozinha depois de 12 horas sem uso, e depois de 7 dias de qualquer
forma.

## Perdeu o celular

- **Com um código de recuperação**: entre com ele e, em *Minhas configurações*, desative e ative de
  novo as duas etapas com o celular novo (ou, se a instalação exigir, peça a um administrador que
  redefina).
- **Outro administrador** redefine: *Configurações → Usuários*, menu do usuário, **Redefinir duas
  etapas**. O segredo e os códigos de recuperação são apagados e as sessões terminam. Se a regra
  exigir, a pessoa configura de novo no próximo login.
- **O último administrador**, no servidor, como o usuário com que o Epiak roda (precisa do
  diretório de dados, logo de acesso ao shell da máquina):

  ```sh
  epiak reset-two-factor --data-dir /var/lib/epiak admin
  # Docker: docker compose exec epiak epiak reset-two-factor admin
  ```

  Tira as duas etapas desse usuário e encerra as sessões, registra no log de auditoria como linha
  de comando, e pode rodar com o Epiak rodando.

## O que é guardado, e onde

- Senhas: hashes Argon2id. Sessões, tokens de API, logins pendentes e cookies de dispositivo:
  SHA-256 de valores aleatórios. Códigos de recuperação: SHA-256 de 80 bits aleatórios cada.
- Os segredos das duas etapas são selados com `secret.key`, que fica ao lado do banco e vai nos
  backups junto com ele, como todo outro segredo: um backup e a sua senha são a instalação inteira.
- Todo login, login falho, mudança nas duas etapas, uso de código de recuperação, confirmação de
  senha e sessão encerrada está no log de auditoria (*Configurações → Auditoria*). Nenhuma entrada
  guarda um código ou um segredo.

## Do que não protege

Um site que imita o Epiak e repassa a sua senha e um código novo na hora (phishing em tempo real):
só um fator preso ao endereço, como uma passkey, impede isso, e o Epiak ainda não tem. Um malware
no navegador conectado pode agir dentro de uma janela que você abrir. Quem controla o servidor ou o
diretório de dados controla as contas.
