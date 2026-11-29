// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Dialog from "@radix-ui/react-dialog";
import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { get, post } from "../api/client";
import type { PackageChart } from "../charts/host";
import f from "./Form.module.css";
import p from "./Panels.module.css";
import { asInput, type Pinned } from "./MyCharts";
import { BoardLimit, chartKey, filterCandidates, type BoardRow, type Candidate, type PanelAccess } from "./panels-data";

// PanelPicker adds charts to a panel's board from here (spec 028): the person's own charts, and
// every chart of every host's package, found by typing. What is already on the board is marked.
export function PanelPicker({ panel, have, onClose }: { panel: PanelAccess; have: BoardRow[]; onClose: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const searchId = useId();
  const [typed, setTyped] = useState("");
  const [chosen, setChosen] = useState<string[]>([]);
  const mine = useQuery({ queryKey: ["mycharts"], queryFn: () => get<Pinned[]>("/me/charts") });
  const hosts = useQuery({ queryKey: ["hosts"], queryFn: () => get<{ name: string }[]>("/hosts"), staleTime: 60_000 });
  const names = (hosts.data ?? []).map((h) => h.name);
  const details = useQueries({
    queries: names.map((name) => ({
      queryKey: ["host", name],
      queryFn: () => get<{ charts?: PackageChart[] }>(`/hosts/${encodeURIComponent(name)}`),
      staleTime: 60_000,
    })),
  });
  const loading = mine.isPending || hosts.isPending || details.some((d) => d.isPending);

  const candidates = useMemo(() => {
    const out: Candidate[] = [];
    const seen = new Set<string>();
    for (const x of mine.data ?? []) {
      const input = asInput(x);
      if (!input) continue;
      const key = chartKey(input);
      seen.add(key);
      out.push({ key, group: "mine", title: x.title, sub: x.host ?? "", input });
    }
    names.forEach((name, i) => {
      for (const c of details[i]?.data?.charts ?? []) {
        const input = { title: `${name} · ${t("chart.host." + c.id)}`, kind: "host" as const, host: name, chart: c.id, period: "6h" };
        const key = chartKey(input);
        if (seen.has(key)) continue;
        seen.add(key);
        out.push({ key, group: "host", title: input.title, sub: name, input });
      }
    });
    return out;
    // details is a new array on every render; its data is what matters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mine.data, hosts.data, details.map((d) => d.dataUpdatedAt).join(","), t]);

  const onBoard = useMemo(() => new Set(have.map(chartKey)), [have]);
  const room = BoardLimit - have.length;
  const shown = filterCandidates(candidates, typed);
  const toggle = (key: string) => setChosen((c) => (c.includes(key) ? c.filter((k) => k !== key) : c.length < room ? [...c, key] : c));
  const add = useMutation({
    mutationFn: () => post(`/panels/${panel.id}/charts`, { charts: candidates.filter((c) => chosen.includes(c.key)).map((c) => c.input) }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["panel-board", panel.id] });
      onClose();
    },
  });
  const groups: { id: Candidate["group"]; label: string }[] = [
    { id: "mine", label: t("panels.pick_mine") },
    { id: "host", label: t("panels.pick_hosts") },
  ];

  return (
    <Dialog.Root open onOpenChange={(o) => !o && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay data-motion="fade" className={p.overlay} />
        <Dialog.Content className={`${p.dialog} ${p.picker}`} aria-describedby={undefined}>
          <Dialog.Title>{t("panels.pick_title", { name: panel.name })}</Dialog.Title>
          <div className={p.search}>
            <label htmlFor={searchId}>{t("panels.pick_search")}</label>
            <input id={searchId} type="search" value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" placeholder={t("panels.pick_placeholder")} />
          </div>
          <div className={p.pickList}>
            {loading && <p className={p.hint} data-motion="wait">{t("common.loading")}</p>}
            {!loading && shown.length === 0 && <p className={p.hint}>{t(candidates.length === 0 ? "panels.pick_none" : "panels.pick_nomatch")}</p>}
            {groups.map((g) => {
              const items = shown.filter((c) => c.group === g.id);
              if (items.length === 0) return null;
              return (
                <fieldset key={g.id} className={p.pickGroup}>
                  <legend>{g.label}</legend>
                  {items.map((c) => {
                    const already = onBoard.has(c.key);
                    const on = chosen.includes(c.key);
                    return (
                      <label key={c.key} className={p.pick} data-on={on ? "" : undefined} data-disabled={already || (!on && chosen.length >= room) ? "" : undefined}>
                        <input type="checkbox" checked={on} disabled={already || (!on && chosen.length >= room)} onChange={() => toggle(c.key)} />
                        <span>{c.title}</span>
                        {already && <small>{t("panels.pick_already")}</small>}
                      </label>
                    );
                  })}
                </fieldset>
              );
            })}
          </div>
          {add.error && (
            <p className={f.error} role="alert">
              {add.error.message}
            </p>
          )}
          <div className={p.dialogButtons}>
            <span className={p.hint} role="status">
              {t("panels.pick_count", { n: chosen.length, room })}
            </span>
            <Dialog.Close className={f.secondary}>{t("common.cancel")}</Dialog.Close>
            <button type="button" className={f.primary} disabled={chosen.length === 0 || add.isPending} onClick={() => add.mutate()}>
              {t("panels.pick_add", { n: chosen.length })}
            </button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
