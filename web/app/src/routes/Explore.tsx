// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import { useSearchParams } from "react-router";
import { useAiStatus } from "../api/ai";
import { can, useMe } from "../api/session";
import { AskPromQL } from "../components/AskPromQL";
import { canAsk } from "../components/askPromqlModel";
import { Chart } from "../charts/Chart";
import { periods, type PeriodId } from "../charts/host";
import { Pin } from "../charts/Pin";
import type { Unit } from "../charts/query";
import f from "./Form.module.css";
import h from "./Host.module.css";
import s from "./Explore.module.css";

async function prom<T>(path: string): Promise<T> {
  const res = await fetch("/prometheus/api/v1" + path, { credentials: "same-origin", headers: { Accept: "application/json" } });
  const body = await res.json();
  if (!res.ok || body.status !== "success") throw new Error(body.error ?? res.statusText);
  return body.data as T;
}

// context finds what the cursor is in: a metric name, a label name inside {…}, or a label value
// after label=".
export function context(text: string): { kind: "metric" | "label" | "value"; prefix: string; metric: string; label: string } {
  const open = text.lastIndexOf("{");
  const close = text.lastIndexOf("}");
  const metric = (text.slice(0, open > close ? open : undefined).match(/([a-zA-Z_:][a-zA-Z0-9_:]*)\s*$/) ?? [])[1] ?? "";
  if (open > close) {
    const inside = text.slice(open + 1);
    const value = inside.match(/([a-zA-Z_][a-zA-Z0-9_]*)\s*(?:=~|!~|!=|=)\s*"([^"]*)$/);
    if (value) return { kind: "value", prefix: value[2] ?? "", metric, label: value[1] ?? "" };
    const label = inside.match(/(?:^|,)\s*([a-zA-Z_][a-zA-Z0-9_]*)?$/);
    return { kind: "label", prefix: label?.[1] ?? "", metric, label: "" };
  }
  return { kind: "metric", prefix: (text.match(/([a-zA-Z_:][a-zA-Z0-9_:]*)$/) ?? [])[1] ?? "", metric: "", label: "" };
}

// Explore runs any PromQL (ADR-0010): only from the advanced menu, never needed elsewhere.
export default function Explore() {
  const { t } = useTranslation();
  const ids = { expr: useId(), unit: useId(), title: useId() };
  // A link can open Explore with the query ready and run (the host page's "All metrics", spec 031).
  const [params] = useSearchParams();
  const [text, setText] = useState(params.get("query") ?? "");
  const [run, setRun] = useState((params.get("query") ?? "").trim());
  const [unit, setUnit] = useState<Unit>("none");
  const [period, setPeriod] = useState<PeriodId>("24h");
  const [title, setTitle] = useState("");
  const [active, setActive] = useState(0);
  const [open, setOpen] = useState(false);
  // Tab picks a suggestion only once an arrow has moved onto one; before that it leaves the field.
  const [moved, setMoved] = useState(false);
  const closing = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(closing.current), []);
  const ctx = context(text);
  // Spec 072: the box shows only when the PromQL feature works and the person may spend on it.
  const ai = useAiStatus();
  const me = useMe();
  const askable = canAsk(ai.data?.promql_assist, can(me.data, "operator"));

  const names =useQuery({ queryKey: ["prom", "names"], queryFn: () => prom<string[]>("/label/__name__/values"), staleTime: 300_000 });
  const labels = useQuery({
    queryKey: ["prom", "labels", ctx.metric],
    queryFn: () => prom<string[]>("/labels?" + new URLSearchParams(ctx.metric ? { "match[]": ctx.metric } : {})),
    enabled: ctx.kind === "label",
    staleTime: 300_000,
  });
  const values = useQuery({
    queryKey: ["prom", "values", ctx.metric, ctx.label],
    queryFn: () =>
      prom<string[]>(`/label/${encodeURIComponent(ctx.label)}/values?` + new URLSearchParams(ctx.metric ? { "match[]": ctx.metric } : {})),
    enabled: ctx.kind === "value" && !!ctx.label,
    staleTime: 300_000,
  });

  const suggestions = useMemo(() => {
    const pool = ctx.kind === "metric" ? names.data : ctx.kind === "label" ? labels.data?.filter((l) => l !== "__name__") : values.data;
    if (!pool || (ctx.kind === "metric" && !ctx.prefix)) return [];
    return pool.filter((x) => x.startsWith(ctx.prefix) && x !== ctx.prefix).slice(0, 12);
  }, [ctx.kind, ctx.prefix, names.data, labels.data, values.data]);

  const accept = (word: string) => {
    setText(text.slice(0, text.length - ctx.prefix.length) + word + (ctx.kind === "label" ? '="' : ctx.kind === "value" ? '"' : ""));
    setActive(0);
    setMoved(false);
  };
  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      setRun(text.trim());
      setOpen(false);
      return;
    }
    if (!open || suggestions.length === 0) return;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setMoved(true);
      setActive((active + 1) % suggestions.length);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setMoved(true);
      setActive((active - 1 + suggestions.length) % suggestions.length);
    } else if ((e.key === "Tab" && moved) || e.key === "Enter") {
      e.preventDefault();
      accept(suggestions[active] ?? "");
    } else if (e.key === "Escape") {
      setOpen(false);
    }
  };
  const periodS = periods.find((p) => p.id === period)?.s ?? 86400;

  return (
    <section className={s.page}>
      <h1>{t("nav.explore")}</h1>
      <p className={f.lead}>{t("explore.explain")}</p>
      {askable && <AskPromQL onUse={setText} />}
      <div className={f.field}>
        <label htmlFor={ids.expr} className={s.label}>{t("explore.query")}</label>
        <div className={s.editor}>
          <textarea
            id={ids.expr}
            className={s.expr}
            value={text}
            spellCheck={false}
            autoComplete="off"
            rows={3}
            role="combobox"
            aria-expanded={open && suggestions.length > 0}
            aria-controls={ids.expr + "-list"}
            aria-activedescendant={open && suggestions.length > 0 ? `${ids.expr}-opt-${active}` : undefined}
            aria-autocomplete="list"
            onChange={(e) => {
              setText(e.target.value);
              setOpen(true);
              setActive(0);
              setMoved(false);
            }}
            onKeyDown={onKey}
            onBlur={() => {
              clearTimeout(closing.current);
              closing.current = setTimeout(() => setOpen(false), 150);
            }}
          />
          {open && suggestions.length > 0 && (
            <ul id={ids.expr + "-list"} role="listbox" className={s.suggestions}>
              {suggestions.map((x, i) => (
                <li key={x} id={`${ids.expr}-opt-${i}`} role="option" aria-selected={i === active} onMouseDown={(e) => (e.preventDefault(), accept(x))}>
                  {x}
                </li>
              ))}
            </ul>
          )}
        </div>
        <p className={f.hint}>{t("explore.keys")}</p>
      </div>
      <div className={s.row}>
        <button type="button" className={f.primary} onClick={() => setRun(text.trim())} disabled={!text.trim()}>
          {t("explore.run")}
        </button>
        <label className={s.inline}>
          <span className={s.label}>{t("explore.unit")}</span>
          <select value={unit} onChange={(e) => setUnit(e.target.value as Unit)}>
            {(["none", "percent", "bytes", "bytes_per_second", "seconds"] as const).map((u) => (
              <option key={u} value={u}>
                {t("unit." + u)}
              </option>
            ))}
          </select>
        </label>
        <div className={h.periods} role="group" aria-label={t("host.period")}>
          {periods.map((p) => (
            <button key={p.id} type="button" aria-pressed={p.id === period} onClick={() => setPeriod(p.id)}>
              {t("period." + p.id)}
            </button>
          ))}
        </div>
      </div>
      {run && (
        <>
          <div className={f.field}>
            <label htmlFor={ids.title} className={s.label}>{t("explore.title")}</label>
            <input id={ids.title} value={title} onChange={(e) => setTitle(e.target.value)} maxLength={100} />
          </div>
          <Chart
            title={title || run}
            queries={[{ expr: run }]}
            unit={unit}
            periodS={periodS}
            height={260}
            actions={<Pin key={run + unit + period + title} chart={{ title: (title || run).slice(0, 100), kind: "query", expr: run, unit, period }} />}
          />
        </>
      )}
    </section>
  );
}
