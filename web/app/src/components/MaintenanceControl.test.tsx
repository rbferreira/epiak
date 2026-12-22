// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { forgetServerDate, noteServerDate } from "../api/clock";

const getMock = vi.fn();
const postMock = vi.fn();
const patchMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  post: (...a: unknown[]) => postMock(...a),
  patch: (...a: unknown[]) => patchMock(...a),
}));

import { MaintenanceControl } from "./MaintenanceControl";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  forgetServerDate();
  getMock.mockImplementation((path: string) =>
    Promise.resolve(path === "/me" ? { username: "u", role: "operator", kind: "user" } : []),
  );
  postMock.mockResolvedValue({});
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  forgetServerDate();
  getMock.mockReset();
  postMock.mockReset();
  patchMock.mockReset();
});

describe("Put in maintenance", () => {
  it("stamps the window with the server's clock, not the browser's", async () => {
    const browser = Date.parse("2026-12-21T10:00:00Z");
    vi.setSystemTime(browser);
    noteServerDate("Mon, 21 Dec 2026 10:08:00 GMT", browser); // the browser is 8 min behind
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MaintenanceControl object="host:web1" name="web1" state="up" />
      </QueryClientProvider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: "maintenance.put" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "maintenance.put" }));
    await vi.waitFor(() => expect(postMock).toHaveBeenCalled());
    const body = postMock.mock.calls[0]?.[1] as { starts_at: string; ends_at: string };
    expect(body.starts_at).toBe("2026-12-21T10:08:00.000Z");
    expect(body.ends_at).toBe("2026-12-21T11:08:00.000Z");
  });

  it("announces a refusal of the server as an alert", async () => {
    postMock.mockRejectedValue(new Error("down"));
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MaintenanceControl object="host:web1" name="web1" state="up" />
      </QueryClientProvider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: "maintenance.put" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "maintenance.put" }));
    expect(await within(dialog).findByRole("alert")).toBeInTheDocument();
  });

  it("hands the focus to Put in maintenance when the window it ended is gone", async () => {
    let windows: unknown[] = [{ id: 1, object: "host:web1", version: 1, kind: "once", starts_at: "2026-12-21T09:00:00Z", ends_at: null, note: "", active_now: true }];
    getMock.mockImplementation((path: string) => Promise.resolve(path === "/me" ? { username: "u", role: "operator", kind: "user" } : path === "/maintenance" ? windows : []));
    patchMock.mockImplementation(() => {
      windows = [];
      return Promise.resolve({});
    });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MaintenanceControl object="host:web1" name="web1" state="up" />
      </QueryClientProvider>,
    );
    const end = await screen.findByRole("button", { name: "maintenance.end" });
    end.focus();
    fireEvent.click(end);
    await vi.waitFor(() => expect(screen.getByRole("button", { name: "maintenance.put" })).toHaveFocus());
  });

  it("says at the end field what is wrong with it, and sends on Enter", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <MaintenanceControl object="host:web1" name="web1" state="up" />
      </QueryClientProvider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: "maintenance.put" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("radio", { name: "maintenance.quick_custom" }));
    fireEvent.submit(within(dialog).getByLabelText("maintenance.note").closest("form") as HTMLFormElement); // what Enter in a field does
    const end = within(dialog).getByLabelText("maintenance.ends_at");
    expect(end).toBeInvalid();
    expect(end).toHaveAccessibleDescription("maintenance.problem_no_end");
    expect(postMock).not.toHaveBeenCalled();
  });
});
