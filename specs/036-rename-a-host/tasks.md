# Tasks: Rename a Host

**Input**: [spec.md](spec.md), [plan.md](plan.md)

## Phase 1: Storage and history (#81, US1)

- [x] T001 Migration `0019_host_aliases.sql`: alias, host, renamed_at; removed with the host (FR-005)
- [x] T002 `internal/hostalias`: the map of names, replaced after each rename (FR-005)
- [x] T003 `internal/query/aliased.go`: host equality widened, series under the current name and
  chained; `LabelValues` lists a renamed host once (FR-005, US1 scenario 3 and 6)
- [x] T004 Old names reserved on create and rename; renaming back to an own old name allowed (FR-003)

## Phase 2: The rename (#81, US1)

- [x] T005 `internal/hostrename`: preview (counts, references, owner) and the one-transaction move
  of FR-004; `inventory/rename.go` holds the row updates
- [x] T006 `PATCH /hosts/{name}` with only `name` renames; `GET /hosts/{name}/rename-preview`;
  reader-owned host 409 `host_owned` (FR-001 to FR-003)
- [x] T007 Afterwards: incident engine, agent service, maintenance windows, alias map, configuration
  apply (FR-004)
- [x] T008 Agent CA accepts the host's old names as common name; a renewal issues the new one (FR-006)
- [x] T009 Threshold incidents keyed by the host's first name, so they continue (Assumptions)
- [x] T010 Audit `host.renamed` with `{from, to}`, and `host.update` / `check.update` for the
  dependents (FR-007)
- [x] T011 Tests: `internal/api/hostrename_test.go`, `internal/hostrename`, `internal/hostalias`,
  `internal/query/aliased_test.go`, `internal/agentca`, `internal/agentsrv/rename_test.go`
- [x] T012 Contract `contracts/rest-api.yaml` for the preview and the `renamed` answer

## Phase 3: The screen (US2)

- [x] T013 **Rename** in the host header (admin): the dialog with the new name, the counts and the
  references from the preview, the reason for a reader-owned host; the page opens under the new
  address (`web/app/src/routes/HostRename.tsx`)
- [x] T014 Texts in both catalogs: `host_owned`, `audit.action.host.renamed`, `hostrename.*` (FR-009)
- [x] T015 Guide in both languages, the host section of `ui.md` (FR-009)
