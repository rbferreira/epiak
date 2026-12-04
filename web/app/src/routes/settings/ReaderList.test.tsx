// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactElement } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
const postMock = vi.fn();
const delMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  post: (...a: unknown[]) => postMock(...a),
  del: (...a: unknown[]) => delMock(...a),
}));

import Clusters from "./Clusters";
import Coolify from "./Coolify";

const clusterItem = {
  name: "pve1",
  url: "https://192.0.2.10:8006",
  token_id: "epiak@pve!monitor",
  has_secret: true,
  tls_fingerprint: "AA:BB",
  interval_s: 60,
  enabled: true,
  version: 2,
  status: { health: "up", last_read_at: "2026-12-01T10:00:00Z", last_error: "", nodes: 2, guests: 5 },
};

const coolifyItem = {
  name: "cool1",
  url: "http://192.0.2.20:8000",
  has_secret: true,
  tls_fingerprint: "",
  interval_s: 60,
  enabled: true,
  version: 3,
  status: { health: "up", last_read_at: "2026-12-01T10:00:00Z", last_error: "", servers: 1, resources: 4 },
};

afterEach(cleanup);

beforeEach(() => {
  getMock.mockReset();
  postMock.mockReset();
  delMock.mockReset();
  getMock.mockImplementation((path: string) => {
    if (path === "/proxmox/clusters") return Promise.resolve([clusterItem]);
    if (path === "/coolify/instances") return Promise.resolve([coolifyItem]);
    if (path === "/me") return Promise.resolve({ id: 1, username: "admin", role: "admin", kind: "user", must_change_password: false, disabled: false, version: 1 });
    return Promise.resolve({});
  });
});

function mount(path: string, element: ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path, element }], { initialEntries: [path] });
  return render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("Settings › Clusters and Coolify shared ReaderList", () => {
  it("keeps Clusters' token_id field and prevents double submit on Test and Remove", async () => {
    let finishTest!: (v: unknown) => void;
    let finishDel!: () => void;
    postMock.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finishTest = resolve;
        }),
    );
    delMock.mockImplementationOnce(
      () =>
        new Promise<void>((resolve) => {
          finishDel = resolve;
        }),
    );

    const user = userEvent.setup();
    mount("/settings/clusters", <Clusters />);

    await user.click(await screen.findByRole("button", { name: "checkform.edit" }));
    expect(screen.getByLabelText("clusters.field_token_id")).toHaveValue("epiak@pve!monitor");

    const testBtn = screen.getByRole("button", { name: "clusters.test" });
    fireEvent.click(testBtn);
    fireEvent.click(testBtn);
    await waitFor(() => expect(testBtn).toBeDisabled());
    expect(testBtn).toHaveAttribute("aria-busy", "true");
    expect(postMock).toHaveBeenCalledTimes(1);
    expect(postMock).toHaveBeenCalledWith("/proxmox/clusters/pve1/test");

    finishTest({ version: "8.2", nodes: 2, guests: 5, storages: 3, would_add: [], would_adopt: [] });
    await waitFor(() => expect(testBtn).toBeEnabled());

    await user.click(screen.getByRole("button", { name: "clusters.remove" }));
    const dialog = await screen.findByRole("dialog");
    const confirmBtn = within(dialog).getByRole("button", { name: "clusters.remove" });
    fireEvent.click(confirmBtn);
    fireEvent.click(confirmBtn);
    await waitFor(() => expect(confirmBtn).toBeDisabled());
    expect(confirmBtn).toHaveAttribute("aria-busy", "true");
    expect(delMock).toHaveBeenCalledTimes(1);
    expect(delMock).toHaveBeenCalledWith("/proxmox/clusters/pve1", { ifMatch: 2 });

    finishDel();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("omits token_id on Coolify and prevents double submit on Test and Remove", async () => {
    let finishTest!: (v: unknown) => void;
    let finishDel!: () => void;
    postMock.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finishTest = resolve;
        }),
    );
    delMock.mockImplementationOnce(
      () =>
        new Promise<void>((resolve) => {
          finishDel = resolve;
        }),
    );

    const user = userEvent.setup();
    mount("/settings/coolify", <Coolify />);

    await user.click(await screen.findByRole("button", { name: "checkform.edit" }));
    expect(screen.queryByLabelText("clusters.field_token_id")).toBeNull();

    const testBtn = screen.getByRole("button", { name: "clusters.test" });
    fireEvent.click(testBtn);
    fireEvent.click(testBtn);
    await waitFor(() => expect(testBtn).toBeDisabled());
    expect(postMock).toHaveBeenCalledTimes(1);
    expect(postMock).toHaveBeenCalledWith("/coolify/instances/cool1/test");

    finishTest({ version: "4.0", servers: 1, resources: 4, skipped: 0, would_add: [], would_adopt: [] });
    await waitFor(() => expect(testBtn).toBeEnabled());

    await user.click(screen.getByRole("button", { name: "coolify.remove" }));
    const dialog = await screen.findByRole("dialog");
    const confirmBtn = within(dialog).getByRole("button", { name: "coolify.remove" });
    fireEvent.click(confirmBtn);
    fireEvent.click(confirmBtn);
    await waitFor(() => expect(confirmBtn).toBeDisabled());
    expect(delMock).toHaveBeenCalledTimes(1);
    expect(delMock).toHaveBeenCalledWith("/coolify/instances/cool1", { ifMatch: 3 });

    finishDel();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});
