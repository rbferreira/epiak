// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The charts of the Insights screen, drawn to the Epiak design system's chart rules (DESIGN.md,
// "Charts"): series in s1..s6 in order, square marks no wider than 24px, a zero draws nothing,
// three gridlines, a hover tooltip, and every chart summed up in its aria-label.
import { useId, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import s from "./InsightsCharts.module.css";

export const palette = ["var(--s1)", "var(--s2)", "var(--s3)", "var(--s4)", "var(--s5)", "var(--s6)"];

// useWidth follows an element's width, so a chart draws in real pixels instead of stretching.
function useWidth<T extends HTMLElement>(): [RefObject<T | null>, number] {
  const ref = useRef<T>(null);
  const [w, setW] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setW(Math.floor(e?.contentRect.width ?? 0)));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, w];
}

// nice rounds a chart's top up to a value people read, close to the highest mark, whose half is
// also round: 30 stays 30 (0, 15, 30), 31 becomes 40.
export function nice(max: number): number {
  if (max <= 0) return 1;
  const p = 10 ** Math.floor(Math.log10(max));
  const m = max / p;
  const step = [1, 2, 3, 4, 5, 6, 8, 10].find((x) => m <= x) ?? 10;
  return Math.max(step * p, 2);
}

export interface Series {
  name: string;
  values: (number | null)[];
  kind: "bar" | "line";
}

// Columns draws counts per bucket as columns (the first bar series) and lines, with the period
// before hatched behind each column when it is known. A null breaks a line.
export function Columns({
  buckets,
  label,
  series,
  previous,
  previousName,
  format,
  height = 180,
}: {
  buckets: string[];
  label: (i: number) => string;
  series: Series[];
  previous?: (number | null)[] | null;
  previousName?: string;
  format: (v: number) => string;
  height?: number;
}) {
  const { t } = useTranslation();
  const [ref, W] = useWidth<HTMLDivElement>();
  const [hover, setHover] = useState<number | null>(null);
  const hatch = `hatch${useId().replace(/:/g, "")}`;
  const n = Math.max(1, buckets.length);
  const L = 34;
  const B = 22;
  const H = height;
  const band = Math.max(0, (W - L) / n);
  const all = [...series.flatMap((x) => x.values), ...(previous ?? [])].map((v) => v ?? 0);
  // Counts get a whole middle gridline: a top of 5 would read 0, 2,5, 5.
  const top0 = nice(Math.max(0, ...all));
  const top = top0 % 2 && all.every(Number.isInteger) ? top0 + 1 : top0;
  const y = (v: number) => H - B - (v / top) * (H - B - 8);
  const bars = series.filter((x) => x.kind === "bar");
  const bw = Math.min(24, (band * 0.62) / Math.max(1, bars.length));
  const cx = (i: number) => L + band * i + band / 2;
  const ticks = n <= 8 ? buckets.map((_, i) => i) : [0, Math.floor((n - 1) / 2), n - 1];
  const total = (v: (number | null)[]) => v.reduce<number>((a, x) => a + (x ?? 0), 0);
  const summary = series.map((x) => `${x.name}: ${format(total(x.values))}`).join(" · ");
  return (
    <div className={s.chart}>
      {(series.length > 1 || previous) && (
        <div className={s.legend}>
          {series.map((x, i) => (
            <span key={x.name}>
              <i className={x.kind === "line" ? s.keyLine : s.key} style={{ background: palette[i] }} />
              {x.name}
            </span>
          ))}
          {previous && previousName && (
            <span>
              <i className={s.keyHatch} />
              {previousName}
            </span>
          )}
        </div>
      )}
      <div ref={ref} className={s.plot} onMouseLeave={() => setHover(null)}>
        {W > 0 && (
          <svg width={W} height={H} role="img" aria-label={summary}>
            <defs>
              <pattern id={hatch} width="5" height="5" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
                <rect width="2" height="5" className={s.hatch} />
              </pattern>
            </defs>
            {[0, top / 2, top].map((t) => (
              <g key={t}>
                <line className={s.grid} x1={L} x2={W} y1={Math.round(y(t)) + 0.5} y2={Math.round(y(t)) + 0.5} />
                <text x={0} y={y(t) + 4}>
                  {format(t)}
                </text>
              </g>
            ))}
            {previous?.map((v, i) =>
              v ? <rect key={`p${i}`} x={cx(i) - bw / 2 + 3} y={y(v)} width={bw} height={H - B - y(v)} fill={`url(#${hatch})`} /> : null,
            )}
            {bars.map((x, bi) =>
              x.values.map((v, i) =>
                v ? (
                  <rect key={`${bi}-${i}`} className={s.bar} x={cx(i) - (bw * bars.length) / 2 + bi * bw} y={y(v)} width={bw} height={H - B - y(v)} style={{ fill: palette[series.indexOf(x)] }} />
                ) : null,
              ),
            )}
            {series.map((x, si) => {
              if (x.kind !== "line") return null;
              let d = "";
              let pen = false;
              let last = -1;
              x.values.forEach((v, i) => {
                if (v === null) {
                  pen = false;
                  return;
                }
                d += `${pen ? "L" : "M"}${cx(i).toFixed(1)},${y(v).toFixed(1)} `;
                pen = true;
                last = i;
              });
              const lv = last >= 0 ? x.values[last] : null;
              return (
                <g key={x.name}>
                  <path d={d} className={s.line} style={{ stroke: palette[si] }} />
                  {lv !== null && lv !== undefined && <circle cx={cx(last)} cy={y(lv)} r={4} className={s.dot} style={{ fill: palette[si] }} />}
                </g>
              );
            })}
            <line className={s.base} x1={L} x2={W} y1={H - B + 0.5} y2={H - B + 0.5} />
            {ticks.map((i) => (
              <text key={i} x={cx(i)} y={H - 6} textAnchor={n <= 8 ? "middle" : i === 0 ? "start" : i === n - 1 ? "end" : "middle"}>
                {label(i)}
              </text>
            ))}
            {hover !== null && <line className={s.grid} x1={cx(hover)} x2={cx(hover)} y1={0} y2={H - B} />}
            {buckets.map((b, i) => (
              <rect key={b} x={L + band * i} y={0} width={band} height={H - B} fill="transparent" onMouseEnter={() => setHover(i)} />
            ))}
          </svg>
        )}
        {hover !== null && W > 0 && (
          <div className={s.tip} style={cx(hover) > W - 190 ? { right: W - cx(hover) + 12 } : { left: cx(hover) + 12 }}>
            <b>{label(hover)}</b>
            {series.map((x, i) => (
              <span key={x.name}>
                <i style={{ background: palette[i] }} />
                {x.name} {x.values[hover] === null ? t("insights.none") : format(x.values[hover] ?? 0)}
              </span>
            ))}
            {previous && previousName && (
              <span className={s.tipMuted}>
                {previousName} {format(previous[hover] ?? 0)}
              </span>
            )}
          </div>
        )}
      </div>
    </div>
  );
}

export interface RankItem {
  key: string;
  label: string;
  sub?: string;
  count: number;
  to: string | null;
}

// Ranked lists the objects or labels that fail most: the name on its line, a thin bar under it.
export function Ranked({ items, empty }: { items: RankItem[]; empty: string }) {
  if (items.length === 0) return <p className={s.empty}>{empty}</p>;
  const max = Math.max(1, ...items.map((i) => i.count));
  return (
    <ol className={s.rank}>
      {items.map((i) => (
        <li key={i.key}>
          <span className={s.name} title={i.sub ? `${i.label} · ${i.sub}` : i.label}>
            {i.to ? <Link to={i.to}>{i.label}</Link> : i.label}
            {i.sub && <small>{i.sub}</small>}
          </span>
          <b>{i.count}</b>
          <span className={s.track} aria-hidden="true">
            <i style={{ width: `${(i.count / max) * 100}%` }} />
          </span>
        </li>
      ))}
    </ol>
  );
}

// Heatmap shows when incidents open, weekday by hour, with the totals in its margins.
export function Heatmap({ matrix, weekdays, label }: { matrix: number[][]; weekdays: string[]; label: string }) {
  const { t } = useTranslation();
  const max = Math.max(0, ...matrix.flat());
  const rows = matrix.map((r) => r.reduce((a, b) => a + b, 0));
  const cols = Array.from({ length: 24 }, (_, h) => matrix.reduce((a, r) => a + (r[h] ?? 0), 0));
  const maxR = Math.max(1, ...rows);
  const maxC = Math.max(1, ...cols);
  const step = (v: number) => (v ? `var(--seq-${Math.min(6, Math.max(1, Math.ceil((v / max) * 6)))})` : "var(--well)");
  const hh = (h: number) => String(h).padStart(2, "0") + "h";
  return (
    <div className={s.heatWrap}>
      <div className={s.heat} role="img" aria-label={label}>
        <span />
        <div className={s.hours}>
          {cols.map((v, h) => (
            <i key={h} style={{ height: `${(v / maxC) * 100}%` }} title={`${hh(h)} · ${v}`} />
          ))}
        </div>
        <span />
        {matrix.map((r, d) => (
          <Row key={d} day={weekdays[d] ?? ""} total={rows[d] ?? 0} width={((rows[d] ?? 0) / maxR) * 28}>
            {r.map((v, h) => (
              <i key={h} style={{ background: step(v) }} title={t("insights.cell", { day: weekdays[d], hour: hh(h), count: v })} />
            ))}
          </Row>
        ))}
        <span />
        <div className={s.hourAxis}>
          {[0, 6, 12, 18, 23].map((h) => (
            <span key={h}>{hh(h)}</span>
          ))}
        </div>
        <span />
      </div>
      <div className={s.ramp}>
        {t("insights.fewer")}
        {["var(--well)", "var(--seq-1)", "var(--seq-2)", "var(--seq-3)", "var(--seq-4)", "var(--seq-5)", "var(--seq-6)"].map((c) => (
          <i key={c} style={{ background: c }} />
        ))}
        {t("insights.more")}
      </div>
    </div>
  );
}

function Row({ day, total, width, children }: { day: string; total: number; width: number; children: ReactNode }) {
  return (
    <>
      <span>{day}</span>
      <div className={s.cells}>{children}</div>
      <span className={s.total}>
        <i style={{ width }} />
        {total}
      </span>
    </>
  );
}

const sevColor: Record<string, string> = { critical: "var(--crit)", high: "var(--high)", medium: "var(--med)", low: "var(--low)", info: "var(--dim)" };

// Severities is the one chart in severity colors, since each color is a severity's name.
export function Severities({ items, name, share }: { items: { severity: string; count: number }[]; name: (sev: string) => string; share: (v: number) => string }) {
  const { t } = useTranslation();
  const sum = items.reduce((a, x) => a + x.count, 0);
  return (
    <div className={s.sev}>
      <div className={s.sevBar} role="img" aria-label={items.map((x) => `${name(x.severity)} ${x.count}`).join(", ")}>
        {items.map((x) => (x.count ? <i key={x.severity} style={{ flex: x.count, background: sevColor[x.severity] ?? "var(--dim)" }} /> : null))}
      </div>
      <ul className={s.sevList}>
        {items.map((x) => (
          <li key={x.severity}>
            <i style={{ background: sevColor[x.severity] ?? "var(--dim)" }} />
            <span>{name(x.severity)}</span>
            <b className={x.count ? undefined : s.zero}>{x.count}</b>
            <span>{x.count && sum ? share(x.count / sum) : t("insights.none")}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}
