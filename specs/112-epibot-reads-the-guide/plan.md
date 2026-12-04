# Plan: Epibot Reads Epiak's Guide (spec 112)

1. `docs/guide.go` (package `docs`) embeds `guide/*.md guide/pt-BR/*.md`.
2. `internal/guide`: cuts pages into sections (`Sections`), builds the index once (`New`, `Default`),
   `Search` (folded words, link targets and tags ignored, heading weight, rarity weight, language
   order with English only for pages a language lacks, limit 5, stop words in both languages) and
   `Read` (whole, cut at 12,000).
3. `internal/api/guide.go`: `GET /guide/search` and `GET /guide/sections/{id}`, read permission, no
   panel; `guide_query_too_short` in both catalogs; `routes.txt`; the spec's REST contract.
4. `internal/mcp/tools.go`: read tools `search_guide` and `read_guide`; the agent's tools are the
   MCP read tools, so Epibot has them with no other change. Tool counts in the tests move by two.
5. `plugins/epibot/chat.go`: the rule of FR-004 in the instructions; a scripted-model test.
6. `docs/guide/epibot.md` and `docs/guide/pt-BR/epibot.md` (FR-006); CHANGELOG "Added" line.

Not done here: the production check of SC-001, which needs the release.
