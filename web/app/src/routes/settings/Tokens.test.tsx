// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
const postMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  post: (...a: unknown[]) => postMock(...a),
}));

import Tokens from "./Tokens";

afterEach(cleanup);

beforeEach(() => {
  getMock.mockReset();
  postMock.mockReset();
  getMock.mockImplementation((path: string) => {
    if (path === "/tokens") return Promise.resolve([]);
    if (path === "/me") return Promise.resolve({ id: 1, username: "admin", role: "admin", kind: "user", must_change_password: false, disabled: false, version: 1 });
    return Promise.resolve({});
  });
});

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={["/settings/tokens"]}>
        <Tokens />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("Settings › Tokens double submit", () => {
  it("disables Create and ignores a second submit while a token is being created", async () => {
    let finish!: (v: { value_once: string }) => void;
    postMock.mockImplementationOnce(
      () =>
        new Promise<{ value_once: string }>((resolve) => {
          finish = resolve;
        }),
    );
    const user = userEvent.setup();
    mount();

    const name = await screen.findByLabelText("tokens.name");
    await user.type(name, "grafana");
    const form = screen.getByRole("form", { name: "tokens.create" });
    const btn = screen.getByRole("button", { name: "tokens.create" });

    fireEvent.submit(form);
    fireEvent.submit(form);

    await waitFor(() => expect(btn).toBeDisabled());
    expect(btn).toHaveAttribute("aria-busy", "true");
    expect(postMock).toHaveBeenCalledTimes(1);

    finish({ value_once: "epiak_secret_once_1" });
    await waitFor(() => expect(btn).toBeEnabled());
    expect(screen.getByText("epiak_secret_once_1")).toBeInTheDocument();
  });
});
