// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
}));

import { HostTraffic } from "./HostTraffic";

afterEach(cleanup);

function mount(admin: boolean) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={qc}>
      <HostTraffic name="web1" admin={admin} />
    </QueryClientProvider>,
  );
}

describe("HostTraffic", () => {
  it("says once what a dependency does, and per host the service its port usually is", async () => {
    getMock.mockResolvedValue([
      { target: "nas2", ports: [2049, 111], connections: 4 },
      { target: "pve1", ports: [7777], connections: 1 },
    ]);
    mount(true);
    expect(await screen.findByText("host.traffic_title")).toBeTruthy();
    expect(screen.getAllByText("host.traffic_intro")).toHaveLength(1);
    expect(screen.getByText("host.traffic_uses")).toBeTruthy();
    expect(screen.getByText("host.traffic_port")).toBeTruthy();
    expect(screen.getByText("host.traffic_connects")).toBeTruthy();
    expect(screen.getByText("host.traffic_port_unknown")).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "host.traffic_add_label" })).toHaveLength(2);
  });
  it("shows a reader the suggestions without the buttons", async () => {
    getMock.mockResolvedValue([{ target: "nas2", ports: [2049], connections: 1 }]);
    mount(false);
    expect(await screen.findByText("host.traffic_uses")).toBeTruthy();
    expect(screen.queryByRole("button")).toBeNull();
  });
});
