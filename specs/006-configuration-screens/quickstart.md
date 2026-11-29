# Quickstart: checking spec 006 on the lab

Run on the lab with a server built with the UI (`make ui`, then the binary). Each step
names its story.

1. **Coverage (SC-001).** `go test ./internal/api -run TestEveryWriteHasAScreen`: passes. Add a
   dummy write route in a scratch branch: the test fails naming it.
2. **A host and its checks (story 1).** Open a host, Edit: change its address and a label, save.
   Add an HTTP check with a header and an expected text; make the router a dependency; remove an
   old check: the confirmation names what goes with it. Type an invalid URL: the API's message sits
   under the field and the rest of the form is kept.
3. **Two people (FR-003).** Open the same host in two browsers; save in one, then in the other: the
   second sees which fields changed and chooses.
4. **Channels and thresholds (story 2).** Add a second Telegram channel; edit its opening template:
   the preview follows the typing, in the channel's language; a broken variable says where. Send a
   test. Change the filesystem threshold to 95% for one host.
5. **Maintenance (story 3).** A weekly window, Sunday 02:00 to 04:00, for a node: the next five
   runs show before saving. End an active window early: its object leaves maintenance at once.
   Select ten hosts, "Maintenance…" for two hours: progress, then all ten in maintenance.
6. **People and server (story 4).** Add an operator; create a read-only token (shown once, copied);
   shorten the history retention below the oldest data: the screen says what will be deleted.
   Upload a certificate and key that do not match: refused before anything changes.
7. **Backups and files (story 5).** A manual backup with its password, downloaded. Export the
   configuration, change a host in the file, import it: the preview lists the change; apply.
8. **Agents and audit (story 6).** With an agent older than the server, "update all": waves and
   outcomes appear live. Filter the audit log by user and action.
9. **Phone and accessibility (FR-007, SC-003).** `make ui-e2e`: every new screen at desktop and
   phone width, axe with no serious violation.
10. **Someone new (SC-002).** A person who has not used Epiak adds the HTTP check of step 2 and the
    window of step 5, each in under 2 minutes, without documentation.
