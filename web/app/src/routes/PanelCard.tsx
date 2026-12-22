// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { del, get, patch, put } from "../api/client";
import { Mark } from "../components/Mark";
import { Segmented } from "../components/Segmented";
import { When } from "../components/When";
import fm from "../forms/Forms.module.css";
import f from "./Form.module.css";
import p from "./Panels.module.css";
import { PanelPicker } from "./PanelPicker";
import { BoardLimit, miniLayout, shiftId, type BoardRow, type Content, type PanelAccess } from "./panels-data";

// State is what a panel is doing as a plain mark with its state dot (DESIGN.md §4, "Mark").
export function State({ state }: { state: PanelAccess["state"] }) {
  const { t } = useTranslation();
  return (
    <Mark dot data-state={state}>
      {t("panels.state." + state)}
    </Mark>
  );
}

// Mini is the schematic of what the panel shows: the overview's strip, the tiles of its board, or both.
function Mini({ content, rows }: { content: Content; rows: BoardRow[] }) {
  const { t } = useTranslation();
  const m = miniLayout(content, rows.length);
  return (
    <div className={p.mini} role="img" aria-label={t("panels.mini", { what: t("panels.content." + content), n: rows.length })}>
      {m.overview && (
        <div className={p.miniOverview} data-alone={m.tiles === 0 ? "" : undefined}>
          {t("panels.mini_overview")}
        </div>
      )}
      {m.tiles > 0 && (
        <ul className={p.miniTiles} style={{ gridTemplateColumns: `repeat(${m.columns}, minmax(0, 1fr))` }}>
          {rows.slice(0, m.tiles).map((r) => (
            <li key={r.id}>
              <span>{r.title}</span>
              <svg viewBox="0 0 40 10" preserveAspectRatio="none" aria-hidden="true">
                <polyline points="0,8 8,6 16,7 24,3 32,4 40,2" fill="none" stroke="currentColor" strokeWidth="1" vectorEffect="non-scaling-stroke" />
              </svg>
            </li>
          ))}
          {m.more > 0 && <li className={p.miniMore}>{t("panels.mini_more", { n: m.more })}</li>}
        </ul>
      )}
      {!m.overview && m.tiles === 0 && <p className={p.miniEmpty}>{t("panels.mini_empty")}</p>}
    </div>
  );
}

// PanelCard is one live panel: what it is doing, what it shows, a miniature of it, and its board
// (spec 024, spec 028).
export function PanelCard({ panel, onRevoke }: { panel: PanelAccess; onRevoke: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [picking, setPicking] = useState(false);
  const board = useQuery({ queryKey: ["panel-board", panel.id], queryFn: () => get<BoardRow[]>(`/panels/${panel.id}/charts`) });
  const rows = board.data ?? [];
  const refreshBoard = () => qc.invalidateQueries({ queryKey: ["panel-board", panel.id] });
  const setContent = useMutation({
    mutationFn: (content: Content) => patch(`/panels/${panel.id}`, { content }),
    onMutate: (content) => {
      const prev = qc.getQueryData<PanelAccess[]>(["panels"]);
      if (prev) qc.setQueryData<PanelAccess[]>(["panels"], prev.map((x) => (x.id === panel.id ? { ...x, content } : x)));
    },
    onSettled: () => qc.invalidateQueries({ queryKey: ["panels"] }),
  });
  const drop = useMutation({ mutationFn: (chart: number) => del(`/panels/${panel.id}/charts/${chart}`), onSettled: refreshBoard });
  const order = useMutation({
    mutationFn: (ids: number[]) => put(`/panels/${panel.id}/charts/order`, { ids }),
    onMutate: (ids) => {
      qc.setQueryData<BoardRow[]>(["panel-board", panel.id], ids.map((id) => rows.find((r) => r.id === id)).filter((r): r is BoardRow => !!r));
    },
    onSettled: refreshBoard,
  });
  const ids = rows.map((r) => r.id);
  const error = setContent.error ?? drop.error ?? order.error;

  return (
    <article className={p.card} aria-label={panel.name}>
      <header className={p.cardHead}>
        <h2>{panel.name}</h2>
        <State state={panel.state} />
      </header>
      <div className={p.cardBody}>
        {panel.state !== "claimed" && <p className={p.note}>{t("panels.note." + panel.state)}</p>}
      <div className={p.shows}>
        <Segmented<Content>
          label={t("panels.content")}
          value={panel.content}
          onChange={(c) => setContent.mutate(c)}
          options={[
            { value: "overview", label: t("panels.seg.overview") },
            { value: "charts", label: t("panels.seg.charts") },
            { value: "charts_alerts", label: t("panels.seg.both") },
          ]}
        />
        <p className={p.hint}>{t("panels.content_hint." + panel.content)}</p>
      </div>
      <Mini content={panel.content} rows={rows} />
      <section className={p.board} aria-label={t("panels.board")}>
        <div className={p.boardHead}>
          <h3>{t("panels.board_title", { n: rows.length, limit: BoardLimit })}</h3>
          <button type="button" className={f.secondary} onClick={() => setPicking(true)} disabled={rows.length >= BoardLimit || !board.data}>
            {t("panels.add_charts")}
          </button>
        </div>
        {panel.content === "overview" && rows.length > 0 && <p className={p.hint}>{t("panels.board_hidden")}</p>}
        {board.isError && !board.data ? (
          <p className={p.hint} role="alert">
            {t("common.load_failed")}
          </p>
        ) : rows.length === 0 ? (
          <p className={p.hint}>{t("panels.board_empty")}</p>
        ) : (
          <ol className={p.rows}>
            {rows.map((r, i) => (
              <li key={r.id}>
                <span className={p.rowTitle}>
                  {r.title}
                  {r.host && <small>{r.host}</small>}
                </span>
                <span className={p.tools}>
                  <button type="button" className={p.tool} disabled={i === 0 || order.isPending} onClick={() => order.mutate(shiftId(ids, i, -1))} aria-label={t("panels.up", { title: r.title })}>
                    ↑
                  </button>
                  <button type="button" className={p.tool} disabled={i === rows.length - 1 || order.isPending} onClick={() => order.mutate(shiftId(ids, i, 1))} aria-label={t("panels.down", { title: r.title })}>
                    ↓
                  </button>
                  <button type="button" className={`${p.tool} ${p.toolText}`} disabled={drop.isPending} onClick={() => drop.mutate(r.id)} aria-label={t("panels.board_remove", { title: r.title })}>
                    {t("panels.board_drop")}
                  </button>
                </span>
              </li>
            ))}
          </ol>
        )}
      </section>
      {error && (
        <p className={f.error} role="alert">
          {error.message}
        </p>
      )}
        <footer className={p.cardFoot}>
          <button type="button" className={`${f.secondary} ${fm.danger}`} onClick={onRevoke}>
            {t("panels.revoke")}
          </button>
          <span className={p.seen}>
            <span className={p.seenLabel}>{t("panels.last_contact")}</span>
            {panel.last_seen_at ? <When at={panel.last_seen_at} since /> : <span className={p.seenNone}>{t("panels.never")}</span>}
          </span>
        </footer>
      </div>
      {picking && <PanelPicker panel={panel} have={rows} onClose={() => setPicking(false)} />}
    </article>
  );
}
