// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
const putMock = vi.fn();
vi.mock("../api/client", async (orig) => ({
  ...(await orig<typeof import("../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  put: (...a: unknown[]) => putMock(...a),
}));

import { HostServices } from "./HostServices";

afterEach(() => {
  cleanup();
  getMock.mockReset();
  putMock.mockReset();
});

const show = (operator: boolean, hasAgent = true) =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter>
        <HostServices host="nas1" operator={operator} hasAgent={hasAgent} />
      </MemoryRouter>
    </QueryClientProvider>,
  );

const answer = {
  has_report: true,
  received_at: new Date().toISOString(),
  omitted: 0,
  services: [
    { unit: "nginx.service", state: "failed", scheduled: false, reported: true, watched: true, incident: 7 },
    { unit: "certbot.service", state: "inactive", scheduled: true, reported: true, watched: true },
    { unit: "sshd.service", state: "active", scheduled: false, reported: true, watched: true },
  ],
};

describe("the services of a host", () => {
  it("draws nothing for a host with no agent and no choice made", async () => {
    getMock.mockResolvedValue({ has_report: false, omitted: 0, services: [] });
    const { container } = show(true, false);
    await vi.waitFor(() => expect(getMock).toHaveBeenCalled());
    expect(container).toBeEmptyDOMElement();
  });

  it("says an agent that sends no list is too old for it", async () => {
    getMock.mockResolvedValue({ has_report: false, omitted: 0, services: [] });
    show(true);
    expect(await screen.findByText("services.no_report")).toBeInTheDocument();
  });

  it("opens on the failed one, links its incident, and switches it off in one gesture", async () => {
    getMock.mockResolvedValue(answer);
    putMock.mockResolvedValue(undefined);
    show(true);
    const box = await screen.findByRole("checkbox", { name: "services.monitor_aria" });
    expect(screen.getAllByRole("listitem")).toHaveLength(1);
    expect(screen.getByRole("link", { name: "services.incident" })).toHaveAttribute("href", "/incidents/7");
    fireEvent.click(box);
    await vi.waitFor(() => expect(putMock).toHaveBeenCalledWith("/hosts/nas1/services/nginx.service/watched", { watched: false }));
    fireEvent.click(screen.getByRole("button", { name: /services.view_all/ }));
    expect(screen.getAllByRole("listitem")).toHaveLength(3);
  });

  it("shows a reader the choices, and lets them change none", async () => {
    getMock.mockResolvedValue(answer);
    show(false);
    const box = await screen.findByRole("checkbox", { name: "services.monitor_aria" });
    expect(box).toBeDisabled();
    expect(screen.getByText("services.note_reader")).toBeInTheDocument();
  });
});
