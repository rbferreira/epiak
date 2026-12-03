// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render } from "@testing-library/react";
import type { ReactElement } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { When } from "./When";

afterEach(cleanup);

function mount(ui: ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}

describe("When", () => {
  const now = Date.parse("2026-12-03T08:16:00Z");

  it("renders relative time in a <time dateTime> with full date and zone in title, and no date line by default", () => {
    const at = "2026-12-03T07:37:45Z";
    const { container } = mount(<When at={at} now={now} timeZone="UTC" lang="pt-BR" />);
    const time = container.querySelector("time");
    expect(time).not.toBeNull();
    expect(time).toHaveAttribute("dateTime", at);
    expect(time?.getAttribute("title")).toMatch(/2026.*07:37:45.*UTC/);
    const spans = time?.querySelectorAll("span") ?? [];
    expect(spans).toHaveLength(1);
    expect(spans[0]?.textContent).toMatch(/há 38 min/i);
  });

  it("renders the short date without seconds or current year when since is set", () => {
    const at = "2026-12-03T07:37:45Z";
    const { container } = mount(<When at={at} now={now} since timeZone="UTC" lang="pt-BR" />);
    const spans = container.querySelectorAll("time > span");
    expect(spans).toHaveLength(2);
    expect(spans[0]?.textContent).toMatch(/há 38 min/i);
    expect(spans[1]?.textContent).toBe("03/12 07:37");
    expect(spans[1]?.textContent).not.toMatch(/:\d\d:\d\d/);
    expect(spans[1]?.textContent).not.toContain("2026");
  });

  it("shows the instant to the second, with the zone, when exact is set", () => {
    const { container } = mount(<When at="2026-12-03T07:37:45Z" now={now} exact timeZone="UTC" lang="pt-BR" />);
    const spans = container.querySelectorAll("time span");
    expect(spans).toHaveLength(2);
    expect(spans[1]?.textContent).toBe("03/12 07:37:45 UTC");
  });

  it("includes the year only when the instant is in a different calendar year, and formats future instants", () => {
    const future = "2029-03-07T08:15:54Z";
    const { container } = mount(<When at={future} now={now} since timeZone="UTC" lang="pt-BR" />);
    const spans = container.querySelectorAll("time > span");
    expect(spans).toHaveLength(2);
    expect(spans[0]?.textContent).toMatch(/em 2 anos|em 2 a/i);
    expect(spans[1]?.textContent).toBe("07/03/2029 08:15");
    expect(spans[1]?.textContent).not.toMatch(/:\d\d:\d\d/);
  });

  it("supports a primary duration override over the short date and inline layout", () => {
    const at = "2026-12-02T03:45:19Z";
    const { container } = mount(<When at={at} now={now} primary="durou 17 min" since inline timeZone="UTC" lang="pt-BR" />);
    const time = container.querySelector("time");
    const spans = container.querySelectorAll("time > span");
    expect(time).toHaveAttribute("dateTime", at);
    expect(spans).toHaveLength(2);
    expect(spans[0]?.textContent).toBe("durou 17 min");
    expect(spans[1]?.textContent).toBe("02/12 03:45");
  });
});
