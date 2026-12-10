# Images of the README

The pictures used by the [README](../../README.md) and [README.pt-BR.md](../../README.pt-BR.md).
`banner.svg` is drawn by hand. The `.png` files are screenshots of `epiak demo` (see
[the demo guide](../guide/demo.md)); the demo's data is generated, so nothing private is in them.

## How to capture

1. Build with a release version, so the host page says "version v0.1.0" and not "dev"
   (`make release VERSION=v0.1.0 REVISION=<sha>`, with the UI built into `internal/webui/dist`). Then
   `./epiak demo --months 3` and sign in with the password it prints. The same seed gives the same
   history, so a screenshot can be taken again. Starting takes a few minutes; capture about 90 seconds
   after it is up, so every check has run and the demo's late incident (the silent agent on `nas1`)
   has opened: the alert count must be the same in every picture.
2. Desktop: a 1440 x 900 window, device scale factor 1.5 (it keeps each file under about 500 KB without a
   PNG optimiser), the page captured whole, or cut at the end of a row of cards where it is very tall
   (`host.png`). Phone: 390 wide, 844 high, the window only, device scale factor 1.5.
3. Light theme unless said otherwise (Settings > My settings > Appearance). Where the table says
   "also dark", a dark one can be taken too (`<name>-dark.png`), but the README uses only the light
   ones: keep the dark ones out of `docs/images/`, so every file there is referenced.
4. Nothing hovered, no tooltip open, no toast on screen, the language set to English.
5. PNG, no larger than about 500 KB each (run `oxipng` or similar when it is installed). Do not
   crop the interface's own frame. Wait for the animations to end before each capture (the e2e
   helper `web/app/e2e/settle.ts` shows how).

## What to capture

Only the first screen of the overview stays in the READMEs; every other screen, in light and dark,
is on the landing page (https://epiak-project.rafalab.dev/#screens, repository
`rbferreira/epiak-site`).

| File | Route and state | What must be visible |
|---|---|---|
| `overview.png` | `/`, light, English, the first screen only (1440 x 900 at device scale factor 1.25, about 460 KB) | The object list with several hosts and checks, at least one open incident in colour (everything else grey), the summary at the top, the generated-data line. |
