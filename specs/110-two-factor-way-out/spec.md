# Feature Specification: A way out of two-factor, and why there is none

**Feature Branch**: `twofactor-off`

**Created**: 2026-12-03

**Status**: Draft

**Input**: Issue #358. The maintainer, the only administrator of his installation, 2026-12-03:
"Login em 2 etapas, faltou botão pra desligar/revogar, ou é porque estou como admin e fica
obrigatório? Deveria poder desligar e ficar com um aviso ou algo assim."

**Builds on**: spec 089 (two-factor sign-in and its policy: nobody, administrators, everyone),
ADR-0020, `docs/design/DESIGN.md` §4, `docs/design/MESSAGES.md`.

## The problem

With the policy "Administrators" (the default of a new installation) the server refuses to turn an
administrator's two-factor off, and My settings hides the "Turn off" row without a word. The
person sees two-factor on, no way off, and no reason. The way out exists (an administrator
changes the policy), but nothing points to it. And once the policy is "Nobody" and two-factor is
off, nothing says what that leaves open.

## Requirements

- **FR-001** When two-factor is on and required of the account, My settings › Two-factor sign-in
  still draws the "Turn off" row, with its button disabled and one sentence saying who requires
  it: "This installation requires two-factor of administrators." or "... of everyone." The row is
  never missing. `GET /me/two-factor` answers the policy beside `required` for this.
- **FR-002** For an administrator that sentence ends with a link to the policy's screen ("Change
  who must use it"). For anyone else it ends "An administrator decides this."
- **FR-003** On Settings › Server, after an administrator saves "Nobody", the screen says they may
  now turn theirs off in My settings, with the link, and that the change turned nobody's off.
  Changing the policy never turns anyone's two-factor off by itself.
- **FR-004** An administrator whose account signs in with a password only has a standing warning:
  a mark ("Password only") and one sentence (an administrator's password alone opens everything,
  and the access to hosts if it is set up), in My settings where the state is "Off" and in the
  Settings page where the quiet prompt already was. It has no dismiss; only turning two-factor on
  removes it. Operators and viewers keep the plain "Off" text of today.
- **FR-005** The server's refusal, `two_factor_required`, says the same reason: this installation
  requires it of this account, and an administrator can change who must use it. The check itself
  does not change.
- **FR-006** Every sentence in `en` and `pt-BR`; the guides and the changelog say it.

## Not in this spec

No new endpoint and no new permission. No change to who can set the policy (administrators, with
re-authentication).

## Success criteria

- **SC-001** As the administrator under "Administrators", the row explains and links; under
  "Nobody" it turns off, and the warning shows.
- **SC-002** The screens work in the three looks and at 390 px.
