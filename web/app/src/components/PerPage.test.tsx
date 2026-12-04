// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { act, cleanup, render, screen } from "@testing-library/react";
import { useState } from "react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, describe, expect, it } from "vitest";
import { PerPage } from "./PerPage";

afterEach(cleanup);

function Page() {
  const [command, setCommand] = useState("");
  return <button onClick={() => setCommand("install web1")}>{command || "none"}</button>;
}

describe("PerPage", () => {
  it("starts a page's state over when the page is another host's", async () => {
    const router = createMemoryRouter(
      [{ path: "/hosts/:name", element: <PerPage param="name"><Page /></PerPage> }],
      { initialEntries: ["/hosts/web1"] },
    );
    render(<RouterProvider router={router} />);
    await act(async () => screen.getByRole("button").click());
    expect(screen.getByRole("button").textContent).toBe("install web1");
    await act(async () => {
      await router.navigate("/hosts/web2");
    });
    expect(screen.getByRole("button").textContent).toBe("none");
  });
});
