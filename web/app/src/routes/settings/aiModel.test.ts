// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { capBody, capFill, providerBody, switchState, totals, type Feature, type Provider } from "./aiModel";

const provider: Provider = { kind: "ollama", base_url: "http://localhost:11434/v1", model: "llama3.2", key_set: false, version: 1 };
const off: Feature = { feature: "probable_cause", enabled: false, model: "", raw_metrics: false, version: 1 };

describe("switchState", () => {
  it("needs a provider, then the preview, before switching on", () => {
    expect(switchState(null, off, true)).toBe("no_provider");
    expect(switchState(provider, off, false)).toBe("needs_preview");
    expect(switchState(provider, off, true)).toBe("ready");
  });
  it("always lets a feature that is on be switched off", () => {
    expect(switchState(null, { ...off, enabled: true }, false)).toBe("ready");
  });
});

describe("totals", () => {
  it("adds a month of usage", () => {
    const t = totals([
      { feature: "probable_cause", calls: 3, failed: 1, skipped: 2, tokens_in: 300, tokens_out: 60 },
      { feature: "test", calls: 1, failed: 0, skipped: 0, tokens_in: 10, tokens_out: 1 },
    ]);
    expect(t).toEqual({ feature: "total", calls: 4, failed: 1, skipped: 2, tokens_in: 310, tokens_out: 61 });
  });
});

describe("providerBody", () => {
  it("sends the key only when typed or removed, and an empty one when the kind changes to Ollama", () => {
    expect(providerBody({ kind: "openai", base_url: " https://x/v1 ", model: "m" })).toEqual({ kind: "openai", base_url: "https://x/v1", model: "m" });
    expect(providerBody({ kind: "openai", base_url: "https://x", model: "m", key: "" }).key).toBe("");
    expect(providerBody({ kind: "ollama", base_url: "http://h", model: "m", key: "k" }, "openai").key).toBe("");
    // already local, or new: the stored key is not touched
    expect(providerBody({ kind: "ollama", base_url: "http://h", model: "m" }, "ollama")).not.toHaveProperty("key");
    expect(providerBody({ kind: "ollama", base_url: "http://h", model: "m" })).not.toHaveProperty("key");
  });
});

describe("cap", () => {
  it("fills the meter up to the cap and no further", () => {
    expect(capFill({ monthly_tokens: 0, percent: 0 })).toBe(0);
    expect(capFill({ monthly_tokens: 1000, percent: 42 })).toBe(42);
    expect(capFill({ monthly_tokens: 1000, percent: 130 })).toBe(100);
  });
  it("sends an empty, negative or fractional field as a whole number, none being 0", () => {
    expect(capBody(null)).toEqual({ monthly_tokens: 0 });
    expect(capBody(-5)).toEqual({ monthly_tokens: 0 });
    expect(capBody(1500.9)).toEqual({ monthly_tokens: 1500 });
  });
});
