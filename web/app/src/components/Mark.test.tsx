// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { capitalizeFirst, Mark } from "./Mark";

afterEach(cleanup);

function markOf(text: string): HTMLElement {
  const outer = screen.getByText(text).parentElement;
  if (!outer) throw new Error(`missing outer mark for ${text}`);
  return outer;
}

describe("Mark", () => {
  it("defaults to the plain tone with no dot and wraps text inside an inner span", () => {
    render(<Mark>Incident report</Mark>);
    const inner = screen.getByText("Incident report");
    const el = markOf("Incident report");
    expect(inner.tagName).toBe("SPAN");
    expect(el.tagName).toBe("SPAN");
    expect(el).toHaveAttribute("data-tone", "plain");
    expect(el).not.toHaveAttribute("data-upper");
    expect(el.querySelector('[aria-hidden="true"]')).toBeNull();
  });

  it("capitalises the first letter of string children and leaves non-strings untouched", () => {
    render(
      <>
        <Mark tone="medium">médio</Mark>
        <Mark>água</Mark>
        <Mark mono>3 points</Mark>
        <Mark mono>{4}</Mark>
        <Mark>
          <em>raw</em>
        </Mark>
      </>,
    );
    expect(markOf("Médio")).toHaveAttribute("data-tone", "medium");
    expect(markOf("Água")).toHaveAttribute("data-tone", "plain");
    expect(markOf("3 points")).toHaveAttribute("data-tone", "plain");
    expect(markOf("4")).toHaveAttribute("data-tone", "plain");
    expect(screen.getByText("raw").tagName).toBe("EM");
  });

  it("capitalises in the interface's language, not the browser's", () => {
    expect(capitalizeFirst("info", "en")).toBe("Info");
    expect(capitalizeFirst("info", "tr")).toBe("İnfo"); // what a Turkish locale would write: never passed for English
    expect(capitalizeFirst("médio", "pt-BR")).toBe("Médio");
  });

  it("keeps a name exactly as given when verbatim", () => {
    render(<Mark verbatim>admin · 09:38</Mark>);
    expect(screen.getByText("admin · 09:38")).toBeInTheDocument();
  });

  it("sets data-tone from the tone prop and marks upper when asked", () => {
    render(
      <>
        <Mark tone="critical" upper>
          critical
        </Mark>
        <Mark tone="s6">Resolution</Mark>
      </>,
    );
    const crit = markOf("Critical");
    expect(crit).toHaveAttribute("data-tone", "critical");
    expect(crit).toHaveAttribute("data-upper", "");
    const res = markOf("Resolution");
    expect(res).toHaveAttribute("data-tone", "s6");
    expect(res).not.toHaveAttribute("data-upper");
  });

  it("renders the dot hidden from assistive technology, and pulses when asked", () => {
    render(
      <>
        <Mark tone="medium" dot>
          draft
        </Mark>
        <Mark tone="high" pulse>
          nobody yet
        </Mark>
      </>,
    );
    const draft = markOf("Draft");
    const draftDot = draft.querySelector('[aria-hidden="true"]');
    expect(draftDot).not.toBeNull();
    expect(draftDot?.tagName).toBe("SPAN");
    expect(draft.firstChild).toBe(draftDot);
    expect(draftDot).not.toHaveAttribute("data-pulse");

    const nobody = markOf("Nobody yet");
    const pulseDot = nobody.querySelector('[aria-hidden="true"]');
    expect(pulseDot).not.toBeNull();
    expect(pulseDot?.tagName).toBe("SPAN");
    expect(nobody.firstChild).toBe(pulseDot);
    expect(pulseDot).toHaveAttribute("data-pulse", "");
  });

  it("passes other attributes through and keeps placement className", () => {
    render(
      <Mark tone="high" mono className="place" title="Full explanation" aria-label="Accessible label" data-severity="high" data-kind="note">
        3 points
      </Mark>,
    );
    const el = markOf("3 points");
    expect(el).toHaveAttribute("data-tone", "high");
    expect(el).toHaveAttribute("title", "Full explanation");
    expect(el).toHaveAttribute("aria-label", "Accessible label");
    expect(el).toHaveAttribute("data-severity", "high");
    expect(el).toHaveAttribute("data-kind", "note");
    expect(el).toHaveClass("place");
  });
});
