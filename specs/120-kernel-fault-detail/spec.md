# Feature Specification: What a kernel fault was

**Feature Branch**: `kernel-fault-detail`

**Created**: 2026-12-11

**Status**: Draft

**Input**: Incident 522 of the maintainer's installation, 2026-12-09. A Proxmox node was upgraded
to a new kernel and restarted. The new kernel logs a harmless warning in the early boot (a known
upstream regression), which sets the warning flag. Epiak opened "The kernel of the host reported a
warning" and said no more: learning which warning took a shell on the host and the kernel log of
each boot.

**Builds on**: spec 087 (the kernel's fault flags, the host events, the kernel log read for OOM
kills), spec 010 and ADR-0016 (probable cause), spec 099 (plain messages).

## The problem

The flag in `/proc/sys/kernel/tainted` says that a fault happened; what it was is only in the
kernel log, and the agent reads the log from the moment it starts ("an old kill is not news"). A
fault of the early boot is logged before the agent runs and is never seen. The incident cannot
say which fault it is about, and neither can the probable cause.

## Requirements

- **FR-001** When the agent starts it reads the kernel log of the boot once from its beginning,
  and from then on as it grows, for the headers of the faults whose flags it emits: a warning
  (`WARNING: file:line at function`, in both layouts the kernel has used), an oops (`kernel BUG
  at`, `BUG: kernel NULL pointer dereference`, `BUG: unable to handle`, `Oops:`), a soft lockup, a
  machine check that is not a corrected error, and a bad page.
- **FR-002** Each fault is one host event, `kernel_fault`, with detail `flag` and, when the log
  said so, `where` (file:line), `func`, `msg` (the kernel's own sentence: for a warning the line
  before it) and `release` (the kernel's). Its time is the log's. Its key is the boot and the
  record, so it is stored once.
- **FR-003** Only a line of the kernel's own facility is a fault: a process that writes a line
  that looks like one cannot choose that facility. What is kept of a sentence is cut to 64
  characters of letters, digits, spaces and a little punctuation. The headers of one fault a few
  records apart are one event, and a flag raises at most five events while the agent runs.
- **FR-004** The agent keeps the highest record it examined with the boot's id: restarted in the
  same boot it raises nothing again and still finds what was logged while it was down. A log that
  cannot be read (a container, a hardened kernel) leaves everything as it was before this spec.
- **FR-005** A kernel fault is a candidate of the probable cause of an incident on its machine in
  the hour after it, in words: "the kernel of {host} logged {what} ({where}, {function})".
- **FR-006** The reason of a kernel fault incident says what the log said of the fault that raised
  it, the last of its flag in the boot the incident opened in: "the kernel logged {what}
  ({where}, {function}), on kernel {release}". With nothing read, the generic sentence stands.
- **FR-007** Every sentence in `en` and `pt-BR`; the guide and the changelog say it.

## Not in this spec

- What the incident says when the fault comes back after a restart, and accepting a known fault
  for one kernel: spec 121.
- A mark for kernel faults on the charts, and an event of the kernel's release changing.
- Other flags (`S`, out-of-spec CPU: old microcode): facts about how the machine is set up.

## Success criteria

- **SC-001** A log holding that warning before the agent starts gives one `kernel_fault` event
  with `where` `arch/x86/mm/pat/set_memory.c:721`, `func` `__change_page_attr_set_clr` and `msg`
  starting "CPA detected W^X violation"; the agent restarted in the same boot gives none.
- **SC-002** The incident of that flag reads what the kernel logged.
