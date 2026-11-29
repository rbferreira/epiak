// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { defineConfig, devices } from "@playwright/test";

// Browser tests run against a real Epiak with the UI built in (research R14). EPIAK_URL points
// at it; the server's certificate is self-signed in tests.
export default defineConfig({
  testDir: "e2e",
  timeout: 60_000,
  retries: 0,
  reporter: [["list"]],
  use: {
    baseURL: process.env.EPIAK_URL ?? "https://127.0.0.1:8443",
    ignoreHTTPSErrors: true,
    screenshot: "only-on-failure",
  },
  projects: [
    { name: "desktop", use: { ...devices["Desktop Chrome"] } },
    { name: "phone", use: { ...devices["Pixel 7"] } },
  ],
});
