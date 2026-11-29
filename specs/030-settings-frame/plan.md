# Plan: Settings Frame

References: ADR-0014, `docs/design/DESIGN.md`, specs 006 and 021.

- `components/SettingsFrame.tsx` (+ css): crumbs, head (title, line, actions), content.
- `forms/SaveBar.tsx`: sticky Save/Cancel/status; `useForm.revert` for Cancel.
- `routes/Host.module.css`: `.list li > form` spans the row (the Coolify fix).
- Every screen of `routes/settings/` and the three `New*` pages move onto the frame; Users, My
  settings (language, UTC), the MCP switch and Labels move off save-on-change.
- Labels: `LabelChip` takes an optional colour (preview), `.swatch`, tokens `--l-*`; server
  `inventory.LabelColorNames` has ten names (validation reads it); contract and DESIGN.md updated.
- Catalogs (en, pt-BR) and the guide (en, pt-BR).
- No migration, no new API.
