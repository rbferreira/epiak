# Escrevendo plugins do Epiak

Um plugin ensina o Epiak a descobrir objetos que ele não vê sozinho: os servidores, máquinas e
aplicações por trás de uma API. O Epiak transforma cada objeto em um host, com dependências, estado
e incidentes, como faz com o [Proxmox VE e o Coolify](../../guide/pt-BR/packages.md). Esta página é
tudo o que quem escreve um plugin precisa, pessoa ou assistente de IA: o contrato, um exemplo
completo e como compilar e testar na sua máquina. Ela é autossuficiente.

- Um plugin é **um módulo WebAssembly**, compilado de **Go** com a toolchain padrão e o kit do
  projeto. Ele roda dentro do servidor, isolado, nunca como um processo separado.
- Um plugin **só lê**. Nunca inicia, para nem altera o que vê.
- Um plugin só acessa a rede **por meio do Epiak**, e só os hosts que o administrador aprovou. Ele
  não tem arquivos, nem variáveis de ambiente, nem sockets próprios.
- A decisão por trás de tudo isso é o [ADR-0017](../../decisions/0017-run-discovery-plugins-as-sandboxed-webassembly.md).
  O JSON Schema de tudo abaixo é [`epiak.plugin.v1.schema.json`](../epiak.plugin.v1.schema.json).

## 1. Começo rápido

```bash
cp -r pluginkit/template my-plugin && cd my-plugin       # o modelo, com o próprio AGENTS.md
# edite o go.mod (o nome do módulo; apague a linha replace) e rode:
go get github.com/rbferreira/epiak/pluginkit@latest
# edite o main.go: describe, test (opcional), discover
go test ./...                                            # roda as funções nativamente, depois compila o
                                                         # módulo e confere com o contrato
GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o my-plugin.wasm .
```

Depois, no Epiak, **Configurações › Plugins › Enviar um plugin** (ou copie o `.wasm` para a pasta
`plugins/` do diretório de dados e aperte *Reler a pasta*). Go 1.24 ou mais novo; sem TinyGo, sem cgo.

## 2. O contrato, `epiak.plugin/v1`

Quem usa o kit não escreve nada disto; está aqui para você saber o que o Epiak vê, e para um
assistente poder escrever um plugin de outro jeito, se precisar.

### O módulo

Um **reactor** WASI preview 1 (`-buildmode=c-shared`). Exports:

| Export | Assinatura | Obrigatório | Significado |
|---|---|---|---|
| `_initialize` | `() → ()` | sim | o início do runtime do Go; o Epiak chama uma vez por chamada |
| `epiak_abi` | `() → i32` | sim | devolve `1` |
| `epiak_alloc` | `(size i32) → i32` | sim | dá ao Epiak memória para escrever uma entrada |
| `describe` | `() → i64` | sim | o que o plugin é e o que pede |
| `test` | `(ptr i32, len i32) → i64` | não | confere se as configurações funcionam |
| `discover` | `(ptr i32, len i32) → i64` | sim | os objetos |
| `agent_turn` | `(ptr i32, len i32) → i64` | não | um turno de um agente (seção 5) |

Um resultado `i64` empacota o ponteiro e o tamanho de uma resposta JSON na memória do módulo
(`ptr << 32 | len`). O Epiak escreve uma entrada com `epiak_alloc` e lê a resposta. Imports, do
módulo `epiak`:

| Import | Assinatura | Significado |
|---|---|---|
| `http` | `(ptr i32, len i32) → i64` | uma requisição JSON entra, uma resposta JSON sai (abaixo) |
| `log` | `(level i32, ptr i32, len i32) → ()` | uma linha de log; nível 0 debug, 1 info, 2 aviso, 3 erro |

Um módulo sem `epiak_abi`, com outra interface (um módulo Extism importa `extism:...`) ou que
importe qualquer outra coisa é **recusado no envio, com o motivo**.

### `describe` → o que ele é

```json
{ "abi": "epiak.plugin/v1", "name": "jsonapi", "version": "1.0.0", "title": "JSON API example",
  "settings": [
    { "key": "url",   "type": "url",    "label": "API address", "required": true },
    { "key": "token", "type": "secret", "label": "API token",   "required": false } ],
  "hosts": ["url"] }
```

- `name`: letras minúsculas, dígitos, `.`, `_`, `-` (1 a 63). `version`: texto livre. `title`: até 120.
- Tipos de configuração: `string`, `secret` (guardado cifrado, nunca mostrado de novo), `url`,
  `fingerprint` (impressão digital SHA-256 do certificado, que fixa o TLS), `int`, `bool`. Chaves:
  minúsculas, dígitos, `_`.
- `hosts`: as chaves das configurações `url` **cujo host o plugin acessa**. O Epiak os mostra ao
  administrador, que os aprova; o plugin pode chamar esses hosts e **nenhum outro**.

### `test(settings)` → funciona? (opcional)

Entrada: as configurações, como um objeto JSON por chave (`{"url": "https://…", "token": "…"}`).
Resposta `{"ok": true}` ou `{"ok": false, "error": {"code": "unauthorized", "message": "o token foi recusado"}}`.
**Quando um plugin não tem `test`, o botão Testar do Epiak executa `discover` e mostra os objetos
que ele devolveu, ou o erro.** (O export `test` do kit responde o código `test_not_implemented`
quando você não registrou `Test`, e o Epiak então faz o mesmo.)

### `discover(settings)` → os objetos

Resposta `{"objects": [...]}`, ou `{"error": {"code": "...", "message": "..."}}`. Um objeto:

| Campo | Significado |
|---|---|
| `id` | **estável** entre execuções (um uuid, um vmid, um nome): nunca um contador nem a hora. Único em uma resposta. |
| `kind` | `node` (uma máquina com endereço), `guest`, `container`, `application`, `service` ou `device` (um cliente que um controlador de rede vê: valem `vlan`, `switch`, `port`) |
| `name` | como uma pessoa o chama |
| `state` | `up`, `down` (deveria estar no ar e não está), `stopped` (desligado de propósito), `unknown` |
| `parent` | o `id` do node em que um guest roda, ou do servidor em que uma aplicação roda; um objeto da mesma resposta |
| `addresses`, `labels` | endereços IP ou nomes de host; pares de texto livre |
| `identifiers` | `mac`, `machine-id`, `hostname` e chaves com um ponto, como `proxmox.vmid` |
| `metrics` | opcional, formato de exposição do Prometheus; gravado como séries: todo nome começa com o nome do plugin e `_`, o Epiak põe os rótulos `host`, `plugin` e `id`, no máximo 20 000 séries por leitura (spec 074) |

Os `identifiers` são como o Epiak acha uma máquina conhecida de várias fontes (um agente, outro plugin,
um host adicionado à mão). Envie o que é verdade sobre a máquina e nada além: um `machine-id`, MAC ou
chave com ponto iguais viram uma sugestão, então um valor que dois objetos compartilham por acidente
(o MAC de uma VM clonada) é ignorado. Diga a que cluster uma chave com ponto pertence com
`<namespace>.cluster` (`proxmox.vmid` vai com `proxmox.cluster`); essa só delimita o escopo e nunca
casa sozinha.

**O que o Epiak faz com eles**: um `node` ou `device` vira um host (adota o host existente que tem o
nome e o endereço dele; um host que casa em menos é sugerido a um administrador, que confirma ou
descarta) e, quando tem endereço e está `up`, um ping decide o estado dele; qualquer
outro objeto vira um host que depende do host do seu pai e tira o estado do plugin (`down` abre um
incidente, com o que depende dele impactado; `stopped` e `unknown` não levantam nada). Um host que
o plugin criou some quando o objeto sai; um adotado apenas perde o vínculo.

### `epiak.http`

Requisição: `{"method": "GET", "url": "https://…", "headers": {"Authorization": "Bearer …"}, "body": "<base64>"}`.
Resposta: `{"status": 200, "headers": {"content-type": "…"}, "body": "<base64>"}` ou
`{"error": {"code": "...", "message": "..."}}` com código `host_not_approved`, `bad_request`,
`response_too_large`, `unreachable` ou `tls_unverified`.

- Só os hosts aprovados; **redirecionamentos só para hosts aprovados**, no máximo 5. Um host é
  aprovado como `host:porta` (443 para https, 80 para http).
- A resposta tem teto (4 MiB por padrão, até 16 MiB): **acima do teto, a chamada inteira falha**,
  o que quer que o plugin faça depois.
- O TLS verifica com as raízes do sistema, ou contra a configuração `fingerprint` fixada.
- Cada requisição termina quando o limite de tempo da chamada termina.

### Limites (por plugin, definidos pelo administrador)

| | padrão | no máximo |
|---|---|---|
| Memória | 64 MiB | 256 MiB |
| Tempo por chamada | 30 s | 300 s |
| Intervalo da descoberta | 60 s | 3600 s |
| Resposta HTTP | 4 MiB | 16 MiB |
| Saída (stdout, stderr, log) | 64 KiB por chamada | |

Um plugin acima da memória ou do tempo é interrompido; a chamada conta como falha e o Epiak segue. Um
plugin que falha ou é lento vira um incidente **próprio** (do plugin), como um cluster Proxmox VE
inacessível, e os hosts que ele decide ficam sob esse incidente.

## 3. O kit

`github.com/rbferreira/epiak/pluginkit` (um módulo Go próprio, para você não puxar o servidor).

```go
pluginkit.Register(pluginkit.Plugin{Describe: describe, Test: test, Discover: discover}) // no init()

type Settings map[string]any                      // .String(key) .Int(key) .Bool(key)
func Errorf(code, format string, args ...any) *Error   // uma falha com código
func Get(url string, headers map[string]string) (Response, error)
func GetJSON(url string, headers map[string]string, out any) error // JSON 2xx; senão *Error "http_<status>"
func Do(Request) (Response, error)                // qualquer método, um corpo
func Infof / Warnf / Debugf(format string, args ...any)            // no log do Epiak
```

Tudo no kit também compila nativamente, então seus próprios testes chamam suas funções com
`go test`, e o `GetJSON` então conversa com um servidor `httptest`. Constantes: `KindNode`…,
`StateUp`…, `TypeURL`….

## 4. Um exemplo completo

Um plugin que lê uma pequena API JSON que lista servidores, máquinas virtuais e aplicações. É o
arquivo `pluginkit/examples/jsonapi/main.go`; o `main_test.go` ao lado dele o testa nativamente.

```go
// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command jsonapi is the example plugin of the Epiak plugin kit: it reads a small JSON HTTP API
// that lists servers, virtual machines and applications, and returns them as Epiak objects.
//
// Build it with the standard Go toolchain:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o jsonapi.wasm
//
// The API it reads answers GET <url>/api/objects with
//
//	{"items": [{"id": "srv1", "type": "server", "name": "pve1", "status": "running",
//	            "host": "", "address": "192.0.2.10", "mac": "00:00:5e:00:53:01"}]}
//
// where type is server, vm or app, status is running, stopped or failed, and host is the id of the
// server a vm or app runs on.
package main

import (
	"strings"

	"github.com/rbferreira/epiak/pluginkit"
)

func init() {
	pluginkit.Register(pluginkit.Plugin{Describe: describe, Test: test, Discover: discover})
}

func main() {}

func describe() pluginkit.Description {
	return pluginkit.Description{
		Name:    "jsonapi",
		Version: "1.0.0",
		Title:   "JSON API example",
		Settings: []pluginkit.Setting{
			{Key: "url", Type: pluginkit.TypeURL, Label: "API address", Required: true},
			{Key: "token", Type: pluginkit.TypeSecret, Label: "API token", Required: false},
			{Key: "fingerprint", Type: pluginkit.TypeFingerprint, Label: "Certificate fingerprint (SHA-256)", Required: false},
		},
		// The host of the url setting is the only one this plugin reaches.
		Hosts: []string{"url"},
	}
}

// item is one entry of the API's answer.
type item struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Host    string `json:"host"`
	Address string `json:"address"`
	MAC     string `json:"mac"`
}

type answer struct {
	Items []item `json:"items"`
}

func fetch(s pluginkit.Settings) ([]item, error) {
	base := strings.TrimRight(s.String("url"), "/")
	if base == "" {
		return nil, pluginkit.Errorf("no_url", "the API address is not set")
	}
	headers := map[string]string{}
	if tok := s.String("token"); tok != "" {
		headers["Authorization"] = "Bearer " + tok
	}
	var a answer
	if err := pluginkit.GetJSON(base+"/api/objects", headers, &a); err != nil {
		if e, ok := err.(*pluginkit.Error); ok && (e.Code == "http_401" || e.Code == "http_403") {
			return nil, pluginkit.Errorf("unauthorized", "the API refused the token")
		}
		return nil, err
	}
	return a.Items, nil
}

// test checks that the API answers and that the token is accepted.
func test(s pluginkit.Settings) error {
	items, err := fetch(s)
	if err != nil {
		return err
	}
	pluginkit.Infof("the API lists %d objects", len(items))
	return nil
}

func discover(s pluginkit.Settings) ([]pluginkit.Object, error) {
	items, err := fetch(s)
	if err != nil {
		return nil, err
	}
	out := make([]pluginkit.Object, 0, len(items))
	for _, it := range items {
		o := pluginkit.Object{
			ID:     it.ID,
			Kind:   kind(it.Type),
			Name:   it.Name,
			State:  state(it.Status),
			Parent: it.Host,
			Labels: map[string]string{"type": it.Type},
		}
		if it.Address != "" {
			o.Addresses = []string{it.Address}
		}
		if it.MAC != "" {
			o.Identifiers = map[string]string{"mac": strings.ToLower(it.MAC)}
		}
		out = append(out, o)
	}
	return out, nil
}

func kind(t string) string {
	switch t {
	case "server":
		return pluginkit.KindNode
	case "vm":
		return pluginkit.KindGuest
	}
	return pluginkit.KindApplication
}

func state(status string) string {
	switch status {
	case "running":
		return pluginkit.StateUp
	case "stopped":
		return pluginkit.StateStopped
	case "failed":
		return pluginkit.StateDown
	}
	return pluginkit.StateUnknown
}
```

### Dois exemplos maiores: Proxmox VE e Coolify

Os plugins do próprio projeto são escritos com este kit e ficam no repositório, como os exemplos para
ler depois do acima: [`plugins/proxmox`](../../../plugins/proxmox) e
[`plugins/coolify`](../../../plugins/coolify). Cada um é um `package main` com `describe`, `test` e
`discover` nos três arquivos que você já conhece, e um `main_test.go` com os mesmos dois testes do
modelo: testes nativos contra um falso da API e o `TestContract`, que compila o módulo e o roda no
harness.

- **Proxmox VE** mostra uma fonte com uma *parte lenta* (uma requisição por convidado para a
  configuração e os endereços, com um orçamento de tempo para que um nó que parou de responder não gaste
  a chamada inteira), objetos que dependem uns dos outros (`parent`), identificadores para o casamento
  (`proxmox.vmid`, o `mac` da primeira placa), um `test` que recusa um token que escreve e um certificado
  fixado pela configuração `fingerprint`: o Epiak faz a fixação para todo plugin que tenha uma
  configuração desse tipo.
- **Coolify** mostra uma resposta que traz **segredos que o plugin nunca deve guardar**: ele decodifica
  só os campos que usa, uma entrada por vez, aceita JSON de tipos frouxos (`1`, `true`, `"1"` ou `null`
  no mesmo campo) e transforma o texto de status (`running:healthy`, `exited:unhealthy`) nos quatro
  estados.

Eles devolvem os mesmos hosts, pais e estados que os leitores embutidos no Epiak, e um teste prova:
`cmd/epiak/officialplugins_test.go` roda cada um pelo host de plugins contra os simuladores com que os
leitores embutidos são testados (`bench/pvesim`, `bench/coolifysim`) e compara o que os dois fazem deles.
As poucas diferenças estão em `specs/071-proxmox-coolify-plugins/spec.md`, *Known differences*. Compile-os
com `make plugins` (módulos em `bin/plugins/`; nada binário é versionado). Ainda não vêm instalados, e os
leitores embutidos no Epiak continuam fazendo o trabalho: a chave de assinatura do projeto precisa existir
antes.

Um terceiro, [`plugins/unifi`](../../../plugins/unifi) (spec 074), não tem leitor embutido no Epiak por
trás: lê um console UniFi OS e devolve seus pontos de acesso, switches e gateways, cada um dependendo do
seu uplink. Ele mostra **medidas em `metrics`** (portas, rádios, WANs, CPU e memória, no formato texto do
Prometheus, todo nome com o prefixo do plugin e sem o rótulo `host`, que o Epiak acrescenta), uma
configuração `bool` que muda o que é lido (clientes só quando pedido) e um `test` que *avisa* quando a
chave poderia mudar a rede em vez de recusá-la, porque a UniFi dá à chave o papel do seu administrador.

## 5. Um plugin que é um agente

Um plugin também pode ser um **agente**: o raciocínio por trás de uma conversa com uma pessoa e por
trás da investigação de um incidente (spec 109,
[ADR-0022](../../decisions/0022-give-an-agent-plugin-the-thinking-and-keep-the-acting-in-epiak.md)).
A divisão é fixa: **o plugin pede, o Epiak faz.** O plugin decide o que olhar e o que dizer; o
Epiak chama o modelo, roda as consultas como a pessoa que está perguntando, classifica e roda cada
comando num host, guarda as aprovações e mantém o registro. O plugin não importa nada novo: nem
SSH, nem HTTP para o modelo, nem chave.

O `describe` dele diz isso:

```json
{ "abi": "epiak.plugin/v1", "name": "epibot", "version": "1.0.0", "title": "Epibot Agent",
  "settings": [], "hosts": [],
  "provides": "agent",
  "agent": { "name": "Epibot",
             "suggestions": { "en": ["Check the web1 alert"], "pt-BR": ["Veja o alerta de web1"] } } }
```

- `provides` é `"agent"` ou não existe; o bloco `agent` existe exatamente quando `provides` existe.
  O nome é o que a pessoa vê (de 1 a 40 caracteres, começando por letra); as sugestões são as
  perguntas oferecidas quando a conversa está vazia, em `en` e `pt-BR` (no máximo 4, cada uma com
  no máximo 80 caracteres numa linha).
- **No máximo um plugin de agente fica ligado por vez.** Ligar um segundo é recusado, com o nome do
  que está ligado.
- O módulo exporta mais uma função, `agent_turn`, com a mesma convenção de chamada de `discover`:
  um documento JSON entra, um documento JSON sai. Um turno é só computação: tem **2 segundos**,
  seja qual for o tempo configurado do plugin, e a resposta tem no máximo **256 KiB**. Um módulo
  que diz `provides: "agent"` sem a função exportada é recusado no envio.
- **Um turno não tem rede.** O `epiak.http` recusa todo pedido feito durante `agent_turn`, sejam
  quais forem os hosts que o administrador aprovou para as outras chamadas do plugin: um turno
  carrega a conversa de uma pessoa, e o que o agente precisar de fora ele pede ao Epiak, na
  resposta.

**O que entra** (um objeto): `v` (1), `place` (`chat` ou `investigation`), `lang`, `person` (nome e
papel), `allowed` (as consultas, os hosts e os passos que essa pessoa pode usar aqui, agora:
calculados pelo Epiak, nunca pela conversa), `subject` (o incidente ou o host sobre o qual a
conversa foi aberta), `context` (o que o Epiak já sabe, cercado como dado), `history` (os turnos
até aqui: pessoa, agente, consulta, comando, proposta; o turno de uma consulta traz `refs`, as
referências que o resultado deu e as únicas que um fato pode citar) e, na segunda chamada de um passo, `model`
(o que o modelo do administrador respondeu ao seu `ask_model`).

Desde a 0.3 vêm também, para quem quiser ler: `now` (a hora, com o fuso da instalação), `page` (o
endereço de onde a pessoa escreveu, nunca uma instrução) e `screens` (as telas que essa pessoa vê,
pelos nomes que ela lê). Dois tipos de turno são novos em `history`: `epiak`, o Epiak falando com você
(uma resposta devolvida porque nada foi consultado, ou porque prometeu uma mudança e não pediu
nenhuma), e o turno de uma consulta com `plan`, que diz em que pé está uma mudança que você pediu.

**Estudar à noite** (spec 115, opcional). Declare com `Studies: true` em
`AgentInfo`; sem isso o Epiak não oferece o Modo Aprender. O lugar `study` vem com `study`: `material` (o JSON de
alguns assuntos do histórico da instalação, cercado como dado), `kind` (`night` ou `general`),
`guidance` (as palavras do administrador) e os limites `max_ops`, `max_per_subject`, `max_text`. A
resposta é `study` com `ops`, no máximo 40 operações no caderno (`add`, `join`, `correct`, `archive`:
os campos de `pluginkit.AgentNoteOp`), nenhuma quando não há o que aprender, e nenhuma prosa;
antes, `ask_model`, como nos outros lugares. O Epiak confere cada operação e recusa, uma de cada
vez, uma fonte que aquele pedido não deu e um texto que manda alguém fazer algo. Um plugin que
responde ao lugar com outra coisa não sabe estudar, e o Epiak diz isso; continua um bom agente nos
outros dois lugares.

**Fazer coisas.** Duas consultas alcançam tudo o que o papel da pessoa permite. `find_action` recebe as
palavras dela e devolve as ações com seus argumentos; `do_action` pede uma, sobre um objeto ou vários.
Uma leitura é respondida na hora. O resto vira um plano: o passo termina, a pessoa decide num cartão e,
quando ele acaba, você é chamado de novo com o resultado. Um campo que a pessoa digita (uma senha) fica
de fora.

**O que pode sair**: exatamente um destes

| Resposta | Significado |
|---|---|
| `ask_model` | o Epiak chama o modelo do administrador uma vez (registrado, contado, com limite) e chama você de novo com `model` preenchido |
| `say` | texto para a pessoa; com `conclusion`, `check_first` e `facts` ele é desenhado como a tela desenha; numa investigação, `evidence` diz em que passos o achado se apoia; `asks` traz uma pergunta e até 6 respostas curtas para a pessoa tocar (mande só quando `screens` vier: um Epiak mais antigo recusa) |
| `consult` | uma consulta, rodada como a pessoa que está perguntando (os argumentos têm no máximo 8 KiB). Uma ferramenta marcada `"changes": true` muda o Epiak (manutenção, Sob demanda…): não roda pela sua palavra, é mostrada à pessoa, que aprova ou rejeita, e o passo termina; o histórico do passo seguinte diz como foi |
| `run` | um comando num host; o Epiak classifica e recusa o que não for leitura |
| `propose` | um conserto: os comandos, o que deve valer depois, o risco; vindo de uma conversa, sempre espera o sim da pessoa |
| `end` | o passo termina, com um motivo para o registro |

Qualquer outra coisa (dois tipos de resposta de uma vez, um campo desconhecido, uma resposta acima
do limite, um turno com mais de 2 segundos) encerra o passo com uma frase simples para a pessoa. O
`ref` de um fato tem de ser uma referência que o Epiak deu no resultado de uma consulta; uma
inventada é descartada e contada.

**Com o kit**: registre `Agent` e `AgentInfo` ao lado de `Describe`; `Discover` pode ficar de fora
(o módulo então responde uma lista vazia de objetos). Os tipos do turno são `pluginkit.AgentIn` e
`pluginkit.AgentOut`. Teste um turno com `harness.Turn`:

```go
out := harness.Turn(t, wasm, pluginkit.AgentIn{V: 1, Place: pluginkit.PlaceChat, Lang: pluginkit.LangPTBR,
	History: []pluginkit.AgentTurn{{Role: pluginkit.TurnPerson, Text: "Veja o alerta de web1"}}}, harness.Options{})
```

Sem um plugin de agente, o Epiak tem a causa provável e mais nada: nem conversa, nem acesso aos
hosts, nem tela para eles.

## 6. Compilar, testar localmente, instalar

**Testes nativos** chamam suas funções diretamente (veja o `main_test.go` do exemplo e do modelo).

**O harness** roda o módulo compilado como o Epiak roda, com os mesmos limites, um `epiak.http` que
só permite os hosts das configurações `url` que você listou em `hosts`, e confere cada resposta com o
contrato. Ele diz exatamente o que está errado:

```go
func TestContract(t *testing.T) {
	wasm, _ := os.ReadFile("my-plugin.wasm")
	harness.Check(t, wasm, harness.Options{Settings: map[string]any{"url": fake.URL, "token": "t"}})
}
```

```
2 problem(s):
  - discover.objects[0].kind: "vm" must be one of node, guest, container, application, service, device
  - discover.objects[1].parent: "nowhere" is not the id of any object in the answer
```

O `harness.Run` devolve o mesmo como um `Report` (`Problems`, `Objects`, as requisições HTTP feitas, a
saída do módulo) quando você quer olhar por conta própria. O `TestContract` do modelo compila o módulo
e roda o harness em um único `go test`.

**Onde o harness e o Epiak diferem.** O harness é uma cópia própria das checagens do Epiak: ele vem no
kit, um módulo à parte que o autor do plugin importa, e as checagens do Epiak são internas a ele, então
o harness não consegue chamá-las. As listas de limites (endereços, rótulos, identificadores, o tamanho
de `metrics`, o comprimento do rótulo de uma configuração) são as mesmas e são testadas com os mesmos
arquivos. Estas diferem, e um plugin pode esbarrar nelas:
- Um `parent` que não está na resposta reprova no harness; o Epiak só registra um aviso e lê a resposta.
- O harness fixa o certificado da única configuração chamada `fingerprint`; o Epiak fixa todas as
  configurações do tipo `fingerprint`.
- Os redirecionamentos, os métodos do `epiak.http` e o que acontece com o cabeçalho `Authorization` são
  cópias do harness das regras do Epiak, e a checagem do turno de um agente repete o leitor do Epiak.
  Se os dois divergirem, quem está certo é o Epiak: o botão **Testar** de Configurações › Plugins é a
  última checagem.

**Instalar**: envie em **Configurações › Plugins**, ou copie para `<diretório-de-dados>/plugins/` e
aperte *Reler a pasta*. Ele é instalado **desligado**. O administrador vê o nome, a versão, os hosts
que ele vai acessar e as credenciais de que precisa, preenche as configurações, aprova os hosts,
aperta **Testar** e o liga. Tudo é auditado.

**Oficial e não oficial.** Um plugin é *oficial* quando uma assinatura Ed25519 separada
(`nome.wasm.sig`, ao lado do módulo) confere com a chave do projeto, embutida no Epiak. Qualquer outro
é *não oficial*: o Epiak diz, antes de ele ser ativado e na página dele, que é código de outra pessoa
que o projeto não revisou, e nenhuma configuração esconde isso. Isso é normal para o seu próprio
plugin. (A chave do projeto ainda não está embutida, então por ora todo plugin é não oficial.) A
ferramenta do projeto `go run ./tools/signplugin -key private.key nome.wasm` gera o arquivo de
assinatura.

## 7. Para assistentes de IA

Dê ao assistente esta página e o `pluginkit/template/AGENTS.md`, a documentação da API de origem e
um simulador das respostas dela. Peça que: copie o modelo; escreva `describe`, `test` e `discover`;
escreva testes com um servidor `httptest` que responde como a origem (incluindo 401, 500 e lista
vazia); e rode `go test ./...` até o `TestContract` passar, **lendo a mensagem dele a cada vez**: ela
nomeia o campo e o que era esperado. As regras que mais quebra: chamar um host que não está em
`hosts`; ids que mudam de uma execução para outra; um `parent` que não está na resposta; tipos e
estados fora das listas; segredos em logs.

## 8. O que um plugin não pode fazer

Agir (iniciar, parar, alterar); abrir sockets ou executar programas (sem socket do Docker, SNMP,
SSH: isso espera plugins no agente); ler arquivos ou o ambiente; guardar estado entre chamadas; ser
escrito para o Epiak com outro kit (um módulo Extism não carrega). Plugins no agente e um catálogo
para instalar vêm depois. Proxmox VE e Coolify já existem como plugins (seção 4), mas os leitores
embutidos no Epiak continuam fazendo o trabalho até a chave de assinatura do projeto existir.
