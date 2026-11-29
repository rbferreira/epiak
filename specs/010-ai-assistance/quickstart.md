# Quickstart: AI assistance

How to see spec 010 working, end to end. Everything runs on the lab; the fake provider is the
test helper `internal/ai/aitest` started on a local port, which answers fixed texts after a chosen
delay and records every request it receives. The real runs (step 9) use the AI gateway and a local model.

## Prerequisites

- A build of the branch on the lab, a fresh data directory, the admin password changed.
- Two hosts with agents (or the simulated agents of the benchmark) and a Telegram test channel.

## Steps

1. **Nothing leaves (SC-001).** Start with no provider. Open and resolve an incident. The fake
   provider, started anyway, has received nothing; Settings › AI shows no provider and three features
   off.
2. **Cause by rules (story 1, SC-002).** Stop `db-01`'s agent; two minutes later make the HTTP check
   on `web-01` (no declared dependency) fail. The check's incident page shows "db-01 opened an
   incident 2 minutes earlier" first; the Telegram opening message carries the same line. Change a
   check's timeout and make it fail within the hour: the change is listed with who made it.
3. **Provider and preview (story 2, SC-004, SC-005).** Settings › AI: OpenAI-compatible, the fake
   provider's address, any key, model `fake-1`; Test shows `fake-1`, a time and tokens. Open "What would
   be sent" for the probable cause: the request names the incident of step 2. Switch it on. Reopen the
   incident flow; the body the fake provider recorded equals the preview byte for byte (the automated
   test does the comparison).
4. **Model cause (story 3, SC-003).** Set the fake provider's delay to 20 s and open an incident: the
   Telegram message arrives at once with the rules' line; 20 s later it is edited with the fake text
   and the incident page shows it with `fake-1`. Set the provider to never answer: messages still
   arrive within 2 s of the opening. Rate the cause 👍; Insights shows one rated, one right, for the
   model.
5. **Summary and rewrite (story 4).** Switch on the summary; resolve an incident that matters. To review
   holds the resolution draft and a postmortem draft by `fake-1`. Switch on rewriting; on a draft press
   "Rewrite with AI", compare, accept: the entry is still a draft, names `fake-1`, and the audit log
   names you.
6. **MCP (story 5, SC-007).** Switch the MCP server on. With a standard MCP client (for example the
   MCP Inspector) and a read token: list tools (11), read an incident's context, try
   `acknowledge_incident` (refused). With an operator's read-write token: acknowledge (done; the audit
   entry names the token). Switch MCP off: the client is refused with the message.
7. **Storm (SC-008).** Run the benchmark's storm scenario (50 incidents, every feature on, provider
   delay 10 s): at most two calls in flight, the rest queued or skipped and recorded, openings sent
   within 2 s, memory and CPU within ADR-0011 on the standard and small profiles.
8. **Failures.** Wrong key: Test shows the provider's 401 in words; Settings › AI shows the last
   failure and since when; an incident opened meanwhile is notified normally.
9. **Real models (SC-006).** On a copy of the lab's incidents, run the cause and the summary with the AI gateway
   (`qwen3-max`) and with a local model; the maintainer rates each; record the counts, the tokens
   and how often the answer was valid JSON in the pull request.
10. **Production.** After merge, the maintainer's choice: provider: an OpenAI-compatible gateway; every feature on,
    "Include raw metrics" off; watch the first real incident's message and its edit.
