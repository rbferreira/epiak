# Implementation Plan: Availability report by label

**Branch**: `023-sla-by-label` | **Date**: 2026-11-13 | **Spec**: [spec.md](spec.md)

## Summary

The overview already sends every host with its labels, and the report already requests one host
at a time. The label choice is therefore resolved in the browser: the report's object picker gets
a Labels group, the chosen labels become chips and repeated `label` parameters in the URL, and
the set of hosts is computed by a pure function that the unit tests cover. No Go change.

## Technical Context

- **Data**: `OverviewRow.labels` (`web/app/src/routes/overview-data.ts`), loaded by the page
  already (`["overview"]` query).
- **Logic**: `web/app/src/routes/availability-data.ts` gains `readLabels`, `withLabels`,
  `choiceBase`, `labelled` and `reportObjects`.
- **Screen**: `web/app/src/routes/Availability.tsx`: the picker's Labels group, the chips, the
  URL, the print heading. `useSearchParams` as the Hosts screen uses it.
- **Chip**: `LabelChip` (spec 021) with `withKey`; its remove control is a sibling button.
- **Catalogs**: `web/app/src/locales/{en,pt-BR}.json`, flat keys under `availability.`.
- **Guide**: `docs/guide/ui.md` and `docs/guide/pt-BR/ui.md`, the Availability section.

## Constitution Check

| Principle | How this plan meets it |
|---|---|
| II. Light | No request and no query added; the labels are already in the page's data |
| III. API first | No API change; nothing to configure, so no screen is owed |
| VIII. Written first | This spec, plan and tasks before the code |
| IX. Global | Every text in both catalogs; the guide in both languages |

## Decisions

- **Union**, not intersection (spec assumption 1).
- **Browser resolution**, not a `label=` parameter on `GET /availability` (spec assumption 2):
  the cost is nothing extra and the API keeps its contract.
- **The base of a choice** (`choiceBase`): the ticked objects, or, while no label is chosen, every
  host up to the automatic limit. While a label is chosen and nothing was ticked, the base is
  empty, so the first label does not sit on top of "every host" (spec assumption 4).

## Project Structure

```text
specs/023-sla-by-label/spec.md, plan.md, tasks.md
web/app/src/routes/availability-data.ts           # the label logic (pure)
web/app/src/routes/availability-data.test.ts      # its unit tests
web/app/src/routes/Availability.tsx               # picker group, chips, URL, print heading
web/app/src/routes/Availability.module.css        # chip row, label group
web/app/src/locales/en.json, pt-BR.json           # the new texts
docs/guide/ui.md, docs/guide/pt-BR/ui.md          # the Availability section
```

## Revision 2026-11-14

`availability-data.ts` gains `labelKeys` (labels grouped by key with host counts) and `chosenIn`
(the badge); `labelled`, `choiceBase`, `reportObjects` and the URL functions are untouched. In
`Availability.tsx` a `LabelFilter` (Radix dropdown with checkbox items) per key replaces the
objects list's Labels group; the default base is every host with no cap. CSS: two toolbar rows,
the outage bar column widened. Catalogs: `availability.period/covers/labels_clear/labels_none`
added, `availability.labels` removed, `labels_hint` and `none_chosen` reworded.
