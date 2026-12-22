// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ApiError } from "../api/client";
import { changedFields, changedLabels, placeError, useForm } from "./useForm";

describe("placeError", () => {
  it("puts a field error under its field, with the API's message", () => {
    const e = new ApiError(400, "invalid_url", "The URL is not valid", { field: "url" });
    expect(placeError(e, "net")).toEqual({ fields: { url: "The URL is not valid" }, form: null, conflict: false });
  });
  it("puts an error without a field beside the save button", () => {
    expect(placeError(new ApiError(403, "forbidden", "Not allowed"), "net").form).toBe("Not allowed");
  });
  it("puts a field the screen does not draw beside the save button", () => {
    const e = new ApiError(400, "new_address_needs_key", "A new address needs a key", { field: "key" });
    expect(placeError(e, "net", (f) => f !== "key")).toEqual({ fields: {}, form: "A new address needs a key", conflict: false });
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

describe("changedLabels", () => {
  it("maps changed fields to their on-screen labels in the map's order, skipping version and duplicates", () => {
    const a = { name: "web1", address: "192.0.2.1", keep: 7, auto: false, version: 1 };
    const b = { name: "web1", address: "192.0.2.2", keep: 14, auto: true, version: 2 };
    expect(
      changedLabels(a, b, {
        auto: "Automatic backups",
        keep: "Backups kept",
        address: "Backups kept",
        name: "Name",
      }),
    ).toEqual(["Automatic backups", "Backups kept"]);
  });

  it("accepts a label function and skips keys whose label is empty", () => {
    const a = { a: 1, b: 2, c: 3 };
    const b = { a: 9, b: 2, c: 8 };
    const map: Record<string, string | undefined> = { a: "First", c: "" };
    expect(changedLabels(a, b, (k) => map[k])).toEqual(["First"]);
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

  it("shows the message of a failed conflict reload even when it names a field", async () => {
    const { result } = renderHook(() =>
      useForm(host, async () => {
        throw new ApiError(400, "bad", "Not readable", { field: "address" });
      }, "net"),
    );
    await act(async () => {
      await result.current.submit(async () => {
        throw new ApiError(409, "version_conflict", "Changed meanwhile");
      });
    });
    expect(result.current.formError).toBe("Not readable");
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

  it("lists changed fields by label and clears them on revert or save", async () => {
    const labels = { name: "Host name", address: "Address" };
    const { result } = renderHook(() => useForm(host, async () => host, "net"));
    expect(result.current.changes(labels)).toEqual([]);
    act(() => result.current.set("address", "192.0.2.9"));
    expect(result.current.changes(labels)).toEqual(["Address"]);
    act(() => result.current.set("name", "web2"));
    expect(result.current.changes(labels)).toEqual(["Host name", "Address"]);
    act(() => result.current.revert());
    expect(result.current.changes(labels)).toEqual([]);
    act(() => result.current.set("address", "192.0.2.10"));
    await act(async () => {
      await result.current.submit(async (d) => ({ ...d, version: 2 }));
    });
    expect(result.current.changes(labels)).toEqual([]);
  });
});
