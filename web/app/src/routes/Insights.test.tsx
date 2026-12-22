// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Report } from "./insights-data";

const getMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));

import Insights from "./Insights";

const zero = { value: 0, previous: null };
const emptyReport: Report = {
  range: {
    from: "2026-11-01T00:30:00Z",
    to: "2026-11-15T00:00:00Z",
    previous_from: null,
    clamped_from: "2026-11-01T00:30:00Z",
    granularity: "day",
    tz: "utc",
    filtered: false,
  },
  overview: {
    opened: zero,
    resolved: zero,
    open_now: 0,
    series: [],
    by_hour: [],
    by_weekday: [],
    by_weekday_hour: [],
    by_severity: [],
    top_objects: [],
    top_labels: [],
    noise: {
      impacts_joined: zero,
      unstable_changes: zero,
      unstable_incidents: zero,
      short_failures: zero,
      micro_outage_incidents: zero,
      maintenance_silenced: zero,
      messages_sent: zero,
    },
  },
  reliability: {
    recover: { mean_s: null, median_s: null, p90_s: null, count: 0, previous_mean_s: null },
    take: { mean_s: null, median_s: null, p90_s: null, count: 0, previous_mean_s: null },
    take_by_severity: [],
    between_failures: { mean_s: null, median_s: null, p90_s: null, count: 0, previous_mean_s: null },
    fix_did_not_hold: { value: null, previous: null, failed: 0, resolved: 0 },
    taken_share: { value: null, previous: null, taken: 0, notified: 0 },
    per_day: zero,
    trend: [],
  },
  by_object: [],
  label_keys: [],
};

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

beforeEach(() => {
  getMock.mockReset();
  getMock.mockImplementation((path: string) => {
    if (path === "/me") return Promise.resolve({ id: 1, username: "admin", role: "admin", kind: "user", utc: true, must_change_password: false, disabled: false, version: 1 });
    if (path.startsWith("/insights?")) return Promise.resolve(emptyReport);
    if (path === "/overview") return Promise.resolve({ objects: [], counts: {}, incidents: [] });
    if (path === "/me/views") return Promise.resolve([]);
    return Promise.resolve({});
  });
});

describe("Insights UTC clamped date", () => {
  it("formats the clamped start date in the screen's time zone when UTC is selected", async () => {
    const spy = vi.spyOn(Date.prototype, "toLocaleDateString");
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={["/insights"]}>
          <Insights />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    await waitFor(() => {
      expect(screen.getByText("insights.clamped")).toBeInTheDocument();
      expect(spy.mock.calls.some(([, opts]) => (opts as Intl.DateTimeFormatOptions | undefined)?.timeZone === "UTC")).toBe(true);
    });
  });
});

describe("Insights search", () => {
  it("asks the server for the report once, when the typing stops, not at every key", async () => {
    const user = userEvent.setup();
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={["/insights"]}>
          <Insights />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    await user.type(await screen.findByRole("searchbox", { name: "overview.search" }), "database");
    await waitFor(() => expect(getMock.mock.calls.some((c) => String(c[0]).includes("search=database"))).toBe(true));
    expect(getMock.mock.calls.filter((c) => String(c[0]).includes("search="))).toHaveLength(1);
  });
});
