# Plan: the conversation's loop and routes (spec 109, the server side)

What this branch builds, in order. The screen, the plugin runtime and the Epibot plugin are other
work; this code is written against the `Brain` interface (`internal/agentapi/brain.go`) and tested
with fakes.

1. **Migration 0056.** `ai_features` accepts `agent` (off). `repair_proposals` is rebuilt so a
   proposal belongs to an investigation *or* to a conversation: `investigation_id` and `incident_id`
   become nullable, `conversation_id`, `problem` and `outcome` are added. Existing rows keep their ids
   and values.
2. **`internal/investigate`.** `RunOne` (one reading command on a host outside a session: the same
   dial, `hostcmd.ForDiagnosis`, limits, redaction and audit). Proposals of a conversation
   (`ProposeForConversation`, `DecideForConversation`): classified whole by `classifyRepair`, never
   automatic, approved or rejected by the conversation's owner only, run by the same `repair`.
   `PluginThinker`: a `Thinker` that asks the agent plugin for each move (`place: investigation`).
   `Service.Enabled`: no session starts while no agent is on.
3. **`internal/ai`.** Feature `agent`: switch, model and preview in Settings > AI, counted by the
   cap. `Call.System` and `Call.Schema` let a plugin's `ask_model` choose the instructions.
4. **`internal/mcp`.** `RunRead`: a read tool run as a signed-in person through the same handlers
   (the principal travels in the context, no token). `Refs`: the references and the one-line summary
   of a tool's result.
5. **`internal/agentloop`.** `Service` (Start, Say, Decide, View, Doing, Prune, ClearStale, Wait) and
   the step: the bounds, each kind of answer, each refusal, the fencing and the cuts. Dependencies are
   small interfaces, so the tests use fakes.
6. **`internal/api` and `cmd/epiak`.** The routes of `contracts/rest.md` with roles and audit; the
   host AI's routes answer 404 while no agent is on; `routes.txt`, `screens.json`, error codes and
   sentences in both languages. `main.go` wires a `Brains` that says "none" (`noAgentYet`) until the
   plugin runtime gives one.

Two rules decide every doubt: nothing runs on a host without passing through `internal/hostcmd`
(which this branch does not edit), and nothing that came from a conversation, a tool or a command's
output ever decides what is allowed (`allowed` is computed from the person's role and the accesses
at every turn).
