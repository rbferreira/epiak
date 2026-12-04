// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type DragEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useOutletContext } from "react-router";
import { Chart } from "../charts/Chart";
import type { PinnedInput } from "../charts/Pin";
import { ShowOnPanel } from "../charts/ShowOnPanel";
import { periods, toQueries, type PackageChart } from "../charts/host";
import type { SeriesQuery, Unit } from "../charts/query";
import { ApiError, call, del, get, patch } from "../api/client";
import { Empty } from "../components/Empty";
import h from "./Host.module.css";
import s from "./MyCharts.module.css";

export interface Pinned {
  id: number;
  title: string;
  kind: "host" | "query";
  host?: string;
  chart?: string;
  expr?: string;
  unit?: string;
  period: string;
  version: number;
}

// asInput is a pinned chart as a panel's board takes it: its definition, none of the user's own
// bookkeeping (spec 024).
export function asInput(p: Pinned): PinnedInput | null {
  if (p.kind === "host") return p.host && p.chart ? { title: p.title, kind: "host", host: p.host, chart: p.chart, period: p.period } : null;
  return p.expr ? { title: p.title, kind: "query", expr: p.expr, unit: p.unit ?? "none", period: p.period } : null;
}

// moved returns ids with the one at from placed at to.
export function moved(ids: number[], from: number, to: number): number[] {
  const out = [...ids];
  const [x] = out.splice(from, 1);
  if (x !== undefined) out.splice(to, 0, x);
  return out;
}

// definition is a pinned chart's queries: a host chart's come from the host's package, as its page
// shows them (spec 005).
function definition(p: Pinned, charts: Map<string, PackageChart[]>): { queries: SeriesQuery[]; unit: Unit } | null {
  if (p.kind === "host") {
    const c = p.host ? charts.get(p.host)?.find((x) => x.id === p.chart) : undefined;
    return c ? { queries: toQueries(c), unit: c.unit } : null;
  }
  return p.expr ? { queries: [{ expr: p.expr }], unit: (p.unit ?? "none") as Unit } : null;
}

// MyCharts is the user's pinned charts in a grid (ADR-0009): reordered by dragging, or with the
// move buttons from the keyboard; kept on the server, so every device shows the same.
export default function MyCharts() {
  const { t } = useTranslation();
  const tabs = useOutletContext<ReactNode>();
  const qc = useQueryClient();
  const list = useQuery({ queryKey: ["mycharts"], queryFn: () => get<Pinned[]>("/me/charts") });
  // The charts of every host with a pinned chart, as their pages get them.
  const hosts = [...new Set((list.data ?? []).filter((p) => p.kind === "host" && p.host).map((p) => p.host as string))];
  const hostQueries = useQueries({
    queries: hosts.map((name) => ({
      queryKey: ["host", name],
      queryFn: () => get<{ charts?: PackageChart[] }>(`/hosts/${encodeURIComponent(name)}`),
      staleTime: 60_000,
    })),
  });
  const charts = new Map<string, PackageChart[]>();
  hosts.forEach((name, i) => charts.set(name, hostQueries[i]?.data?.charts ?? []));
  const [dragging, setDragging] = useState<number | null>(null);
  const order = useMutation({
    mutationFn: (ids: number[]) => call("PUT", "/me/charts/order", { ids }),
    onMutate: (ids) => {
      const prev = qc.getQueryData<Pinned[]>(["mycharts"]) ?? [];
      qc.setQueryData(["mycharts"], ids.map((id) => prev.find((p) => p.id === id)).filter(Boolean));
    },
    onSettled: () => qc.invalidateQueries({ queryKey: ["mycharts"] }),
  });
  const remove = useMutation({
    mutationFn: (p: Pinned) => del(`/me/charts/${p.id}`, { ifMatch: p.version }),
    onSettled: () => qc.invalidateQueries({ queryKey: ["mycharts"] }),
  });
  // A chart's title is the person's own (spec 006 T061).
  const [renaming, setRenaming] = useState<{ id: number; title: string } | null>(null);
  const rename = useMutation({
    mutationFn: ({ p, title }: { p: Pinned; title: string }) => patch(`/me/charts/${p.id}`, { title }, { ifMatch: p.version }),
    onSuccess: () => setRenaming(null),
    onSettled: () => qc.invalidateQueries({ queryKey: ["mycharts"] }),
  });

  const items = list.data ?? [];
  const inputs = items.map(asInput).filter((x): x is PinnedInput => x !== null);
  const ids = items.map((p) => p.id);
  const move = (from: number, to: number) => {
    if (to < 0 || to >= ids.length || from === to) return;
    order.mutate(moved(ids, from, to));
  };

  if (list.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  return (
    <section className={s.page}>
      <div className={s.head}>
        <h1>{t("nav.charts")}</h1>
        <div className={s.headRight}>
          <ShowOnPanel charts={inputs} label={t("showpanel.all")} />
          {tabs}
        </div>
      </div>
      {items.length === 0 ? (
        <Empty>{t("mycharts.empty")}</Empty>
      ) : (
        <ol className={s.grid}>
          {items.map((p, i) => {
            const def = definition(p, charts);
            const periodS = periods.find((x) => x.id === p.period)?.s ?? 86400;
            const hostQ = p.kind === "host" && p.host ? hostQueries[hosts.indexOf(p.host)] : undefined;
            const waiting = !!hostQ?.isPending;
            // A host that could not be read is not a host that is gone: only a 404 says that.
            const failed = !!hostQ?.isError && !(hostQ.error instanceof ApiError && hostQ.error.status === 404);
            return (
              <li
                key={p.id}
                draggable
                data-dragging={dragging === i ? "" : undefined}
                onDragStart={(e: DragEvent) => {
                  setDragging(i);
                  e.dataTransfer.effectAllowed = "move";
                }}
                onDragEnd={() => setDragging(null)}
                onDragOver={(e: DragEvent) => e.preventDefault()}
                onDrop={(e: DragEvent) => {
                  e.preventDefault();
                  if (dragging !== null) move(dragging, i);
                  setDragging(null);
                }}
              >
                {def ? (
                  <Chart
                    title={p.title}
                    queries={def.queries}
                    unit={def.unit}
                    periodS={periodS}
                    actions={
                      <span className={s.tools}>
                        <button type="button" onClick={() => move(i, i - 1)} disabled={i === 0} aria-label={t("mycharts.up", { title: p.title })}>
                          ↑
                        </button>
                        <button
                          type="button"
                          onClick={() => move(i, i + 1)}
                          disabled={i === items.length - 1}
                          aria-label={t("mycharts.down", { title: p.title })}
                        >
                          ↓
                        </button>
                        <button type="button" onClick={() => setRenaming({ id: p.id, title: p.title })} aria-label={t("mycharts.rename_of", { title: p.title })}>
                          {t("mycharts.rename")}
                        </button>
                        {asInput(p) && <ShowOnPanel charts={[asInput(p) as PinnedInput]} />}
                        <button type="button" onClick={() => remove.mutate(p)} aria-label={t("mycharts.remove", { title: p.title })}>
                          {t("mycharts.unpin")}
                        </button>
                      </span>
                    }
                  />
                ) : waiting ? (
                  <p className={h.muted} role="status">
                    {t("common.loading")}
                  </p>
                ) : failed ? (
                  <p className={h.muted} role="alert">
                    {t("common.load_failed")}
                  </p>
                ) : (
                  <>
                    <p className={h.muted}>{t("mycharts.gone", { title: p.title })}</p>
                    <button type="button" onClick={() => remove.mutate(p)} aria-label={t("mycharts.remove", { title: p.title })}>
                      {t("mycharts.unpin")}
                    </button>
                  </>
                )}
                {renaming?.id === p.id && (
                  <form
                    className={s.tools}
                    onSubmit={(e) => {
                      e.preventDefault();
                      rename.mutate({ p, title: renaming.title.trim() });
                    }}
                  >
                    <input aria-label={t("mycharts.title")} value={renaming.title} onChange={(e) => setRenaming({ id: p.id, title: e.target.value })} required maxLength={200} />
                    <button>{t("form.save")}</button>
                    <button type="button" onClick={() => setRenaming(null)}>
                      {t("common.cancel")}
                    </button>
                    {rename.error && <span role="alert">{rename.error.message}</span>}
                  </form>
                )}
                {p.kind === "host" && p.host && (
                  <Link to={`/hosts/${encodeURIComponent(p.host)}`} className={s.source}>
                    {p.host}
                  </Link>
                )}
              </li>
            );
          })}
        </ol>
      )}
    </section>
  );
}
