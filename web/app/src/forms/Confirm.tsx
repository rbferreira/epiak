// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Dialog from "@radix-ui/react-dialog";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import f from "../routes/Form.module.css";
import s from "./Forms.module.css";

interface Props {
  open: boolean;
  title: string;
  body?: string;
  consequences?: string[]; // what the action takes with it and what it keeps (spec 004 FR-014)
  action: string;
  danger?: boolean;
  busy?: boolean;
  error?: string | null;
  extra?: ReactNode; // another way out, offered after what the action takes (a removal that comes back: disable)
  onConfirm: () => void;
  onCancel: () => void;
}

// Confirm asks before an action with consequences (FR-004): what it is, what happens, then the
// choice. A removal's button is written in --crit, never filled (DESIGN.md §2).
export function Confirm({ open, title, body, consequences, action, danger, busy, error, extra, onConfirm, onCancel }: Props) {
  const { t } = useTranslation();
  return (
    <Dialog.Root open={open} onOpenChange={(o) => !o && onCancel()}>
      <Dialog.Portal>
        <Dialog.Overlay data-motion="fade" className={s.overlay} />
        <Dialog.Content className={s.dialog}>
          <Dialog.Title asChild>
            <h2>{title}</h2>
          </Dialog.Title>
          {/* What the action is and what it takes with it is the dialog's description, read after the title. */}
          {(body || (consequences && consequences.length > 0)) && (
            <Dialog.Description asChild>
              <div>
                {body && <p>{body}</p>}
                {consequences && consequences.length > 0 && (
                  <ul className={s.consequences}>
                    {consequences.map((c) => (
                      <li key={c}>{c}</li>
                    ))}
                  </ul>
                )}
              </div>
            </Dialog.Description>
          )}
          {extra}
          {error && (
            <p className={f.error} role="alert">
              {error}
            </p>
          )}
          <div className={s.buttons}>
            <Dialog.Close className={f.secondary}>{t("common.cancel")}</Dialog.Close>
            <button type="button" className={danger ? `${f.secondary} ${s.danger}` : f.primary} aria-busy={busy} disabled={busy} onClick={onConfirm}>
              {action}
            </button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
