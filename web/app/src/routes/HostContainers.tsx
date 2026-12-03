// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The Containers section of a host's page (spec 081, FR-030): the containers of a host with a Docker
// or Podman engine, in the house list pattern (DESIGN.md §4). What needs someone comes first; a row
// is two lines at most; the section is not there when the host has no engine.
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { get } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import { can, useMe } from "../api/session";
import { useNow } from "../components/useNow";
import { TextField } from "../forms/fields";
import { ContainerHead, ContainerRow } from "./ContainerRow";
import m from "./Containers.module.css";
import { COLLAPSE, FILTER, headerOf, shown, tally, visible, type HostContainers as Data } from "./containersModel";
import { useContainerUsage } from "./containersUsage";
import type { Overview } from "./overview-data";
import f from "./Form.module.css";
import c from "./settings/Lists.module.css";

export function HostContainers({ host }: { host: string }) {
  const { t } = useTranslation();
  const live = useLive();
  const now = useNow();
  const me = useMe().data;
  const [text, setText] = useState("");
  const [all, setAll] = useState(false);
  const q = useQuery({
    queryKey: ["host", host, "containers"],
    queryFn: () => get<Data>(`/hosts/${encodeURIComponent(host)}/containers`),
    refetchInterval: refetchEvery(live),
    staleTime: 15_000,
    retry: 0,
  });
  const overview = useQuery({
    queryKey: ["overview"],
    queryFn: () => get<Overview>("/overview"),
    refetchInterval: refetchEvery(live),
    staleTime: 15_000,
    retry: 0,
  });
  const incidentSeverity = new Map((overview.data?.incidents ?? []).map((i) => [i.id, i.severity]));
  const usage = useContainerUsage(host);
  // No engine on this host, or the answer did not come: no section, not an empty one.
  if (!q.data || !shown(q.data)) return null;
  const h = headerOf(q.data);
  const list = q.data.containers;
  const v = visible(list, text, all);
  const needs = tally(list).attention;
  const operator = can(me, "operator");
  return (
    <section className={m.section} aria-labelledby="containers">
      <div className={m.head}>
        <h2 id="containers" className={m.heading}>
          {t("containers.title")}
        </h2>
        <p className={m.tally} role="status">
          {h.engine && <span>{h.engine} · </span>}
          <strong>{t("containers.n_running", { count: h.running })}</strong> · {t("containers.n_stopped", { count: h.stopped })}
          {h.omitted > 0 && <span> · {t("containers.omitted", { count: h.omitted })}</span>}
        </p>
      </div>
      <p className={m.help}>{t("containers.help")}</p>
      {h.note !== "" && <p className={c.notice}>{t("containers.note_" + h.note)}</p>}
      {list.length > FILTER && (
        <div className={m.tools}>
          <div className={c.search}>
            <TextField label={t("containers.filter")} value={text} onChange={setText} placeholder={t("containers.filter_hint")} spellCheck={false} type="search" />
          </div>
        </div>
      )}
      {list.length === 0 ? (
        <p className={c.empty}>{t("containers.empty")}</p>
      ) : v.rows.length === 0 && v.folded === 0 ? (
        <p className={c.empty}>{t("containers.none_found")}</p>
      ) : v.rows.length === 0 ? null : (
        <div className={c.wrap} role="region" aria-label={t("containers.list")}>
          <table className={c.table}>
            <ContainerHead />
            <tbody>
              {v.rows.map((k) => (
                <ContainerRow
                  key={k.name}
                  container={k}
                  usage={usage.data?.get(k.host + "/" + k.name)}
                  incidentSeverity={k.incident ? incidentSeverity.get(k.incident) : undefined}
                  operator={operator}
                  now={now}
                />
              ))}
            </tbody>
          </table>
        </div>
      )}
      {v.folded > 0 && (
        <p className={m.fold}>
          <span>{needs > 0 ? t("containers.folded_attention", { count: v.folded }) : t("containers.folded", { count: v.folded })}</span>
          <button type="button" className={f.secondary} onClick={() => setAll(true)}>
            {t("containers.show_all", { count: list.length })}
          </button>
        </p>
      )}
      {all && list.length > COLLAPSE && (
        <p className={m.fold}>
          <button type="button" className={f.secondary} onClick={() => setAll(false)}>
            {t("containers.show_less")}
          </button>
        </p>
      )}
    </section>
  );
}
