# Plan: A restart is said once

Parts 1 and 2 are in 0.5.4 (branch `quiet-return`): `internal/incident/engine.go` (`pendingAncestor`,
`settleWaiting`, `confirmAfter`, `ReturnTime`), `internal/incident/settle.go` (`Settles`),
`cmd/epiak/boot.go`. Parts 3 and 4 are built in slices that meet at the contracts below; each slice
has its own worktree and touches only its files.

## What the reviews changed (21 December 2026)

Three independent readings of the design (Gemini, Qwen, DeepSeek), each checked against the code:

- The window ends on the first of the agent connecting or the host's own check passing again
  (FR-015); a connection less than 10 seconds after the notice does not end it.
- `poweroff` and `halt` get a short window, 3 minutes: nothing says the machine comes back, and a
  real power-off must be told soon (FR-013).
- Only failures that began after the notice are held (FR-014), and the quota is on time, 30 minutes
  in 24 hours (FR-017): a window cannot launder an outage.
- What begins to fail after the host is back still has the return time (FR-015): a quick restart
  brings the agent back before a slow service has even been probed.
- The message lists what returned, never what timed out, and never mixes unrelated roots (FR-018).
- Where a check lands: one stable address of exactly one host, three runs in a row, no cycle, never
  a host's own check, never an address two hosts claim (FR-030). No offer to move (FR-031).
- Guests that do not start at boot are already read as off on purpose by the Proxmox reader at any
  time (spec 101, FR-013): nothing new is needed for them.

## Contracts between the slices

### A. The agent's notice (`internal/agentproto`, `internal/agent`, `cmd/epiak-agent`, `internal/agentsrv`)

```go
// agentproto
type Leaving struct {
	Kind string `json:"kind"` // LeaveReboot, LeavePoweroff, LeaveHalt, LeaveKexec, LeaveUnknown
}
// Heartbeat gains: Leaving *Leaving `json:"leaving,omitempty"`
const EventShutdown = "shutdown" // HostEvent kind; detail "kind": the Leaving kind
```

- The agent decides in a new small package `internal/agent/leaving`: `func Kind(ctx) (kind string, ok bool)`.
  systemd: the manager's `SystemState` is `stopping` (go-systemd, over the private socket where it
  can, so it does not need the bus daemon); the kind from the queued job of `reboot.target`,
  `poweroff.target`, `halt.target`, `kexec.target`. OpenRC: `/run/openrc/softlevel` is `shutdown`
  or `reboot`. Else `ok` is false. One second at most.
- `cmd/epiak-agent`: when the context ends, after `sys.Stop()`, if `leaving.Kind` says so, one last
  heartbeat with `Leaving`, with its own 2-second context (the run's is cancelled).
- `agentsrv.Config` gains `Leaving func(host, kind string, at time.Time)` and
  `Returned func(host string, at time.Time)`. The heartbeat handler, on `Leaving`: records the host
  event (`RecordEvents`, key `shutdown:<unix seconds>`), then calls `Leaving`. The stream handler
  calls `Returned` where it logs "agent connected". Both nil-safe.

### B. The window (`internal/incident/leave.go`, engine)

```go
const (
	LeaveMax      = 10 * time.Minute // the longest a window holds: reboot, kexec
	LeaveMaxOff   = 3 * time.Minute  // poweroff, halt, unknown
	LeaveBudget   = 30 * time.Minute // the most window time one host gets in 24 hours
	LeaveSettled  = 10 * time.Second // an agent connecting sooner after the notice is not a return
	LeaveExplains = 30 * time.Second // a failure that began this long before the notice is held too
)
func (e *Engine) Leaving(host, kind string, at time.Time) bool // a window opened
func (e *Engine) Returned(host string, at time.Time)           // its agent is connected again
type RestartState struct {
	Host  string    `json:"host"`
	Kind  string    `json:"kind"`
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
}
func (e *Engine) Restarting() []RestartState
// ObjectState.State gains "restarting": the object is failing and covered by an open window.

const EventHostRestarted = "host_restarted"
type RestartedHost struct {
	Name, Kind, Under string // Under: the restarted host it depends on, "" for the first of the message
	Left, Back        time.Time
}
type RestartReport struct{ Hosts []RestartedHost }
type RestartNotifier interface {
	EnqueueRestart(ctx context.Context, tx *sql.Tx, r RestartReport) error
}
```

- Covered by a window on host H: `host:H`, every node whose `Host` is H, every node with `host:H`
  among its ancestors.
- `confirm` holds a covered key (`leaveHeld`, with its true start) after the maintenance test and
  before the settling's. A pass forgets it, as `forgetSettled` does.
- End by return (`Returned`, or `host:H` passing after it failed inside the window): every covered
  key that is held or failing and not confirmed counts from that moment as released and returning,
  and for `ReturnTime` after it a covered key about to be confirmed is released the same way
  (`e.returned[host]`). The window joins the batch of the message.
- End by time: held keys are confirmed, parents first; they open with the start they had.
- The message is queued 30 seconds after the last return of a root and of what is under it; a
  window still open then is left out. None while the engine settles.

### C. What is said (`internal/notify`, `locales/`, `internal/cause`, `internal/chartevents`)

- `notify.Service.EnqueueRestart` beside `EnqueueSettle`; the event `host_restarted` with a template
  per language, to the channels an incident of the first host would reach.
- The probable cause of a host's incident opened after a window names the shutdown (a rule over
  `host_events` kind `shutdown`); the host's chart shows the event.

### D. The screens (`internal/api`, `web/app`)

- `GET /overview` and the state of an object answer `restarting`; `GET /status` or the overview
  carries `Restarting()` for the line beside the settling's.
- `components/Status.tsx` and every place that switches on a state: the label by kind, the tone of
  maintenance, never the tone of down.

### E. Where a check lands (`internal/checks`, `internal/inventory`, `internal/api`, `web/app`)

- A server-side probe of kind http, tcp or tls reports the address it connected to. The checks
  service keeps, in memory, the address of the last three connected runs of each check.
- `inventory` gains nothing in the database: the landing is not configuration. The nodes handed to
  the engine get the landing host as an extra parent under FR-030's rules (one address, one host,
  three runs, no cycle, not a host's own check).
- `GET /checks/{id}` answers `lands_on: "web2"`; the check's page says it with a link.
