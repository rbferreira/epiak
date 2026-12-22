// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The one chart of the UI, around uPlot (ADR-0009). Every chart names its resolution and warns
// when values are approximate (FR-022); dragging zooms, a double click goes back.
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import uPlot from "uplot";
import "uplot/dist/uPlot.min.css";
import { serverNow } from "../api/clock";
import { useTimeZone } from "../components/Time";
import { bandAt, eligible, fetchBands, hasBand, historyEnd, type Band } from "./baseline";
import { eventText, fetchEvents, markToken, nearest, useEventsPref } from "./events";
import { axisLabels, format, queryRange, startFor, stepFor, type SeriesQuery, type Unit } from "./query";
import s from "./Chart.module.css";

export interface ChartProps {
  title: string;
  queries: SeriesQuery[];
  unit: Unit;
  periodS: number; // the range ending now, unless zoomed
  actions?: ReactNode; // such as the pin button
  height?: number;
  onEmpty?: () => void; // told when the chart has no data, so a page can leave it out
  table?: boolean; // the legend as a table beside the plot (under it in a narrow card), with a link per name
  nameHref?: (label: string) => string; // where a name in the table leads
  limit?: number; // a limit, drawn as a dashed gray line with its value (DESIGN.md §2)
  range?: [number, number]; // a fixed range in seconds instead of the period ending now
  band?: { from: number; to: number; color: string }; // a stretch to shade, such as an incident; color is a token
  events?: { object: string }; // offers the Events toggle: what happened to this object (host:<name> or check:<id>), spec 043
  baseline?: boolean; // offers the Baseline toggle: the usual range per hour of the week behind each line, spec 043
}

// Series colors of DESIGN.md §2, chosen not to be read as alerts; past five, dashes tell them apart.
const palette = ["--s1", "--s2", "--s3", "--s4", "--s5", "--s6"];
const dashes: (number[] | undefined)[] = [undefined, [6, 4], [2, 3]];

export interface SeriesSummary {
  label: string;
  reference: boolean; // a capacity or limit: shown with its value, never with statistics
  color: string;
  now: number | null;
  min: number | null;
  avg: number | null;
  max: number | null;
}

// summarize gives each series its last value and its lowest, average and highest over the range.
export function summarize(series: { label: string; values: (number | null)[]; reference?: boolean }[], colorOf: (i: number) => string): SeriesSummary[] {
  return series.map((x, i) => {
    let min: number | null = null;
    let max: number | null = null;
    let sum = 0;
    let n = 0;
    let now: number | null = null;
    for (const v of x.values) {
      if (v === null) continue;
      min = min === null ? v : Math.min(min, v);
      max = max === null ? v : Math.max(max, v);
      sum += v;
      n++;
      now = v;
    }
    return { label: x.label, reference: !!x.reference, color: colorOf(i), now, min, avg: n ? sum / n : null, max };
  });
}

// clampTo is the range a share cannot leave: a percent is 0 to 100 and a ratio 0 to 1. A sample
// outside it (a counter that reset, a division by a near-zero total) is a measurement error, not a
// value, so it is held at the edge instead of stretching the chart or its statistics.
export function clampTo(unit: Unit): [number, number] | null {
  return unit === "percent" ? [0, 100] : unit === "ratio" ? [0, 1] : null;
}

export function clampSeries<T extends { values: (number | null)[] }>(unit: Unit, series: T[]): T[] {
  const r = clampTo(unit);
  if (!r) return series;
  const [lo, hi] = r;
  return series.map((x) => ({ ...x, values: x.values.map((v) => (v === null ? null : Math.min(hi, Math.max(lo, v)))) }));
}

// varies tells whether a series moved over the period as far as a reader can see: the lowest and
// highest value written in the chart's own format must differ. "min 8 GiB · max 8 GiB" says nothing.
export function varies(x: { min: number | null; max: number | null }, fmt: (v: number | null) => string): boolean {
  return x.min !== null && x.max !== null && fmt(x.min) !== fmt(x.max);
}

// midTruncate shortens a long name by its middle, because what tells two mounts apart is at the end.
export function midTruncate(label: string, max: number): string {
  if (label.length <= max) return label;
  const keep = Math.max(4, max - 1);
  const head = Math.ceil(keep * 0.4);
  return label.slice(0, head) + "…" + label.slice(label.length - (keep - head));
}

function cssVar(name: string): string {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim() || "#777";
}

// withAlpha turns a "#rrggbb" token into the same color, translucent, for the fill under a line.
export function withAlpha(hex: string, alpha: number): string {
  const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(hex);
  if (!m) return "transparent";
  return `rgba(${parseInt(m[1] as string, 16)}, ${parseInt(m[2] as string, 16)}, ${parseInt(m[3] as string, 16)}, ${alpha})`;
}

// minuteNow is the unix time in seconds, rounded down to the minute: the live edge of a chart.
function minuteNow(): number {
  return Math.floor(serverNow() / 60_000) * 60;
}

// yRange is the scale of the value axis. A share is read against its whole, 0 to 100% (a ratio, 0
// to 1), so a quiet host looks quiet and the limit stays on the chart; the values are held to that
// range before they get here (clampSeries), so it never draws below zero or past the whole. Anything
// else starts at zero, unless it goes below, so a small change does not look large.
export function yRange(unit: Unit, min: number, max: number): [number, number] {
  const r = clampTo(unit);
  if (r) return r;
  return [Math.min(0, min), max > 0 ? max * 1.1 : 1];
}

export interface ZoomScope {
  subject: string;
  periodS: number;
  range?: [number, number];
}

// shouldResetZoom tells whether a zoom no longer belongs to what the chart shows: a different
// subject, switching between a fixed range and a rolling period, a new period when rolling, or a
// range that jumped to another window (rather than advancing or widening as live time passes).
export function shouldResetZoom(prev: ZoomScope, next: ZoomScope): boolean {
  if (prev.subject !== next.subject) return true;
  if (Boolean(prev.range) !== Boolean(next.range)) return true;
  if (next.range && prev.range) {
    return next.range[0] > prev.range[0] || next.range[1] < prev.range[1];
  }
  return !Object.is(prev.periodS, next.periodS);
}

export function Chart({ title, queries, unit, periodS, actions, height = 140, onEmpty, table = false, nameHref, limit, range, band, events, baseline }: ChartProps) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const summaryId = useId();
  const box = useRef<HTMLDivElement>(null);
  const plot = useRef<uPlot | null>(null);
  const [width, setWidth] = useState(0);
  // The plot's box may be taller than asked: a card stretched to its row's height gives the plot
  // the spare room instead of leaving it empty.
  const [boxH, setBoxH] = useState(0);
  const [zoom, setZoom] = useState<[number, number] | null>(null);
  // The bucket under the cursor, if any: the legend then shows its values instead of the latest.
  const [hover, setHover] = useState<number | null>(null);
  // The event under the cursor, and where its label goes (spec 043).
  const [tip, setTip] = useState<{ i: number; left: number; top: number } | null>(null);
  const [eventsOn, setEventsOn] = useEventsPref();
  const [baselineOn, setBaselineOn] = useState(false);
  // A zoom belongs to the chart's subject and period; a fixed range advancing with time keeps it.
  const exprs = queries.map((x) => x.expr).join("|");
  const scope: ZoomScope = { subject: exprs, periodS, range };
  const [zoomScope, setZoomScope] = useState<ZoomScope>(scope);
  if (shouldResetZoom(zoomScope, scope)) {
    setZoomScope(scope);
    setZoom(null);
  }
  // The live edge moves on purpose, once a minute, so the window (and the query key) does not
  // change with every render of the page around the chart.
  const following = !zoom && !range;
  const [tick, setTick] = useState(minuteNow);
  useEffect(() => {
    if (!following) return;
    setTick(minuteNow());
    const id = setInterval(() => setTick(minuteNow()), 60_000);
    return () => clearInterval(id);
  }, [following]);
  const bandFrom = band?.from;
  const bandTo = band?.to;
  const bandColor = band?.color;

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => {
      setWidth(Math.floor(e?.contentRect.width ?? 0));
      setBoxH(Math.floor(e?.contentRect.height ?? 0));
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const now = tick;
  const [from, to] = zoom ?? range ?? [now - periodS, now];
  const step = stepFor(to - from, width || 600);
  const start = startFor(from, to, step); // the last point is at the live edge, so a new check has one
  const q = useQuery({
    queryKey: ["chart", exprs, start, to, step, queries.map((x) => x.label ?? "").join("|"), i18n.language],
    queryFn: ({ signal }) =>
      queryRange(
        queries.map((x) => ({ ...x, label: x.label && t(x.label) })),
        start,
        to,
        step,
        signal,
      ),
    enabled: width > 0,
    // The same series over a new window keeps its picture while the new one loads; another series
    // does not borrow it.
    placeholderData: (prev, prevQuery) => (prevQuery?.queryKey[1] === exprs ? keepPreviousData(prev) : undefined),
    staleTime: 30_000,
    // Following the live edge, a new minute is a new key and fetches by itself; a fixed range that
    // ends now (an open incident) is refetched.
    refetchInterval: range && range[1] >= now - 60 && !zoom ? 60_000 : false,
  });
  const eventsObject = events?.object;
  const eq = useQuery({
    queryKey: ["chart-events", eventsObject, Math.floor(from / 60) * 60, Math.floor(to / 60) * 60],
    queryFn: ({ signal }) => fetchEvents(eventsObject ?? "", from, to, signal),
    enabled: !!eventsObject && eventsOn && width > 0,
    staleTime: 30_000,
    placeholderData: keepPreviousData,
  });
  const evs = useMemo(() => (eventsOn ? (eq.data ?? []) : []), [eventsOn, eq.data]);
  const raw = q.data;
  // A share never leaves its range (see clampSeries); the numbers and the plot use the held values.
  const data = useMemo(() => (raw ? { ...raw, series: clampSeries(unit, raw.series) } : raw), [raw, unit]);
  const empty = !!data && data.series.every((x) => x.values.every((v) => v === null));
  // The baseline is offered to a few lines over a few days (spec 043); it costs two queries over
  // four weeks, so nothing is asked until it is switched on.
  const lines = data ? data.series.filter((x) => !x.reference).length : 0;
  const offerBaseline = !!baseline && !!data && !empty && eligible(to - from, lines);
  const lineQueries = queries.filter((x) => !x.reference);
  const bq = useQuery({
    queryKey: ["chart-baseline", lineQueries.map((x) => x.expr).join("|"), historyEnd(from)],
    queryFn: ({ signal }) => fetchBands(lineQueries, from, signal),
    enabled: offerBaseline && baselineOn,
    staleTime: 10 * 60_000,
  });
  // One band per series as drawn, or none when the answer does not line up with the chart.
  const bands = useMemo<(Band | null)[]>(() => {
    if (!offerBaseline || !baselineOn || !data || !bq.data) return [];
    const flat = bq.data.flat();
    if (flat.length !== lines) return [];
    let k = 0;
    return data.series.map((x) => (x.reference ? null : (flat[k++] ?? null)));
  }, [offerBaseline, baselineOn, data, bq.data, lines]);
  const noBaseline = offerBaseline && baselineOn && bq.isSuccess && !bands.some((b) => b && hasBand(b));

  useEffect(() => {
    if (empty) onEmpty?.();
  }, [empty, onEmpty]);

  useEffect(() => {
    const el = box.current;
    if (!el || !data || empty || width === 0) return;
    setHover(null);
    setTip(null);
    const muted = cssVar("--muted");
    const line = cssVar("--line");
    const line2 = cssVar("--line-2");
    const colors = palette.map(cssVar);
    const dpr = devicePixelRatio;
    const mono = cssVar("--mono");
    // A light fill under each line when the chart has few of them (DESIGN.md §4); more would turn
    // into a muddy layer.
    const fill = data.series.filter((x) => !x.reference).length <= palette.length;
    // A reference line takes no color of the palette, so the lines around it keep theirs.
    const slot = data.series.map((_x, i) => data.series.slice(0, i).filter((y) => !y.reference).length);
    const fmtTime = (sec: number) =>
      new Intl.DateTimeFormat(i18n.language, {
        timeZone: tz,
        ...(to - from > 10 * 86400
          ? { day: "2-digit", month: "short" }
          : to - from > 86400
            ? { day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit", hourCycle: "h23" }
            : { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }),
      }).format(new Date(sec * 1000));
    // The usual range of each line at every point of the axis, and how far it reaches, so the
    // scale holds it (spec 043).
    const bandsOn = bands.map((b) => (b && hasBand(b) ? bandAt(b, data.x) : null));
    let bandLo = Infinity;
    let bandHi = -Infinity;
    for (const b of bandsOn) {
      for (const v of b?.lo ?? []) if (v !== null) bandLo = Math.min(bandLo, v);
      for (const v of b?.hi ?? []) if (v !== null) bandHi = Math.max(bandHi, v);
    }
    const whole = unit === "none" && data.series.every((x) => x.values.every((v) => v === null || Number.isInteger(v)));
    const opts: uPlot.Options = {
      width,
      height: Math.max(height, boxH),
      tzDate: (ts) => (tz === "UTC" ? uPlot.tzDate(new Date(ts * 1000), "Etc/UTC") : new Date(ts * 1000)),
      cursor: { drag: { x: true, y: false } },
      // The legend is ours (the numbers above or the one under the title), always showing values;
      // the cursor only moves them to the bucket it is on.
      legend: { show: false },
      // See yRange.
      scales: {
        x: { time: true },
        y: { range: (_u, min, max) => yRange(unit, Math.min(min, bandLo), Math.max(max, bandHi)) },
      },
      // The last time label is centred on its tick, so the right edge leaves room for half of it.
      padding: [8, Math.ceil(fmtTime(to).length * 3.4) + 4, 0, 0] as uPlot.Padding,
      axes: [
        {
          font: `11px ${mono}`,
          stroke: muted,
          grid: { stroke: line, width: 1 },
          ticks: { stroke: line },
          space: to - from > 86400 && to - from <= 10 * 86400 ? 110 : 70,
          size: 30,
          values: (_u, ticks) => ticks.map(fmtTime),
        },
        {
          font: `11px ${mono}`,
          stroke: muted,
          grid: { stroke: line, width: 1 },
          ticks: { stroke: line },
          // As wide as its longest label ("195,3 KiB/s"), so no label is cut at the card's edge.
          size: (u, values) => {
            if (!values?.length) return 40;
            u.ctx.font = `${11 * devicePixelRatio}px ${mono}`;
            const w = Math.max(...values.map((v) => u.ctx.measureText(String(v)).width)) / devicePixelRatio;
            return Math.ceil(w) + 18;
          },
          // Counts (incidents per day, agents) get whole-number ticks, never 0,25 or 2,5.
          ...(whole ? { incrs: [1, 2, 5, 10, 20, 50, 100, 200, 500, 1e3, 2e3, 5e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9] } : {}),
          values: (_u, ticks) => axisLabels(ticks, unit, i18n.language),
        },
      ],
      series: [
        { label: t("chart.time"), value: (_u: uPlot, v: number | null) => (v === null ? "–" : fmtTime(v)) },
        ...data.series.map((x, i) => ({
          label: x.label,
          stroke: x.reference ? line2 : colors[(slot[i] ?? 0) % colors.length],
          ...(fill && !x.reference ? { fill: withAlpha(colors[(slot[i] ?? 0) % colors.length] ?? "", 0.07) } : {}),
          width: x.reference ? 1.25 : 1.75,
          dash: x.reference ? [5, 4] : dashes[Math.floor((slot[i] ?? 0) / colors.length) % dashes.length],
          // A line needs two points: a series with only one or two (a check minutes old) shows them as dots, so it is not empty.
          points: { show: x.values.filter((v) => v !== null).length <= 2, size: 6 },
          value: (_u: uPlot, v: number | null) => format(v, unit, i18n.language),
        })),
      ],
      hooks: {
        // The shaded stretch goes under the lines.
        drawClear: [
          // The usual range of each line, and the maintenance stretches, go under the lines.
          (u) => {
            if (!bandsOn.some(Boolean) && !evs.some((e) => e.kind === "maintenance")) return;
            const c = u.ctx;
            c.save();
            c.beginPath();
            c.rect(u.bbox.left, u.bbox.top, u.bbox.width, u.bbox.height);
            c.clip();
            for (const e of evs) {
              if (e.kind !== "maintenance") continue;
              const a = u.valToPos(Math.max(e.at, from), "x", true);
              const b = u.valToPos(Math.min(e.until ?? to, to), "x", true);
              if (b <= a) continue;
              c.fillStyle = withAlpha(cssVar(markToken(e.kind)), 0.14);
              c.fillRect(a, u.bbox.top, b - a, u.bbox.height);
            }
            bandsOn.forEach((b, i) => {
              if (!b) return;
              c.fillStyle = withAlpha(colors[(slot[i] ?? 0) % colors.length] ?? "", 0.16);
              let run: number[] = [];
              const flush = () => {
                if (run.length > 0) {
                  c.beginPath();
                  run.forEach((j, k) => {
                    const px = u.valToPos(data.x[j] ?? 0, "x", true);
                    const py = u.valToPos(b.hi[j] ?? 0, "y", true);
                    if (k === 0) c.moveTo(px, py);
                    else c.lineTo(px, py);
                  });
                  for (let k = run.length - 1; k >= 0; k--) {
                    const j = run[k] ?? 0;
                    c.lineTo(u.valToPos(data.x[j] ?? 0, "x", true), u.valToPos(b.lo[j] ?? 0, "y", true));
                  }
                  c.closePath();
                  c.fill();
                }
                run = [];
              };
              data.x.forEach((_t, j) => {
                if (b.lo[j] === null || b.hi[j] === null) flush();
                else run.push(j);
              });
              flush();
            });
            c.restore();
          },
          (u) => {
            if (bandFrom === undefined || bandTo === undefined || bandColor === undefined) return;
            const a = Math.max(u.valToPos(bandFrom, "x", true), u.bbox.left);
            const b = Math.min(u.valToPos(bandTo, "x", true), u.bbox.left + u.bbox.width);
            if (b <= a) return;
            u.ctx.save();
            u.ctx.fillStyle = withAlpha(cssVar(bandColor), 0.14);
            u.ctx.fillRect(a, u.bbox.top, b - a, u.bbox.height);
            u.ctx.restore();
          },
        ],
        draw: [
          // A thin mark for each thing that happened, a square at its head, over the lines.
          (u) => {
            const c = u.ctx;
            for (const e of evs) {
              if (e.kind === "maintenance" || e.at < from || e.at > to) continue;
              const x = Math.round(u.valToPos(e.at, "x", true));
              c.save();
              c.strokeStyle = cssVar(markToken(e.kind));
              c.fillStyle = c.strokeStyle;
              c.lineWidth = dpr;
              c.setLineDash([]);
              c.beginPath();
              c.moveTo(x, u.bbox.top);
              c.lineTo(x, u.bbox.top + u.bbox.height);
              c.stroke();
              c.fillRect(x - 3 * dpr, u.bbox.top, 6 * dpr, 6 * dpr);
              c.restore();
            }
          },
          (u) => {
            if (limit === undefined) return;
            const y = u.valToPos(limit, "y", true);
            if (y < u.bbox.top || y > u.bbox.top + u.bbox.height) return;
            const c = u.ctx;
            c.save();
            c.strokeStyle = muted;
            c.setLineDash([6 * devicePixelRatio, 4 * devicePixelRatio]);
            c.lineWidth = devicePixelRatio;
            c.beginPath();
            c.moveTo(u.bbox.left, y);
            c.lineTo(u.bbox.left + u.bbox.width, y);
            c.stroke();
            // The label sits above the line, or below it when a gridline of the top edge is that close;
            // a card-colored plate keeps a gridline from running through it, and the text is the body
            // color, not the faint one.
            const label = format(limit, unit, i18n.language);
            c.font = `${11 * dpr}px ${mono}`;
            c.textAlign = "right";
            const w = c.measureText(label).width;
            const right = u.bbox.left + u.bbox.width - 4 * dpr;
            const below = y - 18 * dpr < u.bbox.top;
            const base = below ? y + 15 * dpr : y - 5 * dpr;
            c.fillStyle = withAlpha(cssVar("--panel"), 0.9);
            c.fillRect(right - w - 3 * dpr, base - 11 * dpr, w + 6 * dpr, 14 * dpr);
            c.fillStyle = cssVar("--text");
            c.fillText(label, right, base);
            c.restore();
          },
        ],
        setCursor: [
          (u) => {
            const i = u.cursor.idx;
            setHover(i === null || i === undefined ? null : i);
          },
          // The label of the event under the cursor: a mark within 6 px, or a maintenance stretch.
          (u) => {
            const left = u.cursor.left;
            if (evs.length === 0 || left === undefined || left === null || left < 0) {
              setTip((p) => (p ? null : p));
              return;
            }
            const span = (u.scales.x?.max ?? to) - (u.scales.x?.min ?? from);
            const i = nearest(evs, u.posToVal(left, "x"), (6 / Math.max(1, u.bbox.width / dpr)) * span, to);
            const e = evs[i];
            if (!e) {
              setTip((p) => (p ? null : p));
              return;
            }
            const x = u.valToPos(Math.min(Math.max(e.at, from), to), "x");
            setTip((p) => (p && p.i === i ? p : { i, left: u.over.offsetLeft + x, top: u.over.offsetTop }));
          },
        ],
        setSelect: [
          (u) => {
            if (u.select.width < 4) return;
            const a = Math.floor(u.posToVal(u.select.left, "x"));
            const b = Math.ceil(u.posToVal(u.select.left + u.select.width, "x"));
            u.setSelect({ left: 0, top: 0, width: 0, height: 0 }, false);
            if (b - a >= 300) setZoom([a, b]);
          },
        ],
      },
    };
    const aligned: uPlot.AlignedData = [data.x, ...data.series.map((x) => x.values)];
    plot.current?.destroy();
    plot.current = new uPlot(opts, aligned, el);
    return () => {
      plot.current?.destroy();
      plot.current = null;
    };
  }, [data, empty, width, height, boxH, unit, tz, i18n.language, from, to, t, limit, bandFrom, bandTo, bandColor, evs, bands]);

  // Every chart carries a compact legend that always holds a value: the latest one, or the one at
  // the cursor. The lowest and highest of the window sit beside it only when the line moved.
  const colorSlots = data ? data.series.map((_x, i) => data.series.slice(0, i).filter((y) => !y.reference).length) : [];
  const legend = data && !empty ? summarize(data.series, (i) => palette[(colorSlots[i] ?? 0) % palette.length] ?? "--s1") : [];
  const at = hover !== null && data ? (data.x[hover] ?? null) : null;
  const atTime = at !== null ? new Intl.DateTimeFormat(i18n.language, { timeZone: tz, hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(new Date(at * 1000)) : null;
  const fmt = (v: number | null) => format(v, unit, i18n.language);
  // A time in an event's label: the day too when the period is longer than one.
  const when = (sec: number) =>
    new Intl.DateTimeFormat(i18n.language, {
      timeZone: tz,
      ...(to - from > 86400 ? { day: "2-digit", month: "short" } : {}),
      hour: "2-digit",
      minute: "2-digit",
      hourCycle: "h23",
    }).format(new Date(sec * 1000));
  const tipEvent = tip ? evs[tip.i] : undefined;

  // The numbers of the chart for a screen reader, when the page does not show them itself.
  const spoken =
    !table && data && !empty
      ? summarize(data.series, () => "")
          .map((x) =>
            x.reference || !varies(x, fmt)
              ? t("chart.sr_fixed", { label: x.label, now: fmt(x.now) })
              : t("chart.sr_series", { label: x.label, now: fmt(x.now), min: fmt(x.min), max: fmt(x.max) }),
          )
          .join("; ") + (evs.length > 0 ? ". " + t("chart.sr_events", { count: evs.length }) : "")
      : "";

  const resolution = data?.resolutions.map((r) => (r === "raw" ? t("chart.raw") : r)).join(" + ");
  return (
    <figure className={s.chart}>
      <figcaption className={s.head}>
        <span className={s.title} title={title}>{title}</span>
        {legend.length > 0 && (
          <span className={s.at} aria-hidden="true">
            {atTime ?? t("chart.latest")}
          </span>
        )}
        {(zoom || events || offerBaseline || actions) && (
          <span className={s.controls}>
            {zoom && (
              <button type="button" className={s.reset} onClick={() => setZoom(null)}>
                {t("chart.reset")}
              </button>
            )}
            {(events || offerBaseline) && (
              <span className={s.toggles}>
                {events && (
                  <button type="button" className={s.toggle} aria-pressed={eventsOn} title={t("chart.events_hint")} onClick={() => setEventsOn(!eventsOn)}>
                    {t("chart.events")}
                  </button>
                )}
                {offerBaseline && (
                  <button type="button" className={s.toggle} aria-pressed={baselineOn} title={t("chart.baseline_hint")} onClick={() => setBaselineOn(!baselineOn)}>
                    {t("chart.baseline")}
                  </button>
                )}
              </span>
            )}
            {actions}
          </span>
        )}
      </figcaption>
      {legend.length > 0 && data && !table && (
        <ul className={s.legend}>
          {legend.map((x, i) => {
            const v = hover !== null ? (data.series[i]?.values[hover] ?? null) : x.now;
            return (
              <li key={x.label + i} className={s.item}>
                <i className={x.reference ? s.ref : undefined} style={x.reference ? undefined : { borderColor: `var(${x.color})` }} aria-hidden="true" />
                <span className={s.who} title={x.label}>
                  {midTruncate(x.label, 36)}
                </span>
                <span className={s.val} title={atTime ?? t("chart.latest")}>
                  {fmt(v)}
                </span>
                {!x.reference && varies(x, fmt) && (
                  <span className={s.range}>
                    {t("chart.min")} {fmt(x.min)} · {t("chart.max")} {fmt(x.max)}
                  </span>
                )}
              </li>
            );
          })}
        </ul>
      )}
      <div className={table ? s.split : s.body}>
        <div
          ref={box}
          className={s.plot}
          style={{ minHeight: height }}
          onDoubleClick={() => setZoom(null)}
          role="img"
          aria-label={t("chart.aria", { title })}
          aria-describedby={spoken ? summaryId : undefined}
        >
          {q.isPending && width > 0 && <span className={s.note} data-motion="wait">{t("common.loading")}</span>}
          {q.isError && <span className={s.note}>{(q.error as Error).message}</span>}
          {empty && <span className={s.note}>{t("chart.no_data")}</span>}
          {tipEvent && tip && (
            <div className={s.tip} style={{ left: tip.left, top: tip.top }} data-flip={tip.left > width / 2 ? "" : undefined} role="status">
              <span>{eventText(tipEvent, t, when)}</span>
              <time>{when(tipEvent.at)}</time>
            </div>
          )}
        </div>
        {table && data && legend.length > 0 && (
          <div className={s.legend} tabIndex={0} role="region" aria-label={t("chart.table_aria", { title })}>
            <table className={s.table}>
              <thead>
                <tr>
                  <th scope="col">{t("chart.col_name")}</th>
                  <th scope="col">{atTime ?? t("chart.latest")}</th>
                  <th scope="col">{t("chart.min")}</th>
                  <th scope="col">{t("chart.max")}</th>
                </tr>
              </thead>
              <tbody>
                {legend.map((x, i) => {
                  const v = hover !== null ? (data.series[i]?.values[hover] ?? null) : x.now;
                  return (
                    <tr key={x.label + i}>
                      <th scope="row">
                        <i className={x.reference ? s.ref : undefined} style={x.reference ? undefined : { borderColor: `var(${x.color})` }} aria-hidden="true" />
                        {nameHref && !x.reference ? (
                          <Link to={nameHref(x.label)} title={x.label}>
                            {midTruncate(x.label, 24)}
                          </Link>
                        ) : (
                          <span title={x.label}>{midTruncate(x.label, 24)}</span>
                        )}
                      </th>
                      <td className={s.strong}>{fmt(v)}</td>
                      <td>{x.reference ? "" : fmt(x.min)}</td>
                      <td>{x.reference ? "" : fmt(x.max)}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>
      {spoken && (
        <p id={summaryId} className="visually-hidden">
          {spoken}
        </p>
      )}
      <p className={s.foot}>
        {resolution && <span>{t("chart.resolution", { resolution })}</span>}
        {data && data.warnings.length > 0 && <span className={s.warn}>{t("chart.approximate")}</span>}
        {noBaseline && <span>{t("chart.baseline_none")}</span>}
      </p>
    </figure>
  );
}
