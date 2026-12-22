// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import {
  memo,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
} from "react";
import { useTranslation } from "react-i18next";
import { Link, useHref, useNavigate } from "react-router";
import { get } from "../api/client";
import { useLabels } from "../api/labels";
import { useMe } from "../api/session";
import { LabelChip } from "../components/LabelChip";
import { Segmented } from "../components/Segmented";
import { SeverityBadge, StateBadge } from "../components/Status";
import type { Overview } from "./overview-data";
import { stateKeyOf } from "./settlingModel";
import {
  MAX_ZOOM,
  MIN_ZOOM,
  buildNodes,
  categories,
  categoryColor,
  categoryOf,
  clampZoom,
  collapseTree,
  collapsibleKeys,
  colorOf,
  computeFitScale,
  HUD_RESERVE,
  focusSubtree,
  groupNodes,
  groupTree,
  inFacet,
  labelColors,
  matches,
  minimapViewport,
  nextZoomStep,
  nodeChain,
  nodeHref,
  onPath,
  readMapView,
  siblingOrder,
  topologyTree,
  writeMapView,
  type BranchInfo,
  type ChainStep,
  type ColorBy,
  type DeviceInfo,
  type Facet,
  type HostInfo,
  type MapGroup,
  type MapNode,
  type MapView,
  type RangeInfo,
  type Shape,
} from "./network-map";
import { layoutRadialCluster, layoutTree, layoutTreeDown, type ClusterPlaced, type Edge, type Placed, type TreeBlock, type TreeNode } from "./tree-layout";
import s from "./NetworkMap.module.css";

// Vertical tree (left-to-right columns): each node is a card centered in its column.
const COL_W = 300;
const ROW_H = 50;
const CARD_W = 248;
const CARD_H = 40;
// Horizontal tree (top-to-bottom levels): each node is a card centered in its column slot.
const LEVEL_H = 108;
const SLOT_W = 216;
const DOWN_W = 198;
const DOWN_H = 48;
const MARK = 6.5;
const PAD = 16;
// A canvas narrower than PHONE_W keeps at least PHONE_SCALE, so a card's text stays readable.
const PHONE_W = 520;
const PHONE_SCALE = 0.72;

const GROUP_KEY = "epiak.networkmap.group";
const COLOR_KEY = "epiak.networkmap.color";

function readStored(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}
function writeStored(key: string, v: string | null) {
  try {
    if (v === null) localStorage.removeItem(key);
    else localStorage.setItem(key, v);
  } catch {
    // storage refused (private window): the choice lasts until the page closes
  }
}

interface Paint {
  typeLabel: (n: MapNode) => string;
  color: (n: MapNode) => string | undefined;
  filtered: boolean;
  match: (n: MapNode) => boolean;
}

interface Selection {
  panelKey: string;
  id: string;
  key: string;
}

interface CenterRequest {
  panelKey: string;
  key: string;
  tick: number;
}

interface FacetItem {
  facet: Facet;
  label: string;
  color?: string;
  count: number;
}

// NetworkMap draws the hosts and the Found devices (spec 068, #239, #245): single-row toolbar,
// master-detail collapsible side panel, interactive 2D pan/zoom canvas, bottom-right minimap, and
// vertical, horizontal or radial topologies.
export default function NetworkMap() {
  const { t } = useTranslation();
  const me = useMe();
  const admin = me.data?.role === "admin" && me.data.kind === "user";
  const [view, setView] = useState<MapView>(readMapView);
  const [group, setGroup] = useState<MapGroup>(() => (readStored(GROUP_KEY) === "subnet" ? "subnet" : "topology"));
  const [colorKey, setColorKey] = useState<string>(() => readStored(COLOR_KEY) ?? "type");
  const [facet, setFacet] = useState<Facet | null>(null);
  const [problemsOnly, setProblemsOnly] = useState(false);
  const [monitoredOnly, setMonitoredOnly] = useState(false);
  const [sideOpen, setSideOpen] = useState(true);
  const [collapsed, setCollapsed] = useState<Set<string>>(() => new Set());
  const [focusKey, setFocusKey] = useState<string | null>(null);
  const [selected, setSelected] = useState<Selection | null>(null);
  const [centerReq, setCenterReq] = useState<CenterRequest | null>(null);
  const [query, setQuery] = useState("");
  const [zoom, setZoom] = useState<"fit" | number>("fit");
  const [fitTick, setFitTick] = useState(0);

  const hosts = useQuery({ queryKey: ["hosts"], queryFn: () => get<HostInfo[]>("/hosts"), refetchInterval: 60_000 });
  const overview = useQuery({ queryKey: ["overview"], queryFn: () => get<Overview>("/overview"), refetchInterval: 30_000 });
  const found = useQuery({ queryKey: ["discovery-devices", ""], queryFn: () => get<{ devices: DeviceInfo[] }>("/discovery/devices"), enabled: admin, refetchInterval: 60_000, retry: 0 });
  const ranges = useQuery({ queryKey: ["discovery-ranges"], queryFn: () => get<{ ranges: RangeInfo[] }>("/discovery/ranges"), enabled: admin, refetchInterval: 60_000, retry: 0 });
  const labels = useLabels();

  const keys = useMemo(() => [...new Set((labels.data?.labels ?? []).map((l) => l.key))].sort(), [labels.data]);
  const labelKey = colorKey !== "type" && colorKey !== "none" && keys.includes(colorKey) ? colorKey : null;
  const by: ColorBy = colorKey === "none" ? { by: "none" } : labelKey ? { by: "label", key: labelKey } : { by: "type" };
  const colors = useMemo(() => (labelKey ? labelColors(labels.data?.labels ?? [], labelKey) : new Map<string, string>()), [labels.data, labelKey]);

  const typeLabel = (n: MapNode) => t("netmap.type_" + n.typeKey, { defaultValue: n.typeKey });
  const allNodes = useMemo(
    () => buildNodes({ hosts: hosts.data ?? [], rows: overview.data?.objects ?? [], incidents: overview.data?.incidents ?? [], devices: found.data?.devices ?? [], ranges: ranges.data?.ranges ?? [] }),
    [hosts.data, overview.data, found.data, ranges.data],
  );
  const nodes = useMemo(() => (monitoredOnly ? allNodes.filter((n) => n.monitored) : allNodes), [allNodes, monitoredOnly]);
  const nodeByKey = useMemo(() => new Map(allNodes.map((n) => [n.key, n])), [allNodes]);

  const isProblemNode = (n: MapNode) => Boolean(n.alert) || n.state === "down" || n.state === "impacted";
  const match = (n: MapNode) => n.kind !== "subnet" && inFacet(n, facet) && (!problemsOnly || isProblemNode(n)) && matches(n, query, typeLabel);
  const filtered = facet !== null || problemsOnly || query.trim() !== "";

  const panels = useMemo(() => {
    const keep = (n: MapNode) => inFacet(n, facet) && (!problemsOnly || isProblemNode(n)) && matches(n, query, (x) => t("netmap.type_" + x.typeKey, { defaultValue: x.typeKey }));
    if (group === "topology") {
      const tree = topologyTree(nodes, t("netmap.root"), keep);
      return tree ? [{ key: "root", title: t("netmap.topology"), name: "", nodes, alerts: nodes.filter((n) => n.alert).length, fullTree: tree }] : [];
    }
    return groupNodes(nodes, ranges.data?.ranges ?? []).flatMap((g) => {
      const other = g.subnet.key === "other";
      const root = other ? { ...g.root, name: t("netmap.other_short") } : g.root;
      const tree = groupTree({ ...g, root }, keep);
      return tree ? [{ key: g.root.key, title: other ? t("netmap.other") : g.subnet.key, name: g.subnet.name ?? "", nodes: g.nodes, alerts: g.alerts, fullTree: tree }] : [];
    });
  }, [nodes, ranges.data, group, facet, problemsOnly, query, t]);

  const branchTargets = useMemo(() => {
    const out = new Set<string>();
    for (const p of panels) {
      const rootKids = p.fullTree.children;
      const startChildren = rootKids.length === 1 && (rootKids[0]?.children.length ?? 0) > 0 ? (rootKids[0]?.children ?? []) : rootKids;
      for (const c of startChildren) {
        for (const k of collapsibleKeys({ ...p.fullTree, children: [c] })) out.add(k);
      }
    }
    return [...out];
  }, [panels]);

  const legend = useMemo(() => {
    if (by.by === "none") return [];
    const items: FacetItem[] = [];
    if (!labelKey) {
      for (const c of categories) {
        const count = nodes.filter((n) => categoryOf(n) === c).length;
        if (count > 0) items.push({ facet: { kind: "type", value: c }, label: t("netmap.cat_" + c), color: categoryColor[c], count });
      }
    } else {
      for (const [value, color] of colors) {
        const count = nodes.filter((n) => n.labels[labelKey] === value).length;
        if (count > 0) items.push({ facet: { kind: "label", key: labelKey, value }, label: value, color, count });
      }
      const none = nodes.filter((n) => n.labels[labelKey] === undefined).length;
      if (none > 0) items.push({ facet: { kind: "nolabel", key: labelKey }, label: t("netmap.without", { key: labelKey }), count: none });
    }
    return items;
  }, [nodes, by.by, labelKey, colors, t]);

  // The list offers only what the map draws now: a click on a node the filter hides would do nothing.
  const alertNodes = nodes.filter((n) => isProblemNode(n) && match(n)).sort(siblingOrder);

  const paint: Paint = { typeLabel, color: (n) => colorOf(n, by, colors), filtered, match };
  const total = allNodes.length;
  const totalMonitored = allNodes.filter((n) => n.monitored).length;
  const totalUnmonitored = total - totalMonitored;
  const totalAlerts = allNodes.filter((n) => n.alert).length;

  const chooseView = (v: MapView) => {
    setView(v);
    writeMapView(v);
  };
  const chooseGroup = (g: MapGroup) => {
    setGroup(g);
    setFocusKey(null);
    writeStored(GROUP_KEY, g === "topology" ? null : g);
  };
  const chooseColor = (k: string) => {
    setColorKey(k);
    setFacet(null);
    writeStored(COLOR_KEY, k === "type" ? null : k);
  };
  const toggleCollapse = (key: string) => {
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };
  const resetFit = () => {
    setZoom("fit");
    setFitTick((k) => k + 1);
  };

  const selectFromCanvas = (sel: Selection | null) => {
    setSelected(sel);
    if (sel) setSideOpen(true);
  };

  const jumpToKey = (targetKey: string) => {
    if (!nodeByKey.has(targetKey)) return;
    for (const p of panels) {
      const id = findNodeIdByKey(p.fullTree, targetKey);
      if (id) {
        if (collapsed.size > 0) setCollapsed(new Set());
        // A branch in focus that does not hold the node is left, so the node can be drawn and centered.
        if (focusKey !== null && findNodeIdByKey(focusSubtree(p.fullTree, focusKey).tree, targetKey) === null) setFocusKey(null);
        setSelected({ panelKey: p.key, id, key: targetKey });
        setSideOpen(true);
        setCenterReq((prev) => ({ panelKey: p.key, key: targetKey, tick: (prev?.tick ?? 0) + 1 }));
        return;
      }
    }
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setSelected(null);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // Derive details for the currently selected node across panels.
  const activeCollapsed = filtered ? emptySet : collapsed;
  const selectedContext = useMemo(() => {
    if (!selected) return null;
    const node = nodeByKey.get(selected.key);
    if (!node || node.kind === "subnet") return null;
    const panel = panels.find((p) => p.key === selected.panelKey) ?? panels.find((p) => findNodeIdByKey(p.fullTree, selected.key) !== null);
    if (!panel) return { node, stats: undefined, canFocus: false, chain: [] as ChainStep[] };
    const { tree: focused } = focusSubtree(panel.fullTree, focusKey);
    const { stats } = collapseTree(focused, activeCollapsed);
    const id = findNodeIdByKey(focused, node.key) ?? selected.id;
    const canFocus = collapsibleKeys(panel.fullTree).includes(node.key);
    const chain = nodeChain(panel.fullTree, node.key);
    return { node, stats: stats.get(id), canFocus, chain };
  }, [selected, nodeByKey, panels, focusKey, activeCollapsed]);

  const loading = hosts.isPending || overview.isPending;
  const singlePanel = panels.length === 1;

  return (
    <section className={s.page}>
      <div className={s.top}>
        <h1>{t("netmap.title")}</h1>
        <Link to="/discovery" className={s.found}>
          {t("netmap.found")}
        </Link>
      </div>

      <div className={s.tools}>
        <label className={s.search}>
          <span className="visually-hidden">{t("netmap.search")}</span>
          <input type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t("netmap.search")} spellCheck={false} />
        </label>
        <Segmented<MapGroup>
          label={t("netmap.group")}
          value={group}
          onChange={chooseGroup}
          options={[
            { value: "topology", label: t("netmap.group_topology") },
            { value: "subnet", label: t("netmap.group_subnet") },
          ]}
        />
        <Segmented<MapView>
          label={t("netmap.view")}
          value={view}
          onChange={chooseView}
          options={[
            { value: "tree", label: t("netmap.view_tree") },
            { value: "tree-down", label: t("netmap.view_tree_down") },
            { value: "radial", label: t("netmap.view_radial") },
          ]}
        />
        <div className={s.segScroll}>
          <Segmented<string>
            dense
            label={t("netmap.color")}
            value={colorKey === "none" ? "none" : (labelKey ?? "type")}
            onChange={chooseColor}
            options={[
              { value: "none", label: t("netmap.color_none") },
              { value: "type", label: t("netmap.color_type") },
              ...keys.map((k) => ({ value: k, label: k })),
            ]}
          />
        </div>
        <div className={s.filters}>
          <button
            type="button"
            className={s.chipBtn}
            aria-pressed={problemsOnly}
            disabled={!problemsOnly && totalAlerts === 0}
            onClick={() => setProblemsOnly((v) => !v)}
          >
            <span className={s.chipDot} data-open={totalAlerts > 0 ? "" : undefined} aria-hidden="true" />
            {t("netmap.filter_problems")}
            <span className={s.chipCount}>{totalAlerts}</span>
          </button>
          {(totalUnmonitored > 0 || monitoredOnly) && (
            <button type="button" className={s.chipBtn} aria-pressed={monitoredOnly} onClick={() => setMonitoredOnly((v) => !v)}>
              {t("netmap.filter_monitored")}
            </button>
          )}
          {(branchTargets.length > 0 || collapsed.size > 0) && !filtered && (
            <button
              type="button"
              className={s.chipBtn}
              onClick={() => (collapsed.size > 0 ? setCollapsed(new Set()) : setCollapsed(new Set(branchTargets)))}
            >
              {collapsed.size > 0 ? t("netmap.expand_all") : t("netmap.collapse_all")}
            </button>
          )}
        </div>
      </div>

      {(hosts.isError || overview.isError) && (
        <p className={s.error} role="alert">
          {t("netmap.load_failed")}
        </p>
      )}
      {!admin && me.isSuccess && <p className={s.hint}>{t("netmap.hosts_only")}</p>}
      {loading ? (
        <p className={s.hint} role="status" data-motion="wait">
          {t("common.loading")}
        </p>
      ) : panels.length === 0 ? (
        <p className={s.empty}>{t(total === 0 ? "netmap.none" : "netmap.none_matching")}</p>
      ) : (
        <div className={s.workspace} data-single={singlePanel ? "" : undefined} data-closed={!sideOpen ? "" : undefined}>
          <div className={s.panelsCol}>
            {panels.map((p, idx) => (
              <Panel
                key={p.key}
                panelKey={p.key}
                title={p.title}
                name={p.name}
                nodes={p.nodes}
                alerts={p.alerts}
                fullTree={p.fullTree}
                view={view}
                singlePanel={singlePanel}
                showSideOpenBtn={!sideOpen && idx === 0}
                onOpenSide={() => setSideOpen(true)}
                zoom={zoom}
                fitTick={fitTick}
                onZoomChange={setZoom}
                onResetFit={resetFit}
                collapsed={activeCollapsed}
                onToggleCollapse={toggleCollapse}
                focusKey={focusKey}
                onFocusBranch={setFocusKey}
                selected={selected?.panelKey === p.key ? selected : null}
                onSelect={selectFromCanvas}
                centerReq={centerReq?.panelKey === p.key ? centerReq : null}
                paint={paint}
              />
            ))}
          </div>

          {sideOpen && (
            <SidePanel
              selectedContext={selectedContext}
              focusKey={focusKey}
              onFocusBranch={setFocusKey}
              onToggleCollapse={toggleCollapse}
              onJumpKey={jumpToKey}
              onClearSelection={() => setSelected(null)}
              onCloseSide={() => setSideOpen(false)}
              alertNodes={alertNodes}
              legend={legend}
              facet={facet}
              onFacetChange={setFacet}
              paint={paint}
            />
          )}
        </div>
      )}
    </section>
  );
}

const emptySet: ReadonlySet<string> = new Set();

interface SidePanelProps {
  selectedContext: { node: MapNode; stats: BranchInfo | undefined; canFocus: boolean; chain: ChainStep[] } | null;
  focusKey: string | null;
  onFocusBranch: (key: string | null) => void;
  onToggleCollapse: (key: string) => void;
  onJumpKey: (key: string) => void;
  onClearSelection: () => void;
  onCloseSide: () => void;
  alertNodes: MapNode[];
  legend: FacetItem[];
  facet: Facet | null;
  onFacetChange: (f: Facet | null) => void;
  paint: Paint;
}

function SidePanel({
  selectedContext,
  focusKey,
  onFocusBranch,
  onToggleCollapse,
  onJumpKey,
  onClearSelection,
  onCloseSide,
  alertNodes,
  legend,
  facet,
  onFacetChange,
  paint,
}: SidePanelProps) {
  const { t } = useTranslation();
  const sameFacet = (a: Facet | null, b: Facet) => JSON.stringify(a) === JSON.stringify(b);

  if (selectedContext) {
    const { node: n, stats, canFocus, chain } = selectedContext;
    const color = paint.color(n);
    const to = nodeHref(n);
    const isFocused = focusKey === n.key;
    const labelEntries = Object.entries(n.labels);
    const lastStep = chain[chain.length - 1];

    return (
      <aside className={s.side} aria-label={t("netmap.details")}>
        <header className={s.sideHead}>
          <h2>{t("netmap.details")}</h2>
          <div className={s.sideHeadBtns}>
            <button type="button" className={s.sideIconBtn} onClick={onClearSelection}>
              {t("netmap.clear_selection")} ×
            </button>
            <button type="button" className={s.sideIconBtn} aria-label={t("netmap.side_collapse")} title={t("netmap.side_collapse")} onClick={onCloseSide}>
              ›
            </button>
          </div>
        </header>

        <div className={s.sideBody}>
          <div className={s.sideSection}>
            <div className={s.nodeBox} data-alert={n.alert} style={color ? ({ "--c": color } as CSSProperties) : undefined}>
              <h3 className={s.inspTitle}>
                <svg width="16" height="16" viewBox="-9 -9 18 18" aria-hidden="true">
                  <Mark shape={n.shape} node={n} r={6.5} />
                </svg>
                {n.name}
              </h3>
              <div className={s.inspMeta}>
                <p>
                  {n.monitored ? <StateBadge state={n.state || "unknown"} kind={n.restartKind} /> : <span>{t("netmap.not_monitored")}</span>}
                  <span>· {paint.typeLabel(n)}</span>
                </p>
                {n.address && n.address !== n.name && (
                  <p className={s.mono}>
                    {n.address}
                    {n.subnet && n.subnet !== "other" && <span>· {t("netmap.subnet_label", { subnet: n.subnet })}</span>}
                  </p>
                )}
                {stats && stats.descendants > 0 && (
                  <p className={s.mono}>
                    {t("netmap.below", { count: stats.descendants })}
                    {stats.openAlerts > 0 && <strong className={s.open}> · {t("netmap.open", { count: stats.openAlerts })}</strong>}
                  </p>
                )}
              </div>
            </div>

            {n.incident && (
              <div className={s.inspIncident} data-alert={n.incident.severity}>
                <SeverityBadge severity={n.incident.severity} />
                {n.incident.reason ? ` · ${n.incident.reason}` : ""}
              </div>
            )}

            {labelEntries.length > 0 && (
              <div className={s.inspLabels}>
                {labelEntries.map(([k, v]) => (
                  <LabelChip key={k} name={k} value={v} withKey />
                ))}
              </div>
            )}

            <div className={s.inspActions}>
              {to && (
                <Link to={to} className={s.primaryLink}>
                  {n.kind === "host" ? t("netmap.open_host") : t("netmap.open_device")}
                </Link>
              )}
              {n.incident && (
                <Link to={`/incidents/${n.incident.id}`} className={s.secondaryLink} data-alert={n.incident.severity}>
                  {t("netmap.open_incident")}
                </Link>
              )}
              {canFocus && (
                <button type="button" className={s.actionBtn} onClick={() => onFocusBranch(isFocused ? null : n.key)}>
                  {isFocused ? t("netmap.exit_focus") : t("netmap.focus_branch")}
                </button>
              )}
              {stats && stats.descendants > 0 && !isFocused && !paint.filtered && (
                <button type="button" className={s.actionBtn} onClick={() => onToggleCollapse(n.key)}>
                  {stats.collapsed ? t("netmap.branch_expand", { name: n.name }) : t("netmap.branch_collapse", { name: n.name })}
                </button>
              )}
            </div>
          </div>

          {chain.length > 1 && (
            <div className={s.sideSection}>
              <h3 className={s.secTitle}>{t("netmap.path_impact")}</h3>
              <ul className={s.chainList}>
                {chain.map((step) => {
                  const stateWord = !step.node.monitored
                    ? t("netmap.not_monitored")
                    : step.role === "self"
                      ? t("netmap.selected_tag")
                      : step.node.state && step.node.state !== "up"
                        ? t(stateKeyOf(step.node.state, step.node.restartKind))
                        : paint.typeLabel(step.node);
                  return (
                    <li key={step.role + ":" + step.node.key} className={s.chainRow} style={{ paddingLeft: `${step.depth * 14}px` }}>
                      {step.depth > 0 && <span className={s.chainElbow} aria-hidden="true">└</span>}
                      <button
                        type="button"
                        className={s.chainJump}
                        data-self={step.role === "self" ? "" : undefined}
                        data-alert={step.node.alert}
                        onClick={() => onJumpKey(step.node.key)}
                      >
                        {step.node.name}
                      </button>
                      <span className={s.chainRole}>· {stateWord}</span>
                    </li>
                  );
                })}
              </ul>
              {lastStep?.moreChildren && (
                <p className={s.chainMore} style={{ paddingLeft: `${lastStep.depth * 14 + 14}px` }}>
                  {t("netmap.more_children", { count: lastStep.moreChildren })}
                </p>
              )}
            </div>
          )}

          <div className={s.sideSection}>
            <h3 className={s.secTitle}>{t("netmap.legend")}</h3>
            <Shapes />
          </div>
        </div>
      </aside>
    );
  }

  return (
    <aside className={s.side} aria-label={t("netmap.side_summary")}>
      <header className={s.sideHead}>
        <h2>{t("netmap.side_summary")}</h2>
        <button type="button" className={s.sideIconBtn} aria-label={t("netmap.side_collapse")} title={t("netmap.side_collapse")} onClick={onCloseSide}>
          ›
        </button>
      </header>

      <div className={s.sideBody}>
        <div className={s.sideSection}>
          <h3 className={s.secTitle}>{t("netmap.alerts_on_map")}</h3>
          {alertNodes.length === 0 ? (
            <p className={s.calmNote}>{t("netmap.no_alerts_map")}</p>
          ) : (
            <ul className={s.alertList}>
              {alertNodes.slice(0, 8).map((a) => {
                const statusWord = a.incident
                  ? `${t("severity." + a.incident.severity)}${a.incident.reason ? ` · ${a.incident.reason}` : ""}`
                  : a.state
                    ? t(stateKeyOf(a.state, a.restartKind))
                    : "";
                return (
                  <li key={a.key}>
                    <button type="button" className={s.alertItem} data-alert={a.alert} onClick={() => onJumpKey(a.key)}>
                      <span className={s.alertItemName}>{a.name}</span>
                      {statusWord && <span className={s.alertItemSub}>{statusWord}</span>}
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </div>

        {legend.length > 0 && (
          <div className={s.sideSection}>
            <div className={s.secHeadRow}>
              <h3 className={s.secTitle}>{t("netmap.facets")}</h3>
              {facet && (
                <button type="button" className={s.clearBtn} onClick={() => onFacetChange(null)}>
                  {t("netmap.show_all")}
                </button>
              )}
            </div>
            <ul className={s.facets} aria-label={t("netmap.facets")}>
              {legend.map((i) => {
                const on = sameFacet(facet, i.facet);
                return (
                  <li key={i.label}>
                    <button
                      type="button"
                      className={s.facet}
                      aria-pressed={on}
                      data-off={facet && !on ? "" : undefined}
                      style={i.color ? ({ "--c": i.color } as CSSProperties) : undefined}
                      onClick={() => onFacetChange(on ? null : i.facet)}
                    >
                      <span className={s.swatch} data-none={i.color ? undefined : ""} />
                      <span className={s.facetLabel}>{i.label}</span>
                      <span className={s.facetCount}>{i.count}</span>
                    </button>
                  </li>
                );
              })}
            </ul>
          </div>
        )}

        <div className={s.sideSection}>
          <h3 className={s.secTitle}>{t("netmap.legend")}</h3>
          <Shapes />
        </div>
      </div>
    </aside>
  );
}

function Shapes() {
  const { t } = useTranslation();
  const items: { shape: Shape; word: string; dashed?: boolean }[] = [
    { shape: "diamond", word: t("netmap.legend_network") },
    { shape: "square", word: t("netmap.legend_machine") },
    { shape: "circle", word: t("netmap.legend_guest") },
    { shape: "triangle", word: t("netmap.legend_endpoint") },
    { shape: "hexagon", word: t("netmap.legend_unknown") },
    { shape: "square", word: t("netmap.legend_unmonitored"), dashed: true },
  ];
  return (
    <ul className={s.legend} aria-label={t("netmap.legend")}>
      {items.map((i) => (
        <li key={i.word}>
          <svg width="16" height="16" viewBox="-9 -9 18 18" aria-hidden="true">
            <Mark shape={i.shape} node={{ monitored: !i.dashed }} />
          </svg>
          {i.word}
        </li>
      ))}
    </ul>
  );
}

function Mark({ shape, node, r = MARK }: { shape: Shape; node: { monitored: boolean; alert?: string; kind?: string }; r?: number }) {
  const props = {
    className: s.mark,
    "data-monitored": node.monitored ? "" : undefined,
    "data-alert": node.alert,
    "data-subnet": node.kind === "subnet" ? "" : undefined,
  };
  switch (shape) {
    case "circle":
      return <circle r={r} {...props} />;
    case "diamond":
      return <polygon points={`0,${-r * 1.3} ${r * 1.3},0 0,${r * 1.3} ${-r * 1.3},0`} {...props} />;
    case "triangle":
      return <polygon points={`0,${-r * 1.2} ${r * 1.15},${r * 0.9} ${-r * 1.15},${r * 0.9}`} {...props} />;
    case "hexagon": {
      const pts = [0, 1, 2, 3, 4, 5].map((i) => `${(r * 1.1 * Math.cos((Math.PI / 3) * i)).toFixed(2)},${(r * 1.1 * Math.sin((Math.PI / 3) * i)).toFixed(2)}`);
      return <polygon points={pts.join(" ")} {...props} />;
    }
    default:
      return <rect x={-r} y={-r} width={r * 2} height={r * 2} {...props} />;
  }
}

const cut = (text: string, max: number) => (text.length > max ? text.slice(0, max - 1) + "…" : text);
// Characters a text of the given width holds: the advance of the face at its size (Plex Mono is 0.6 em
// wide, so 6.3 px at 10.5 px and 7.5 px at 12.5 px; the sans averages about 7 px at 12.5 px semibold).
const PER_CHAR = { sans: 7, mono: 6.3, monoName: 7.5 };
const fit = (text: string, px: number, face: keyof typeof PER_CHAR) => cut(text, Math.max(4, Math.floor(px / PER_CHAR[face])));

function arrange<R extends { key: string }>(n: TreeNode<R>): TreeNode<R> {
  const kids = n.children.map(arrange);
  const inner = kids.filter((c) => c.children.length > 0);
  const leaves = kids.filter((c) => c.children.length === 0);
  return { ...n, children: [...inner, ...leaves] };
}

// What a card does with the pointer: stable for the life of the panel, so a hover re-renders no card whose look did not change.
interface Acts {
  wasDragged: () => boolean;
  enter: (id: string) => void;
  leave: (id: string) => void;
  select: (id: string, node: MapNode) => void;
}

interface Look {
  activeId: string | null;
  selectedId: string | null;
  acts: Acts;
}

const lit = (id: string, active: string | null) => active !== null && (onPath(id, active) || id.startsWith(active + "\n"));

function NodeShell({ id, n, label, acts, hot, dim, isSelected, paint, rootNode, children }: { id: string; n: MapNode; label: string; acts: Acts; hot: boolean; dim: boolean; isSelected: boolean; paint: Paint; rootNode?: boolean; children: ReactNode }) {
  const to = rootNode ? null : nodeHref(n);
  const href = useHref(to ?? "/");
  const navigate = useNavigate();
  const color = rootNode ? undefined : paint.color(n);
  const context = paint.filtered && !rootNode && n.kind !== "subnet" && !paint.match(n);
  const common = {
    "data-dim": dim ? "" : undefined,
    "data-hot": hot ? "" : undefined,
    "data-selected": isSelected ? "" : undefined,
    "data-context": context ? "" : undefined,
    "data-colored": color && !context ? "" : undefined,
    "data-alert": rootNode ? undefined : n.alert,
    style: color && !context ? ({ "--c": color } as CSSProperties) : undefined,
    onMouseEnter: () => acts.enter(id),
    onMouseLeave: () => acts.leave(id),
    onFocus: () => acts.enter(id),
    onBlur: () => acts.leave(id),
  };
  return to ? (
    <a
      href={href}
      className={s.node}
      aria-current={isSelected ? "true" : undefined}
      {...common}
      onClick={(e) => {
        if (acts.wasDragged()) {
          e.preventDefault();
          return;
        }
        if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        if (isSelected) {
          void navigate(to);
        } else {
          acts.select(id, n);
        }
      }}
    >
      <title>{label}</title>
      {children}
    </a>
  ) : (
    <g className={s.plain} {...common}>
      <title>{label}</title>
      {children}
    </g>
  );
}

function useDescribe(typeLabel: (n: MapNode) => string) {
  const { t } = useTranslation();
  return (n: MapNode): { label: string; word: string } => {
    if (n.kind === "subnet") return { label: n.name, word: "" };
    const word = !n.monitored ? t("netmap.not_monitored") : n.state && n.state !== "up" ? t(stateKeyOf(n.state, n.restartKind)) : "";
    const parts = [n.name, typeLabel(n), word, n.address !== n.name ? n.address : "", n.runsOn ? t("netmap.runs_on", { host: n.runsOn }) : ""];
    return { label: parts.filter(Boolean).join(", "), word };
  };
}

function subline(n: MapNode, word: string, typeLabel: (n: MapNode) => string): string {
  if (n.kind === "subnet") return n.name !== n.address ? n.address : "";
  const addr = n.address && n.address !== n.name ? n.address : "";
  if (word) return [word, addr || typeLabel(n)].filter(Boolean).join(" · ");
  return [typeLabel(n), addr].filter(Boolean).join(" · ");
}

type Geometry =
  | { kind: "tree"; down: boolean; g: ReturnType<typeof layoutTree<MapNode>>; w: number; h: number }
  | { kind: "radial"; g: ReturnType<typeof layoutRadialCluster<MapNode>>; w: number; h: number };

function geometryOf(tree: TreeNode<MapNode>, view: MapView): Geometry {
  const t = arrange(tree);
  if (view === "radial") {
    const g = layoutRadialCluster(t, { ringGap: 94, minArc: 20, labelPad: 176, branchGap: 1.35 });
    return { kind: "radial", g, w: g.size, h: g.size };
  }
  const down = view === "tree-down";
  const g = down
    ? layoutTreeDown(t, { levelH: LEVEL_H, colW: SLOT_W, wrapAt: 4, wrapRows: 3 })
    : layoutTree(t, { colW: COL_W, rowH: ROW_H, wrapAt: 9, wrapRows: 8 });
  return { kind: "tree", down, g, w: g.width + PAD * 2, h: g.height + PAD * 2 };
}

function findNodeIdByKey(root: TreeNode<MapNode>, key: string): string | null {
  if (root.row.key === key) return root.id;
  for (const c of root.children) {
    const found = findNodeIdByKey(c, key);
    if (found) return found;
  }
  return null;
}

interface PanelProps {
  panelKey: string;
  title: string;
  name: string;
  nodes: MapNode[];
  alerts: number;
  fullTree: TreeNode<MapNode>;
  view: MapView;
  singlePanel: boolean;
  showSideOpenBtn: boolean;
  onOpenSide: () => void;
  zoom: "fit" | number;
  fitTick: number;
  onZoomChange: (z: "fit" | number) => void;
  onResetFit: () => void;
  collapsed: ReadonlySet<string>;
  onToggleCollapse: (key: string) => void;
  focusKey: string | null;
  onFocusBranch: (key: string | null) => void;
  selected: Selection | null;
  onSelect: (sel: Selection | null) => void;
  centerReq: CenterRequest | null;
  paint: Paint;
}

function Panel({
  panelKey,
  title,
  name,
  nodes,
  alerts,
  fullTree,
  view,
  singlePanel,
  showSideOpenBtn,
  onOpenSide,
  zoom,
  fitTick,
  onZoomChange,
  onResetFit,
  collapsed,
  onToggleCollapse,
  focusKey,
  onFocusBranch,
  selected,
  onSelect,
  centerReq,
  paint,
}: PanelProps) {
  const { t } = useTranslation();
  const canvasRef = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ w: 0, h: 0 });
  const [hovered, setHovered] = useState<string | null>(null);
  const [expanded, setExpanded] = useState(false);
  const [miniOpen, setMiniOpen] = useState(true);
  const [pan, setPan] = useState<{ x: number; y: number } | null>(null);
  const [dragging, setDragging] = useState(false);
  const dragRef = useRef<{ id: number; startX: number; startY: number; baseTx: number; baseTy: number; moved: boolean } | null>(null);
  const draggedRecently = useRef(false);

  const { tree: focusedTree, crumbs } = useMemo(() => focusSubtree(fullTree, focusKey), [fullTree, focusKey]);
  const { tree, stats } = useMemo(() => collapseTree(focusedTree, collapsed), [focusedTree, collapsed]);
  const geo = useMemo(() => geometryOf(tree, view), [tree, view]);

  useEffect(() => {
    const el = canvasRef.current;
    if (!el) return;
    const update = () => setSize({ w: el.clientWidth, h: el.clientHeight });
    update();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(update);
    ro.observe(el);
    return () => ro.disconnect();
  }, [expanded, singlePanel, geo.h]);

  useEffect(() => {
    setPan(null);
  }, [view, focusKey, fitTick]);

  const widthFit = size.w > 0 ? computeFitScale(geo.w, geo.h, size.w, 0, 28) : 1;
  // On a phone the whole drawing would be a tenth of its size, too small to read: it keeps a readable
  // scale, starts at its left edge, and the canvas is as tall as the drawing, not as the screen.
  const phone = size.w > 0 && size.w < PHONE_W && !expanded;
  const phoneScale = Math.max(widthFit, PHONE_SCALE);
  const multiHeight = Math.min(Math.max(220, Math.ceil(geo.h * widthFit + 44 + HUD_RESERVE)), 580);
  const canvasStyle: CSSProperties = expanded
    ? { height: "calc(100dvh - 140px)" }
    : phone
      ? { height: `${Math.min(Math.max(260, Math.ceil(geo.h * phoneScale + 44 + HUD_RESERVE)), 1400)}px` }
      : singlePanel
        ? { height: "clamp(460px, calc(100dvh - 205px), 840px)" }
        : { height: `${multiHeight}px` };

  const fitScale = phone ? phoneScale : computeFitScale(geo.w, geo.h, size.w, size.h, 32, HUD_RESERVE);
  const scale = zoom === "fit" ? fitScale : zoom;

  // Center viewport on a specific node when requested from the side panel (alerts list / impact chain).
  const appliedCenterTick = useRef<number | null>(null);
  useEffect(() => {
    if (!centerReq || centerReq.tick === appliedCenterTick.current || size.w <= 0 || size.h <= 0) return;
    const placed = geo.g.nodes.find((p) => p.row.key === centerReq.key);
    if (!placed) return;
    appliedCenterTick.current = centerReq.tick;
    const offset = geo.kind === "tree" ? PAD : 0;
    const gx = placed.x + offset;
    const gy = placed.y + offset;
    setPan({ x: size.w / 2 - gx * scale, y: size.h / 2 - gy * scale });
  }, [centerReq, geo, size.w, size.h, scale]);

  const defaultTx = size.w > 0 ? Math.max(8, (size.w - geo.w * scale) / 2) : 12;
  const defaultTy = size.h > 0 ? Math.max(12, (size.h - HUD_RESERVE - geo.h * scale) / 2) : 12;
  const tx = pan ? pan.x : defaultTx;
  const ty = pan ? pan.y : defaultTy;

  const stateRef = useRef({ scale, tx, ty, expanded });
  stateRef.current = { scale, tx, ty, expanded };

  useEffect(() => {
    const el = canvasRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      const cur = stateRef.current;
      if (!e.ctrlKey && !e.metaKey && !cur.expanded) return;
      e.preventDefault();
      const box = el.getBoundingClientRect();
      const mx = e.clientX - box.left;
      const my = e.clientY - box.top;
      const factor = Math.exp(-e.deltaY * 0.0018);
      const nextS = clampZoom(cur.scale * factor);
      const nextX = mx - ((mx - cur.tx) / cur.scale) * nextS;
      const nextY = my - ((my - cur.ty) / cur.scale) * nextS;
      onZoomChange(nextS);
      setPan({ x: nextX, y: nextY });
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [onZoomChange]);

  const stepZoom = (dir: 1 | -1) => {
    const nextS = nextZoomStep(scale, dir);
    if (size.w > 0 && size.h > 0) {
      const cx = size.w / 2;
      const cy = size.h / 2;
      setPan({ x: cx - ((cx - tx) / scale) * nextS, y: cy - ((cy - ty) / scale) * nextS });
    }
    onZoomChange(nextS);
  };

  const onPointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    const target = e.target as Element | null;
    if (target?.closest(`.${s.hudLeft}`) || target?.closest(`.${s.minimap}`)) return;
    draggedRecently.current = false;
    dragRef.current = { id: e.pointerId, startX: e.clientX, startY: e.clientY, baseTx: tx, baseTy: ty, moved: false };
  };
  const onPointerMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    const d = dragRef.current;
    if (!d || d.id !== e.pointerId) return;
    if (e.buttons === 0) {
      // The button went up where no pointerup reached the canvas: the drag is over.
      if (d.moved) setDragging(false);
      dragRef.current = null;
      return;
    }
    const dx = e.clientX - d.startX;
    const dy = e.clientY - d.startY;
    if (!d.moved) {
      if (Math.hypot(dx, dy) < 5) return;
      d.moved = true;
      draggedRecently.current = true;
      setDragging(true);
      try {
        e.currentTarget.setPointerCapture(e.pointerId);
      } catch {
        // synthetic pointer events in tests may not support capture
      }
    }
    setPan({ x: d.baseTx + dx, y: d.baseTy + dy });
  };
  const endDrag = (e: ReactPointerEvent<HTMLDivElement>) => {
    const d = dragRef.current;
    if (!d || d.id !== e.pointerId) return;
    if (d.moved) {
      try {
        e.currentTarget.releasePointerCapture(e.pointerId);
      } catch {
        // ignore
      }
      setDragging(false);
    }
    dragRef.current = null;
  };
  const onCanvasClick = (e: ReactMouseEvent<HTMLDivElement>) => {
    if (draggedRecently.current) {
      draggedRecently.current = false;
      return;
    }
    const target = e.target as Element | null;
    if (target?.closest(`.${s.hudLeft}`) || target?.closest(`.${s.minimap}`)) return; // the controls are not the empty canvas
    if (target === e.currentTarget || target?.tagName.toLowerCase() === "svg") {
      onSelect(null);
    }
  };
  const onCanvasKeyDown = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    if (e.target !== e.currentTarget) return;
    const step = 48;
    if (e.key === "ArrowLeft") {
      e.preventDefault();
      setPan({ x: tx + step, y: ty });
    } else if (e.key === "ArrowRight") {
      e.preventDefault();
      setPan({ x: tx - step, y: ty });
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setPan({ x: tx, y: ty + step });
    } else if (e.key === "ArrowDown") {
      e.preventDefault();
      setPan({ x: tx, y: ty - step });
    } else if (e.key === "+" || e.key === "=") {
      e.preventDefault();
      stepZoom(1);
    } else if (e.key === "-") {
      e.preventDefault();
      stepZoom(-1);
    } else if (e.key === "0") {
      e.preventDefault();
      onResetFit();
    }
  };

  const selectedIdInTree = selected ? (findNodeIdByKey(tree, selected.key) ?? selected.id) : null;
  const activeId = hovered ?? selectedIdInTree;

  const onSelectRef = useRef(onSelect);
  onSelectRef.current = onSelect;
  const acts = useMemo<Acts>(
    () => ({
      wasDragged: () => draggedRecently.current,
      enter: (id) => setHovered(id),
      leave: (id) => setHovered((cur) => (cur === id ? null : cur)),
      select: (id, node) => onSelectRef.current({ panelKey, id, key: node.key }),
    }),
    [panelKey],
  );
  const look: Look = { activeId, selectedId: selectedIdInTree, acts };

  const monitored = nodes.filter((n) => n.monitored).length;
  const unmonitored = nodes.length - monitored;

  return (
    <section className={s.panel} data-expanded={expanded ? "" : undefined} aria-label={title}>
      <header className={s.panelHead}>
        <div className={s.panelTitleGroup}>
          <h2>
            <span className={s.mono}>{title}</span>
            {name && <span className={s.rangeName}>{name}</span>}
          </h2>
          <span className={s.counts}>
            {t("netmap.hosts_count", { count: monitored })}
            {unmonitored > 0 && <> · {t("netmap.unmonitored_count", { count: unmonitored })}</>}
            {alerts > 0 && <strong className={s.open}> · {t("netmap.open", { count: alerts })}</strong>}
          </span>
        </div>
        <div className={s.panelMeta}>
          <button type="button" className={s.headBtn} aria-pressed={expanded} onClick={() => setExpanded((v) => !v)}>
            {expanded ? t("netmap.shrink_panel") : t("netmap.expand_panel")}
          </button>
          {showSideOpenBtn && (
            <button type="button" className={s.headBtn} onClick={onOpenSide}>
              ‹ {t("netmap.side_expand")}
            </button>
          )}
        </div>
      </header>

      {crumbs.length > 0 && (
        <nav className={s.crumbs} aria-label={t("netmap.focus_trail")}>
          <button type="button" className={s.crumbBtn} onClick={() => onFocusBranch(null)}>
            ‹ {t("netmap.exit_focus")}
          </button>
          {crumbs.slice(1).map((c, i, arr) => {
            const last = i === arr.length - 1;
            return (
              <span key={c.key}>
                <span className={s.crumbSep}> › </span>
                {last ? (
                  <span className={s.crumbCurrent}>{c.name}</span>
                ) : (
                  <button type="button" className={s.crumbBtn} onClick={() => onFocusBranch(c.key)}>
                    {c.name}
                  </button>
                )}
              </span>
            );
          })}
        </nav>
      )}

      <div
        ref={canvasRef}
        className={s.canvas}
        style={canvasStyle}
        data-dragging={dragging ? "" : undefined}
        data-expanded={expanded ? "" : undefined}
        tabIndex={0}
        role="region"
        aria-label={t("netmap.canvas", { subnet: title })}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={endDrag}
        onPointerCancel={endDrag}
        onClick={onCanvasClick}
        onKeyDown={onCanvasKeyDown}
        onMouseLeave={() => setHovered(null)}
      >
        <svg className={s.svg} viewBox={size.w > 0 ? undefined : `0 0 ${geo.w + 24} ${geo.h + 24}`} role="group">
          <g transform={size.w > 0 ? `translate(${tx},${ty}) scale(${scale})` : `translate(12,12)`}>
            {geo.kind === "radial" ? (
              <RadialDrawing geo={geo} look={look} paint={paint} stats={stats} onToggleCollapse={onToggleCollapse} />
            ) : (
              <TreeDrawing geo={geo} look={look} paint={paint} stats={stats} onToggleCollapse={onToggleCollapse} />
            )}
          </g>
        </svg>

        <div className={s.hud}>
          <div className={s.hudLeft}>
            <div className={s.zoom} role="group" aria-label={t("netmap.zoom")}>
              <button type="button" aria-label={t("netmap.zoom_out")} disabled={scale <= MIN_ZOOM + 0.01} onClick={() => stepZoom(-1)}>
                −
              </button>
              <button type="button" className={s.fit} aria-pressed={zoom === "fit" && pan === null} onClick={onResetFit}>
                {zoom === "fit" && pan === null ? t("netmap.fit") : `${Math.round(scale * 100)}%`}
              </button>
              <button type="button" aria-label={t("netmap.zoom_in")} disabled={scale >= MAX_ZOOM - 0.01} onClick={() => stepZoom(1)}>
                +
              </button>
            </div>
            {singlePanel && (
              <p className={s.canvasHint} aria-hidden="true">
                {t("netmap.pan_hint")}
              </p>
            )}
          </div>

          {geo.g.nodes.length > 2 && (
            <Minimap
              geo={geo}
              scale={scale}
              tx={tx}
              ty={ty}
              viewW={size.w}
              viewH={size.h}
              open={miniOpen}
              onToggle={() => setMiniOpen((v) => !v)}
              onCenterAt={(gx, gy) => {
                if (size.w <= 0 || size.h <= 0) return;
                setPan({ x: size.w / 2 - gx * scale, y: size.h / 2 - gy * scale });
              }}
            />
          )}
        </div>
      </div>
    </section>
  );
}

interface MinimapProps {
  geo: Geometry;
  scale: number;
  tx: number;
  ty: number;
  viewW: number;
  viewH: number;
  open: boolean;
  onToggle: () => void;
  onCenterAt: (gx: number, gy: number) => void;
}

function Minimap({ geo, scale, tx, ty, viewW, viewH, open, onToggle, onCenterAt }: MinimapProps) {
  const { t } = useTranslation();
  const svgRef = useRef<SVGSVGElement>(null);
  const draggingRef = useRef(false);

  const moveFromEvent = (clientX: number, clientY: number) => {
    const svg = svgRef.current;
    if (!svg || geo.w <= 0 || geo.h <= 0) return;
    const rect = svg.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;
    // Account for preserveAspectRatio="xMidYMid meet" inside the minimap box.
    const ratio = Math.min(rect.width / geo.w, rect.height / geo.h);
    const ox = (rect.width - geo.w * ratio) / 2;
    const oy = (rect.height - geo.h * ratio) / 2;
    const gx = Math.max(0, Math.min(geo.w, (clientX - rect.left - ox) / ratio));
    const gy = Math.max(0, Math.min(geo.h, (clientY - rect.top - oy) / ratio));
    onCenterAt(gx, gy);
  };

  const vp = minimapViewport(geo.w, geo.h, viewW, viewH, tx, ty, scale);

  return (
    <div className={s.minimap} data-closed={!open ? "" : undefined}>
      <div className={s.miniHead}>
        <span className={s.miniTitle}>
          {t("netmap.minimap")} · {Math.round(scale * 100)}%
        </span>
        <button
          type="button"
          className={s.miniToggle}
          aria-label={open ? t("netmap.minimap_hide") : t("netmap.minimap_show")}
          title={open ? t("netmap.minimap_hide") : t("netmap.minimap_show")}
          onClick={onToggle}
        >
          {open ? "−" : "+"}
        </button>
      </div>
      {open && (
        <svg
          ref={svgRef}
          className={s.miniBody}
          viewBox={`0 0 ${geo.w} ${geo.h}`}
          preserveAspectRatio="xMidYMid meet"
          aria-hidden="true"
          onPointerDown={(e) => {
            e.stopPropagation();
            draggingRef.current = true;
            try {
              e.currentTarget.setPointerCapture(e.pointerId);
            } catch {
              // ignore
            }
            moveFromEvent(e.clientX, e.clientY);
          }}
          onPointerMove={(e) => {
            if (!draggingRef.current) return;
            e.stopPropagation();
            moveFromEvent(e.clientX, e.clientY);
          }}
          onPointerUp={(e) => {
            if (!draggingRef.current) return;
            e.stopPropagation();
            draggingRef.current = false;
            try {
              e.currentTarget.releasePointerCapture(e.pointerId);
            } catch {
              // ignore
            }
          }}
        >
          {geo.kind === "radial" ? (
            <>
              <circle className={s.miniRing} cx={geo.w / 2} cy={geo.h / 2} r={geo.g.leafR} />
              {geo.g.nodes.map((p) => {
                const isRoot = p.depth === 0;
                const r = isRoot ? 18 : p.row.alert ? 16 : 9;
                return <circle key={p.id} className={isRoot ? s.miniRoot : s.miniNode} data-alert={p.row.alert} cx={p.x} cy={p.y} r={r} />;
              })}
            </>
          ) : (
            <g transform={`translate(${PAD},${PAD})`}>
              {geo.g.nodes.map((p) => {
                const cw = geo.down ? DOWN_W : CARD_W;
                const ch = geo.down ? DOWN_H : CARD_H;
                const isRoot = p.depth === 0;
                return (
                  <rect
                    key={p.id}
                    className={isRoot ? s.miniRoot : s.miniNode}
                    data-alert={p.row.alert}
                    x={p.x - cw / 2}
                    y={p.y - ch / 2}
                    width={cw}
                    height={p.row.alert ? ch * 1.15 : ch}
                  />
                );
              })}
            </g>
          )}
          {vp && <rect className={s.miniViewport} x={vp.x} y={vp.y} width={vp.w} height={vp.h} />}
        </svg>
      )}
    </div>
  );
}

// Rounded orthogonal bus path between parent card and child card (or leaf-grid block port).
function busPath(x1: number, y1: number, x2: number, y2: number, down: boolean): string {
  if (down) {
    const my = y1 + 26;
    const dx = x2 - x1;
    if (Math.abs(dx) < 1) return `M${x1},${y1} V${y2}`;
    const r = Math.min(6, Math.abs(dx) / 2, Math.abs(my - y1) / 2, Math.abs(y2 - my) / 2);
    const sx = dx > 0 ? 1 : -1;
    return `M${x1},${y1} V${my - r} Q${x1},${my} ${x1 + sx * r},${my} H${x2 - sx * r} Q${x2},${my} ${x2},${my + r} V${y2}`;
  }
  const mx = x1 + 22;
  const dy = y2 - y1;
  if (Math.abs(dy) < 1) return `M${x1},${y1} H${x2}`;
  const r = Math.min(6, Math.abs(dy) / 2, Math.abs(mx - x1) / 2, Math.abs(x2 - mx) / 2);
  const sy = dy > 0 ? 1 : -1;
  return `M${x1},${y1} H${mx - r} Q${mx},${y1} ${mx},${y1 + sy * r} V${y2 - sy * r} Q${mx},${y2} ${mx + r},${y2} H${x2}`;
}

interface FittedBlock {
  x: number;
  y: number;
  w: number;
  h: number;
  portX: number;
  portY: number;
  ids: Set<string>;
  firstId: string;
}

type TreeNodeProps = { p: Placed<MapNode>; bi: BranchInfo | undefined; paint: Paint; acts: Acts; hot: boolean; dim: boolean; isSelected: boolean; cw: number; ch: number; down: boolean; onToggleCollapse: (key: string) => void };

const TreeNode = memo(function TreeNode({ p, bi, paint, acts, hot, dim, isSelected, cw, ch, down, onToggleCollapse }: TreeNodeProps) {
  const { t } = useTranslation();
  const describe = useDescribe(paint.typeLabel);
  const n = p.row;
  const d = describe(n);
  const b = { x: p.x - cw / 2, y: p.y - ch / 2 };
  const isRoot = p.depth === 0;
  const headerCard = n.kind === "subnet" || isRoot;
  const descCount = !isRoot && n.kind !== "subnet" && !paint.filtered ? (bi?.descendants ?? 0) : 0; // a filter shows every branch open: the pill would do nothing
  const badgeLabel = descCount > 0 ? `${bi?.collapsed ? "+" : "−"}${descCount}` : "";
  const pillW = descCount > 0 ? 12 + badgeLabel.length * 6.2 : 0;
  const textX = b.x + 29;
  const second = subline(n, d.word, paint.typeLabel);
  const single = headerCard && !second;
  const nameY = single ? b.y + ch / 2 + 4.5 : down ? b.y + 20 : b.y + 16;
  const subY = down ? b.y + 36 : b.y + 31;
  const markY = single ? b.y + ch / 2 : down ? b.y + 16 : b.y + ch / 2;
  return (
    <g>
      <NodeShell id={p.id} n={n} label={d.label} acts={acts} hot={hot} dim={dim} isSelected={isSelected} paint={paint} rootNode={isRoot && n.kind === "subnet"}>
        {bi?.collapsed && <rect className={s.stackBack} x={b.x + 3} y={b.y + 3} width={cw} height={ch} />}
        <rect className={s.card} data-monitored={n.monitored || headerCard ? "" : undefined} data-subnet={headerCard ? "" : undefined} x={b.x} y={b.y} width={cw} height={ch} />
        {!headerCard && (down ? <rect className={s.rule} x={b.x} y={b.y} width={cw} height={3} /> : <rect className={s.rule} x={b.x} y={b.y} width={4} height={ch} />)}
        <g transform={`translate(${b.x + 15},${markY})`}>
          <Mark shape={n.shape} node={headerCard ? { ...n, kind: "subnet" } : n} r={headerCard ? 5.5 : MARK} />
        </g>
        <text aria-hidden="true" className={s.name} data-subnet={headerCard ? "" : undefined} x={textX} y={nameY}>
          {fit(n.name, cw - 29 - 8 - (pillW > 0 ? pillW + 4 : 0), headerCard ? "monoName" : "sans")}
        </text>
        {second && (
          <text aria-hidden="true" className={s.sub} data-subnet={headerCard ? "" : undefined} data-alert={headerCard ? undefined : n.alert} x={textX} y={subY}>
            {fit(second, cw - 29 - 8, "mono")}
          </text>
        )}
      </NodeShell>
      {descCount > 0 && (
        <g
          role="button"
          tabIndex={0}
          className={s.branchBtn}
          data-collapsed={bi?.collapsed ? "" : undefined}
          data-alert={bi?.collapsed ? bi.worstAlert : undefined}
          aria-label={bi?.collapsed ? t("netmap.branch_expand", { name: n.name }) : t("netmap.branch_collapse", { name: n.name })}
          onClick={(e) => {
            e.stopPropagation();
            e.preventDefault();
            onToggleCollapse(n.key);
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter" || e.key === " ") {
              e.stopPropagation();
              e.preventDefault();
              onToggleCollapse(n.key);
            }
          }}
        >
          <rect className={s.branchPill} x={b.x + cw - pillW - 6} y={b.y + 6} width={pillW} height={16} />
          <text aria-hidden="true" className={s.branchText} x={b.x + cw - 6 - pillW / 2} y={b.y + 17.5} textAnchor="middle">
            {badgeLabel}
          </text>
        </g>
      )}
    </g>
  );
});

function TreeDrawing({
  geo,
  look,
  paint,
  stats,
  onToggleCollapse,
}: {
  geo: Extract<Geometry, { kind: "tree" }>;
  look: Look;
  paint: Paint;
  stats: Map<string, BranchInfo>;
  onToggleCollapse: (key: string) => void;
}) {
  const { g, down } = geo;
  const at = useMemo(() => new Map(g.nodes.map((p) => [p.id, p])), [g.nodes]);
  const cw = down ? DOWN_W : CARD_W;
  const ch = down ? DOWN_H : CARD_H;
  const box = (p: Placed<MapNode>) => ({ x: p.x - cw / 2, y: p.y - ch / 2 });

  const fittedBlocks = useMemo(() => {
    const byFirst = new Map<string, FittedBlock>();
    const list: FittedBlock[] = [];
    for (const b of g.blocks as TreeBlock[]) {
      const ids = b.ids ?? [];
      const firstId = ids[0];
      if (!firstId) continue;
      let minX = Infinity;
      let minY = Infinity;
      let maxX = -Infinity;
      let maxY = -Infinity;
      for (const id of ids) {
        const p = at.get(id);
        if (!p) continue;
        const bx = p.x - cw / 2;
        const by = p.y - ch / 2;
        minX = Math.min(minX, bx);
        minY = Math.min(minY, by);
        maxX = Math.max(maxX, bx + cw);
        maxY = Math.max(maxY, by + ch);
      }
      if (!Number.isFinite(minX)) continue;
      const fx = minX - 7;
      const fy = minY - 6;
      const fw = maxX - minX + 14;
      const fh = maxY - minY + 12;
      const fb: FittedBlock = {
        x: fx,
        y: fy,
        w: fw,
        h: fh,
        portX: down ? fx + fw / 2 : fx,
        portY: down ? fy : fy + fh / 2,
        ids: new Set(ids),
        firstId,
      };
      byFirst.set(firstId, fb);
      list.push(fb);
    }
    return { list, byFirst };
  }, [g.blocks, at, cw, ch, down]);

  const orderedEdges = useMemo(() => {
    const isEdgeHot = (e: Edge) => {
      if (look.activeId === null) return false;
      const blk = fittedBlocks.byFirst.get(e.to);
      if (blk) return lit(e.from, look.activeId) && [...blk.ids].some((id) => lit(id, look.activeId));
      return lit(e.to, look.activeId);
    };
    return [...g.edges].sort((a, b) => Number(isEdgeHot(a)) - Number(isEdgeHot(b)));
  }, [g.edges, look.activeId, fittedBlocks]);

  return (
    <g transform={`translate(${PAD},${PAD})`}>
      {fittedBlocks.list.map((b) => (
        <rect key={`${b.x},${b.y}`} className={s.block} x={b.x} y={b.y} width={b.w} height={b.h} />
      ))}
      {orderedEdges.map((e) => {
        const a = at.get(e.from) as Placed<MapNode>;
        const c = at.get(e.to) as Placed<MapNode>;
        const A = box(a);
        const C = box(c);
        const blk = fittedBlocks.byFirst.get(e.to);
        const x1 = down ? a.x : A.x + cw;
        const y1 = down ? A.y + ch : a.y;
        const x2 = blk ? blk.portX : down ? c.x : C.x;
        const y2 = blk ? blk.portY : down ? C.y : c.y;
        const hot = look.activeId !== null && (blk ? [...blk.ids].some((id) => lit(id, look.activeId)) : lit(e.to, look.activeId));
        return <EdgePath key={e.from + ">" + e.to} n={blk ? a.row : c.row} isBlock={Boolean(blk)} hot={hot} dimmed={look.activeId !== null && !hot} d={busPath(x1, y1, x2, y2, down)} paint={paint} />;
      })}
      {g.nodes.map((p) => {
        const hot = lit(p.id, look.activeId);
        return <TreeNode key={p.id} p={p} bi={stats.get(p.id)} paint={paint} acts={look.acts} hot={hot} dim={look.activeId !== null && !hot} isSelected={look.selectedId === p.id} cw={cw} ch={ch} down={down} onToggleCollapse={onToggleCollapse} />;
      })}
    </g>
  );
}

const EdgePath = memo(function EdgePath({ n, isBlock, hot, dimmed, d, paint }: { n: MapNode; isBlock?: boolean; hot: boolean; dimmed: boolean; d: string; paint: Paint }) {
  const color = isBlock ? undefined : paint.color(n);
  const context = !isBlock && paint.filtered && !paint.match(n);
  return (
    <path
      className={s.edge}
      data-alert={isBlock ? undefined : n.alert}
      data-colored={color && !context ? "" : undefined}
      data-context={context ? "" : undefined}
      data-look={hot ? "hot" : dimmed ? "dim" : undefined}
      style={color && !context ? ({ "--c": color } as CSSProperties) : undefined}
      d={d}
    />
  );
});

const hubW = (n: MapNode) => 30 + 7.4 * Math.min(28, n.name.length);
const innerTagW = (text: string) => 24 + 6.9 * Math.min(20, text.length);
const pillText = (bi: BranchInfo) => `${bi.collapsed ? "+" : "−"}${bi.descendants}`;
const radialPillW = (bi: BranchInfo) => Math.max(24, 12 + pillText(bi).length * 6.2);

const polar = (c: number, angle: number, r: number) => [c + r * Math.sin(angle), c - r * Math.cos(angle)] as const;

function band(g: Extract<Geometry, { kind: "radial" }>["g"], p: ClusterPlaced<MapNode>, hasAlert: boolean) {
  const c = g.size / 2;
  const half = Math.max(0.012, (p.slot / 2) * 0.86);
  const r0 = g.leafR + 9;
  const r1 = g.leafR + (hasAlert ? 18 : 15);
  const [ax, ay] = polar(c, p.angle - half, r0);
  const [bx, by] = polar(c, p.angle + half, r0);
  const [cx, cy] = polar(c, p.angle + half, r1);
  const [dx, dy] = polar(c, p.angle - half, r1);
  return `M${ax},${ay} A${r0},${r0} 0 0 1 ${bx},${by} L${cx},${cy} A${r1},${r1} 0 0 0 ${dx},${dy} Z`;
}

type RadialNodeProps = { p: ClusterPlaced<MapNode>; bi: BranchInfo | undefined; g: Extract<Geometry, { kind: "radial" }>["g"]; paint: Paint; acts: Acts; hot: boolean; dim: boolean; isSelected: boolean; onToggleCollapse: (key: string) => void };

const RadialNode = memo(function RadialNode({ p, bi, g, paint, acts, hot, dim, isSelected, onToggleCollapse }: RadialNodeProps) {
  const { t } = useTranslation();
  const describe = useDescribe(paint.typeLabel);
  const n = p.row;
  const d = describe(n);
  if (p.depth === 0) {
    const w = hubW(n);
    return (
      <NodeShell id={p.id} n={n} label={d.label} acts={acts} hot={hot} dim={dim} isSelected={isSelected} paint={paint} rootNode={n.kind === "subnet"}>
        <rect className={s.hub} x={p.x - w / 2} y={p.y - 14} width={w} height={28} />
        <text aria-hidden="true" className={s.name} data-subnet="" x={p.x} y={p.y + 4.5} textAnchor="middle">
          {cut(n.name, 28)}
        </text>
      </NodeShell>
    );
  }
  const collapsedLabel = bi?.collapsed && bi.descendants > 0 ? `${n.name} (+${bi.descendants})` : n.name;
  return (
    <g>
      <NodeShell id={p.id} n={n} label={d.label} acts={acts} hot={hot} dim={dim} isSelected={isSelected} paint={paint}>
        {p.leaf && <path className={s.band} d={band(g, p, Boolean(n.alert))} />}
        <g transform={`translate(${p.x},${p.y})`}>
          <circle className={s.hit} r={p.leaf ? 11 : 15} />
          {n.alert && <circle className={s.alertRing} data-alert={n.alert} r={p.leaf ? 9 : 11.5} />}
          {p.leaf ? (
            <>
              <Mark shape={n.shape} node={n} r={5.5} />
              <g transform={`rotate(${p.rot})`}>
                <text aria-hidden="true" className={s.leafName} data-alert={n.alert} data-state={n.state} x={p.flip ? -24 : 24} y={4} textAnchor={p.flip ? "end" : "start"}>
                  {cut(collapsedLabel, 24)}
                </text>
              </g>
            </>
          ) : p.crowded ? (
            <>
              <Mark shape={n.shape} node={n} r={7.5} />
              <g transform={`rotate(${p.rot})`}>
                <text aria-hidden="true" className={`${s.innerName} ${s.halo}`} data-alert={n.alert} x={p.flip ? -12 : 12} y={4} textAnchor={p.flip ? "end" : "start"}>
                  {cut(n.name, 20)}
                </text>
              </g>
            </>
          ) : (
            (() => {
              const labelText = cut(n.name, 20);
              const tw = innerTagW(labelText);
              return (
                <>
                  <rect className={s.innerTag} x={-tw / 2} y={-11} width={tw} height={22} />
                  <rect className={s.rule} x={-tw / 2} y={-11} width={3} height={22} />
                  <g transform={`translate(${-tw / 2 + 11},0)`}>
                    <Mark shape={n.shape} node={n} r={4.5} />
                  </g>
                  <text aria-hidden="true" className={s.innerName} data-alert={n.alert} x={-tw / 2 + 20} y={4}>
                    {labelText}
                  </text>
                </>
              );
            })()
          )}
        </g>
      </NodeShell>
      {bi && bi.descendants > 0 && !paint.filtered && (p.leaf ? bi.collapsed : !p.crowded) && (
        <g
          role="button"
          tabIndex={0}
          className={s.branchBtn}
          data-collapsed={bi.collapsed ? "" : undefined}
          data-alert={bi.collapsed ? bi.worstAlert : undefined}
          aria-label={bi.collapsed ? t("netmap.branch_expand", { name: n.name }) : t("netmap.branch_collapse", { name: n.name })}
          transform={
            p.leaf
              ? `translate(${p.x - Math.sin(p.angle) * 22 - radialPillW(bi) / 2},${p.y + Math.cos(p.angle) * 22 - 8})` // a collapsed branch is a leaf: its pill sits on the inner side of the dot
              : `translate(${p.x + innerTagW(cut(n.name, 20)) / 2 + 2},${p.y - 8})`
          }
          onClick={(e) => {
            e.stopPropagation();
            e.preventDefault();
            onToggleCollapse(n.key);
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter" || e.key === " ") {
              e.stopPropagation();
              e.preventDefault();
              onToggleCollapse(n.key);
            }
          }}
        >
          <rect className={s.branchPill} x={0} y={0} width={radialPillW(bi)} height={16} />
          <text aria-hidden="true" className={s.branchText} x={radialPillW(bi) / 2} y={11.5} textAnchor="middle">
            {pillText(bi)}
          </text>
        </g>
      )}
    </g>
  );
});

function RadialDrawing({
  geo,
  look,
  paint,
  stats,
  onToggleCollapse,
}: {
  geo: Extract<Geometry, { kind: "radial" }>;
  look: Look;
  paint: Paint;
  stats: Map<string, BranchInfo>;
  onToggleCollapse: (key: string) => void;
}) {
  const { g } = geo;
  const at = useMemo(() => new Map(g.nodes.map((p) => [p.id, p])), [g.nodes]);
  const c = g.size / 2;
  const link = (a: ClusterPlaced<MapNode>, b: ClusterPlaced<MapNode>) => {
    const m = (a.r + b.r) / 2;
    const [x1, y1] = polar(c, a.r === 0 ? b.angle : a.angle, m);
    const [x2, y2] = polar(c, b.angle, m);
    return `M${a.x},${a.y} C${x1},${y1} ${x2},${y2} ${b.x},${b.y}`;
  };
  const orderedEdges = useMemo(
    () => [...g.edges].sort((a, b) => Number(lit(a.to, look.activeId)) - Number(lit(b.to, look.activeId))),
    [g.edges, look.activeId],
  );

  return (
    <>
      {g.rings.map((r) => (
        <circle key={r} className={s.ring} cx={c} cy={c} r={r} />
      ))}
      <circle className={s.ringOuter} cx={c} cy={c} r={g.leafR} />
      {orderedEdges.map((e) => {
        const a = at.get(e.from) as ClusterPlaced<MapNode>;
        const b = at.get(e.to) as ClusterPlaced<MapNode>;
        const hot = lit(e.to, look.activeId);
        return <EdgePath key={e.from + ">" + e.to} n={b.row} hot={hot} dimmed={look.activeId !== null && !hot} d={link(a, b)} paint={paint} />;
      })}
      {g.nodes.map((p) => {
        const hot = lit(p.id, look.activeId);
        return <RadialNode key={p.id} p={p} bi={stats.get(p.id)} g={g} paint={paint} acts={look.acts} hot={hot} dim={look.activeId !== null && !hot} isSelected={look.selectedId === p.id} onToggleCollapse={onToggleCollapse} />;
      })}
    </>
  );
}
