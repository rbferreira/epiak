// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Dialog from "@radix-ui/react-dialog";
import { useTranslation } from "react-i18next";
import f from "../routes/Form.module.css";
import { lines, split, type BulkPlan } from "./bulk-plan";
import s from "./Forms.module.css";

interface Props {
  plan: BulkPlan;
  busy?: boolean;
  error?: string | null;
  onConfirm: () => void;
  onCancel: () => void;
}

// BulkConfirm asks before a bulk disable, enable or removal (spec 017): every object by name with
// what the action takes with it, then what is skipped and why, then the choice. The list is the
// server's plan; with nothing to do there is no button to press. A removal's button is --crit,
// never filled, and states how many (DESIGN.md §2, §4).
export function BulkConfirm({ plan, busy, error, onConfirm, onCancel }: Props) {
  const { t } = useTranslation();
  const { apply, skip } = split(plan);
  const tr = (k: string, o?: Record<string, unknown>) => t(k, o);
  const remove = plan.action === "remove";
  return (
    <Dialog.Root open onOpenChange={(o) => !o && onCancel()}>
      <Dialog.Portal>
        <Dialog.Overlay data-motion="fade" className={s.overlay} />
        <Dialog.Content className={`${s.dialog} ${s.wide}`}>
          <Dialog.Title asChild>
            <h2>{t(`bulk.confirm.${plan.action}`, { count: apply.length })}</h2>
          </Dialog.Title>
          <Dialog.Description asChild>
            <div>
              {apply.length > 0 && (
                <ul className={s.plan}>
                  {apply.map((i) => (
                    <li key={i.object}>
                      <span className={s.example}>{i.name}</span>
                      {lines(plan.action, i.takes, tr, i.kind).length > 0 && (
                        <ul className={s.consequences}>
                          {lines(plan.action, i.takes, tr, i.kind).map((l) => (
                            <li key={l}>{l}</li>
                          ))}
                        </ul>
                      )}
                    </li>
                  ))}
                </ul>
              )}
              {remove && apply.length > 0 && <p>{t("bulk.remove_history")}</p>}
              {skip.length > 0 && (
                <>
                  <h3 className={s.planHead}>{t("bulk.skipped", { count: skip.length })}</h3>
                  <ul className={s.plan}>
                    {skip.map((i) => (
                      <li key={i.object}>
                        <span className={s.example}>{i.name}</span>: {t("bulk.skip." + (i.reason ?? ""))}
                      </li>
                    ))}
                  </ul>
                </>
              )}
            </div>
          </Dialog.Description>
          {error && (
            <p className={f.error} role="alert">
              {error}
            </p>
          )}
          <div className={s.buttons}>
            <Dialog.Close className={f.secondary}>{t("common.cancel")}</Dialog.Close>
            {apply.length > 0 && (
              <button type="button" className={remove ? `${f.secondary} ${s.danger}` : f.primary} aria-busy={busy} disabled={busy} onClick={onConfirm}>
                {t(`bulk.do.${plan.action}`, { count: apply.length })}
              </button>
            )}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
