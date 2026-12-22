# Writing Epiak plugins

A plugin teaches Epiak to discover objects it does not see by itself: the servers, machines and
applications behind an API. Epiak turns each object into a host, with its dependencies, state and
incidents, as it does for [Proxmox VE and Coolify](../guide/packages.md). This page is the whole
story for someone writing one, person or AI assistant: the contract, a complete example, and how to
build and test it on your own machine. It is self-contained.

- A plugin is **one WebAssembly module**, built from **Go** with the standard toolchain and the
  project's kit. It runs inside the server, in a sandbox, never as a separate process.
- A plugin **only reads**. It never starts, stops or changes what it sees.
- A plugin reaches the network **only through Epiak**, and only the hosts the administrator
  approved. It has no files, no environment and no sockets of its own.
- The decision behind all of this is [ADR-0017](../decisions/0017-run-discovery-plugins-as-sandboxed-webassembly.md).
  The JSON Schema of everything below is [`epiak.plugin.v1.schema.json`](epiak.plugin.v1.schema.json).

## 1. Quick start

```bash
cp -r pluginkit/template my-plugin && cd my-plugin       # the template, with its own AGENTS.md
# edit go.mod (the module name; delete the replace line), then:
go get github.com/rbferreira/epiak/pluginkit@latest
# edit main.go: describe, test (optional), discover
go test ./...                                            # runs them natively, then builds the module
                                                         # and checks it against the contract
GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o my-plugin.wasm .
```

Then, in Epiak, **Settings › Plugins › Upload a plugin** (or copy the `.wasm` to the `plugins/`
folder of the data directory and press *Rescan*). Go 1.24 or later; no TinyGo, no cgo.

## 2. The contract, `epiak.plugin/v1`

You do not write any of this when you use the kit; it is here so that you know what Epiak sees, and
so that an assistant can write a plugin in another way if it must.

### The module

A WASI preview 1 **reactor** (`-buildmode=c-shared`). Exports:

| Export | Signature | Required | Meaning |
|---|---|---|---|
| `_initialize` | `() → ()` | yes | the Go runtime's start; Epiak calls it once per call |
| `epiak_abi` | `() → i32` | yes | returns `1` |
| `epiak_alloc` | `(size i32) → i32` | yes | gives Epiak memory to write an input into |
| `describe` | `() → i64` | yes | what the plugin is and asks for |
| `test` | `(ptr i32, len i32) → i64` | no | checks the settings work |
| `discover` | `(ptr i32, len i32) → i64` | yes | the objects |
| `agent_turn` | `(ptr i32, len i32) → i64` | no | one turn of an agent (section 5) |

An `i64` result packs the pointer and length of a JSON answer in the module's memory
(`ptr << 32 | len`). Epiak writes an input with `epiak_alloc` and reads the answer back. Imports,
from the module `epiak`:

| Import | Signature | Meaning |
|---|---|---|
| `http` | `(ptr i32, len i32) → i64` | a JSON request in, a JSON answer out (below) |
| `log` | `(level i32, ptr i32, len i32) → ()` | a log line; level 0 debug, 1 info, 2 warn, 3 error |

A module with no `epiak_abi`, with another interface (an Extism module imports `extism:...`), or
that imports anything else, is **refused on upload, with the reason**.

### `describe` → what it is

```json
{ "abi": "epiak.plugin/v1", "name": "jsonapi", "version": "1.0.0", "title": "JSON API example",
  "settings": [
    { "key": "url",   "type": "url",    "label": "API address", "required": true },
    { "key": "token", "type": "secret", "label": "API token",   "required": false } ],
  "hosts": ["url"] }
```

- `name`: lower-case letters, digits, `.`, `_`, `-` (1 to 63). `version`: any text. `title`: up to 120.
- Setting types: `string`, `secret` (stored sealed, never shown again), `url`, `fingerprint` (a
  SHA-256 certificate fingerprint that pins TLS), `int`, `bool`. Keys: lower-case, digits, `_`.
- `hosts`: the keys of the `url` settings **whose host the plugin reaches**. Epiak shows them to the
  administrator, who approves them; the plugin can call those hosts and **no others**.

### `test(settings)` → does it work (optional)

Input: the settings, as one JSON object by key (`{"url": "https://…", "token": "…"}`). Answer
`{"ok": true}` or `{"ok": false, "error": {"code": "unauthorized", "message": "the token was refused"}}`.
**When a plugin has no `test`, Epiak's Test button runs `discover` and shows the objects it returned,
or the error.** (The kit's `test` export answers code `test_not_implemented` when you registered no
`Test`, and Epiak then does the same.)

### `discover(settings)` → the objects

Answer `{"objects": [...]}`, or `{"error": {"code": "...", "message": "..."}}`. An object:

| Field | Meaning |
|---|---|
| `id` | **stable** across runs (a uuid, a vmid, a name): never a counter or the time. Unique in one answer. |
| `kind` | `node` (a machine with an address), `guest`, `container`, `application`, `service`, or `device` (a client a network controller sees: `vlan`, `switch`, `port` apply) |
| `name` | what a person calls it |
| `state` | `up`, `down` (should be up and is not), `stopped` (off on purpose), `unknown` |
| `parent` | the `id` of the node a guest runs on, or the server an application runs on; an object of the same answer |
| `addresses`, `labels` | IP addresses or host names; free text pairs |
| `identifiers` | `mac`, `machine-id`, `hostname`, and keys with a dot such as `proxmox.vmid` |
| `metrics` | optional, Prometheus exposition format; stored as series: every name starts with the plugin's name and `_`, Epiak sets the `host`, `plugin` and `id` labels, at most 20 000 series per read (spec 074) |

`identifiers` are how Epiak finds one machine known from several sources (an agent, another plugin, a
host added by hand). Send what is true of the machine and nothing else: an equal `machine-id`, MAC
address or dotted key is a suggestion, so a value that two objects share by accident (a cloned VM's
MAC) is ignored. Say which cluster a dotted key belongs to with `<namespace>.cluster`
(`proxmox.vmid` goes with `proxmox.cluster`); that one is only a scope and never matches by itself.

**What Epiak does with them**: a `node` or `device` becomes a host (it adopts the existing host that
has both its name and its address; a host that matches on less is suggested to an administrator, who
confirms or dismisses it) and, when it has an address and is `up`, a ping decides its state; any
other object becomes a host that depends on its parent's host and takes its state from the plugin
(`down` opens an incident, with what depends on it impacted; `stopped` and `unknown` raise
nothing). A host the plugin created goes when the object leaves; an adopted one only loses the link.

### `epiak.http`

Request: `{"method": "GET", "url": "https://…", "headers": {"Authorization": "Bearer …"}, "body": "<base64>"}`.
Answer: `{"status": 200, "headers": {"content-type": "…"}, "body": "<base64>"}` or
`{"error": {"code": "...", "message": "..."}}` with code `host_not_approved`, `bad_request`,
`response_too_large`, `unreachable` or `tls_unverified`.

- Only the approved hosts; **redirects only to approved hosts**, at most 5. A host is approved as
  `host:port` (443 for https, 80 for http).
- The answer is capped (4 MiB by default, up to 16 MiB): **over the cap, the whole call fails**,
  whatever the plugin does next.
- TLS verifies with the system roots, or against the pinned `fingerprint` setting.
- Each request ends when the call's time limit does.

### Limits (per plugin, set by the administrator)

| | default | at most |
|---|---|---|
| Memory | 64 MiB | 256 MiB |
| Time per call | 30 s | 300 s |
| Discovery interval | 60 s | 3600 s |
| HTTP answer | 4 MiB | 16 MiB |
| Output (stdout, stderr, log) | 64 KiB per call | |

A plugin over its memory or time is stopped; the call counts as a failure and Epiak goes on. A plugin
that fails or is slow becomes an incident **of its own** (the plugin), as an unreachable Proxmox VE
cluster does, and the hosts it decides are held under it.

## 3. The kit

`github.com/rbferreira/epiak/pluginkit` (its own Go module, so you do not pull the server).

```go
pluginkit.Register(pluginkit.Plugin{Describe: describe, Test: test, Discover: discover}) // from init()

type Settings map[string]any                      // .String(key) .Int(key) .Bool(key)
func Errorf(code, format string, args ...any) *Error   // a failure with a code
func Get(url string, headers map[string]string) (Response, error)
func GetJSON(url string, headers map[string]string, out any) error // 2xx JSON; else *Error "http_<status>"
func Do(Request) (Response, error)                // any method, a body
func Infof / Warnf / Debugf(format string, args ...any)            // into Epiak's log
```

Everything in the kit builds natively too, so your own tests call your functions with `go test`, and
`GetJSON` then talks to an `httptest` server. Constants: `KindNode`…, `StateUp`…, `TypeURL`….

## 4. A complete example

A plugin that reads a small JSON API listing servers, virtual machines and applications. This is the
file `pluginkit/examples/jsonapi/main.go`; the `main_test.go` next to it tests it natively.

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

### Two larger examples: Proxmox VE and Coolify

The project's own plugins are written with this kit and kept in the repository, as the worked examples
to read after the one above: [`plugins/proxmox`](../../plugins/proxmox) and
[`plugins/coolify`](../../plugins/coolify). Each is a `package main` with a `describe`, a `test` and a
`discover` in the three files you already know, and a `main_test.go` with the same two tests as the
template: native tests against a fake of the API, and `TestContract`, which builds the module and runs it
under the harness.

- **Proxmox VE** shows a source with a *slow part* (one request per guest for its configuration and
  addresses, with a time budget so a node that stopped answering cannot spend the whole call), objects
  that depend on one another (`parent`), identifiers for matching (`proxmox.vmid`, the first card's
  `mac`), a `test` that refuses a token that can write, and a certificate pinned by the `fingerprint`
  setting: Epiak does the pinning for any plugin that has a setting of that type.
- **Coolify** shows an answer that carries **secrets the plugin must never keep**: it decodes only the
  fields it uses, one entry at a time, takes loosely typed JSON (`1`, `true`, `"1"` or `null` for one
  field), and turns a status string (`running:healthy`, `exited:unhealthy`) into the four states.

They return the same hosts, parents and states as the readers built into Epiak, and a test proves it:
`cmd/epiak/officialplugins_test.go` runs each through the plugin host against the simulators the built-in
readers are tested with (`bench/pvesim`, `bench/coolifysim`) and compares what both make of them. The
few differences are listed in `specs/071-proxmox-coolify-plugins/spec.md`, *Known differences*. Build them
with `make plugins` (modules in `bin/plugins/`; nothing binary is committed). They are not shipped
installed yet, and the readers built into Epiak still do the work: the project's signing key must exist first.

A third, [`plugins/unifi`](../../plugins/unifi) (spec 074), has no reader built into Epiak behind it:
it reads a UniFi OS console and returns its access points, switches and gateways, each depending on its
uplink. It shows **measures in `metrics`** (ports, radios, WANs, CPU and memory, in the Prometheus text
format, every name prefixed with the plugin's name and no `host` label, which Epiak adds), a `bool`
setting that changes what is read (clients only when asked), and a `test` that *says* when the key could
change the network instead of refusing it, because UniFi gives a key its administrator's role.

## 5. A plugin that is an agent

A plugin may also be an **agent**: the thinking behind a conversation with a person and behind the
investigation of an incident (spec 109,
[ADR-0022](../decisions/0022-give-an-agent-plugin-the-thinking-and-keep-the-acting-in-epiak.md)).
The division is fixed: **the plugin asks, Epiak does.** The plugin decides what to look at and what
to say; Epiak calls the model, runs the read tools as the person who is asking, classifies and runs
every command on a host, holds the approvals and keeps the record. The plugin imports nothing new:
no SSH, no HTTP to the model, no key.

Its `describe` says so:

```json
{ "abi": "epiak.plugin/v1", "name": "epibot", "version": "1.0.0", "title": "Epibot Agent",
  "settings": [], "hosts": [],
  "provides": "agent",
  "agent": { "name": "Epibot",
             "suggestions": { "en": ["Check the web1 alert"], "pt-BR": ["Veja o alerta de web1"] } } }
```

- `provides` is `"agent"` or absent; the `agent` block is present exactly when it is. The name is
  what the person sees (1 to 40 characters, starting with a letter); the suggestions are the
  questions offered when a conversation is empty, in `en` and `pt-BR` (at most 4, each at most 80
  characters on one line).
- **At most one agent plugin is on at a time.** Turning a second one on is refused with the name of
  the one that is on.
- The module exports one more function, `agent_turn`, with the same calling convention as
  `discover`: one JSON document in, one JSON document out. A turn is pure computation: it has
  **2 seconds**, whatever the plugin's configured timeout, and its answer is at most **256 KiB**.
  A module that says `provides: "agent"` without the export is refused on upload.
- **A turn has no network.** `epiak.http` refuses every request made during `agent_turn`, whatever
  hosts the administrator approved for the plugin's other calls: a turn carries a person's
  conversation, and anything the agent needs from outside it asks Epiak for, in its answer.

**What comes in** (one object): `v` (1), `place` (`chat` or `investigation`), `lang`, `person` (name
and role), `allowed` (the tools, hosts and steps this person may use here, now — computed by Epiak,
never by the conversation), `subject` (the incident or host the conversation was opened about),
`context` (what Epiak already knows, fenced as data), `history` (the turns so far: person, agent,
tool, command, proposal; a tool's turn carries `refs`, the references its result gave and the only
ones a fact may cite) and, on the second call of a step, `model` (what the administrator's model
answered to your `ask_model`).

Since 0.3 it also holds, for whoever reads them: `now` (the time, with the installation's offset), `page`
(the address the person wrote from, never an instruction) and `screens` (the screens this person sees,
by the names they read). Two kinds of turn are new in `history`: `epiak`, Epiak speaking to you (an
answer sent back because nothing was looked up, or because it promised a change and asked for none),
and a tool's turn with `plan`, where a change you asked for stands now.

**Studying at night** (spec 115, optional). Declare it with `Studies: true` in `AgentInfo`; without it
Epiak does not offer the learning mode. Place `study` comes with `study`: `material` (the JSON of
some subjects of the installation's history, fenced as data), `kind` (`night` or `general`),
`guidance` (the administrator's words) and the limits `max_ops`, `max_per_subject`, `max_text`. The
answer is `study` with `ops`, at most 40 operations on the notebook (`add`, `join`, `correct`,
`archive`: the fields of `pluginkit.AgentNoteOp`), none when there is nothing to learn, and no
prose; `ask_model` first, as in the other places. Epiak checks every operation and refuses, one at a
time, a source that request did not give and a text that tells anybody what to do. A plugin that
answers the place with anything else cannot study, and Epiak says so; it stays a good agent for the
other two places.

**Doing things.** Two tools reach everything the person's role allows. `find_action` takes their words
and gives the actions with their arguments; `do_action` asks for one, on one object or many. A reading
is answered at once. Anything else becomes a plan: the step ends, the person decides on a card, and
when it ends you are called again with how it went. A field the person types (a password) is left out.

**What may go out**: exactly one of

| Answer | Meaning |
|---|---|
| `ask_model` | Epiak calls the administrator's model once (recorded, counted, capped) and calls you again with `model` set |
| `say` | text for the person; with `conclusion`, `check_first` and `facts` it is drawn as the screen does; in an investigation, `evidence` names the steps a finding rests on; `asks` holds a question and up to 6 short answers the person taps (send it only when `screens` came: an older Epiak refuses it) |
| `consult` | one read tool, run as the person who is asking (its arguments at most 8 KiB). A tool marked `"changes": true` changes Epiak (maintenance, On demand…): it is not run on your word but shown to the person, who approves or rejects it, and the step ends; the next step's history says how it went |
| `run` | one command on one host; Epiak classifies it and refuses what is not reading |
| `propose` | a repair: the commands, what should be true after, the risk; from a conversation it always waits for the person's yes |
| `end` | the step ends, with a reason for the record |

Anything else — two kinds at once, an unknown field, an answer over the cap, a turn over 2 seconds —
ends the step with a plain sentence to the person. A fact's `ref` must be a reference Epiak gave in
a tool's result; an invented one is dropped and counted.

**With the kit**: register `Agent` and `AgentInfo` beside `Describe`; `Discover` may be left out
(the module then answers an empty list of objects). The types of the turn are `pluginkit.AgentIn`
and `pluginkit.AgentOut`. Test a turn with `harness.Turn`:

```go
out := harness.Turn(t, wasm, pluginkit.AgentIn{V: 1, Place: pluginkit.PlaceChat, Lang: pluginkit.LangEN,
	History: []pluginkit.AgentTurn{{Role: pluginkit.TurnPerson, Text: "Check the web1 alert"}}}, harness.Options{})
```

Without an agent plugin, Epiak has the probable cause and nothing else: no conversation, no access
to hosts, no screen for them.

## 6. Build, test locally, install

**Native tests** call your functions directly (see `main_test.go` in the example and the template).

**The harness** runs the built module the way Epiak does, with the same limits, an `epiak.http` that
allows only the hosts of the `url` settings you listed under `hosts`, and checks every answer against
the contract. It says exactly what is wrong:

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

`harness.Run` returns the same as a `Report` (`Problems`, `Objects`, the HTTP requests made, the
module's output) when you want to look at it yourself. The template's `TestContract` builds the module
and runs the harness in one `go test`.

**Where the harness and Epiak differ.** The harness is its own copy of Epiak's checks: it ships in
the kit, a module of its own that a plugin's author imports, and Epiak's checks are internal to
Epiak, so the harness cannot call them. The lists of limits (addresses,
labels, identifiers, the size of `metrics`, the length of a setting's label) are the same and are
tested against the same files. These differ, and a plugin can meet them:
- A `parent` that is not in the answer fails the harness; Epiak only logs a warning and reads the
  answer.
- The harness pins the certificate of the one setting named `fingerprint`; Epiak pins every setting of
  type `fingerprint`.
- Redirects, the methods of `epiak.http` and what happens to the `Authorization` header are the
  harness' own copies of Epiak's rules, and the check of an agent's turn repeats Epiak's parser. If
  the two ever disagree, Epiak is right: the `Test` button of Settings › Plugins is the last check.

**Install**: upload in **Settings › Plugins**, or copy to `<data-dir>/plugins/` and press *Rescan*.
It is installed **switched off**. The administrator sees the name, the version, the hosts it will
reach and the credentials it needs, fills in its settings, approves the hosts, presses **Test** and
switches it on. Everything is audited.

**Official and unofficial.** A plugin is *official* when a detached Ed25519 signature
(`name.wasm.sig`, next to the module) verifies against the project's key, which is embedded in
Epiak. Anything else is *unofficial*: Epiak says, before it is activated and on its page, that it is
someone else's code that the project did not review, and no setting hides it. That is normal for
your own plugin. (The project key is not embedded yet, so every plugin is unofficial for now.) The
project's tool `go run ./tools/signplugin -key private.key name.wasm` makes the signature file.

## 7. For AI assistants

Give the assistant this page and `pluginkit/template/AGENTS.md`, the source API's documentation, and
a fake of its answers. Ask it to: copy the template; write `describe`, `test` and `discover`; write
tests with an `httptest` server that answers like the source (including 401, 500 and an empty list);
and run `go test ./...` until `TestContract` passes, **reading its message each time**: it names the
field and what was expected. The rules it most often breaks: calling a host not listed under
`hosts`; ids that change from run to run; a `parent` that is not in the answer; kinds and states
outside the lists; secrets in logs.

## 8. What a plugin cannot do

Act (start, stop, change); open sockets or run programs (no Docker socket, SNMP, SSH: those wait for
plugins on the agent); read files or the environment; keep state between calls; be written for Epiak
with another kit (an Extism module does not load). Plugins on the agent and a catalog to install
from come later. Proxmox VE and Coolify exist as plugins now (section 4), but the readers built into
Epiak still do the work until the project's signing key exists.
