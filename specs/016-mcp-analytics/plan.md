# Implementation Plan: MCP Analytics Tools

**Branch**: `016-mcp-analytics` | **Date**: 2026-11-13 | **Spec**: [spec.md](spec.md)

## Summary

Five read tools in `internal/mcp/insights_tools.go`. Each builds a `GET /insights` request through
the in-process caller (the client's own token, so permission, validation and audit are the API's),
unmarshals the report into raw parts and returns the range plus one part. Only a cut, an order
(`insights_by_object`) and a limit are done in the tool.

## Decisions

- Tools are inserted after `get_insights` in `Tools` by `init`, so `tools.go` keeps its shape.
- `insightsQuery` (period default 30 days) is shared with `get_insights`.
- Projection uses `json.RawMessage`, so the tool does not depend on the insights package and a
  new report field flows through untouched.
- Rows with no measurement (null) sort last.

## Constitution Check

III (API first): the only data path is `GET /insights`. VII/IX: descriptions are English like the
others; no UI text added.

## Tests

`internal/api/mcp_insights_test.go` against seeded incidents: each tool's happy path, the limit and
sort, bad parameters, a token refused. `internal/mcp` tests: tool count, descriptions.
