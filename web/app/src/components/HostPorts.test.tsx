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

import { HostPorts } from "./HostPorts";

afterEach(() => {
  cleanup();
  getMock.mockReset();
});

const show = () =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <HostPorts host="web1" operator={false} />
    </QueryClientProvider>,
  );

describe("the ports of a host", () => {
  it("says it could not read them, which is not the silence of a host that never reported", async () => {
    getMock.mockRejectedValue(new Error("down"));
    show();
    expect(await screen.findByRole("alert")).toHaveTextContent("common.load_failed");
  });

  it("draws nothing for a host that never reported", async () => {
    getMock.mockResolvedValue({ has_report: false, firewall: null, ports: [] });
    const { container } = show();
    await vi.waitFor(() => expect(getMock).toHaveBeenCalled());
    expect(container).toBeEmptyDOMElement();
  });
});
