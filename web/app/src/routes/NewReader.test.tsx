// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactElement } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../api/client";

const postMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  post: (...a: unknown[]) => postMock(...a),
}));

import NewCluster from "./NewCluster";
import NewCoolify from "./NewCoolify";

afterEach(cleanup);

beforeEach(() => {
  postMock.mockReset();
});

function mount(element: ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>{element}</MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("NewCluster and NewCoolify shared NewReader", () => {
  it("tests, confirms TLS fingerprint, and creates a Proxmox cluster with token_id", async () => {
    postMock
      .mockRejectedValueOnce(new ApiError(409, "tls_unknown", "Unknown cert", { fingerprint: "AA:BB:CC" }))
      .mockResolvedValueOnce({ version: "8.2", nodes: 1, guests: 2, storages: 1, would_add: ["pve1"], would_adopt: [] })
      .mockResolvedValueOnce({});

    const user = userEvent.setup();
    mount(<NewCluster />);

    await user.type(screen.getByLabelText("newcluster.name"), "pve1");
    await user.type(screen.getByLabelText("newcluster.url"), "192.0.2.10");
    await user.type(screen.getByLabelText("newcluster.secret"), "secret-value");
    expect(screen.getByLabelText("newcluster.token_id")).toHaveValue("epiak@pve!monitor");

    await user.click(screen.getByRole("button", { name: "newcluster.test" }));
    await waitFor(() => expect(screen.getByText("AA:BB:CC")).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: "newcluster.fingerprint_confirm" }));
    await waitFor(() => expect(screen.getByText("newcluster.found")).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: "newcluster.add" }));
    await waitFor(() => expect(screen.getByText("newcluster.added")).toBeInTheDocument());
    expect(postMock).toHaveBeenLastCalledWith("/proxmox/clusters", {
      name: "pve1",
      url: "https://192.0.2.10:8006",
      token_id: "epiak@pve!monitor",
      secret: "secret-value",
      tls_fingerprint: "AA:BB:CC",
    });
  });

  it("tests and creates a Coolify instance without token_id", async () => {
    postMock
      .mockResolvedValueOnce({ version: "4.0", servers: 1, resources: 3, skipped: 0, would_add: ["web1"], would_adopt: [] })
      .mockResolvedValueOnce({});

    const user = userEvent.setup();
    mount(<NewCoolify />);

    expect(screen.queryByLabelText("newcluster.token_id")).toBeNull();
    await user.type(screen.getByLabelText("newcluster.name"), "cool1");
    await user.type(screen.getByLabelText("newcluster.url"), "192.0.2.20");
    await user.type(screen.getByLabelText("newcoolify.secret"), "cool-secret");

    await user.click(screen.getByRole("button", { name: "newcluster.test" }));
    await waitFor(() => expect(screen.getByText("newcoolify.found")).toBeInTheDocument());

    await user.click(screen.getByRole("button", { name: "newcoolify.add" }));
    await waitFor(() => expect(screen.getByText("newcoolify.added")).toBeInTheDocument());
    expect(postMock).toHaveBeenLastCalledWith("/coolify/instances", {
      name: "cool1",
      url: "http://192.0.2.20:8000",
      secret: "cool-secret",
    });
  });
});
