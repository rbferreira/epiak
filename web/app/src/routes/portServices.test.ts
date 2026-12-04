// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import en from "../locales/en.json";
import pt from "../locales/pt-BR.json";
import { knownPorts, usualPort } from "./portServices";

describe("portServices", () => {
  it("names the busiest port whose service is known", () => {
    expect(usualPort([7777, 2049, 111])).toBe(2049);
    expect(usualPort([7777])).toBeUndefined();
  });
  it("has a name and a sentence for every known port, in both languages", () => {
    for (const cat of [en, pt] as Record<string, string>[]) {
      for (const p of knownPorts) {
        expect(cat[`port.${p}.name`], `port.${p}.name`).toBeTruthy();
        expect(cat[`port.${p}.what`], `port.${p}.what`).toBeTruthy();
      }
    }
  });
});
