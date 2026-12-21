// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import { get } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import { can, useMe } from "../api/session";
import { rememberList } from "../components/BackLink";
import g from "../components/Glide.module.css";
import { HostMatches } from "../components/HostMatches";
import { Icon } from "../components/Icon";
import { LabelChip } from "../components/LabelChip";
import { Mark } from "../components/Mark";
import { Meter } from "../components/Meter";
import { SavedViews } from "../components/SavedViews";
import { SortHead } from "../components/SortHead";
import { bySeverity, severityTone, StateBadge } from "../components/Status";
import { Since } from "../components/Time";
import { Tick } from "../components/Tick";
import { useGlide } from "../components/useGlide";
import { useNow } from "../components/useNow";
import { usePresence } from "../components/usePresence";
import { BulkBar } from "../forms/BulkBar";
import { Select, TextField } from "../forms/fields";
import f from "./Form.module.css";
import c from "./Hosts.module.css";
import { fetchHostMetrics, fetchHostSeen, level, limits, shownState, watchedBy, worst, type HostMetrics, type HostSeen, type Metric } from "./host-metrics";
import {
  barWidth,
  grouped,
  hostRule,
  hostViewCounts,
  hostViews,
  inHostView,
  isCoolifyServer,
  isServer,
  labelValue,
  needsAttention,
  silenced,
  nextSort,
  originOf,
  readHostsState,
  shortAlertName,
  sortRows,
  writeHostsState,
  type HostInfo,
  type HostsState,
  type HostView,
  type Origin,
  type SortKey,
} from "./hosts-data";
import { cpuSeverity, fetchSparks, SPARK_H, SPARK_W, sparkHosts, sparkShape } from "./hostSparkModel";
import { ContainersView } from "./Containers";
import { ObjectTree } from "./ObjectTree";
import { filtered, href, labelChoices, rank, type Overview as Data, type OverviewRow } from "./overview-data";
import { readObjectsView, writeObjectsView, type ObjectsView } from "./overview-tree";
import s from "./Overview.module.css";

// Rows rendered at first and per "show more": the list stays light on a phone at 500 hosts.
const PAGE = 200;
const GROUP_KEY = "epiak.hosts.grouped";
const metricsOrder: readonly Metric[] = ["cpu", "memory", "disk"];

// readGrouped is the Group toggle, kept on this browser; grouped by default.
function readGrouped(): boolean {
  try {
    return localStorage.getItem(GROUP_KEY) !== "0";
  } catch {
    return true;
  }
}

function writeGrouped(on: boolean) {
  try {
    localStorage.setItem(GROUP_KEY, on ? "1" : "0");
  } catch {
    // a browser that keeps nothing still groups for this visit
  }
}

type Shape = ObjectsView | "containers";

// HostShape is the switch of how Hosts is shown: the list, the tree, the containers of every host
// (spec 107, the fourth choice) and, a screen of its own, the map. The containers view is the host
// views' sibling, so it sits in the same strip.
function HostShape({ current, onPick }: { current: Shape; onPick: (s: Shape) => void }) {
  const { t } = useTranslation();
  const glide = useGlide<HTMLDivElement>({ items: "button, a", current: '[aria-pressed="true"]' });
  const choices: Shape[] = ["list", "tree", "containers"];
  return (
    <div role="group" aria-label={t("hosts.shape")} className={c.segs} ref={glide.box}>
      <span ref={glide.mark} className={`${g.mark} ${c.segMark}`} aria-hidden="true" />
      {choices.map((x) => (
        <button key={x} type="button" className={c.seg} aria-pressed={current === x} onClick={() => onPick(x)}>
          {t("hosts.view_" + x)}
        </button>
      ))}
      <Link to="/network-map" className={c.seg}>
        {t("hosts.view_map")}
      </Link>
    </div>
  );
}

// Hosts is every host and standalone check (spec 004 FR-007, redesigned by spec 078 after the
// devices found list, DESIGN.md §4): counters that are the list's views, opening on what needs
// attention; rows of two lines, grouped by where the host comes from when Group is on. Its fourth
// view, ?view=containers, is every container of every host (spec 107).
export default function Hosts() {
  const { t } = useTranslation();
  const live = useLive();
  const q = useQuery({ queryKey: ["overview"], queryFn: () => get<Data>("/overview"), refetchInterval: refetchEvery(live) });
  const metrics = useQuery({
    queryKey: ["host-metrics"],
    queryFn: ({ signal }) => fetchHostMetrics(signal),
    refetchInterval: 60_000,
    staleTime: 30_000,
    retry: 0,
  });
  const list = useQuery({ queryKey: ["hosts"], queryFn: () => get<HostInfo[]>("/hosts"), staleTime: 60_000 });
  const seen = useQuery({
    queryKey: ["host-seen"],
    queryFn: ({ signal }) => fetchHostSeen(signal),
    refetchInterval: 60_000,
    staleTime: 30_000,
    retry: 0,
  });
  const me = useMe().data;
  const [params, setParams] = useSearchParams();
  const inContainers = params.get("view") === "containers";
  const data = q.data;
  if (q.isPending) return <p role="status" data-motion="wait">{t("common.loading")}</p>;
  if (q.isError || !data) {
    return (
      <p className={s.error} role="alert">
        {t("overview.load_failed")}
      </p>
    );
  }
  return (
    <div className={s.page}>
      <div className={c.head}>
        <div>
          <h1 className={s.title}>{t("nav.hosts")}</h1>
          <p className={c.lead}>{inContainers ? t("containers.lead") : t("hosts.lead")}</p>
        </div>
        {can(me, "admin") && (
          <div className={c.headActions}>
            <Link to="/hosts/new" className={f.secondary}>
              <span className={c.long}>{t("overview.add_host")}</span>
              <span className={c.short} aria-hidden="true">
                {t("hosts.add_host_short")}
              </span>
            </Link>
            <Link to="/proxmox/new" className={f.secondary}>
              <span className={c.long}>{t("overview.add_cluster")}</span>
              <span className={c.short} aria-hidden="true">
                {t("hosts.add_cluster_short")}
              </span>
            </Link>
          </div>
        )}
      </div>
      {inContainers ? (
        <ContainersView
          switcher={
            <HostShape
              current="containers"
              onPick={(x) => {
                if (x === "containers") return;
                writeObjectsView(x);
                setParams({});
              }}
            />
          }
        />
      ) : (
        <>
          {can(me, "admin") && <HostMatches />}
          <Objects
            data={data}
            metrics={metrics.data}
            metricsSettled={!metrics.isPending}
            metricsFailed={metrics.isError}
            seen={seen.data}
            hosts={list.data}
          />
        </>
      )}
    </div>
  );
}

// lastData is the newest good data of a row; a host that is down and sent nothing lately last did
// when its incident opened, or else when it went down.
function lastData(r: OverviewRow, seen: Map<string, HostSeen> | undefined, data: Data): number | undefined {
  const hs = r.kind === "host" ? seen?.get(r.name) : undefined;
  const opened = r.state === "down" ? data.incidents.find((i) => i.id === r.incident)?.opened_at ?? r.since : undefined;
  return hs?.at ?? (opened ? Date.parse(opened) : undefined);
}

type Row = OverviewRow & { info?: HostInfo; m?: HostMetrics; hs?: HostSeen };

function Objects({
  data,
  metrics,
  metricsSettled,
  metricsFailed,
  seen,
  hosts,
}: {
  data: Data;
  metrics?: Map<string, HostMetrics>;
  metricsSettled: boolean;
  metricsFailed: boolean;
  seen?: Map<string, HostSeen>;
  hosts?: HostInfo[];
}) {
  const { t } = useTranslation();
  const me = useMe().data;
  const picking = can(me, "operator");
  const admin = can(me, "admin");
  const now = useNow();
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [menu, setMenu] = useState<string | null>(null);
  const [shown, setShown] = useState(PAGE);
  const [shape, setShape] = useState<ObjectsView>(readObjectsView); // list or tree (spec 052)
  const [groupOn, setGroupOn] = useState(readGrouped);
  // The view, the search, the label and the sort live in the URL, so a visit to a host and back
  // finds the list as it was.
  const [params, setParams] = useSearchParams();
  const viewsGlide = useGlide<HTMLDivElement>({ items: "button", current: '[aria-pressed="true"]' });
  useEffect(() => rememberList("/hosts", params.toString()), [params]);
  const state = useMemo(() => readHostsState(params), [params]);
  const { search, label, sort } = state;
  const set = (next: Partial<HostsState>) => {
    setParams(writeHostsState({ ...state, ...next }), { replace: true });
    setShown(PAGE);
  };

  const info = useMemo(() => new Map((hosts ?? []).map((h) => [h.name, h])), [hosts]);
  const under = useMemo(() => {
    const n = new Map<string, number>();
    for (const h of hosts ?? []) for (const d of h.depends_on) n.set(d, (n.get(d) ?? 0) + 1);
    return n;
  }, [hosts]);
  const rows: Row[] = useMemo(
    () =>
      data.objects.map((r) =>
        r.kind === "host" ? { ...r, info: info.get(r.name), m: metrics?.get(r.name), hs: seen?.get(r.name) } : { ...r },
      ),
    [data, info, metrics, seen],
  );
  const counts = useMemo(() => hostViewCounts(rows, metrics), [rows, metrics]);
  // Without a view in the address the screen opens on what needs attention, or on everything when
  // nothing does; it waits for the numbers, which can put a host in attention.
  const view: HostView | null = state.view ?? (metricsSettled ? (counts.attention > 0 ? "attention" : "all") : null);
  const choose = (v: HostView) => {
    setPicked(new Set());
    set({ view: v });
  };

  const labels = useMemo(() => labelChoices(data.objects), [data]);
  const visible = useMemo(() => {
    if (!view) return [];
    const keep = new Set(filtered(rows, search, label).map((r) => r.key));
    const base = rows.filter((r) => keep.has(r.key) && inHostView(r, r.m, view));
    if (sort) {
      const value = (r: Row, k: SortKey): number | string | undefined => {
        switch (k) {
          case "name":
            return r.name;
          case "state":
            return rank(r);
          case "since":
            return lastData(r, seen, data);
          case "runs_on":
            return r.info?.runs_on;
          case "cpu":
          case "memory":
          case "disk":
            return r.m?.[k];
          default:
            return labelValue(r, k);
        }
      };
      return sortRows(base, sort, value);
    }
    // Problems first, maintenance after what is up (rank); then an open alert, the busiest numbers. Grouped, a
    // group's servers lead and the rest follow the server they run on.
    return [...base].sort(
      (a, b) =>
        rank(a) - rank(b) ||
        Number((b.alerts?.length ?? 0) > 0) - Number((a.alerts?.length ?? 0) > 0) ||
        worst(b.m) - worst(a.m) ||
        (groupOn ? Number(isServer(b.info)) - Number(isServer(a.info)) || (a.info?.runs_on ?? "").localeCompare(b.info?.runs_on ?? "") : 0) ||
        a.name.localeCompare(b.name, undefined, { numeric: true }),
    );
  }, [rows, view, search, label, sort, groupOn, seen, data]);
  const page = visible.slice(0, shown);
  // The last hour of CPU of the hosts on this page that send it: one query for all (spec 083).
  const sparkNames = useMemo(
    () => (shape === "list" ? sparkHosts(page.filter((r) => r.kind === "host" && r.m?.cpu !== undefined).map((r) => r.name)) : []),
    [page, shape],
  );
  const sparks = useQuery({
    queryKey: ["host-sparks", sparkNames],
    queryFn: ({ signal }) => fetchSparks(sparkNames, Date.now(), signal),
    enabled: sparkNames.length > 0,
    refetchInterval: 120_000,
    staleTime: 60_000,
    retry: 0,
    placeholderData: keepPreviousData,
  });
  const groups = groupOn ? grouped(page, (r) => originOf(r, r.info)) : [{ key: "all", origin: null, rows: page }];
  const allPicked = page.length > 0 && page.every((r) => picked.has(r.key));
  const toggle = (key: string) =>
    setPicked((p) => {
      const next = new Set(p);
      if (!next.delete(key)) next.add(key);
      return next;
    });
  const onSort = (k: SortKey) => set({ sort: nextSort(sort, k) });
  const names = { cpu: t("hosts.short_cpu"), memory: t("hosts.short_memory"), disk: t("hosts.short_disk") };

  // The line under each counter: what is in the view, in a few words.
  const context = (v: HostView): string => {
    const inView = rows.filter((r) => inHostView(r, r.m, v));
    const agents = (rs: Row[]) => rs.filter((r) => r.kind === "host" && watchedBy(r.m, r.hs) === "agent").length;
    switch (v) {
      case "attention": {
        const parts = [
          [inView.filter((r) => r.state === "down" || r.state === "impacted").length, "hosts.ctx_down"],
          [inView.filter((r) => (r.alerts?.length ?? 0) > 0).length, "hosts.ctx_alerts"],
          [inView.filter((r) => worst(r.m) > 0).length, "hosts.ctx_limits"],
          [inView.filter((r) => r.state === "up" && r.problems > 0).length, "hosts.ctx_parts"],
          [inView.filter((r) => r.state === "unknown").length, "hosts.ctx_unknown"],
        ] as const;
        const said = parts.filter(([n]) => n > 0).map(([n, k]) => t(k, { count: n }));
        return said.length ? said.join(" · ") : t("hosts.ctx_nothing");
      }
      case "up":
      case "all":
        return t("hosts.ctx_agents", { count: agents(inView) });
      case "maintenance":
        return t("hosts.silenced");
      default:
        return t("hosts.not_collected");
    }
  };

  const groupTitle = (o: Origin | null): string => {
    if (!o) return "";
    switch (o.kind) {
      case "proxmox":
        return `Proxmox · ${o.name}`;
      case "coolify":
        return o.name.toLowerCase() === "coolify" ? "Coolify" : `Coolify · ${o.name}`;
      case "plugin":
        return t("hosts.plugin_" + o.name, { defaultValue: o.name });
      case "manual":
        return t("hosts.group_manual");
      default:
        return t("hosts.checks");
    }
  };

  return (
    <>
      <div className={c.counters} role="group" aria-label={t("hosts.views")} ref={viewsGlide.box}>
        <span ref={viewsGlide.mark} className={`${g.mark} ${c.counterMark}`} aria-hidden="true" />
        {hostViews.map((v) => (
          <button
            key={v}
            type="button"
            className={c.counter}
            aria-pressed={view === v}
            data-alert={v === "attention" && counts.attention > 0 ? "" : undefined}
            onClick={() => choose(v)}
          >
            <span className={c.label}>{t("hosts.view_" + v)}</span>
            <Tick className={counts[v] === 0 ? `${c.big} ${c.zero}` : c.big} value={counts[v]} />
            <span className={c.context} title={context(v)}>
              {context(v)}
            </span>
          </button>
        ))}
      </div>

      <div className={c.tools}>
        <div className={c.filters}>
          <div className={c.search}>
            <TextField label={t("hosts.search")} value={search} onChange={(v) => set({ search: v })} placeholder={t("hosts.search_hint")} spellCheck={false} type="search" />
          </div>
          {labels.length > 0 && (
            <div className={c.labelPick}>
              <Select
                label={t("overview.label")}
                value={label}
                onChange={(v) => set({ label: v })}
                options={[{ value: "", label: t("overview.any_label") }, ...labels.map((l) => ({ value: l, label: l.replace("=", ": ") }))]}
              />
            </div>
          )}
          <SavedViews filter={{ search, label }} onApply={(x) => set(x)} />
        </div>
        <div className={c.shape}>
          <button type="button" className={c.groupToggle} aria-pressed={groupOn} onClick={() => {
              setGroupOn(!groupOn);
              writeGrouped(!groupOn);
            }}>
            {t("hosts.group")}
          </button>
          <HostShape
            current={shape}
            onPick={(x) => {
              if (x === "containers") {
                setParams({ view: "containers" });
                return;
              }
              setShape(x);
              writeObjectsView(x);
            }}
          />
        </div>
      </div>

      {metricsFailed && <p className={c.notice}>{t("table.no_metrics")}</p>}
      {picking && picked.size > 0 && (
        <BulkBar
          selected={data.objects.filter((o) => picked.has(o.key)).map((o) => ({ key: o.key, name: o.name }))}
          onDone={() => setPicked(new Set())}
        />
      )}

      {shape === "tree" ? (
        <ObjectTree
          data={data}
          on={new Map((hosts ?? []).map((h) => [h.name, h.depends_on]))}
          runsOn={new Map((hosts ?? []).filter((h) => h.runs_on).map((h) => [h.name, h.runs_on as string]))}
          hostCheck={new Map((hosts ?? []).filter((h) => h.host_check).map((h) => [h.name, h.host_check as string]))}
          metrics={metrics}
          search={search}
          label={label}
          problems={view === "attention"}
        />
      ) : !view ? (
        <p role="status" className={c.empty} data-motion="wait">
          {t("common.loading")}
        </p>
      ) : visible.length === 0 ? (
        <p className={c.empty}>{search || label ? t("overview.no_match") : t("hosts.empty_" + view)}</p>
      ) : (
        <div className={c.wrap} role="region" aria-label={t("hosts.list")}>
          <table className={c.table} data-picking={picking ? "" : undefined}>
            <colgroup>
              {picking && <col className={c.colCheck} />}
              <col />
              <col className={c.colState} />
              <col className={c.colHow} />
              <col className={c.colNow} />
              <col className={c.colActions} />
            </colgroup>
            <thead>
              <tr>
                {picking && (
                  <th scope="col">
                    <label className={c.pick}>
                      <input
                        type="checkbox"
                        aria-label={t("bulk.select_all")}
                        checked={allPicked}
                        onChange={() => setPicked(allPicked ? new Set() : new Set(page.map((r) => r.key)))}
                      />
                    </label>
                  </th>
                )}
                <SortHead k="name" label={t("hosts.col_host")} sort={sort} onSort={onSort} />
                <SortHead k="state" label={t("table.state")} sort={sort} onSort={onSort} />
                <th scope="col">{t("hosts.col_how")}</th>
                <th scope="col">{t("hosts.col_now")}</th>
                <th scope="col">
                  <span className={c.sr}>{t("hosts.col_actions")}</span>
                </th>
              </tr>
            </thead>
            {groups.map((g) => (
              <tbody key={g.key}>
                {g.origin && (
                  <tr className={c.group}>
                    <th colSpan={picking ? 6 : 5} scope="rowgroup">
                      {groupTitle(g.origin)} <span className={c.count}>{g.rows.length}</span>
                    </th>
                  </tr>
                )}
                {g.rows.map((r) => (
                  <HostRow
                    key={r.key}
                    r={r}
                    data={data}
                    now={now}
                    names={names}
                    under={under.get(r.name) ?? 0}
                    last={lastData(r, seen, data)}
                    spark={sparks.data?.get(r.name)}
                    picking={picking}
                    picked={picked.has(r.key)}
                    onPick={() => toggle(r.key)}
                    menuOpen={menu === r.key}
                    onMenu={(open) => setMenu(open ? r.key : null)}
                    admin={admin}
                  />
                ))}
              </tbody>
            ))}
          </table>
        </div>
      )}
      {shape === "list" && visible.length > shown && (
        <div className={c.more}>
          <button type="button" className={f.secondary} onClick={() => setShown(shown + PAGE)}>
            {t("overview.show_more", { count: Math.min(PAGE, visible.length - shown) })}
          </button>
        </div>
      )}
    </>
  );
}

// HostRow is one host or standalone check: two lines, the reasons it needs attention as badges.
function HostRow({
  r,
  data,
  now,
  names,
  under,
  last,
  spark,
  picking,
  picked,
  onPick,
  menuOpen,
  onMenu,
  admin,
}: {
  r: Row;
  data: Data;
  now: number;
  names: Record<Metric, string>;
  under: number;
  last: number | undefined;
  spark: (number | null)[] | undefined;
  picking: boolean;
  picked: boolean;
  onPick: () => void;
  menuOpen: boolean;
  onMenu: (open: boolean) => void;
  admin: boolean;
}) {
  const { t } = useTranslation();
  const to = href(r);
  const host = r.kind === "host";
  const how = host ? watchedBy(r.m, r.hs) : undefined;
  const types = [...(r.hs?.types ?? [])].filter((x) => x !== "local").sort();
  const attention = needsAttention(r, r.m);
  const rule = hostRule(r, r.m, data.incidents);
  const silent = silenced(r.state);
  const hasNumbers = host && metricsOrder.some((k) => r.m?.[k] !== undefined);
  const coolify = !!r.info?.coolify;
  const shape = host && r.m?.cpu !== undefined && spark ? sparkShape(spark) : null;
  const line = shape?.path ?? "";
  const lineSeverity = cpuSeverity((r.alerts ?? []).flatMap((id) => data.incidents.filter((i) => i.id === id)));

  // The second line: address, where it runs, what depends on it.
  const meta: string[] = [];
  if (r.info?.address && r.info.address !== r.name) meta.push(r.info.address);
  if (r.info?.proxmox?.id.startsWith("node/")) meta.push(t("hosts.node"));
  else if (r.info?.runs_on) meta.push(t(coolify && !isCoolifyServer(r.info) ? "hosts.app_on" : "hosts.on", { name: r.info.runs_on }));
  else if (r.info && r.info.depends_on.length > 0) meta.push(t("hosts.on", { name: r.info.depends_on.join(", ") }));
  if (isCoolifyServer(r.info)) meta.push(t("hosts.coolify_server"));
  if (under > 0) meta.push(t("hosts.under", { count: under }));
  if (!host) meta.push(t("table.kind." + r.kind));

  // Why it needs attention: short marks (at most two after the name, and "+N" for the rest with
  // the full descriptions in its title; DESIGN.md §2 and §4).
  const badgeItems: { key: string; node: ReactNode; summary: string }[] = [];
  if (attention) {
    const rowIncidents = (r.alerts ?? [])
      .map((id) => data.incidents.find((i) => i.id === id))
      .filter((i): i is Data["incidents"][number] => Boolean(i))
      .sort(bySeverity);
    for (const inc of rowIncidents) {
      const { label, title } = shortAlertName(inc, r.name, t);
      badgeItems.push({
        key: "i" + inc.id,
        summary: title,
        node: (
          <Link key={"i" + inc.id} to={`/incidents/${inc.id}`} className={c.badgeLink} title={title}>
            <Mark tone={severityTone(inc.severity)}>{label}</Mark>
          </Link>
        ),
      });
    }
    if (r.state === "up" && r.problems > 0) {
      const text = t("overview.parts_failing", { count: r.problems });
      badgeItems.push({
        key: "parts",
        summary: text,
        node: (
          <Mark key="parts" tone="high">
            {text}
          </Mark>
        ),
      });
    }
    for (const k of metricsOrder) {
      const v = r.m?.[k];
      const lv = v === undefined ? "ok" : level(k, v);
      if (v !== undefined && lv !== "ok") {
        const markLevel = lv === "crit" ? "critical" : "medium";
        const text = `${names[k]} ${Math.round(v)}%`;
        const tip = k === "disk" && r.m?.diskMount ? `${text} (${r.m.diskMount})` : text;
        badgeItems.push({
          key: k,
          summary: tip,
          node: (
            <Mark key={k} tone={markLevel} title={k === "disk" && r.m?.diskMount ? r.m.diskMount : undefined}>
              {text}
            </Mark>
          ),
        });
      }
    }
  }
  const visibleBadges = badgeItems.slice(0, 2);
  const extraBadges = badgeItems.slice(2);

  const howWord = !host ? t("table.kind." + r.kind) : how === "agent" ? t("hosts.how_agent") : how === "ping" ? t("hosts.how_ping") : coolify && types.length === 0 ? "Coolify" : types.length > 0 ? t("hosts.how_checks") : t("hosts.how_none");
  const howSub = !host
    ? ""
    : how === "agent"
      ? types.length > 0
        ? "+ " + types.join(" · ")
        : ""
      : how === "ping"
        ? types.filter((x) => x !== "ping").join(" · ") || t("hosts.no_agent")
        : coolify && types.length === 0
          ? t("hosts.container_state")
          : types.join(" · ") || t("hosts.no_check");
  const stateSub: ReactNode =
    r.state === "maintenance" ? (
      t(r.info?.stopped_normal ? "hosts.on_demand_off" : "hosts.silenced")
    ) : r.state === "restarting" ? (
      t("hosts.silenced")
    ) : r.state === "disabled" ? (
      t("hosts.not_collected")
    ) : last !== undefined ? (
      <Since iso={new Date(last).toISOString()} now={Math.max(now, Date.now())} />
    ) : coolify ? (
      t("hosts.by_coolify")
    ) : (
      "—"
    );
  const useNote = !host ? "" : how === "ping" ? t("hosts.use_ping") : coolify ? t("hosts.use_coolify") : t("hosts.use_none");

  return (
    <tr className={c.row} data-rule={rule} data-silent={silent ? "" : undefined} data-picked={picked ? "" : undefined}>
      {picking && (
        <td className={c.cellCheck}>
          <label className={c.pick}>
            <input type="checkbox" aria-label={t("bulk.select", { name: r.name })} checked={picked} onChange={onPick} />
          </label>
        </td>
      )}
      <td className={c.cellHost}>
        <span className={c.line1}>
          {to ? (
            <Link to={to} className={c.name}>
              {r.name}
            </Link>
          ) : (
            <span className={c.name}>{r.name}</span>
          )}
          {visibleBadges.map((b) => b.node)}
          {extraBadges.length > 0 && (
            <Link to={`/hosts/${encodeURIComponent(r.name)}`} className={c.badgeLink} title={extraBadges.map((b) => b.summary).join(" · ")} aria-label={extraBadges.map((b) => b.summary).join(", ")}>
              <Mark mono>{`+${extraBadges.length}`}</Mark>
            </Link>
          )}
          {Object.keys(r.labels ?? {}).length > 0 && (
            <span className={c.labels}>
              {Object.entries(r.labels ?? {}).map(([k, v]) => (
                <LabelChip key={k} name={k} value={v} />
              ))}
            </span>
          )}
        </span>
        {meta.length > 0 && (
          <span className={c.meta} title={meta.join(" · ")}>
            {meta.map((m) => (
              <span key={m}>{m}</span>
            ))}
          </span>
        )}
      </td>
      <td className={c.cellState}>
        <span className={c.line1}>
          <StateBadge state={host ? shownState(r.state, hasNumbers) : r.state} belowPlan={r.below_plan} host={host ? r.name : undefined} />
        </span>
        <span className={c.sub}>{stateSub}</span>
      </td>
      <td className={c.cellHow}>
        <span className={c.line1}>{howWord}</span>
        {howSub && <span className={c.sub}>{howSub}</span>}
      </td>
      <td className={c.cellNow}>
        {hasNumbers ? (
          <span className={c.numbers}>
            {metricsOrder.map((k) => {
              const v = r.m?.[k];
              const lv = v === undefined ? "ok" : level(k, v);
              return (
                <span key={k} className={c.number} data-level={lv}>
                  <span className={c.numberHead}>
                    <span className={c.numberName}>{names[k]}</span>
                    <span className={c.numberValue}>{v === undefined ? "—" : `${Math.round(v)}%`}</span>
                  </span>
                  <Meter
                    fill={barWidth(v ?? 0)}
                    tick={limits[k].warn}
                    over={lv !== "ok"}
                    markTitle={t("hosts.meter_mark", { limit: limits[k].warn })}
                    label={names[k]}
                    valueText={v === undefined ? t("table.no_data") : `${Math.round(v)}%${k === "disk" && r.m?.diskMount ? " " + r.m.diskMount : ""}`}
                  />
                  {k === "cpu" && line && (
                    <svg
                      className={c.spark}
                      data-level={lineSeverity}
                      preserveAspectRatio="none"
                      viewBox={`0 0 ${SPARK_W} ${SPARK_H}`}
                      role="img"
                      aria-label={t("hosts.spark_label", { name: names[k] })}
                      focusable="false"
                    >
                      <title>{t("hosts.spark_title", { name: names[k] })}</title>
                      <path d={line} fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
                      {shape?.last && (
                        // "Now": a round dot on the newest point; a zero-length round stroke stays round however the box is stretched.
                        <path d={`M${shape.last.x.toFixed(1)} ${shape.last.y.toFixed(1)}h0`} stroke="currentColor" strokeWidth="5" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
                      )}
                    </svg>
                  )}
                </span>
              );
            })}
          </span>
        ) : (
          <span className={c.note}>{useNote}</span>
        )}
      </td>
      <td className={c.cellActions}>
        {to && (
          <RowMenu name={r.name} to={to} host={host} admin={admin} open={menuOpen} onOpen={onMenu} />
        )}
      </td>
    </tr>
  );
}

// RowMenu is the row's one action (DESIGN.md §4): a menu of where to go for the host.
function RowMenu({ name, to, host, admin, open, onOpen }: { name: string; to: string; host: boolean; admin: boolean; open: boolean; onOpen: (open: boolean) => void }) {
  const { t } = useTranslation();
  const ref = useRef<HTMLDivElement>(null);
  const shown = usePresence(open);
  const glide = useGlide<HTMLUListElement>({ items: "a", follow: true });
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
  return (
    <div
      className={c.menuWrap}
      ref={ref}
      onKeyDown={(e) => {
        if (e.key === "Escape" && open) {
          e.stopPropagation();
          onOpen(false);
          ref.current?.querySelector("button")?.focus();
        }
      }}
    >
      <button type="button" className={c.menuButton} aria-expanded={open} aria-label={t("hosts.menu", { name })} title={t("hosts.menu", { name })} onClick={() => onOpen(!open)}>
        <Icon name="more" size={16} />
      </button>
      {shown.mounted && (
        <ul className={c.menu} data-float ref={list} data-motion="pop" data-state={shown.state}>
          <li ref={glide.hover} className={`${g.follow} ${c.menuMark}`} aria-hidden="true" />
          <li>
            <Link to={to} onClick={() => onOpen(false)}>
              {t("hosts.menu_open")}
            </Link>
          </li>
          {host && admin && (
            <li>
              <Link to={to + "?edit=1"} onClick={() => onOpen(false)}>
                {t("hosts.menu_edit")}
              </Link>
            </li>
          )}
          {host && (
            <li>
              <Link to={to + "?view=all"} onClick={() => onOpen(false)}>
                {t("hosts.menu_charts")}
              </Link>
            </li>
          )}
        </ul>
      )}
    </div>
  );
}
