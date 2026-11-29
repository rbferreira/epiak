# Plan: Chart Layout

UI only (`web/app/src`). No API, schema or migration.

- `charts/Chart.module.css`, `charts/Chart.tsx`: legend grid columns, legend cap of three lines,
  `.body` wrapper (`display: contents`, or a split in `table` mode), table markup and styles;
  remove `summary` prop, its padding branch and its draw hook.
- `charts/host.ts`: `plotHeightOf` constant (120).
- `routes/Host.module.css`, `routes/MyCharts.module.css`, `routes/PanelBoard.module.css`:
  `grid-auto-rows: 1fr` so rows have equal height; cards stretch.
- `routes/Fleet.tsx`: `table` instead of `summary`, smaller plot.
- `locales/en.json`, `locales/pt-BR.json`: `chart.col_name`.
- Tests: `host.test.ts` (height), a Chart test for the table rows if the neighbours test the legend.
- Docs: `docs/guide/ui.md` and its `pt-BR` twin, one short note.
