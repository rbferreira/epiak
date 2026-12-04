// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../api/client";
import type { HealthReportSettings } from "./healthreportModel";

const getMock = vi.fn();
const putMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  put: (...a: unknown[]) => putMock(...a),
}));

import HealthReport from "./HealthReport";

const baseSettings: HealthReportSettings = {
  report: {
    enabled: false,
    period: "weekly",
    time: "08:00",
    weekday: 1,
    month_day: 1,
    channel: "",
    exclude_hosts: [],
    exclude_labels: [],
    include_checkup: true,
  },
  checkup: {
    enabled: false,
    time: "08:00",
    channel: "",
  },
  version: 1,
};

afterEach(cleanup);

beforeEach(() => {
  getMock.mockReset();
  putMock.mockReset();
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/settings/health-report", element: <HealthReport /> }], { initialEntries: ["/settings/health-report"] });
  return render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("Settings › Health report version conflicts", () => {
  it("shows Conflict on version_conflict and retries with the reloaded version after Keep mine", async () => {
    let calls = 0;
    getMock.mockImplementation((path: string) => {
      if (path === "/settings/health-report") {
        return Promise.resolve(++calls === 1 ? baseSettings : { ...baseSettings, report: { ...baseSettings.report, time: "09:00" }, version: 2 });
      }
      if (path === "/channels") return Promise.resolve([]);
      return Promise.resolve({});
    });
    putMock
      .mockRejectedValueOnce(new ApiError(409, "version_conflict", "Changed meanwhile"))
      .mockResolvedValueOnce({ ...baseSettings, report: { ...baseSettings.report, enabled: true }, version: 3 });

    const user = userEvent.setup();
    mount();

    const toggle = await screen.findByRole("checkbox", { name: /health\.report_on/ });
    await user.click(toggle);
    await user.click(screen.getByRole("button", { name: "form.save" }));

    await waitFor(() => expect(screen.getByText("form.conflict_title")).toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: "form.conflict_overwrite" }));
    await user.click(screen.getByRole("button", { name: "form.save" }));

    await waitFor(() => expect(putMock).toHaveBeenLastCalledWith("/settings/health-report", expect.objectContaining({ version: 2 }), { ifMatch: 2 }));
  });
});
