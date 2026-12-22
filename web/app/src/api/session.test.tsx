// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
const postMock = vi.fn();
vi.mock("./client", async (orig) => ({
  ...(await orig<typeof import("./client")>()),
  get: (...a: unknown[]) => getMock(...a),
  post: (...a: unknown[]) => postMock(...a),
}));

import { ApiError } from "./client";
import { meKey, useLogout, useMe } from "./session";

const me = { id: 1, username: "u", role: "admin", kind: "user", must_change_password: false, disabled: false, version: 1 };

function setup() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
  return { qc, wrapper };
}

beforeEach(() => {
  getMock.mockReset();
  postMock.mockReset();
});

describe("useMe", () => {
  it("keeps the person known when the server cannot be reached for a moment", async () => {
    const { qc, wrapper } = setup();
    getMock.mockResolvedValueOnce(me);
    const { result } = renderHook(() => useMe(), { wrapper });
    await waitFor(() => expect(result.current.data).toEqual(me));
    getMock.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    await qc.invalidateQueries({ queryKey: meKey });
    expect(getMock).toHaveBeenCalledTimes(2);
    expect(qc.getQueryState(meKey)?.error).toBeInstanceOf(TypeError);
    expect(result.current.data).toEqual(me);
  });

  it("is an error, not a signed-out person, when nothing is known and the server fails", async () => {
    const { wrapper } = setup();
    getMock.mockRejectedValue(new ApiError(502, "http_502", "Bad Gateway"));
    const { result } = renderHook(() => useMe(), { wrapper });
    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(result.current.data).toBeUndefined();
  });

  it("is null on a 401, and forgets what the person saw", async () => {
    const { qc, wrapper } = setup();
    qc.setQueryData(["overview"], { incidents: [1] });
    getMock.mockRejectedValue(new ApiError(401, "unauthorized", "Sign in"));
    const { result } = renderHook(() => useMe(), { wrapper });
    await waitFor(() => expect(result.current.data).toBeNull());
    expect(qc.getQueryData(["overview"])).toBeUndefined();
  });
});

describe("useLogout", () => {
  it("leaves the session as it was when the server could not end it", async () => {
    const { qc, wrapper } = setup();
    qc.setQueryData(meKey, me);
    postMock.mockRejectedValue(new TypeError("Failed to fetch"));
    const { result } = renderHook(() => useLogout(), { wrapper });
    await expect(result.current()).rejects.toThrow("Failed to fetch");
    expect(qc.getQueryData(meKey)).toEqual(me);
  });

  it("signs out, and forgets what was cached, once the server ended it or had no session left", async () => {
    for (const outcome of [() => Promise.resolve({}), () => Promise.reject(new ApiError(401, "unauthorized", "Sign in"))]) {
      const { qc, wrapper } = setup();
      qc.setQueryData(meKey, me);
      qc.setQueryData(["overview"], { incidents: [1] });
      postMock.mockImplementation(outcome);
      const { result } = renderHook(() => useLogout(), { wrapper });
      await result.current();
      expect(qc.getQueryData(meKey)).toBeNull();
      expect(qc.getQueryData(["overview"])).toBeUndefined();
    }
  });
});
