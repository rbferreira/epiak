# Tasks

- [x] T1 `netscan.Exclusions`, `ParseEntry`, `Scanner.ScanExcluding` with tests (parsing, refusals, matching, every probe kind)
- [x] T2 Migration `0053`, store (`Exclusion` CRUD, `Exclusions`, purge of found devices, upsert guard, counts on ranges) with tests
- [x] T3 Manager: server scan, passive (queue and probe), scan summary; a test per path
- [x] T4 Agent: `ScanJob.Exclude`, feature `scan_exclude`, agent `Validate`/`Run`, server skip for an agent without it; tests
- [x] T5 API, audit entries, route list, screens.json, Go messages (en, pt-BR); tests
- [x] T6 Configuration export and import; tests
- [x] T7 Screen: `DiscoveryExclusions.tsx`, model function and vitest, strings, range row summary
- [x] T8 Browser test `discovery-exclusions.spec.ts`
- [x] T9 Lab run: gofmt, vet, golangci-lint, tsc, lint, vitest, the Go packages touched, the browser test
