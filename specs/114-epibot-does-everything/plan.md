# Plan: Epibot Does What You Can Do

How spec 114 is built. ADR-0023 decides; this says where and in what order.

## What exists (done)

- `tools/actioncatalog` → `internal/actions/sources.json`: every route's arguments, from the sources.
- `internal/actions`: `written.json` (sentences, words, risk), `All`, `Get`, `Never`, `Find`.
- `tools/epiboteval` and `evals.json`: the forty requests. Before this spec: 23 of 40 with qwen4-max
  (change 4/14, bulk 1/6, read 8/8, ask 2/4, refuse 5/5, how-to 3/3), no wrong change, 11 false
  denials, 15 s a request. qwen4-max-thinking: 18 of 40, 79 s.
- `internal/actions/screens.json`: the map of the interface.
- `internal/plans`: step 1. It differs from the contracts below where its code says so.

## The pieces

```
agent plugin ──consult find_action / do_action──▶ agentloop ──▶ api.AgentTools
                                                                  │ read, own: at once
                                                                  └ change, alone, or many: plans.Build
person ── approve / untick / decline / stop ──▶ plans.Service ── one item at a time ──▶ the API's own routes,
(conversation or Telegram)                                                             as that person
```

### `internal/plans` (new): a plan is kept, decided once and run

Migration `0058_plans.sql`:

- `plans`: `id`, `user_id` (whose it is; NULL for the learning mode's, which any operator decides),
  `conversation_id` (NULL likewise; removed with it), `action` (a catalogue name or a pair's),
  `risk`, `note` (the agent's words, marked so), `state`, `created_at`, `expires_at`, `decided_at`,
  `decided_by`, `decided_in` (`interface`, `telegram`).
- `plan_items`: `plan_id`, `n`, `name` (the object as the person knows it), `args` (JSON), `version`,
  `changes` (JSON: `[{field, before, after}]`), `chosen`, `state`, `detail` (a code and its
  parameters), `at`.

States of a plan: `waiting` → `running` → `done` | `stopped` | `interrupted`; `waiting` → `declined` |
`expired`. Of an item: `waiting` → `running` → `done` | `failed` | `skipped` (it changed, or is gone);
`left` (unticked, or after Stop); `unknown` (a restart caught it running).

```go
type Person struct { ID int64; Name, Role, Language string }

// Caller calls one route as a person: the API's handler in process, with a principal that is a
// person's and not a token's, so that what only people may do is done (ADR-0015).
type Caller interface {
	Call(ctx context.Context, p Person, agent, method, path string, query url.Values, body any, version string) (status int, answer []byte, err error)
}

type Ask struct {
	Action  string           // "PATCH /checks/{id}", or a pair: "accept_rewrites"
	Args    map[string]any   // path, query and body arguments together, by name
	Items   []map[string]any // the same for several objects, each over Args
	ForEach *Each            // or the objects of a reading
	Note    string
}
type Each struct { Action string; Args map[string]any; As map[string]string } // As: argument → field of the object

func (s *Service) Build(ctx context.Context, p Person, conversationID int64, a Ask) (Plan, error) // resolved, checked, kept; not run
func (s *Service) Decide(ctx context.Context, p Person, where string, id int64, d Decision) error   // once: UPDATE … WHERE state = 'waiting' AND expires_at > ?
func (s *Service) Start(ctx context.Context, p Person, id int64) error                              // what needs no approval (read, own), in the background
func (s *Service) Stop(ctx context.Context, p Person, id int64) error
func (s *Service) Get(ctx context.Context, p Person, id int64) (Plan, error)
func (s *Service) Recover(ctx context.Context) error // at start: running → interrupted, its running item → unknown
```

`Decision`: `Approve bool`, `Left []int` (unticked), `Secrets map[string]string` (never kept, in memory
until the run ends).

**Build**: the action is in the catalogue and the person's role allows it; every argument is one the
action has, of its type; a secret field is dropped and named in the plan; the object is read through
its GET (the same path; or `object` in `written.json` where there is none) for its name, its version
and the fields about to change; `ForEach` is read to its last page. Errors are for the agent, in
English, and say what would be right. At most 500 items.

**Run**: one at a time; before each, the person is read again (disabled, role) and the object's
version compared; `If-Match` is the version kept. Progress is published on the live stream as
`plan`. After the last one, `Done(plan)` is called: the conversation's next step, or the edit of the
Telegram message.

### Pairs and the review queue

`internal/plans/pairs.go`: what one person calls one thing and takes two calls, written in Go and
named in the catalogue. One today, `accept_rewrites`: for a draft with a proposal, accept it, then
confirm the entry that came back. Its items are the drafts of a finished `POST /knowledge/{id}/rewrite`
plan; one without its fix is an item that cannot be chosen, with what is missing.

### `internal/api`

- `agent_actions.go` replaces `agent_changes.go`: `find_action`, `do_action`. `do_action` answers at
  once for `read` (cut to 16 KB) and `own`; else it makes a plan and the step ends on its card.
- `plans.go`: `GET /plans/{id}`, `POST /plans/{id}/decide`, `POST /plans/{id}/stop`, sessions only;
  `decide` of an `alone` plan whose route asks for re-authentication asks for it. The old
  `/conversations/{id}/proposals/{seq}/…` stay for repairs on hosts.
- The principal of `Caller`: the person as they are in the database, `TokenID` 0, a CSRF value of its
  own, `Agent` (new, the agent's name, for the audit log), and the re-authentication of the session
  that approved. `authorize` is not touched.
- The four tools of spec 113 stay on the MCP server and leave the agent's list.

**On the wire.** A plan is the JSON of `plans.Plan`. `POST /plans/{id}/decide` takes `{"approve": true,
"left": [3, 7], "secrets": {"password": "…"}}` and answers 202; `stop` takes nothing and answers 202. In a
conversation a plan is an entry of role `tool` whose body has `"plan": <id>`; the card reads the rest from
`GET /plans/{id}`. The live stream sends `plan` with `{"id": …}` when an item or the plan changes. What an
action made that holds a secret (a token) is kept in memory for ten minutes and given once, as `"made"`
on its item, to the person who approved.

### `internal/agentapi`, `pluginkit`, `plugins/epibot`

Additive: `AgentIn.Screens` (name, path, what is there), `AgentIn.Page`; `AgentSay.Asks`; a history turn
of role `plan` (what, how many, state, counts). The prompt: the map; find before refusing; one
short answer; ask when a word has two meanings.

### Interface

`web/app/src/components/PlanCard.tsx`, in the conversation: heading, the agent's note, items (eight, then
"show all"), each with its changes one click away and a tick; the inputs of secrets; Approve N,
Decline; running: a bar, the item now, Stop; ended: counts, and the ones that failed or were skipped
first.

### Telegram

`internal/notify`: a plan's message has the heading, eight items a page, a button for each (☑/☐), ‹ ›,
Approve N, Decline, Open in Epiak. Callback data is the plan, the item and the page. Only a linked
account of an operator or administrator; `alone` plans have Open in Epiak alone.

As built (step 4): sent to the owner's own chat (the link's Telegram id) after two minutes, once,
from the one-minute loop that expires plans; `plan_messages` (migration 0059) keeps where and what
is unticked. A plan Telegram cannot approve (`plans.Service.InTelegram`: `alone`, secrets, or a
route that asks for re-authentication) keeps Decline beside Open in Epiak, so it can be refused
from there; Decide refuses its approval.

## Order

1. `internal/plans` with a fake `Caller` (tests first).
2. `Caller`, the routes, `find_action`/`do_action`, the pair; the plugin's prompt; the evaluator again.
3. The card; browser tests.
4. Telegram.
5. Undo for `own`; the guide.

Each step passes the gate alone; the plugin of production keeps working throughout (FR-009).

## Constitution check

III: the new routes have their screen; the catalogue is the API. V: one word more for the person, "plan",
which the interface never says: it says what will be done. VI: approval, re-authentication, secrets and
the audit log as ADR-0023. VIII: this file.
