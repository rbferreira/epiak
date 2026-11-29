# Tasks: Temperature

**Input**: [spec.md](spec.md), [plan.md](plan.md), ADR-0008, ADR-0010

- [x] T001 Agent: a container drops `node_hwmon_*`; fixture `testdata/sys/class/hwmon` with a
  coretemp and a dell_smm with 0 and 255 readings; tests for sensors reaching storage, a
  container sending none, `inContainer` by file and by environment (FR-004)
- [x] T002 `linux.yaml` v3: chart and two thresholds; unit `celsius`; test over real series:
  garbage ignored, no-sensor host absent, chips named (FR-001..003)
- [x] T003 `inventory.HostedOn` / `hostingChain`; tests for chains, cycles, unknown, Proxmox
  links (FR-005)
- [x] T004 `GET /hosts/{name}` carries `hosted_on`; API test; `contracts/rest-api.yaml` (FR-005)
- [x] T005 `host-temperature.ts` and the host page fact; tests for the pick and the query (FR-006)
- [x] T006 Catalogs in `en` and `pt-BR`: notification names, threshold names, chart, host facts
  (FR-007)
- [x] T007 Guide `packages.md` and `pt-BR/packages.md`: Temperature section, thresholds, the
  container rule, the node needing an agent (FR-007, FR-008)
- [x] T008 Lab: build, tests, lint, UI lint/tests/types/check, one full `go test ./...`
