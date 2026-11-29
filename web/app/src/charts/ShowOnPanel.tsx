// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Dialog from "@radix-ui/react-dialog";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, get, post } from "../api/client";
import { useMe } from "../api/session";
import { CopyText } from "../components/CopyText";
import type { PinnedInput } from "./Pin";
import s from "./ShowOnPanel.module.css";

interface PanelRow {
  id: number;
  name: string;
  state: "waiting" | "expired" | "claimed" | "revoked";
  content: "overview" | "charts" | "charts_alerts";
}

interface Made {
  link: string;
  missing: boolean;
}

// panelLink is the link as the person should open it: relative when the public address is not set.
export function panelLink(link: string, missing: boolean): string {
  return missing ? window.location.origin + link : link;
}

// ShowOnPanel copies charts to a panel's board (spec 024): a new panel, or one that exists. Only
// administrators manage panels, so nobody else sees the button.
export function ShowOnPanel({ charts, label }: { charts: PinnedInput[]; label?: string }) {
  const { t } = useTranslation();
  const me = useMe();
  const qc = useQueryClient();
  const nameId = useId();
  const [open, setOpen] = useState(false);
  const [target, setTarget] = useState("new");
  const [made, setMade] = useState<Made | null>(null);
  const [added, setAdded] = useState<string | null>(null);
  const panels = useQuery({ queryKey: ["panels"], queryFn: () => get<PanelRow[]>("/panels"), enabled: open });
  const live = (panels.data ?? []).filter((p) => p.state !== "revoked");
  const chosen = live.find((p) => String(p.id) === target);

  const send = useMutation({
    mutationFn: async (name: string) => {
      if (chosen) {
        await post(`/panels/${chosen.id}/charts`, { charts });
        return null;
      }
      return post<{ link: string; public_address_missing: boolean }>("/panels", { name, content: "charts", charts });
    },
    onSuccess: (p) => {
      if (p) setMade({ link: panelLink(p.link, p.public_address_missing), missing: p.public_address_missing });
      else setAdded(chosen?.name ?? "");
      void qc.invalidateQueries({ queryKey: ["panels"] });
      void qc.invalidateQueries({ queryKey: ["panel-board"] });
    },
  });

  if (me.data?.role !== "admin" || charts.length === 0) return null;
  const close = (o: boolean) => {
    setOpen(o);
    if (!o) {
      setMade(null);
      setAdded(null);
      setTarget("new");
      send.reset();
    }
  };
  const submit = (ev: FormEvent<HTMLFormElement>) => {
    ev.preventDefault();
    send.mutate(String(new FormData(ev.currentTarget).get("name") ?? "").trim());
  };
  const done = made !== null || added !== null;

  return (
    <Dialog.Root open={open} onOpenChange={close}>
      <Dialog.Trigger className={s.open} aria-label={label ?? t("showpanel.button")}>
        {label ?? (
          <>
            <span className={s.long}>{t("showpanel.button")}</span>
            <span className={s.short} aria-hidden="true">
              {t("showpanel.short")}
            </span>
          </>
        )}
      </Dialog.Trigger>
      <Dialog.Portal>
        <Dialog.Overlay data-motion="fade" className={s.overlay} />
        <Dialog.Content className={s.dialog}>
          <Dialog.Title>{t("showpanel.title")}</Dialog.Title>
          <Dialog.Description className={s.hint}>{t("showpanel.count", { count: charts.length })}</Dialog.Description>
          {done ? (
            <>
              {made ? (
                <div role="status" className={s.stack}>
                  <p>{t("showpanel.done_new")}</p>
                  <CopyText text={made.link} />
                  {made.missing && <p className={s.hint}>{t("panels.public_missing")}</p>}
                </div>
              ) : (
                <p role="status">{t("showpanel.done_existing", { name: added })}</p>
              )}
              <div className={s.buttons}>
                <Link to="/charts/panels" className={s.secondary} onClick={() => close(false)}>
                  {t("showpanel.manage")}
                </Link>
                <Dialog.Close className={s.primary}>{t("showpanel.close")}</Dialog.Close>
              </div>
            </>
          ) : (
            <form onSubmit={submit} className={s.stack}>
              <fieldset className={s.choices}>
                <legend className={s.hint}>{t("showpanel.target")}</legend>
                <label className={s.choice}>
                  <input type="radio" name="target" checked={target === "new"} onChange={() => setTarget("new")} />
                  <span>{t("showpanel.new")}</span>
                </label>
                {live.map((p) => (
                  <label key={p.id} className={s.choice}>
                    <input type="radio" name="target" checked={target === String(p.id)} onChange={() => setTarget(String(p.id))} />
                    <span>{p.name}</span>
                    <small>{t("panels.content." + p.content)}</small>
                  </label>
                ))}
              </fieldset>
              {!chosen && (
                <div className={s.field}>
                  <label htmlFor={nameId}>{t("panels.name")}</label>
                  <input id={nameId} name="name" required maxLength={60} autoComplete="off" />
                </div>
              )}
              {chosen?.content === "overview" && <p className={s.hint}>{t("showpanel.overview_hint")}</p>}
              <p className={s.hint}>{t("showpanel.copy_note")}</p>
              {send.error && (
                <p className={s.error} role="alert">
                  {send.error instanceof ApiError ? send.error.message : t("showpanel.failed")}
                </p>
              )}
              <div className={s.buttons}>
                <Dialog.Close className={s.secondary}>{t("common.cancel")}</Dialog.Close>
                <button className={s.primary} disabled={send.isPending}>
                  {t("showpanel.submit")}
                </button>
              </div>
            </form>
          )}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
