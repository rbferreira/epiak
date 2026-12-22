// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { WatchPanel } from "./WatchPanel";
import type { Condition, WatchView } from "./watchModel";

afterEach(cleanup);

const check: Condition = { kind: "check_passes", target: "check:4", target_name: "git1 http", value: null, unit: "", minutes: null, times: 90, interval_s: 60 };
const view: WatchView = { current: null, proposal: null, default: check, targets: [check], allowed: true };

describe("the watch form", () => {
  it("names a wrong field by its error and announces it, apart from the field's name", () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <WatchPanel incident={1} view={view} canEdit />
      </QueryClientProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "watch.start" }));
    const times = screen.getByRole("textbox", { name: /watch.form.times/ });
    fireEvent.change(times, { target: { value: "2" } });
    const alert = screen.getByRole("alert");
    expect(alert).toHaveTextContent("watch.form.times_error");
    expect(times).toBeInvalid();
    expect(times).toHaveAccessibleDescription("watch.form.times_error");
    expect(times).toHaveAccessibleName("watch.form.times");
    const note = screen.getByRole("textbox", { name: "watch.form.note" });
    expect(note).toHaveAccessibleDescription("watch.form.note_hint");
  });

  it("takes the focus into the form when it opens, and gives it back to the button when it closes", () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <WatchPanel incident={1} view={view} canEdit />
      </QueryClientProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "watch.start" }));
    expect(screen.getByRole("textbox", { name: /watch.form.times/ })).toHaveFocus();
    fireEvent.click(screen.getByRole("button", { name: "common.cancel" }));
    expect(screen.getByRole("button", { name: "watch.start" })).toHaveFocus();
  });
});
