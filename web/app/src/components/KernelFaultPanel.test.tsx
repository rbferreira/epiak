// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const postMock = vi.fn();
const delMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  post: (...a: unknown[]) => postMock(...a),
  del: (...a: unknown[]) => delMock(...a),
}));

import { KernelFaultPanel } from "./KernelFaultPanel";
import type { KernelFaultView } from "./kernelFaultModel";

const one: KernelFaultView = { host: "pve2", flag: "warning", fault: "mm/x.c:12", release: "7.0.14-32-pve", several: false, accepted: null };
const accepted: KernelFaultView = { ...one, accepted: { by: "alex", at: "2026-12-11T10:00:00Z", fault: one.fault, release: one.release } };

function mount(view: KernelFaultView | null, open: boolean, canEdit: boolean) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={qc}>
      <KernelFaultPanel incident={522} view={view} open={open} canEdit={canEdit} />
    </QueryClientProvider>,
  );
}

afterEach(() => cleanup());
beforeEach(() => {
  postMock.mockReset().mockResolvedValue({});
  delMock.mockReset().mockResolvedValue(undefined);
});

describe("KernelFaultPanel", () => {
  it("draws nothing for another incident, or a closed one nobody accepted", () => {
    mount(null, true, true);
    mount(one, false, true);
    expect(screen.queryByRole("heading")).toBeNull();
  });

  it("an administrator accepts the one fault of an open incident", async () => {
    mount(one, true, true);
    expect(screen.getByText("kernel_fault.offer")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "kernel_fault.accept" }));
    await waitFor(() => expect(postMock).toHaveBeenCalledWith("/incidents/522/kernel-fault/accept"));
  });

  it("anyone else reads that it can be accepted, with no button", () => {
    mount(one, true, false);
    expect(screen.getByText("kernel_fault.offer_admin")).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("an acceptance is shown on the closed incident and can be taken back", async () => {
    mount(accepted, false, true);
    expect(screen.getByText("kernel_fault.accepted")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "kernel_fault.stop" }));
    await waitFor(() => expect(delMock).toHaveBeenCalledWith("/incidents/522/kernel-fault/accept"));
  });

  it("says why a fault cannot be accepted", () => {
    mount({ ...one, fault: "", release: "", several: true }, true, true);
    expect(screen.getByText("kernel_fault.several")).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
    cleanup();
    mount({ ...one, fault: "", release: "" }, true, true);
    expect(screen.getByText("kernel_fault.unread")).toBeInTheDocument();
  });
});
