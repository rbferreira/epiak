// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../api/client";

const getMock = vi.fn();
const postMock = vi.fn();
const patchMock = vi.fn();
const putMock = vi.fn();
vi.mock("../../api/client", async (orig) => ({
  ...(await orig<typeof import("../../api/client")>()),
  get: (...a: unknown[]) => getMock(...a),
  post: (...a: unknown[]) => postMock(...a),
  patch: (...a: unknown[]) => patchMock(...a),
  put: (...a: unknown[]) => putMock(...a),
}));

import Backups from "./Backups";

const baseSchedule = {
  backup_enabled: false,
  backup_frequency: "daily",
  backup_keep: 7,
  backup_dir: "/var/backups/epiak",
  version: 1,
};

const baseOffsite = {
  kind: "none" as const,
  secret_set: false,
  version: 1,
};

const doneJob = {
  id: 10,
  kind: "manual",
  parts: ["config"],
  state: "done" as const,
  file_name: "epiak-10.bak",
  size_bytes: 2048,
  estimated_bytes: 2048,
  started_at: "2026-12-01T10:00:00Z",
  finished_at: "2026-12-01T10:00:05Z",
};

afterEach(cleanup);

beforeEach(() => {
  getMock.mockReset();
  postMock.mockReset();
  patchMock.mockReset();
  putMock.mockReset();
  postMock.mockImplementation((path: string) => {
    if (path === "/backups/estimate") return Promise.resolve({ estimated_bytes: 4096 });
    return Promise.resolve({});
  });
});

function setupGets(overrides?: { schedule?: () => unknown; offsite?: () => unknown; backups?: () => unknown }) {
  getMock.mockImplementation((path: string) => {
    if (path === "/backups") return Promise.resolve(overrides?.backups ? overrides.backups() : [doneJob]);
    if (path === "/settings") return Promise.resolve(overrides?.schedule ? overrides.schedule() : baseSchedule);
    if (path === "/settings/backup-offsite") return Promise.resolve(overrides?.offsite ? overrides.offsite() : baseOffsite);
    if (path === "/me") return Promise.resolve({ id: 1, username: "admin", role: "admin", kind: "user", must_change_password: false, disabled: false, version: 1 });
    return Promise.resolve({});
  });
}

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{ path: "/settings/backups", element: <Backups /> }], { initialEntries: ["/settings/backups"] });
  return render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

describe("Settings › Backups double submit and conflicts", () => {
  it("disables Back up now and ignores a second submit while busy", async () => {
    setupGets();
    let finish!: () => void;
    postMock.mockImplementation((path: string) => {
      if (path === "/backups/estimate") return Promise.resolve({ estimated_bytes: 4096 });
      if (path === "/backups") {
        return new Promise<void>((resolve) => {
          finish = resolve;
        });
      }
      return Promise.resolve({});
    });

    const user = userEvent.setup();
    mount();

    const pw = await screen.findByLabelText("backups.password");
    await user.type(pw, "backup-secret-123");
    const form = screen.getByRole("form", { name: "backups.now" });
    const btn = screen.getByRole("button", { name: "backups.start" });

    fireEvent.submit(form);
    fireEvent.submit(form);

    await waitFor(() => expect(btn).toBeDisabled());
    expect(btn).toHaveAttribute("aria-busy", "true");
    const calls = postMock.mock.calls.filter(([p]) => p === "/backups");
    expect(calls).toHaveLength(1);

    finish();
    await waitFor(() => expect(btn).toBeEnabled());
  });

  it("keeps the Restore confirmation dialog open and busy until the restore request finishes", async () => {
    setupGets();
    let finish!: () => void;
    postMock.mockImplementation((path: string) => {
      if (path === "/backups/estimate") return Promise.resolve({ estimated_bytes: 4096 });
      if (path === "/restore") {
        return new Promise<void>((resolve) => {
          finish = resolve;
        });
      }
      return Promise.resolve({});
    });

    const user = userEvent.setup();
    mount();

    const openRestore = await screen.findByRole("button", { name: "backups.restore" });
    await user.click(openRestore);
    await user.type(screen.getByLabelText("restore.password"), "backup-secret-123");

    const restoreRegion = screen.getByRole("region", { name: "backups.restore_title" });
    await user.click(within(restoreRegion).getByRole("button", { name: "backups.restore" }));

    const dialog = await screen.findByRole("dialog");
    const confirmBtn = within(dialog).getByRole("button", { name: "backups.restore" });
    fireEvent.click(confirmBtn);
    fireEvent.click(confirmBtn);

    await waitFor(() => expect(confirmBtn).toBeDisabled());
    expect(confirmBtn).toHaveAttribute("aria-busy", "true");
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(postMock.mock.calls.filter(([p]) => p === "/restore")).toHaveLength(1);

    finish();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByText("restore.done")).toBeInTheDocument();
  });

  it("starts the restore of another backup with an empty password, and names the backup", async () => {
    const older = { ...doneJob, id: 9, file_name: "epiak-9.bak", started_at: "2026-11-30T10:00:00Z", size_bytes: 1000 };
    setupGets({ backups: () => [doneJob, older] });
    const user = userEvent.setup();
    mount();

    const rows = await screen.findAllByRole("button", { name: "backups.restore" });
    await user.click(rows[0] as HTMLElement);
    await user.type(screen.getByLabelText("restore.password"), "first-secret");
    expect(screen.getByText(/backups\.restore_which/)).toBeInTheDocument();

    await user.click(rows[1] as HTMLElement);
    expect(screen.getByLabelText("restore.password")).toHaveValue("");
  });

  it("shows Conflict on Automatic backups version conflict and retries with the reloaded version", async () => {
    let settingsCalls = 0;
    setupGets({
      schedule: () => (++settingsCalls === 1 ? baseSchedule : { ...baseSchedule, backup_keep: 10, version: 2 }),
    });
    patchMock
      .mockRejectedValueOnce(new ApiError(409, "version_conflict", "Changed meanwhile"))
      .mockResolvedValueOnce({ ...baseSchedule, backup_keep: 14, version: 3 });

    const user = userEvent.setup();
    mount();

    const keep = await screen.findByLabelText("backups.keep");
    await user.clear(keep);
    await user.type(keep, "14");
    await user.click(screen.getByRole("button", { name: "form.save" }));

    await waitFor(() => expect(screen.getByText("form.conflict_title")).toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: "form.conflict_overwrite" }));
    await user.click(screen.getByRole("button", { name: "form.save" }));

    await waitFor(() => expect(patchMock).toHaveBeenLastCalledWith("/settings", { backup_keep: 14 }, { ifMatch: 2 }));
  });

  it("shows Conflict on Off-site copy version conflict and retries with the draft's version", async () => {
    let offsiteCalls = 0;
    const savedS3 = {
      kind: "s3" as const,
      s3: { endpoint: "https://s3.example.com", region: "us-east-1", bucket: "b1", prefix: "", access_key_id: "AKIA", path_style: true },
      secret_set: true,
      version: 1,
    };
    setupGets({
      offsite: () => (++offsiteCalls === 1 ? savedS3 : { ...savedS3, s3: { ...savedS3.s3, bucket: "b2" }, version: 2 }),
    });
    putMock
      .mockRejectedValueOnce(new ApiError(409, "version_conflict", "Changed meanwhile"))
      .mockResolvedValueOnce({ ...savedS3, s3: { ...savedS3.s3, bucket: "b3" }, version: 3 });

    const user = userEvent.setup();
    mount();

    const bucket = await screen.findByLabelText("offsite.bucket");
    await user.clear(bucket);
    await user.type(bucket, "b3");
    await user.click(screen.getByRole("button", { name: "form.save" }));

    await waitFor(() => expect(screen.getByText("form.conflict_title")).toBeInTheDocument());
    expect(screen.queryByText("common.network_error")).toBeNull();
    await user.click(screen.getByRole("button", { name: "form.conflict_overwrite" }));
    await user.click(screen.getByRole("button", { name: "form.save" }));

    await waitFor(() => expect(putMock).toHaveBeenLastCalledWith("/settings/backup-offsite", expect.objectContaining({ kind: "s3" }), { ifMatch: 2 }));
  });
});
