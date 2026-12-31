// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId } from "react";
import { useTranslation } from "react-i18next";
import { del, post } from "../api/client";
import { dayTime, useTimeZone } from "./Time";
import { kernelFaultSay, type KernelFaultView } from "./kernelFaultModel";
import s from "./KernelFaultPanel.module.css";

// KernelFaultPanel is spec 121's "known fault" on the page of a kernel fault incident: a fault a
// kernel release logs at every boot can be accepted for that kernel, which closes the incident and
// keeps Epiak quiet until the kernel logs another fault or another kernel is installed.
export function KernelFaultPanel({ incident, view, open, canEdit }: { incident: number; view: KernelFaultView | null | undefined; open: boolean; canEdit: boolean }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const qc = useQueryClient();
  const id = useId();
  const done = () => {
    void qc.invalidateQueries({ queryKey: ["incident", String(incident)] });
    void qc.invalidateQueries({ queryKey: ["overview"] });
    void qc.invalidateQueries({ queryKey: ["incidents"] });
  };
  const accept = useMutation({ mutationFn: () => post(`/incidents/${incident}/kernel-fault/accept`), onSuccess: done });
  const stop = useMutation({ mutationFn: () => del(`/incidents/${incident}/kernel-fault/accept`), onSuccess: done });
  const say = kernelFaultSay(view, open);
  if (!view || !say) return null;
  const failed = (accept.submittedAt > stop.submittedAt ? accept.error : stop.error) as Error | null;
  const acc = view.accepted;

  return (
    <section className={s.panel} aria-labelledby={id + "-title"} data-state={say}>
      <div className={s.head}>
        <h2 id={id + "-title"}>{t("kernel_fault.title")}</h2>
        {canEdit && (say === "offer" || say === "accepted") && (
          <div className={s.actions}>
            {say === "offer" ? (
              <button type="button" className={s.secondary} onClick={() => accept.mutate()} aria-busy={accept.isPending} disabled={accept.isPending}>
                {t("kernel_fault.accept")}
              </button>
            ) : (
              <button type="button" className={s.secondary} onClick={() => stop.mutate()} aria-busy={stop.isPending} disabled={stop.isPending}>
                {t("kernel_fault.stop")}
              </button>
            )}
          </div>
        )}
      </div>
      <div className={s.main}>
        {say === "accepted" && acc && (
          <>
            <p className={s.what}>{t("kernel_fault.accepted", { by: acc.by, fault: acc.fault, release: acc.release, when: dayTime(acc.at, i18n.language, tz) })}</p>
            <p className={s.muted}>{t("kernel_fault.accepted_until")}</p>
          </>
        )}
        {say === "offer" && (
          <>
            <p className={s.what}>{t("kernel_fault.offer", { fault: view.fault, release: view.release })}</p>
            <p className={s.muted}>{t(canEdit ? "kernel_fault.offer_hint" : "kernel_fault.offer_admin")}</p>
          </>
        )}
        {say === "several" && <p className={s.muted}>{t("kernel_fault.several")}</p>}
        {say === "unread" && <p className={s.muted}>{t("kernel_fault.unread")}</p>}
        {failed && (
          <p className={s.error} role="alert">
            {failed.message}
          </p>
        )}
      </div>
    </section>
  );
}
