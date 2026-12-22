// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The fonts ship with Epiak, never from another host (ADR-0014): Latin first, through unicode-range.
import "@fontsource/ibm-plex-sans/400.css";
import "@fontsource/ibm-plex-sans/500.css";
import "@fontsource/ibm-plex-sans/600.css";
import "@fontsource/ibm-plex-mono/400.css";
import "@fontsource/ibm-plex-mono/500.css";
import "@fontsource/ibm-plex-mono/600.css";
import "./theme/tokens.css";
import "./theme/interaction.css";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { initI18n, pickLanguage } from "./i18n";
import { applyAppearance } from "./theme/theme";
import { registerServiceWorker } from "./pwa/register";

// No inline script is allowed by the CSP, so the theme is applied here, before the first render.
applyAppearance();
registerServiceWorker();

const root = document.getElementById("root");
if (root) {
  // The browser's language until the user's own is known (FR-031).
  void initI18n(pickLanguage(undefined, navigator.languages))
    .then(() => {
      createRoot(root).render(
        <StrictMode>
          <App />
        </StrictMode>,
      );
    })
    .catch(() => {
      // The text of the interface did not load (a stale page after an upgrade, a flaky network): no
      // catalog to say it with, so it is said in both languages, plainly, instead of a blank page.
      root.textContent = "Epiak could not load its text. Reload the page. / O Epiak não conseguiu carregar os textos. Recarregue a página.";
    });
}
