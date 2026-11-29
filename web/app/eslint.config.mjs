// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import js from "@eslint/js";
import { defineConfig } from "eslint/config";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";
import tseslint from "typescript-eslint";
import epiak from "./scripts/eslint-epiak.mjs";

export default defineConfig(
  { ignores: ["dist", "node_modules", "playwright-report", "test-results"] },
  js.configs.recommended,
  tseslint.configs.strict,
  {
    files: ["src/**/*.{ts,tsx}"],
    languageOptions: { globals: globals.browser },
    plugins: { "react-hooks": reactHooks, epiak },
    rules: {
      "react-hooks/rules-of-hooks": "error",
      "react-hooks/exhaustive-deps": "error",
      "epiak/no-visible-literal": "error",
    },
  },
  {
    files: ["src/**/*.test.{ts,tsx}"],
    rules: { "epiak/no-visible-literal": "off" },
  },
  {
    files: ["scripts/**/*.mjs", "e2e/**/*.ts", "*.config.{ts,mjs}"],
    languageOptions: { globals: globals.node },
  },
  {
    // The service worker runs in its own scope; the build fills in __EPIAK_SHELL__ (spec 039).
    files: ["public/sw.js"],
    languageOptions: { globals: { ...globals.serviceworker, __EPIAK_SHELL__: "readonly" } },
  },
);
