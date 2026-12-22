// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
const patchMock = vi.fn();
const delMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  patch: (...a: unknown[]) => patchMock(...a),
  del: (...a: unknown[]) => delMock(...a),
}));

import { SavedViews } from "./SavedViews";

const views = [
  { id: 1, name: "web tier", search: "web", label: "", version: 1, created_at: "2026-12-01T10:00:00Z" },
  { id: 2, name: "databases", search: "db", label: "", version: 1, created_at: "2026-12-01T10:00:00Z" },
];

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={qc}>
      <SavedViews filter={{ search: "", label: "" }} onApply={() => undefined} />
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  getMock.mockResolvedValue(views);
  delMock.mockResolvedValue(undefined);
});
afterEach(() => {
  cleanup();
  getMock.mockReset();
  patchMock.mockReset();
  delMock.mockReset();
});

async function open() {
  mount();
  const toggle = await screen.findByRole("button", { name: "views.button", expanded: false });
  fireEvent.click(toggle);
  return toggle;
}

describe("SavedViews", () => {
  it("hands the focus back to its button on Escape", async () => {
    const toggle = await open();
    const rename = (await screen.findAllByRole("button", { name: /^views.rename_view/ }))[0] as HTMLElement;
    rename.focus();
    fireEvent.keyDown(rename, { key: "Escape" });
    expect(screen.queryByRole("region")).toBeNull();
    expect(toggle).toHaveFocus();
  });

  it("says why a name cannot be taken when a rename is refused", async () => {
    await open();
    fireEvent.click((await screen.findAllByRole("button", { name: /^views.rename_view/ }))[0] as HTMLElement); // "databases"
    fireEvent.change(screen.getByLabelText("views.new_name"), { target: { value: "web tier" } });
    fireEvent.click(screen.getByRole("button", { name: "views.save_name" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("views.err_taken");
    expect(patchMock).not.toHaveBeenCalled();
  });

  it("asks in a dialog of its own, not the browser's, before it deletes a view", async () => {
    const native = vi.spyOn(window, "confirm");
    await open();
    fireEvent.click((await screen.findAllByRole("button", { name: /^views.delete_view/ }))[0] as HTMLElement);
    const dialog = await screen.findByRole("dialog");
    expect(native).not.toHaveBeenCalled();
    expect(delMock).not.toHaveBeenCalled();
    fireEvent.click(within(dialog).getByRole("button", { name: "views.delete" }));
    await waitFor(() => expect(delMock).toHaveBeenCalledWith("/me/views/2", { ifMatch: 1 }));
  });

  it("leaves the rename, not the panel, on Escape, and gives the focus back to the row", async () => {
    await open();
    fireEvent.click((await screen.findAllByRole("button", { name: /^views.rename_view/ }))[0] as HTMLElement);
    const input = screen.getByLabelText("views.new_name");
    fireEvent.keyDown(input, { key: "Escape" });
    expect(screen.queryByLabelText("views.new_name")).toBeNull();
    expect(screen.getByRole("region")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /^views.rename_view/ })[0]).toHaveFocus();
  });

  it("ties a refused name to the rename field and names each row's buttons by its view", async () => {
    await open();
    fireEvent.click((await screen.findAllByRole("button", { name: /^views.rename_view/ }))[0] as HTMLElement);
    fireEvent.change(screen.getByLabelText("views.new_name"), { target: { value: "web tier" } });
    fireEvent.click(screen.getByRole("button", { name: "views.save_name" }));
    await screen.findByRole("alert");
    expect(screen.getByLabelText("views.new_name")).toBeInvalid();
    expect(screen.getByLabelText("views.new_name")).toHaveAccessibleDescription("views.err_taken");
  });
});

describe("SavedViews that cannot be read", () => {
  it("says so, and does not say there are none", async () => {
    getMock.mockRejectedValue(new Error("down"));
    mount();
    fireEvent.click(await screen.findByRole("button", { name: "views.button" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("common.load_failed");
    expect(screen.queryByText("views.none")).toBeNull();
  });

  it("says it is loading while a filter is set and the list is on its way", async () => {
    getMock.mockReturnValue(new Promise(() => undefined));
    const qc = new QueryClient();
    render(
      <QueryClientProvider client={qc}>
        <SavedViews filter={{ search: "web", label: "" }} onApply={() => undefined} />
      </QueryClientProvider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: "views.button" }));
    expect(screen.getByRole("status")).toHaveTextContent("common.loading");
    expect(screen.queryByText("views.none")).toBeNull();
  });
});
