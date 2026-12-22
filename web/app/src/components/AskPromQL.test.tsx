// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const postMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  post: (...a: unknown[]) => postMock(...a),
}));

import { AskPromQL } from "./AskPromQL";

afterEach(() => {
  cleanup();
  postMock.mockReset();
});

describe("Ask in plain language", () => {
  it("does not show the review of a question that was edited while it was being fetched", async () => {
    let answer: (v: unknown) => void = () => undefined;
    postMock.mockReturnValue(new Promise((resolve) => (answer = resolve)));
    render(
      <QueryClientProvider client={new QueryClient()}>
        <AskPromQL onUse={() => undefined} />
      </QueryClientProvider>,
    );
    const box = screen.getByRole("textbox");
    fireEvent.change(box, { target: { value: "question A" } });
    fireEvent.click(screen.getByRole("button", { name: "promql_ask.review" }));
    fireEvent.change(box, { target: { value: "question B" } });
    await act(async () => answer({ request: { model: "m", messages: [{ role: "user", content: "about A" }] } }));
    expect(postMock).toHaveBeenCalledWith("/ai/promql/preview", { question: "question A" });
    // the review is of A: with the box saying B there is nothing to send
    expect(screen.queryByRole("button", { name: "promql_ask.send" })).toBeNull();
    fireEvent.change(box, { target: { value: "question A" } });
    expect(screen.getByRole("button", { name: "promql_ask.send" })).toBeInTheDocument();
  });
});
