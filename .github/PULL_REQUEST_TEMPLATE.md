<!-- One topic per pull request. Describe the change in plain words; the title is an imperative
     sentence, like the history's ("Add a retry to the off-site copy"). -->

## What this changes and why

## How it was checked

<!-- The tests you added or changed, and what you ran by hand. "CI is green" does not say what
     proves the behavior. -->

## Checklist

- [ ] A spec under `specs/` covers this, or it is a fix that needs none (see CONTRIBUTING.md).
- [ ] Every new file starts with the license header (`make headers`).
- [ ] Every user-facing string is in both `en.json` and `pt-BR.json` (`npm run check`).
- [ ] Every new API write has a screen that uses it.
- [ ] The guide under `docs/guide/` says what changed, and `CHANGELOG.md` has a line under Unreleased if users will notice.
- [ ] No passwords, tokens, private addresses or machine names in code, tests, docs or screenshots.
- [ ] The commits carry no `Co-authored-by` or tool-generated trailers.

Closes #
