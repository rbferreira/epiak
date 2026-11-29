// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { get } from "../api/client";
import { LabelChip } from "../components/LabelChip";
import { StateBadge } from "../components/Status";
import type { HostMetrics } from "./host-metrics";
import { needsAttention } from "./hosts-data";
import { buildTree, treeRows, type CheckRef, type TreeNode } from "./overview-tree";
import { filtered, href, type Overview as Data, type OverviewRow } from "./overview-data";
import s from "./ObjectTree.module.css";

// ObjectTree is the object list as a tree (spec 052): each object with the objects that depend on
// it nested below. The filters are the list's; a match keeps its ancestors visible.
export function ObjectTree({
  data,
  on,
  runsOn,
  hostCheck,
  metrics,
  search,
  label,
  problems,
}: {
  data: Data;
  on: Map<string, string[]>;
  runsOn: Map<string, string>;
  hostCheck: Map<string, string>;
  metrics?: Map<string, HostMetrics>;
  search: string;
  label: string;
  problems: boolean;
}) {
  const { t } = useTranslation();
  const checks = useQuery({
    queryKey: ["checks", "tree"],
    queryFn: () => get<CheckRef[]>("/checks"),
    refetchInterval: 60_000,
    staleTime: 30_000,
  });
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set());
  const forest = useMemo(() => {
    const { rows, parentsOf } = treeRows({
      objects: data.objects,
      checks: checks.data ?? [],
      hostCheck,
      runsOn,
      dependsOn: on,
    });
    const matching = new Set(
      filtered(rows, search, label)
        .filter((r) => !problems || needsAttention(r, metrics?.get(r.name)))
        .map((r) => r.key),
    );
    return buildTree(rows, parentsOf, (r) => matching.has(r.key));
  }, [data, checks.data, hostCheck, runsOn, on, search, label, problems, metrics]);
  const toggle = (id: string) =>
    setCollapsed((c) => {
      const next = new Set(c);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  if (forest.length === 0) return <p className={s.calm}>{t("overview.no_match")}</p>;
  return (
    <div className={s.wrap}>
      <Branch nodes={forest} collapsed={collapsed} toggle={toggle} root />
    </div>
  );
}

function Branch({
  nodes,
  collapsed,
  toggle,
  root = false,
}: {
  nodes: TreeNode[];
  collapsed: Set<string>;
  toggle: (id: string) => void;
  root?: boolean;
}) {
  return (
    <ul className={root ? s.root : s.branch}>
      {nodes.map((n) => (
        <Node key={n.id} node={n} collapsed={collapsed} toggle={toggle} />
      ))}
    </ul>
  );
}

function Node({ node, collapsed, toggle }: { node: TreeNode; collapsed: Set<string>; toggle: (id: string) => void }) {
  const { t } = useTranslation();
  const r: OverviewRow = node.row;
  const to = href(r);
  const open = !collapsed.has(node.id);
  const hasKids = node.children.length > 0;
  const labels = Object.entries(r.labels ?? {});
  return (
    <li>
      <div className={s.row} data-problem={r.state === "down" || r.state === "impacted" ? "" : undefined}>
        {hasKids ? (
          <button
            type="button"
            className={s.twist}
            data-open={open ? "" : undefined}
            aria-expanded={open}
            aria-label={t(open ? "hosts.tree_collapse" : "hosts.tree_expand", { name: r.name })}
            onClick={() => toggle(node.id)}
          />
        ) : (
          <span className={s.twistSpace} aria-hidden="true" />
        )}
        {to ? (
          <Link to={to} className={s.name}>
            {r.name}
          </Link>
        ) : (
          <span className={s.name}>{r.name}</span>
        )}
        <span className={s.kind}>{t("table.kind." + r.kind)}</span>
        <StateBadge state={r.state} belowPlan={r.below_plan} />
        {labels.length > 0 && (
          <span className={s.chips}>
            {labels.map(([k, v]) => (
              <LabelChip key={k} name={k} value={v} />
            ))}
          </span>
        )}
      </div>
      {hasKids && open && <Branch nodes={node.children} collapsed={collapsed} toggle={toggle} />}
    </li>
  );
}
