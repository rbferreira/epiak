// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Epiak's own lint rules. no-visible-literal: every text a person reads comes from the catalogs
// (Principle IX, spec 004 research R12), so JSX text and the visible attributes hold no words.

const visible = new Set(["title", "aria-label", "aria-description", "placeholder", "alt"]);
const hasWords = (s) => /[\p{L}\p{N}]/u.test(s);

const noVisibleLiteral = {
  meta: {
    type: "problem",
    docs: { description: "visible text must come from the catalogs, through t()" },
    messages: { literal: "Visible text must come from the catalogs: use t()." },
    schema: [],
  },
  create(context) {
    return {
      JSXText(node) {
        if (hasWords(node.value)) context.report({ node, messageId: "literal" });
      },
      JSXAttribute(node) {
        const name = typeof node.name.name === "string" ? node.name.name : "";
        const v = node.value;
        if (visible.has(name) && v && v.type === "Literal" && typeof v.value === "string" && hasWords(v.value)) {
          context.report({ node, messageId: "literal" });
        }
      },
    };
  },
};

export default { rules: { "no-visible-literal": noVisibleLiteral } };
