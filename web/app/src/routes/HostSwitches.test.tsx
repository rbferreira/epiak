// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const patch = vi.fn();
vi.mock("../api/client", async (orig) => ({ ...(await orig<typeof import("../api/client")>()), patch: (...a: unknown[]) => patch(...a) }));

import { DisableHost, StoppedNormal, type Switchable } from "./HostSwitches";

// Without a catalog loaded, a text is its key: the test reads the keys.
const host = (over: Partial<Switchable> = {}): Switchable => ({
  name: "web1",
  version: 7,
  disabled: false,
  stopped_normal: false,
  host_check: "ping",
  ...over,
});
const wrap = (ui: ReactNode) => render(<QueryClientProvider client={new QueryClient()}>{ui}</QueryClientProvider>);

afterEach(cleanup);

beforeEach(() => {
  patch.mockReset();
  patch.mockResolvedValue({});
});

describe("DisableHost", () => {
  it("asks first, saying what it does, then sends disabled with the version shown", async () => {
    const user = userEvent.setup();
    wrap(<DisableHost host={host()} />);
    await user.click(screen.getByRole("button", { name: "hostswitch.disable" }));
    expect(patch).not.toHaveBeenCalled();
    const dialog = screen.getByRole("dialog");
    expect(dialog).toHaveTextContent("hostswitch.disable_stops");
    expect(dialog).toHaveTextContent("hostswitch.disable_incidents");
    // The dialog's own button has the same name as the one that opened it.
    const buttons = screen.getAllByRole("button", { name: "hostswitch.disable" });
    const confirm = buttons.at(-1);
    if (!confirm) throw new Error("no confirm button");
    await user.click(confirm);
    await waitFor(() => expect(patch).toHaveBeenCalledWith("/hosts/web1", { disabled: true }, { ifMatch: 7 }));
  });

  it("offers Enable on a disabled host, which sends at once", async () => {
    const user = userEvent.setup();
    wrap(<DisableHost host={host({ disabled: true })} />);
    expect(screen.queryByRole("button", { name: "hostswitch.disable" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "hostswitch.enable" }));
    await waitFor(() => expect(patch).toHaveBeenCalledWith("/hosts/web1", { disabled: false }, { ifMatch: 7 }));
  });

  it("shows why it failed and stays open", async () => {
    patch.mockRejectedValue(new Error("changed by someone else"));
    const user = userEvent.setup();
    wrap(<DisableHost host={host({ disabled: true })} />);
    await user.click(screen.getByRole("button", { name: "hostswitch.enable" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("common.network_error");
  });
});

describe("StoppedNormal", () => {
  it("shows the no-reader explanation on a host no reader reads and sends the choice", async () => {
    const user = userEvent.setup();
    wrap(<StoppedNormal host={host({ name: "pi1" })} />);
    expect(screen.getByText("hostswitch.stopped_normal_hint_no_reader")).toBeInTheDocument();
    expect(screen.queryByText("hostswitch.stopped_normal_hint")).toBeNull();
    const box = screen.getByRole("checkbox", { name: "hostswitch.stopped_normal" });
    expect(box).toBeEnabled();
    expect(box).not.toBeChecked();
    await user.click(box);
    await waitFor(() => expect(patch).toHaveBeenCalledWith("/hosts/pi1", { stopped_normal: true }, { ifMatch: 7 }));
  });

  it("shows the reader explanation on a host a reader reads, even without a host check", async () => {
    const user = userEvent.setup();
    for (const reader of [
      { proxmox: { cluster: "pve1", id: "qemu/101", created: false } },
      { coolify: { instance: "lab", id: "server/1", created: false } },
      { plugin: { plugin: "unifi", id: "dev/1", created: false } },
    ]) {
      wrap(<StoppedNormal host={host({ host_check: null, ...reader })} />);
      expect(screen.getByText("hostswitch.stopped_normal_hint")).toBeInTheDocument();
      expect(screen.queryByText("hostswitch.stopped_normal_hint_no_reader")).toBeNull();
      const box = screen.getByRole("checkbox", { name: "hostswitch.stopped_normal" });
      expect(box).toBeEnabled();
      await user.click(box);
      await waitFor(() => expect(patch).toHaveBeenCalledWith("/hosts/web1", { stopped_normal: true }, { ifMatch: 7 }));
      cleanup();
      patch.mockClear();
    }
  });

  it("is checked when the host says so, and turning it off sends false", async () => {
    const user = userEvent.setup();
    wrap(<StoppedNormal host={host({ stopped_normal: true })} />);
    const box = screen.getByRole("checkbox", { name: "hostswitch.stopped_normal" });
    expect(box).toBeChecked();
    await user.click(box);
    await waitFor(() => expect(patch).toHaveBeenCalledWith("/hosts/web1", { stopped_normal: false }, { ifMatch: 7 }));
  });

  it("is disabled with its reason when there is no host check and no reader", async () => {
    const user = userEvent.setup();
    wrap(<StoppedNormal host={host({ name: "pi1", host_check: null })} />);
    expect(screen.getByText("hostswitch.stopped_normal_no_check")).toBeInTheDocument();
    expect(screen.queryByText("hostswitch.stopped_normal_hint")).toBeNull();
    expect(screen.queryByText("hostswitch.stopped_normal_hint_no_reader")).toBeNull();
    const box = screen.getByRole("checkbox", { name: "hostswitch.stopped_normal" });
    expect(box).toBeDisabled();
    await user.click(box);
    expect(patch).not.toHaveBeenCalled();
  });
});
