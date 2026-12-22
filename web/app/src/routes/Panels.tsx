// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Dialog from "@radix-ui/react-dialog";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useOutletContext } from "react-router";
import { ApiError, del, get, post } from "../api/client";
import { CopyText } from "../components/CopyText";
import { Segmented } from "../components/Segmented";
import { When } from "../components/When";
import { Confirm } from "../forms/Confirm";
import f from "./Form.module.css";
import p from "./Panels.module.css";
import { PanelCard, State } from "./PanelCard";
import { splitPanels, type Content, type PanelAccess } from "./panels-data";

interface Made {
  name: string;
  link: string;
  missing: boolean;
}

// NewPanel is the flow that makes a panel and ends on what to do next: the link, to copy, and the
// one line that says where to open it (spec 028).
function NewPanel({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const nameId = useId();
  const [name, setName] = useState("");
  const [content, setContent] = useState<Content>("overview");
  const [made, setMade] = useState<Made | null>(null);
  const create = useMutation({
    mutationFn: () => post<PanelAccess & { link: string; public_address_missing: boolean }>("/panels", { name: name.trim(), content }),
    onSuccess: (r) => {
      setMade({ name: r.name, link: r.public_address_missing ? window.location.origin + r.link : r.link, missing: r.public_address_missing });
      void qc.invalidateQueries({ queryKey: ["panels"] });
    },
  });
  const submit = (ev: FormEvent) => {
    ev.preventDefault();
    create.mutate();
  };
  return (
    <Dialog.Root open onOpenChange={(o) => !o && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay data-motion="fade" className={p.overlay} />
        <Dialog.Content className={p.dialog} aria-describedby={undefined}>
          {made ? (
            <>
              <Dialog.Title>{t("panels.made_title", { name: made.name })}</Dialog.Title>
              <div className={p.made} role="status">
                <p className={p.tv}>{t("panels.open_on_tv")}</p>
                <CopyText text={made.link} />
                <p className={p.hint}>{t("panels.link_once")}</p>
                {made.missing && <p className={p.hint}>{t("panels.public_missing")}</p>}
              </div>
              <div className={p.dialogButtons}>
                <Dialog.Close className={f.primary}>{t("showpanel.close")}</Dialog.Close>
              </div>
            </>
          ) : (
            <form onSubmit={submit} className={p.newForm}>
              <Dialog.Title>{t("panels.new_title")}</Dialog.Title>
              <div className={f.field}>
                <label htmlFor={nameId}>{t("panels.name")}</label>
                <input id={nameId} value={name} onChange={(e) => setName(e.target.value)} required maxLength={60} autoComplete="off" autoFocus />
              </div>
              <div className={f.field}>
                <span className={f.legend}>{t("panels.content")}</span>
                <Segmented<Content>
                  label={t("panels.content")}
                  value={content}
                  onChange={setContent}
                  options={[
                    { value: "overview", label: t("panels.seg.overview") },
                    { value: "charts", label: t("panels.seg.charts") },
                    { value: "charts_alerts", label: t("panels.seg.both") },
                  ]}
                />
                <p className={p.hint}>{t("panels.content_hint." + content)}</p>
              </div>
              {content !== "overview" && <p className={p.hint}>{t("panels.new_charts_later")}</p>}
              {create.error && <p className={f.error} role="alert">{create.error instanceof ApiError ? create.error.message : String(create.error)}</p>}
              <div className={p.dialogButtons}>
                <Dialog.Close className={f.secondary}>{t("common.cancel")}</Dialog.Close>
                <button className={f.primary} disabled={create.isPending || name.trim() === ""}>
                  {t("panels.create")}
                </button>
              </div>
            </form>
          )}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

// Panels is where administrators create and revoke panel accesses and choose what each shows
// (FR-018, FR-020, spec 024, spec 028): a card per live panel, the revoked ones folded away.
export default function Panels() {
  const { t } = useTranslation();
  const tabs = useOutletContext<ReactNode>();
  const qc = useQueryClient();
  const list = useQuery({ queryKey: ["panels"], queryFn: () => get<PanelAccess[]>("/panels") });
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState<PanelAccess | null>(null);
  const revoke = useMutation({
    mutationFn: (id: number) => del(`/panels/${id}`),
    onSuccess: () => {
      setRevoking(null);
      void qc.invalidateQueries({ queryKey: ["panels"] });
    },
  });
  const { live, revoked } = splitPanels(list.data ?? []);

  return (
    <section className={p.page}>
      <header className={p.head}>
        <div>
          <h1>{t("panels.heading")}</h1>
          <p className={p.lead}>{t("panels.explain")}</p>
        </div>
        <div className={p.headActions}>
          {tabs}
          <button type="button" className={f.secondary} onClick={() => setCreating(true)}>
            {t("panels.new")}
          </button>
        </div>
      </header>
      {list.isSuccess && live.length === 0 && (
        <ol className={p.steps} aria-label={t("panels.steps")}>
          {(["1", "2", "3"] as const).map((n) => (
            <li key={n}>
              <b>{n}</b>
              <strong>{t(`panels.step${n}_title`)}</strong>
              <span>{t(`panels.step${n}_body`)}</span>
            </li>
          ))}
        </ol>
      )}
      {live.length > 0 && (
        <div className={p.cards}>
          {live.map((x) => (
            <PanelCard key={x.id} panel={x} onRevoke={() => setRevoking(x)} />
          ))}
        </div>
      )}
      {revoked.length > 0 && (
        <details className={p.revoked}>
          <summary>{t("panels.revoked_title", { n: revoked.length })}</summary>
          <ul>
            {revoked.map((x) => (
              <li key={x.id}>
                <strong>{x.name}</strong>
                <State state="revoked" />
                <span className={p.seen}>
                  <span className={p.seenLabel}>{t("panels.last_contact")}</span>
                  {x.last_seen_at ? <When at={x.last_seen_at} since /> : <span className={p.seenNone}>–</span>}
                </span>
              </li>
            ))}
          </ul>
        </details>
      )}
      {creating && <NewPanel onClose={() => setCreating(false)} />}
      <Confirm
        open={revoking !== null}
        title={t("panels.revoke_title", { name: revoking?.name })}
        body={t("panels.revoke_body")}
        action={t("panels.revoke")}
        danger
        busy={revoke.isPending}
        error={revoke.error ? revoke.error.message : null}
        onConfirm={() => revoking && revoke.mutate(revoking.id)}
        onCancel={() => setRevoking(null)}
      />
    </section>
  );
}
