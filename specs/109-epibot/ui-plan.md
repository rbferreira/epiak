# Epibot interface: plan (frontend only)

Built against `contracts/rest.md`; the server is written elsewhere, so the browser spec mocks the API.

1. `api/agent.ts`: the shapes of the contract and `useAgent` (`GET /agent`; no answer means off).
2. `routes/agentModel.ts`: grouping by day, entries into turns, "consulted N things in N s", what `doing`
   reads as, tokens, fact kinds, what the foot says. Vitest tests beside it.
3. The place: `places.ts` (`shownPlaces`, named after the plugin's agent), `Layout`, `GoTo`; routes
   `/agent` and `/agent/:id`; with `on: false` the routes are the not-found screen.
4. `routes/Agent.tsx` (list, conversation, field, polling), `AgentTurn.tsx` (turns, steps, answer,
   proposal), `Agent.module.css`; phone: the list is a screen of its own.
5. `components/AskAgent.tsx` on the incident's and the host's pages.
6. Catalogs `en` and `pt-BR` (`agent.*`); `e2e/agent.spec.ts` with the API mocked by `page.route`.
