// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import g from "../../components/Glide.module.css";
import { Icon } from "../../components/Icon";
import { Tick } from "../../components/Tick";
import { useGlide } from "../../components/useGlide";
import { usePresence } from "../../components/usePresence";
import c from "./Lists.module.css";

// The parts the settings lists of spec 079 share (DESIGN.md §4 "A list of things"): the views as
// counters, kept in the address, and the row's menu.

export interface ViewCount<V extends string> {
  view: V;
  label: string;
  count: number | undefined; // undefined while it loads
  context?: string;
  alert?: boolean; // the view that needs someone, while it counts something
}

// ViewCounters is the row of counters on top: each one a view, pressed when shown. The pressed
// counter's rule slides to the one chosen (DESIGN.md §10).
export function ViewCounters<V extends string>({ label, views, view, onChoose }: { label: string; views: ViewCount<V>[]; view: V | null; onChoose: (v: V) => void }) {
  const glide = useGlide<HTMLDivElement>({ items: "button", current: '[aria-pressed="true"]' });
  return (
    <div className={c.counters} role="group" aria-label={label} ref={glide.box}>
      <span ref={glide.mark} className={`${g.mark} ${c.counterMark}`} aria-hidden="true" />
      {views.map((v) => (
        <button
          key={v.view}
          type="button"
          className={c.counter}
          aria-pressed={view === v.view}
          data-alert={v.alert && (v.count ?? 0) > 0 ? "" : undefined}
          onClick={() => onChoose(v.view)}
        >
          <span className={c.label}>{v.label}</span>
          <Tick className={v.count === 0 ? `${c.big} ${c.zero}` : c.big} value={v.count ?? "—"} />
          {v.context !== undefined && (
            <span className={c.context} title={v.context}>
              {v.context || " "}
            </span>
          )}
        </button>
      ))}
    </div>
  );
}

// useView is the view in the address (?view=), or the one to open on while none is chosen: the
// view that needs someone when it counts something, all otherwise (null while that is not known).
// Another screen that already uses ?view= (Hosts, whose fourth view holds the containers) names its
// own parameter.
// The view opened on stays while the page is open: ending the last running window must not move
// the list to another view under the person's eyes.
export function useView<V extends string>(views: readonly V[], fallback: V | null, param = "view"): [V | null, (v: V) => void] {
  const [params, setParams] = useSearchParams();
  const [opened, setOpened] = useState<V | null>(fallback);
  if (opened === null && fallback !== null) setOpened(fallback);
  const asked = params.get(param);
  const chosen = views.find((v) => v === asked) ?? null;
  const choose = (v: V) => {
    const next = new URLSearchParams(params);
    next.set(param, v);
    setParams(next, { replace: true });
  };
  return [chosen ?? opened ?? fallback, choose];
}

export interface MenuItem {
  label: string;
  to?: string;
  onClick?: () => void;
  danger?: boolean;
}

// RowMenu is the rest of a row's actions behind "···" (DESIGN.md §4: one action per row, a toggle
// opens the rest).
export function RowMenu({ name, items, open, onOpen }: { name: string; items: MenuItem[]; open: boolean; onOpen: (open: boolean) => void }) {
  const { t } = useTranslation();
  const ref = useRef<HTMLDivElement>(null);
  const shown = usePresence(open);
  const glide = useGlide<HTMLUListElement>({ items: "a, button", follow: true });
  const { ref: shownRef } = shown;
  const { box: glideBox } = glide;
  const list = useCallback(
    (el: HTMLUListElement | null) => {
      shownRef(el);
      glideBox(el);
    },
    [shownRef, glideBox],
  );
  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => {
      if (!ref.current?.contains(e.target as Node)) onOpen(false);
    };
    document.addEventListener("mousedown", away);
    return () => document.removeEventListener("mousedown", away);
  }, [open, onOpen]);
  if (items.length === 0) return null;
  return (
    <div
      className={c.menuWrap}
      ref={ref}
      // Tabbing out of the menu closes it.
      onBlur={(e) => {
        if (open && e.relatedTarget && !e.currentTarget.contains(e.relatedTarget as Node)) onOpen(false);
      }}
      onKeyDown={(e) => {
        if (e.key === "Escape" && open) {
          e.stopPropagation();
          onOpen(false);
          ref.current?.querySelector("button")?.focus();
        }
      }}
    >
      <button type="button" className={c.menuButton} aria-haspopup="true" aria-expanded={open} aria-label={t("lists.menu", { name })} title={t("lists.menu", { name })} onClick={() => onOpen(!open)}>
        <Icon name="more" size={16} />
      </button>
      {shown.mounted && (
        <ul className={c.menu} data-float ref={list} data-motion="pop" data-state={shown.state}>
          <li ref={glide.hover} className={`${g.follow} ${c.menuMark}`} aria-hidden="true" />
          {items.map((it) => (
            <li key={it.label}>
              {it.to ? (
                <Link to={it.to} onClick={() => onOpen(false)} className={it.danger ? c.danger : undefined}>
                  {it.label}
                </Link>
              ) : (
                <button
                  type="button"
                  className={it.danger ? c.danger : undefined}
                  onClick={() => {
                    // The item goes with the menu: focus the menu's button first, so a dialog this opens
                    // gives focus back to something that is still there when it closes.
                    ref.current?.querySelector("button")?.focus();
                    onOpen(false);
                    it.onClick?.();
                  }}
                >
                  {it.label}
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

// GroupHead is a group's heading row: its name, its count, a short context and any marks shared by all its rows.
export function GroupHead({ cols, title, count, context, marks }: { cols: number; title: ReactNode; count: number; context?: ReactNode; marks?: ReactNode }) {
  return (
    <tr className={c.group}>
      <th colSpan={cols} scope="rowgroup">
        <span className={c.groupHeadInner}>
          <span>
            {title} <span className={c.count}>{count}</span>
            {context && <span className={c.groupContext}>{context}</span>}
          </span>
          {marks && <span className={c.groupMarks}>{marks}</span>}
        </span>
      </th>
    </tr>
  );
}
