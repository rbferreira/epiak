// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, del, get, post } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import { Confirm } from "../forms/Confirm";
import { Segmented } from "./Segmented";
import f from "../routes/Form.module.css";
import { relevant, reasonKey, type Link, type Matches, type Suggestion } from "./host-matches-data";
import s from "./HostMatches.module.css";

// HostMatches is the list of *Suggested matches* (spec 069, ADR-0017, #115): a machine known from
// several places (an agent, a plugin, a host added by hand) shows up once per place, and a
// suggestion says two of them may be one. Nothing is joined until an administrator confirms; a
// dismissed suggestion does not come back; a link can be split again. Given `host` it shows only
// what concerns that host (its page); without, every suggestion (the Hosts screen). Administrators
// only: the route is theirs, so the caller does not render it for anyone else.
export function HostMatches({ host }: { host?: string }) {
  const { t } = useTranslation();
  const live = useLive();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["host-matches"], queryFn: () => get<Matches>("/host-matches"), refetchInterval: refetchEvery(live) });
  const [joining, setJoining] = useState<Suggestion | null>(null);
  // The name the joined host keeps: the host's, or the one the plugin gave (#237).
  const [keep, setKeep] = useState<"host" | "with">("host");
  const startJoin = (g: Suggestion) => {
    setKeep("host");
    confirm.reset(); // a refusal of an earlier try is not about this one
    setJoining(g);
  };
  const [splitting, setSplitting] = useState<Link | null>(null);
  const done = () => Promise.all(["host-matches", "hosts", "host", "overview"].map((k) => qc.invalidateQueries({ queryKey: [k] })));
  const confirm = useMutation({
    mutationFn: (g: Suggestion) => post("/host-matches/confirm", { host: g.host, with: g.with, name: keep === "with" ? g.with : g.host }),
    onSuccess: () => {
      setJoining(null);
      return done();
    },
  });
  const dismiss = useMutation({
    mutationFn: (g: Suggestion) => post("/host-matches/dismiss", { host: g.host, with: g.with }),
    onSuccess: done,
  });
  const undo = useMutation({
    mutationFn: (l: Link) => del(`/host-matches/links/${l.id}`),
    onSuccess: () => {
      setSplitting(null);
      return done();
    },
  });
  if (q.isError) {
    return (
      <p className={s.error} role="alert">
        {t("matches.load_failed")}
      </p>
    );
  }
  const { suggestions, links } = relevant(q.data, host);
  if (suggestions.length === 0 && links.length === 0) return null;
  const message = (e: unknown) => (e instanceof ApiError ? e.message : t("common.network_error"));
  const failed = confirm.error ?? dismiss.error ?? undo.error;
  return (
    <section className={s.section} aria-labelledby={host ? undefined : "matches-title"} aria-label={host ? t("matches.title") : undefined}>
      {!host && (
        <>
          <h2 id="matches-title" className={s.heading}>
            {t("matches.title")}
          </h2>
          <p className={s.lede}>{t("matches.lede")}</p>
        </>
      )}
      {suggestions.map((g) => (
        <div key={g.host + "\n" + g.with} className={s.item}>
          <p className={s.text}>{t("matches.suggestion", { host: g.host, with: g.with, plugin: g.plugin })}</p>
          <p className={s.reasons}>
            <span>{t("matches.because")}</span>
            {g.reasons.map((r) => (
              <span key={r.kind + r.value} className={s.reason}>
                {t(reasonKey(r.kind), { kind: r.kind })}
                {r.value && r.kind !== "machine-id" && <code className={s.value}>{r.value}</code>}
              </span>
            ))}
          </p>
          <div className={s.actions}>
            <button type="button" className={f.secondary} disabled={confirm.isPending || dismiss.isPending} onClick={() => startJoin(g)}>
              {t("matches.join")}
            </button>
            <button type="button" className={f.secondary} disabled={confirm.isPending || dismiss.isPending} onClick={() => dismiss.mutate(g)}>
              {t("matches.dismiss")}
            </button>
          </div>
        </div>
      ))}
      {links.map((l) => (
        <div key={l.id} className={s.item}>
          <p className={s.text}>{t("matches.linked", { host: l.host, object: l.object, plugin: l.plugin, absorbed: l.absorbed })}</p>
          <p className={s.reasons}>{l.auto ? t("matches.linked_auto") : t("matches.linked_confirmed")}</p>
          <div className={s.actions}>
            <button type="button" className={f.secondary} disabled={undo.isPending} onClick={() => {
                undo.reset();
                setSplitting(l);
              }}>
              {t("matches.undo")}
            </button>
          </div>
        </div>
      ))}
      {failed && (
        <p className={s.error} role="alert">
          {message(failed)}
        </p>
      )}
      <Confirm
        open={joining !== null}
        title={t("matches.join_title", { host: joining?.host, with: joining?.with })}
        body={t("matches.join_body", { host: joining?.host, with: joining?.with, plugin: joining?.plugin })}
        consequences={[
          t("matches.join_removes", { with: joining?.with }),
          ...(keep === "with" ? [t("matches.join_renames", { host: joining?.host, with: joining?.with })] : []),
          t("matches.join_undo", { with: joining?.with }),
        ]}
        extra={
          joining && (
            <div className={s.keep}>
              <span className={s.keepLabel}>{t("matches.keep_name")}</span>
              <Segmented
                label={t("matches.keep_name")}
                value={keep}
                onChange={setKeep}
                options={[
                  { value: "host", label: joining.host },
                  { value: "with", label: joining.with },
                ]}
              />
            </div>
          )
        }
        action={t("matches.join")}
        busy={confirm.isPending}
        error={confirm.error ? message(confirm.error) : null}
        onConfirm={() => joining && confirm.mutate(joining)}
        onCancel={() => setJoining(null)}
      />
      <Confirm
        open={splitting !== null}
        title={t("matches.undo_title", { host: splitting?.host })}
        body={t("matches.undo_body", { host: splitting?.host, absorbed: splitting?.absorbed, object: splitting?.object })}
        action={t("matches.undo")}
        busy={undo.isPending}
        error={undo.error ? message(undo.error) : null}
        onConfirm={() => splitting && undo.mutate(splitting)}
        onCancel={() => setSplitting(null)}
      />
    </section>
  );
}
