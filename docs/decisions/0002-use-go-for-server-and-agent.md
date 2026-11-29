---
status: accepted
date: 2026-10-13
decision-makers: maintainer
---

# Use Go for the server and the agent

## Context and Problem Statement

Epiak needs an implementation language before any code exists. The constitution sets the forces:

- One binary per role, with no mandatory external service (Principle II).
- A resource budget at 500 monitored hosts, enforced by benchmark (Principle II).
- Speak open formats, above all the Prometheus exposition format / OpenMetrics, and collect from
  existing exporters (Principle IV).
- Linux hosts in v1.

Who writes and reads the code also matters. The maintainer reviews specs and ADRs, not code. Code is
written by coding agents (Constitution, Development Workflow §4) and reviewed by the reviewing
agent. The language must therefore be one that agents generate correctly and that a reviewer can
verify quickly.

## Decision Drivers

* Single, self-contained binary per role, easy to install on any Linux host.
* Memory and CPU low enough to meet the budget at 500 hosts, with predictable behavior.
* Mature libraries for the Prometheus exposition format, HTTP, TLS, DNS and ICMP.
* Code that agents write reliably and that is fast to review: small language, one formatting
  style, fast compile, simple concurrency model.
* Cross-compilation to the target architectures without a per-platform toolchain.

## Considered Options

* Go
* Rust
* A runtime-based language (Python, Node.js, or the JVM)

## Decision Outcome

Chosen option: **Go**, for the server, the agent if one is built (its existence is a separate
ADR), and any command-line tooling.

Rules that follow from it:

- Binaries are built with `CGO_ENABLED=0` and are statically linked. Release targets are
  `linux/amd64` and `linux/arm64`.
- The minimum Go version is pinned in `go.mod` and kept within the releases supported by the Go
  project (the two latest major versions).
- Standard library first. Each third-party module needs a reason stated in the change that adds
  it; the Prometheus libraries (`prometheus/common` for parsing the exposition format,
  `prometheus/client_golang` for Epiak's own metrics) are expected and need no further ADR.
- Code is formatted with `gofmt` and must pass `go vet`, `staticcheck` and `go test -race` in CI.
- The web UI is served by the server binary, with its assets embedded through Go's `embed`
  package, so the UI adds no separate process.
- The server honors `GOMEMLIMIT`, and the resource-budget benchmark runs with the garbage collector
  settings the release ships with.

Non-goals of this ADR: the web UI framework, the storage engine, the agent's existence and
protocol, and any plugin mechanism. Each is a separate ADR.

### Consequences

* Good, because the deliverable is one static binary per role, installable by copying a file.
* Good, because the Prometheus ecosystem is written in Go, so the exposition-format parsing used by
  Prometheus itself is available as a library (Principle IV).
* Good, because Go is small and uniform, which keeps agent-written code predictable and review
  fast.
* Bad, because Go has a garbage collector: memory use includes headroom above the live heap, and
  the runtime costs some megabytes even when idle. This is accepted: at the target scale, memory is
  dominated by the monitoring data itself, not the runtime, and `GOMEMLIMIT` bounds the headroom.
* Bad, because the type system is less expressive than Rust's, so some invariants are checked by
  tests rather than by the compiler.

### Confirmation

- CI builds both targets with `CGO_ENABLED=0`, and a check fails if the binary is dynamically
  linked.
- CI runs `gofmt -l` (must print nothing), `go vet`, `staticcheck` and `go test -race ./...`.
- The resource-budget ADR, once accepted, adds the benchmark that measures the Go runtime overhead
  together with everything else.

## Pros and Cons of the Options

### Go

* Good, because static binaries and cross-compilation come with the standard toolchain.
* Good, because the monitoring ecosystem (Prometheus, exporters, VictoriaMetrics, Telegraf) is
  largely Go, with libraries for exactly the formats Epiak speaks.
* Good, because goroutines make many concurrent network checks simple to write.
* Neutral, because idle memory is in the tens of megabytes: higher than Rust, irrelevant against the
  data held at 500 hosts.
* Bad, because the garbage collector adds memory headroom and occasional sub-millisecond pauses.

### Rust

* Good, because there is no garbage collector: lower idle memory, smaller binaries, and tight
  control over allocation.
* Good, because the type system catches more errors at compile time.
* Bad, because the gain is marginal where Epiak spends memory: the stored series cost the same in
  either language, and a heavy design is heavy in any language (Prometheus and VictoriaMetrics are
  both Go and differ greatly in footprint).
* Bad, because it is harder for agents to get right (ownership and lifetimes) and slower to review
  and to compile.
* Bad, because the Prometheus-format libraries are less central to its ecosystem.

### A runtime-based language (Python, Node.js, or the JVM)

* Good, because development is fast and libraries are plentiful.
* Bad, because each needs a runtime installed on the host, or a bundle that ships one, which breaks
  "one binary per role, nothing else required" (Principle II).
* Bad, because baseline memory is higher and harder to bound, against a budget enforced by
  benchmark.

## More Information

- Constitution v1.0.0: Principles II, IV and the Development Workflow.
- Revisit if the resource-budget benchmark shows the runtime itself, not the design, is what breaks
  the budget.
