// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import "@testing-library/jest-dom/vitest";

// jsdom has no matchMedia; uPlot asks for it when it loads.
if (!window.matchMedia) {
  window.matchMedia = (query: string) =>
    ({
      matches: false,
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    }) as MediaQueryList;
}
