# The conversation's routes (spec 109, FR-003)

All under `/api/v1`, all for a signed-in person; a conversation is only ever its owner's (another
person's answers 404, an administrator's too). While no agent plugin is on, every route below but
`GET /agent` answers 404.

| Route | Answer |
|---|---|
| `GET /agent` | `{"on": false}` or `{"on": true, "name": "Epibot", "suggestions": ["…"], "can_run": true, "hosts": 2}`: the suggestions in the person's language; `can_run` says this person may have commands run (operator, administrator); `hosts` is how many hosts have an access |
| `GET /conversations` | `[Conversation]`, newest first |
| `POST /conversations` `{"text": "…", "incident": 15, "host": "git1"}` (the last two optional) | `201` the `Conversation`, already `working` |
| `GET /conversations/{id}` | `{"conversation": Conversation, "entries": [Entry], "doing": Doing or null}` |
| `POST /conversations/{id}/messages` `{"text": "…"}` | `202`; `409 conversation_busy` while a step runs |
| `POST /conversations/{id}/proposals/{seq}/approve` and `…/reject` | `202`; `409` when it is not waiting |
| `DELETE /conversations/{id}` | `204` |

`Conversation`: `{"id": 7, "title": "Check the git1 alert", "subject_incident": 15, "subject_host":
"git1", "agent": "Epibot", "state": "idle" | "working", "created_at": "…", "updated_at": "…"}`.

`Doing` (only while `working`): `{"kind": "model" | "consult" | "run" | "repair", "what": "the
incidents of git1"}`: a plain phrase for the line "Consulting the incidents of git1…".

`Entry`: `{"seq": 3, "at": "…", "role": "…", "body": {…}}`, the body by role:

- `person`: `{"text": "…"}`
- `agent`: `{"text": "…", "conclusion": "…", "check_first": "…", "facts": [{"ref": "incident:15",
  "text": "…", "to": "/incidents/15"}], "dropped": 1}`: `text` alone is a plain reply; with
  `conclusion` the screen draws the conclusion block, then `check_first`, then the facts as links
  (`to` is absent when the person may not open the thing); `dropped` is how many facts were left
  out for having no source.
- `tool`: `{"name": "incidents", "what": "the open incidents of git1", "ok": true, "summary": "1
  found"}`
- `command`: `{"host": "git1", "command": "…", "reason": "…", "class": "read" | "safe_repair" |
  "needs_person" | "never", "ran": true, "exit": 0, "output": "…", "cut": 0, "refused": "…"}`:
  `refused` is a plain sentence when it did not run.
- `proposal`: `{"host": "git1", "problem": "…", "commands": [{"command": "…", "what": "…",
  "class": "…"}], "expect": "…", "risk": "…", "state": "waiting" | "approved" | "rejected" | "ran"
  | "failed" | "refused", "refused": "…", "outcome": [{"command": "…", "exit": 0, "output": "…"}],
  "recovered": true}`: `recovered` is absent until Epiak knows whether the incident's check
  stopped failing.
- `note`: `{"code": "bound_steps" | "bound_time" | "plugin_unreadable" | "model_failed" |
  "cap_reached" | "feature_off" | "no_access" | "ended", "text": "…"}`: a plain sentence from Epiak, drawn
  quieter than an answer.

A step runs in the background: the screen reads `GET /conversations/{id}` every second while
`state` is `working`, and stops when it is `idle`.
