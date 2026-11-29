# Implementation Plan: Labels

**Spec**: [spec.md](spec.md) | ADRs: 0014 (design); specs 006 (screens), 012 and 013 (hosting)

## Server

- `internal/db/migrations/0016_label_colors.sql`: `label_colors (key, value, color, PRIMARY KEY (key, value))`.
- `internal/inventory/labels.go`: the palette, `ValidLabelKey`, `LabelColors`, `SetLabelColor(Tx)`,
  `LabelPairs` (counts over hosts). `validateHost` uses `ValidLabelKey`. `Host.RunsOn`
  is read with the host (`COALESCE(proxmox_parent, coolify_parent)`).
- `internal/api/labels.go`: `GET /labels` (read), `PUT /label-colors` (admin, audited). `runs_on`
  needs nothing in the API: it is in the `Host` JSON.
- `internal/configio`: `label_colors` in the file (export, diff, apply, remove-missing).
- Catalog messages: `invalid_label_name` and `reserved_label` state the rule;
  `invalid_label_color` and `invalid_label_value` are new.

## UI

- `forms/labels.ts`: the rule, `validateKey`, `suggestKeys`, `suggestValues`, the palette.
- `components/Combobox.tsx`: the ARIA 1.2 combobox with a listbox popup; no dependency.
- `forms/LabelsInput.tsx`: rows of key combobox + value combobox + remove; replaces the free-text
  editors of host, new host, bulk bar and target. `LabelsField` stays for HTTP headers.
- `components/LabelChip.tsx` and `api/labels.ts` (`useLabels`): the tag with its colour.
- `routes/settings/Labels.tsx`: the colour per pair, at `/settings/labels`, a Settings section.
- `routes/hosts-data.ts`: `runs_on` and `label:<key>` sort keys; `Hosts.tsx`: the two columns, the
  select, the phone line.
- DESIGN.md: the label tag rule. Guide en and pt-BR. Backlog.

## Verification

Go tests of `inventory`, `api`, `configio`; vitest for the rule, the suggestions and the sorting;
lint, build, `npm run check`; one `go test ./...` at the end.
