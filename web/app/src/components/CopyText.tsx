// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Icon } from "./Icon";
import s from "./CopyText.module.css";

// How long "Copied" stays before the button says "Copy" again.
const COPIED_FOR = 2500;

// CopyText shows a text to copy, such as an install command or a secret shown once (FR-016). The
// text stays selectable where the clipboard is refused.
export function CopyText({ text }: { text: string }) {
  return (
    <div className={s.box}>
      <code className={s.text}>{text}</code>
      <CopyButton text={text} className={s.copy} />
    </div>
  );
}

// CopyButton copies a text. A copy confirms itself with a check mark that draws in, then the button
// returns to "Copy" (DESIGN.md §10).
export function CopyButton({ text, className }: { text: string; className?: string }) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(0); // the copy being confirmed, 0 for none
  const [refused, setRefused] = useState(false); // the browser would not copy (a page opened over plain HTTP)
  useEffect(() => {
    if (!copied && !refused) return;
    const back = window.setTimeout(() => {
      setCopied(0);
      setRefused(false);
    }, COPIED_FOR);
    return () => window.clearTimeout(back);
  }, [copied, refused]);
  return (
    <button
      type="button"
      className={className}
      aria-live="polite"
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          setRefused(false);
          setCopied((n) => n + 1);
        } catch {
          setCopied(0);
          setRefused(true);
        }
      }}
    >
      {refused ? (
        t("common.copy_by_hand")
      ) : copied ? (
        <span key={copied} className={s.done} data-motion="draw">
          <Icon name="check" size={14} />
          {t("common.copied")}
        </span>
      ) : (
        t("common.copy")
      )}
    </button>
  );
}
