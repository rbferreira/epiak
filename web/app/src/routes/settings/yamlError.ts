// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// lineOf reads the line the server reports in a configuration file's error (spec 050): yaml.v3
// writes "line N" for a syntax error or an unknown field. An object error names no line, and none
// is made up. The number is 1-based, as in the file.
export function lineOf(detail: unknown): number | null {
  if (typeof detail !== "string") return null;
  const m = /\bline (\d+)\b/.exec(detail);
  if (!m) return null;
  const n = Number(m[1]);
  return Number.isSafeInteger(n) && n > 0 ? n : null;
}

// offsetOfLine is the index in text where line (1-based) starts; past the end, the text's end.
export function offsetOfLine(text: string, line: number): number {
  let at = 0;
  for (let i = 1; i < line; i++) {
    const next = text.indexOf("\n", at);
    if (next < 0) return text.length;
    at = next + 1;
  }
  return at;
}
