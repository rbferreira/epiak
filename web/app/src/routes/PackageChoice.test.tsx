// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const getMock = vi.hoisted(() => vi.fn());
vi.mock("../api/client", async (orig) => ({ ...(await orig<typeof import("../api/client")>()), get: getMock }));

import { choices, gigabytes, PackageChoice } from "./PackageChoice";

afterEach(() => {
  cleanup();
  getMock.mockReset();
});

describe("package choice", () => {
  it("offers Epiak's choice, Linux, Windows and none", () => {
    expect([...choices]).toEqual(["auto", "linux", "windows", "none"]);
  });
  it("writes disk in gigabytes, finer under one", () => {
    expect(gigabytes(152_000_000)).toBe("0.15");
    expect(gigabytes(16_500_000_000)).toBe("16.5");
  });
  it("writes them as the reader's language does", () => {
    expect(gigabytes(152_000_000, "pt-BR")).toBe("0,15");
    expect(gigabytes(16_500_000_000, "pt-BR")).toBe("16,5");
  });
});

describe("package choice answers that arrive out of order", () => {
  const cost = (asks: boolean) => ({ series_now: 10, series_after: 20, disk_now_bytes: 1e9, disk_after_bytes: 2e9, asks_confirmation: asks });

  it("shows the cost of the package chosen last, not of the one whose answer came last", async () => {
    let slow!: (v: unknown) => void;
    getMock.mockImplementation((path: string) => (path.endsWith("=windows") ? new Promise((resolve) => (slow = resolve)) : Promise.resolve(cost(false))));
    render(
      <QueryClientProvider client={new QueryClient()}>
        <PackageChoice host="web1" current="auto" version={1} />
      </QueryClientProvider>,
    );
    const select = screen.getByRole("combobox");
    fireEvent.change(select, { target: { value: "windows" } });
    fireEvent.change(select, { target: { value: "linux" } });
    expect(await screen.findByText("host.package_apply")).toBeInTheDocument();
    slow(cost(true)); // the answer for Windows, late
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.getByText("host.package_apply")).toBeInTheDocument();
    expect(screen.queryByText("host.package_confirm_grow")).toBeNull();
  });
});
