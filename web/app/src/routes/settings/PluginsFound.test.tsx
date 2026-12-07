// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { Found } from "./Plugins";

type Answer = Parameters<typeof Found>[0]["found"];

afterEach(cleanup);

// No catalog is loaded here: the screen shows the keys, and the browser test reads the words.

// #413: the test of the agent plugin found no objects and the answer had no list; the screen threw.
describe("the result of a plugin's test", () => {
  it("shows a reader's test that found nothing", () => {
    const none: Answer = { ok: true, used_discover: true, duration_ms: 3, objects: [], objects_total: 0 };
    render(<Found found={none} />);
    expect(screen.getByRole("status")).toHaveTextContent("plugins.found");
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("says the agent plugin loaded and answered, without objects or discovery", () => {
    const ok: Answer = { ok: true, used_discover: true, duration_ms: 3, objects: [], objects_total: 0 };
    render(<Found found={ok} agent />);
    expect(screen.getByRole("status")).toHaveTextContent(/^plugins\.agent_test_ok$/);
  });

  it("still says why an agent plugin's test failed", () => {
    const bad: Answer = { ok: false, error: { code: "plugin_timeout", message: "took too long" }, used_discover: true, duration_ms: 3, objects: [], objects_total: 0 };
    render(<Found found={bad} agent />);
    expect(screen.getByRole("alert")).toBeInTheDocument();
  });

  it("lists the objects a reader found", () => {
    const found: Answer = {
      ok: true,
      used_discover: false,
      duration_ms: 3,
      objects: [{ id: "a", kind: "device", name: "sw1", state: "up" }],
      objects_total: 1,
    };
    render(<Found found={found} />);
    expect(screen.getByRole("table")).toHaveTextContent("sw1");
  });
});
