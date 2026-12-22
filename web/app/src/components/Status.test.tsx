// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { SeverityBadge, severityTone, StateBadge } from "./Status";

afterEach(cleanup);

function badgeOf(text: string): HTMLElement {
  const outer = screen.getByText(text).parentElement;
  if (!outer) throw new Error(`missing severity mark for ${text}`);
  return outer;
}

describe("severityTone", () => {
  it("maps open severities to their mark tones and leaves info or unknown plain", () => {
    expect(severityTone("critical")).toBe("critical");
    expect(severityTone("high")).toBe("high");
    expect(severityTone("medium")).toBe("medium");
    expect(severityTone("low")).toBe("low");
    expect(severityTone("info")).toBe("plain");
    expect(severityTone("other")).toBe("plain");
  });
});

describe("SeverityBadge", () => {
  it("uses severity tone and upper only for open critical and high severities", () => {
    render(
      <>
        <SeverityBadge severity="critical" />
        <SeverityBadge severity="high" />
        <SeverityBadge severity="medium" />
        <SeverityBadge severity="low" />
        <SeverityBadge severity="info" />
      </>,
    );
    const crit = badgeOf("Severity.critical");
    expect(crit).toHaveAttribute("data-tone", "critical");
    expect(crit).toHaveAttribute("data-severity", "critical");
    expect(crit).toHaveAttribute("data-upper", "");
    expect(crit).not.toHaveAttribute("data-resolved");

    const high = badgeOf("Severity.high");
    expect(high).toHaveAttribute("data-tone", "high");
    expect(high).toHaveAttribute("data-severity", "high");
    expect(high).toHaveAttribute("data-upper", "");

    const med = badgeOf("Severity.medium");
    expect(med).toHaveAttribute("data-tone", "medium");
    expect(med).toHaveAttribute("data-severity", "medium");
    expect(med).not.toHaveAttribute("data-upper");

    const low = badgeOf("Severity.low");
    expect(low).toHaveAttribute("data-tone", "low");
    expect(low).toHaveAttribute("data-severity", "low");
    expect(low).not.toHaveAttribute("data-upper");

    const info = badgeOf("Severity.info");
    expect(info).toHaveAttribute("data-tone", "plain");
    expect(info).toHaveAttribute("data-severity", "info");
    expect(info).not.toHaveAttribute("data-upper");
  });

  it("renders a resolved severity as a plain mark in sentence case", () => {
    render(
      <>
        <SeverityBadge severity="critical" resolved />
        <SeverityBadge severity="high" resolved />
      </>,
    );
    const crit = badgeOf("Severity.critical");
    expect(crit).toHaveAttribute("data-tone", "plain");
    expect(crit).toHaveAttribute("data-severity", "critical");
    expect(crit).toHaveAttribute("data-resolved", "");
    expect(crit).not.toHaveAttribute("data-upper");

    const high = badgeOf("Severity.high");
    expect(high).toHaveAttribute("data-tone", "plain");
    expect(high).toHaveAttribute("data-severity", "high");
    expect(high).toHaveAttribute("data-resolved", "");
    expect(high).not.toHaveAttribute("data-upper");
  });
});

describe("StateBadge of a machine that left", () => {
  it("says it was shut down when the row says so, with no host to ask", () => {
    render(<StateBadge state="restarting" kind="poweroff" />);
    expect(screen.getByText(/shut_down/)).toBeInTheDocument();
    expect(screen.queryByText(/state\.restarting/)).toBeNull();
  });

  it("says restarting for a machine that comes back, and when it does not know how it left", () => {
    render(
      <>
        <StateBadge state="restarting" kind="reboot" />
        <StateBadge state="restarting" />
      </>,
    );
    expect(screen.getAllByText(/state\.restarting/)).toHaveLength(2);
  });
});
