// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ErrorBoundary } from "./ErrorBoundary";

afterEach(cleanup);

function Boom(): never {
  throw new Error("boom");
}

describe("ErrorBoundary", () => {
  it("shows a plain message and a way back instead of a blank page", () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    render(
      <ErrorBoundary>
        <Boom />
      </ErrorBoundary>,
    );
    expect(screen.getByRole("alert")).toBeTruthy();
    expect(screen.getByRole("link").getAttribute("href")).toBe("/");
  });
  it("tries the screen again at the next navigation, even to the same address", () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    let fail = true;
    function Maybe() {
      if (fail) throw new Error("boom");
      return <p>fine</p>;
    }
    const { rerender } = render(
      <ErrorBoundary resetKey="a">
        <Maybe />
      </ErrorBoundary>,
    );
    expect(screen.getByRole("alert")).toBeTruthy();
    fail = false;
    rerender(
      <ErrorBoundary resetKey="b">
        <Maybe />
      </ErrorBoundary>,
    );
    expect(screen.getByText("fine")).toBeTruthy();
  });
  it("leaves a healthy tree alone", () => {
    render(
      <ErrorBoundary>
        <p>fine</p>
      </ErrorBoundary>,
    );
    expect(screen.getByText("fine")).toBeTruthy();
  });
});
