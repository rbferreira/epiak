// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

vi.mock("./i18n", () => ({ initI18n: () => Promise.reject(new Error("the catalog chunk is gone")), pickLanguage: () => "en" }));
vi.mock("./App", () => ({ App: () => <p>app</p> }));
vi.mock("./pwa/register", () => ({ registerServiceWorker: () => undefined }));

describe("the entry", () => {
  it("says to reload, instead of a blank page, when the text of the interface does not load", async () => {
    document.body.innerHTML = '<div id="root"></div>';
    await import("./main");
    await waitFor(() => expect(document.getElementById("root")?.textContent).toContain("Reload the page"));
  });
});
