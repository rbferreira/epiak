// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { Page } from "@playwright/test";

// settle waits for the finite animations and transitions of the page to end (spec 085): a menu or
// a dialog that is still arriving, a row that is still fading in, the ink of a button under the
// pointer. axe reads a colour while it blends and a measurement catches a box while it moves;
// after settle they read what a person sees. A loop that never ends (the pulse of an alert nobody
// took, the busy line of a button that waits) is left alone.
export async function settle(page: Page): Promise<void> {
  await page.evaluate(
    "Promise.all(document.getAnimations().filter((a) => a.effect && a.effect.getComputedTiming().endTime !== Infinity).map((a) => a.finished.catch(() => undefined)))",
  );
}
