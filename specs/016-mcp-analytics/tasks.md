# Tasks: MCP Analytics Tools

**Input**: [spec.md](spec.md), [plan.md](plan.md)

- [x] T001 `internal/mcp/insights_tools.go`: the five tools, shared period and limit helpers
- [x] T002 `get_insights` uses the shared period helper; description points to the new tools
- [x] T003 Tests in `internal/api/mcp_insights_test.go` (happy paths, limit, sort, bad parameters, token refused)
- [x] T004 Tool counts in `internal/api/mcp_test.go` and `internal/mcp/server_test.go` (16 read, 20 all)
- [x] T005 `docs/guide/ai.md` and `pt-BR/ai.md`; backlog note
- [x] T006 Verify: build, tests, lint on the lab; one full `go test ./...`
