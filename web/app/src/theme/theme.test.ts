// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 108, US1: the look is a device preference, kept and applied as the theme, the bar and the
// background are; panel mode holds Instrument.
import { afterEach, describe, expect, it } from "vitest";
import { applyAppearance, holdLook, lookHasOwnBars, setAppearance, storedAppearance } from "./theme";

const root = document.documentElement;

afterEach(() => {
  localStorage.clear();
  for (const a of ["data-look", "data-theme", "data-bar", "data-grid"]) root.removeAttribute(a);
});

describe("the look", () => {
  it("is Instrument until a device chooses another", () => {
    expect(storedAppearance().look).toBe("instrument");
    applyAppearance();
    expect(root.getAttribute("data-look")).toBe("instrument");
  });

  it("is kept on this device and applied at once", () => {
    setAppearance("look", "glass-b");
    expect(localStorage.getItem("epiak.look")).toBe("glass-b");
    expect(root.getAttribute("data-look")).toBe("glass-b");
    expect(storedAppearance().look).toBe("glass-b");
  });

  it("forgets the key when the default comes back, and ignores a value it does not know", () => {
    setAppearance("look", "glass-a");
    setAppearance("look", "instrument");
    expect(localStorage.getItem("epiak.look")).toBeNull();
    localStorage.setItem("epiak.look", "neon");
    expect(storedAppearance().look).toBe("instrument");
  });

  it("does not touch the other choices", () => {
    setAppearance("bar", "solid");
    setAppearance("look", "glass-a");
    expect(storedAppearance()).toMatchObject({ bar: "solid", look: "glass-a", theme: "system", background: "plain" });
    expect(root.getAttribute("data-bar")).toBe("solid");
  });

  it("is held at Instrument while panel mode shows, and comes back after", () => {
    setAppearance("look", "glass-b");
    const release = holdLook("instrument");
    expect(root.getAttribute("data-look")).toBe("instrument");
    setAppearance("theme", "dark");
    expect(root.getAttribute("data-look")).toBe("instrument");
    release();
    expect(root.getAttribute("data-look")).toBe("glass-b");
  });

  it("decides the bars itself in the glass looks only", () => {
    expect(lookHasOwnBars("instrument")).toBe(false);
    expect(lookHasOwnBars("glass-a")).toBe(true);
    expect(lookHasOwnBars("glass-b")).toBe(true);
  });
});
