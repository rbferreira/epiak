# Plugins

Um plugin ensina o Epiak a descobrir objetos que ele não vê sozinho: os servidores, máquinas e
aplicações por trás de uma API viram hosts, com dependências, estado e incidentes, como os nodes e
guests de um cluster [Proxmox VE](packages.md) ou os recursos de uma instância
[Coolify](coolify.md). Um plugin é um módulo WebAssembly que roda dentro do servidor, isolado: ele
não tem arquivos, nem variáveis de ambiente, nem rede própria, tem um teto de memória e de tempo, e
só acessa os hosts que você aprovar. Ele só lê; nunca inicia, para nem altera nada do que vê.

Escrever um, em Go, está em [Escrevendo plugins do Epiak](../../plugins/pt-BR/guide.md). Os leitores
de Proxmox VE e de Coolify do próprio Epiak continuam embutidos; eles passam para este contrato mais
tarde.

Um plugin também pode fornecer um **agente** com quem conversar, como faz o [Epibot](epibot.md). Os
plugins do próprio projeto são publicados a cada versão, um módulo cada
(`epiak-plugin-<nome>.wasm`), assinados junto com os outros arquivos da versão.

## Instalando

Só um administrador instala, configura e ativa um plugin. **Plugins** é um grupo à parte no índice de
Configurações, e a tela dele lista cada plugin instalado como uma linha: o nome, uma marca (*Ligado*,
*Desligado* ou *Falhando*), a versão, quem o fez, quantos objetos ele lê e quando leu por último. O
único botão da linha é **Ligar** (para um plugin desligado e pronto) ou **Abrir**; atrás do botão de
três pontos, à direita, ficam **Desligar**, que mantém tudo e só para de ler, e **Remover**, que antes
diz o que vai junto (as configurações dele, os hosts que ele criou, cujo histórico fica, e os que ele
adotou, que ficam sem mais serem lidos por ele). A instalação é em **Configurações › Plugins**:

- **Enviar um plugin**: escolha o módulo `.wasm` e, se veio com um, o arquivo de assinatura `.sig`.
  Ele é instalado com o nome que descreve, ou com outro que você der (instale o mesmo módulo duas
  vezes com dois nomes para ler duas origens).
- Ou copie o módulo para a **pasta `plugins/` do diretório de dados** e aperte **Reler a pasta** (o
  Epiak também lê a pasta ao iniciar). Um arquivo que não é um plugin aparece na lista com o motivo.

Um módulo é **recusado, com o motivo**, quando não tem `epiak_abi` (não foi construído para o
Epiak), quando foi construído com um kit Extism, quando pede algo que o Epiak não oferece ou quando a
descrição dele não é válida. Um plugin é instalado **desligado**; nada dele rodou além da descrição.

## O que ele pede

Abra o plugin. Antes de qualquer coisa rodar você vê o nome e a versão dele, as **credenciais** de
que precisa e, depois de preencher o endereço, os **hosts que ele vai acessar**. Preencha as
configurações (um segredo é guardado cifrado e nunca mais mostrado, como todo segredo), **salve**,
**aprove** cada host que ele vai acessar e salve de novo. O plugin pode chamar esses hosts e nenhum
outro; um redirecionamento para um host não aprovado é recusado. Um endereço alterado precisa de nova
aprovação.

**Testar** executa o teste do próprio plugin ou, quando ele não tem, a descoberta, e mostra os
objetos que encontrou ou o erro. Nada é alterado. Depois ligue o plugin como **Ativo**: exige o
aviso abaixo reconhecido (quando não oficial), as configurações obrigatórias e todos os hosts
aprovados.

## Oficial e não oficial

Um plugin é **oficial** quando a assinatura dele (`nome.wasm.sig`, ao lado do módulo) confere com a
chave do projeto, embutida no Epiak. Qualquer um sem assinatura, ou assinado por outra chave, é
**não oficial**: o Epiak diz, antes de ele ser ativado e na página dele, que é código de outra pessoa
que o projeto não revisou, e você confirma isso antes de o plugin rodar, até para testar. Nenhuma
configuração esconde o aviso. (A chave do projeto não está embutida nesta versão, então todo plugin é
não oficial.)

## Limites

Em **Limites**, por plugin: o teto de memória (padrão 64 MiB, até 256), o tempo por chamada (30 s, até
300), o intervalo da descoberta (60 s, de 30 a 3600) e a maior resposta HTTP (4 MiB, até 16). Um
plugin acima da memória ou do tempo é interrompido e a chamada conta como falha; o Epiak segue. A
saída dele é mantida em 64 KiB por chamada no log.

## No que ele se transforma

Um **node** ou **device** vira um host (adota o host que tem o nome e o endereço dele, se existir; um
host que tem só um dos dois é [sugerido](#uma-máquina-várias-fontes), não adotado) e,
quando tem endereço e está no ar, um ping decide o estado dele. Qualquer outro objeto vira um host
que depende do objeto em que roda. Um host tira o estado do plugin quando nenhum ping o decide: *down*
abre um incidente, com o que depende dele impactado; *stopped* e *unknown* não levantam nada. Um
host que o plugin criou some quando o objeto sai; um adotado apenas perde o vínculo. Remover o
plugin remove os hosts dele do mesmo jeito e apaga o módulo.

## Uma máquina, várias fontes

A mesma máquina pode ser conhecida de vários lugares: um agente roda nela, um plugin lê o hypervisor
em que ela roda, alguém a adicionou à mão. Cada fonte cria o seu próprio host, e a máquina apareceria
duas vezes. O Epiak compara o que cada fonte diz que a máquina é:

- o agente informa o `machine-id`, o hostname e os endereços MAC (um agente anterior a isso continua
  funcionando, só não informa nada);
- o objeto de um plugin traz nome, endereços e `identifiers` (`mac`, `machine-id`, `hostname` e os
  próprios dele, como `proxmox.vmid`);
- um host adicionado à mão tem nome e endereço.

**Nome e endereço iguais** unem sozinhos, e o registro de auditoria diz isso. Qualquer outra coisa é só
uma **sugestão**, nunca unida até um administrador confirmar: um `machine-id`, endereço MAC ou
`proxmox.vmid` iguais (dentro de um mesmo cluster), ou o mesmo nome, ou o mesmo endereço. Um MAC (ou
`machine-id`) que dois objetos de uma mesma fonte carregam, como numa VM clonada, nunca é prova sozinho.

As sugestões ficam em **Correspondências sugeridas**, no alto da tela **Hosts**, e na página de cada
host a que dizem respeito. **Unir** faz o host manter nome, endereço, verificações, agente e histórico
e também ler o objeto do plugin; o host que o plugin criou para ele deixa de existir. **Não é a mesma**
descarta a sugestão de vez. Um host unido mostra o vínculo na página dele, com **Separar**, que devolve
ao objeto um host próprio (e ele não é sugerido de novo). Unir, descartar e separar são auditados.

Só um host que um plugin criou para um objeto pode ser unido a outro host, e só a um host que nenhum
plugin lê ainda: dois plugins lendo a mesma máquina não são sugeridos. Os leitores embutidos de
Proxmox VE e de Coolify continuam adotando um host pelo nome *ou* pelo endereço, como antes.

## Quando um plugin falha

Um plugin que falha (relata um erro, um host não está aprovado, passa dos limites) ou é lento demais
abre um incidente **próprio**, com o nome do plugin, como um cluster Proxmox VE inacessível; os hosts
que ele decide ficam sob esse incidente, não um incidente para cada. Ele fecha quando uma descoberta
tem sucesso.

## Tudo é auditado

Instalar (envio ou pasta), reconhecer o aviso, aprovar hosts, alterar configurações e limites,
ativar, desativar, testar e remover estão no log de auditoria, com quem fez. A configuração
(configurações, hosts aprovados, limites, se roda) viaja no [arquivo de
configuração](configuration-files.md) com os segredos como marcadores; o módulo em si fica no
diretório de dados, e um arquivo pode configurar um plugin que já está instalado, mas nunca instalar
um.
