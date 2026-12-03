# Tasks: The AI Goes into the Host (proof of concept)

## Part 1: the classification

- [x] T001 `internal/hostcmd/classify_test.go`: the table test (more than 150 lines, every slip-through attempt of FR-002), the never-list property, the policies
- [x] T002 `internal/hostcmd/lex.go`: the lexer of the subset, `unreadable` for what it does not understand
- [x] T003 `internal/hostcmd/classify.go`: simple commands, wrappers, redirections, whole-line rules, the policies
- [x] T004 `internal/hostcmd/programs.go`: the tables of reading, safe repairs, the never list
- [x] T005 Lab: `go test -race` of the package, `gofmt`, `go vet`, `golangci-lint`

## Part 2: accesses

- [x] T006 Migration 0054: accesses, their hosts, the settings, sessions and steps
- [x] T007 `internal/hostaccess`: store, key made or pasted, sealed; validation; audit
- [x] T008 `internal/hostaccess/ssh.go`: dial with the pinned key, run with a clean environment and bounds; Test
- [x] T009 API and `contracts/rest-api.yaml`; error codes in the catalog
- [x] T010 Screen Settings › AI › Access to hosts; i18n en and pt-BR; vitest of its model; a Playwright spec (written, not run)

## Part 3: deep diagnosis

- [x] T011 `secrets.RedactOutput` and its table test
- [x] T012 `internal/investigate`: the `Thinker` interface, the built-in thinker, a scripted one for tests
- [x] T013 The session loop: classification, bounds, refusals back to the thinker, audit; SC-004 by a test
- [x] T014 API: start, list, get a session; viewer without outputs
- [x] T015 The incident page's panel; i18n; vitest

## Part 4: repair, asking first

- [x] T016 Proposal: re-classification, never refuses, power alone, expiry
- [x] T017 Approve and run, decline; recheck, watch, timeline, knowledge draft
- [x] T018 The panel's proposal and its buttons

## Part 5: repair by itself

- [x] T019 Automatic start after confirmation; safe-only runs; bounds per incident and per host; the notification's sentence

## Part 6: the thinker as a plugin

- [x] T020 The answer: argued (plan.md, Part 6), not tried as a module

## End

- [x] T021 An end-to-end script, kept outside the repository: SC-001 to SC-004 on the test machine
- [ ] T022 Lab checks of the brief; the report
