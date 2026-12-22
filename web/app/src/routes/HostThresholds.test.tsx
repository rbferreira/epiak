// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../api/client";

const getMock = vi.fn();
const putMock = vi.fn();
const delMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  put: (...a: unknown[]) => putMock(...a),
  del: (...a: unknown[]) => delMock(...a),
}));

import { HostThresholds } from "./HostThresholds";

const threshold = {
  id: 5,
  package: "linux",
  name: "cpu",
  op: ">",
  unit: "percent",
  value: 90,
  for_s: 300,
  severity: "high",
  enabled: true,
  version: 1,
};

afterEach(cleanup);

beforeEach(() => {
  getMock.mockReset();
  putMock.mockReset();
  delMock.mockReset();
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <HostThresholds host="web1" pkg="linux" admin />
    </QueryClientProvider>,
  );
}

describe("HostThresholds version conflicts", () => {
  it("shows Conflict when Back to package hits a version_conflict and retries with the reloaded version", async () => {
    let overrideCalls = 0;
    getMock.mockImplementation((path: string) => {
      if (path === "/thresholds") return Promise.resolve([threshold]);
      if (path === "/thresholds/5/hosts/web1") {
        return Promise.resolve(
          ++overrideCalls === 1
            ? { threshold_id: 5, own: true, value: 85, for_s: 300, enabled: true, version: 1 }
            : { threshold_id: 5, own: true, value: 80, for_s: 300, enabled: true, version: 2 },
        );
      }
      return Promise.resolve({});
    });
    delMock.mockRejectedValueOnce(new ApiError(409, "version_conflict", "Changed meanwhile")).mockResolvedValueOnce(undefined);

    const user = userEvent.setup();
    mount();

    await user.click(await screen.findByRole("button", { name: "hostthresholds.change" }));
    await user.click(screen.getByRole("button", { name: "hostthresholds.back_to_package" }));

    await waitFor(() => expect(screen.getByText("form.conflict_title")).toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: "form.conflict_overwrite" }));
    await user.click(screen.getByRole("button", { name: "hostthresholds.back_to_package" }));

    await waitFor(() => expect(delMock).toHaveBeenLastCalledWith("/thresholds/5/hosts/web1", { ifMatch: 2 }));
  });

  it("shows Conflict when Save hits a version_conflict and loads theirs on Reload", async () => {
    let overrideCalls = 0;
    getMock.mockImplementation((path: string) => {
      if (path === "/thresholds") return Promise.resolve([threshold]);
      if (path === "/thresholds/5/hosts/web1") {
        return Promise.resolve(
          ++overrideCalls === 1
            ? { threshold_id: 5, own: true, value: 85, for_s: 300, enabled: true, version: 1 }
            : { threshold_id: 5, own: true, value: 75, for_s: 300, enabled: true, version: 2 },
        );
      }
      return Promise.resolve({});
    });
    putMock.mockRejectedValueOnce(new ApiError(409, "version_conflict", "Changed meanwhile"));

    const user = userEvent.setup();
    mount();

    await user.click(await screen.findByRole("button", { name: "hostthresholds.change" }));
    const val = screen.getByLabelText("hostthresholds.value");
    await user.clear(val);
    await user.type(val, "95");
    await user.click(screen.getByRole("button", { name: "form.save" }));

    await waitFor(() => expect(screen.getByText("form.conflict_title")).toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: "form.conflict_reload" }));
    await waitFor(() => expect(val).toHaveValue(75));
  });
});

describe("HostThresholds while the host's own value is not known", () => {
  it("says it is loading, never the package's value as if it were the host's", () => {
    getMock.mockImplementation((path: string) => (path === "/thresholds" ? Promise.resolve([threshold]) : new Promise(() => {})));
    mount();
    return waitFor(() => {
      expect(screen.getByText("common.loading")).toBeInTheDocument();
      expect(screen.queryByText("hostthresholds.package")).toBeNull();
      expect(screen.queryByText("> 90%")).toBeNull();
    });
  });

  it("says it could not load when the request fails, and shows no value", async () => {
    getMock.mockImplementation((path: string) =>
      path === "/thresholds" ? Promise.resolve([threshold]) : Promise.reject(new ApiError(500, "internal", "boom")),
    );
    mount();
    expect(await screen.findByText("common.load_failed")).toBeInTheDocument();
    expect(screen.queryByText("hostthresholds.package")).toBeNull();
  });
});
