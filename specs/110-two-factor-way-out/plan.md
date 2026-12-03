# Plan: A way out of two-factor

1. Server: `auth.TwoFactorState` gains `policy` (already read by the same query). The refusal
   sentence of `two_factor_required` in both catalogs names the reason.
2. `components/TwoFactor.tsx`: the "Turn off" row is always drawn; disabled with the reason when
   required, with the policy link for an administrator. State "Off" shows the warning for an
   administrator.
3. `routes/settings/Index.tsx`: the existing prompt gains the mark and the risk sentence.
4. `routes/settings/TwoFactorPolicy.tsx`: the hook remembers the policy just saved; "Nobody" shows
   what it means for the administrator choosing, with the link; the two-factor state is refetched.
5. Catalogs (`src/locales`, `locales`), guides, changelog.
6. Tests: Go (state carries the policy), vitest (TwoFactor, policy screen), browser (two-factor
   spec, themes spec).
