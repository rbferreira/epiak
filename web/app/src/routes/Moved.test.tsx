// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen } from "@testing-library/react";
import { createMemoryRouter, RouterProvider, useLocation } from "react-router";
import { afterEach, describe, expect, it } from "vitest";
import { Moved } from "./Moved";
import { containersAddress, statusPagesAddress } from "./movedPlaces";

afterEach(cleanup);

function Here() {
  const l = useLocation();
  return <p>{l.pathname + l.search + l.hash}</p>;
}

function at(start: string) {
  const router = createMemoryRouter(
    [
      { path: "/containers", element: <Moved to={containersAddress} /> },
      { path: "/settings/status-pages", element: <Moved to={statusPagesAddress} /> },
      { path: "*", element: <Here /> },
    ],
    { initialEntries: [start] },
  );
  render(<RouterProvider router={router} />);
  return router;
}

describe("Moved", () => {
  it("sends /containers to the containers view of Hosts, keeping the view and the search", async () => {
    const router = at("/containers?view=all&q=wor");
    expect(await screen.findByText(/^\/hosts\?/)).toBeTruthy();
    const q = new URLSearchParams(router.state.location.search);
    expect(router.state.location.pathname).toBe("/hosts");
    expect([q.get("view"), q.get("show"), q.get("q")]).toEqual(["containers", "all", "wor"]);
  });
  it("sends /settings/status-pages to Charts", async () => {
    const router = at("/settings/status-pages?x=1");
    expect(await screen.findByText("/charts/status-pages?x=1")).toBeTruthy();
    expect(router.state.historyAction).toBe("REPLACE");
  });
});
