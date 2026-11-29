// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ApiError } from "../api/client";
import { changedFields, placeError, useForm } from "./useForm";

describe("placeError", () => {
  it("puts a field error under its field, with the API's message", () => {
    const e = new ApiError(400, "invalid_url", "The URL is not valid", { field: "url" });
    expect(placeError(e, "net")).toEqual({ fields: { url: "The URL is not valid" }, form: null, conflict: false });
  });
  it("puts an error without a field beside the save button", () => {
    expect(placeError(new ApiError(403, "forbidden", "Not allowed"), "net").form).toBe("Not allowed");
  });
  it("says a version conflict is one", () => {
    expect(placeError(new ApiError(409, "version_conflict", "Changed"), "net").conflict).toBe(true);
  });
  it("falls back to the network message", () => {
    expect(placeError(new TypeError("fetch failed"), "No answer").form).toBe("No answer");
  });
});

describe("changedFields", () => {
  it("lists the fields that differ, version aside", () => {
    const a = { address: "192.0.2.1", labels: { site: "a" }, version: 3 };
    const b = { address: "192.0.2.1", labels: { site: "b" }, version: 4 };
    expect(changedFields(a, b)).toEqual(["labels"]);
  });
});

describe("useForm", () => {
  const host = { name: "web1", address: "192.0.2.1", version: 1 };

  it("tracks changes and keeps the draft when a field is refused", async () => {
    const { result } = renderHook(() => useForm(host, async () => host, "net"));
    expect(result.current.dirty).toBe(false);
    act(() => result.current.set("address", "nope"));
    expect(result.current.dirty).toBe(true);
    let ok = true;
    await act(async () => {
      ok = await result.current.submit(async () => {
        throw new ApiError(400, "invalid_address", "Not an address", { field: "address" });
      });
    });
    expect(ok).toBe(false);
    expect(result.current.errors).toEqual({ address: "Not an address" });
    expect(result.current.draft.address).toBe("nope");
    act(() => result.current.set("address", "192.0.2.9"));
    expect(result.current.errors).toEqual({});
  });

  it("reads the object again on a version conflict", async () => {
    const theirs = { ...host, address: "192.0.2.7", version: 2 };
    const { result } = renderHook(() => useForm(host, async () => theirs, "net"));
    act(() => result.current.set("address", "192.0.2.8"));
    await act(async () => {
      await result.current.submit(async () => {
        throw new ApiError(409, "version_conflict", "Changed meanwhile");
      });
    });
    expect(result.current.conflict).toEqual(theirs);
    expect(changedFields(host, result.current.conflict ?? host)).toEqual(["address"]);
    act(() => result.current.keepMine());
    expect(result.current.draft).toEqual({ ...host, address: "192.0.2.8", version: 2 });
    expect(result.current.conflict).toBeNull();
  });

  it("says so, and does not reject, when the newer version cannot be fetched", async () => {
    const { result } = renderHook(() =>
      useForm(host, async () => {
        throw new ApiError(404, "not_found", "Gone");
      }, "net"),
    );
    let ok = true;
    await act(async () => {
      ok = await result.current.submit(async () => {
        throw new ApiError(409, "version_conflict", "Changed meanwhile");
      });
    });
    expect(ok).toBe(false);
    expect(result.current.conflict).toBeNull();
    expect(result.current.formError).toBe("Gone");
  });

  it("takes the saved object as the new starting point", async () => {
    const { result } = renderHook(() => useForm(host, async () => host, "net"));
    act(() => result.current.set("address", "192.0.2.8"));
    await act(async () => {
      await result.current.submit(async (d) => ({ ...d, version: 2 }));
    });
    expect(result.current.dirty).toBe(false);
    expect(result.current.draft.version).toBe(2);
  });
});
