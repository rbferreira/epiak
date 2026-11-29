// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The JSON expectation of an HTTP check (spec 080), checked in the editor before it is saved. The
// rules are the server's (internal/jsonexpect); the server has the last word.

export const jsonOps = ["exists", "equals", "not_equals", "contains", "greater_than", "less_than"] as const;
export type JsonOp = (typeof jsonOps)[number];

const MAX_STEPS = 16;
const MAX_PATH = 256;
const MAX_VALUE = 200;

// Lengths are in characters (code points), as the server counts them; .length would count the two
// halves of an emoji.
const chars = (s: string): number => [...s].length;

// The one shape of number the server accepts: digits with a sign, a fraction and an exponent; no
// hex, no blank, no "Infinity".
export const isDecimal = (s: string): boolean => /^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$/.test(s.trim());

// pathSteps reads "data.items[0].state", `"build.number"` or "[0].id" into how many steps it has,
// or null when it does not parse. A key with a dot, a bracket or a quote in it is in double quotes.
export function pathSteps(path: string): number | null {
  if (path === "" || chars(path) > MAX_PATH) return null;
  let steps = 0;
  let i = 0;
  const key = (): boolean => {
    if (path[i] === '"') {
      let any = false;
      for (i++; i < path.length; i++) {
        const c = path[i];
        if (c === "\\") {
          if (path[i + 1] !== '"' && path[i + 1] !== "\\") return false;
          i++;
          any = true;
        } else if (c === '"') {
          i++;
          return any;
        } else any = true;
      }
      return false;
    }
    const start = i;
    while (i < path.length && !'.[]"'.includes(path[i] as string)) i++;
    return i > start && !/\s/.test(path.slice(start, i));
  };
  while (i < path.length) {
    if (steps >= MAX_STEPS) return null;
    if (path[i] === "[") {
      const end = path.indexOf("]", i);
      const n = end < 0 ? "" : path.slice(i + 1, end);
      if (!/^\d+$/.test(n) || Number(n) > 1_000_000) return null;
      i = end + 1;
    } else if (path[i] === "." && steps > 0) {
      i++;
      if (i >= path.length || path[i] === "." || path[i] === "[" || !key()) return null;
    } else if (steps === 0) {
      if (!key()) return null;
    } else return null;
    steps++;
  }
  return steps;
}

export interface JsonParams {
  json_path?: string;
  json_op?: string;
  json_value?: string;
}

export interface JsonErrors {
  json_path?: string;
  json_value?: string;
}

// jsonErrors names, as catalog keys, what is wrong with the expectation. An empty path is no
// expectation at all, whatever is left in the comparison: cleanJson drops it, so it is no error.
export function jsonErrors(p: JsonParams): JsonErrors {
  const path = (p.json_path ?? "").trim();
  const op = p.json_op || "exists";
  const value = p.json_value ?? "";
  const out: JsonErrors = {};
  if (path === "") return out;
  if (pathSteps(path) === null) out.json_path = "checkform.json_path_invalid";
  if (op !== "exists") {
    if (value === "" || chars(value) > MAX_VALUE) out.json_value = "checkform.json_value_needed";
    else if ((op === "greater_than" || op === "less_than") && !isDecimal(value)) out.json_value = "checkform.json_value_number";
  }
  return out;
}

// cleanJson drops what the server would refuse: a comparison and a value with no path, a value
// with exists.
export function cleanJson<T extends JsonParams>(p: T): T {
  const out = { ...p };
  if (!(out.json_path ?? "").trim()) {
    delete out.json_path;
    delete out.json_op;
    delete out.json_value;
  } else if (!out.json_op || out.json_op === "exists") {
    delete out.json_value;
  }
  return out;
}
