// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, del, patch } from "../api/client";
import { format } from "../charts/query";
import { Confirm } from "../forms/Confirm";
import { RowMenu, type MenuItem } from "./settings/ListParts";
import c from "./settings/Lists.module.css";
import f from "./Form.module.css";
import m from "./Containers.module.css";
import { actionsOf, facts, forgetTitle, labelOf, reasons, stateText, usageKey, type ContainerInfo, type Reason, type Usage } from "./containersModel";

const critical: Reason[] = ["exited", "oom", "vanished"];

// containerPath is where a container's own page is: its charts.
export const containerPath = (host: string, name: string) => `/hosts/${encodeURIComponent(host)}/containers/${encodeURIComponent(name)}`;

// useContainerWrites sends the two things a person can do to a container (spec 081, FR-025): say it
// is expected, and forget one that is gone. Both refresh every list that shows containers.
function useContainerWrites(host: string, name: string) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [error, setError] = useState<string | null>(null);
  const path = `/hosts/${encodeURIComponent(host)}/containers/${encodeURIComponent(name)}`;
  const refresh = () => Promise.all([qc.invalidateQueries({ queryKey: ["host", host, "containers"] }), qc.invalidateQueries({ queryKey: ["containers"] })]);
  const fail = (e: unknown) => setError(e instanceof ApiError ? e.message : t("common.network_error"));
  const expect = useMutation({
    mutationFn: (expected: boolean) => patch(path, { expected }),
    onMutate: () => setError(null),
    onSuccess: refresh,
    onError: fail,
  });
  const forget = useMutation({
    mutationFn: () => del(path),
    onMutate: () => setError(null),
    onSuccess: refresh,
    onError: fail,
  });
  return { expect, forget, error };
}

interface RowProps {
  container: ContainerInfo;
  usage: Usage | undefined;
  operator: boolean;
  now: number;
}

// ContainerRow is one container in the house list pattern (DESIGN.md §4): its name, a badge only
// when something needs someone, its state in words; a second line only when there is something to
// say; compact CPU and memory; one action, and the rest behind "···".
export function ContainerRow({ container: k, usage, operator, now }: RowProps) {
  const { t } = useTranslation();
  const [menu, setMenu] = useState(false);
  const [asking, setAsking] = useState(false);
  const { expect, forget, error } = useContainerWrites(k.host, k.name);
  const label = labelOf(k);
  const title = label.title;
  const why = reasons(k);
  const a = actionsOf(k, operator);
  const second = facts(k, usage?.exits24h, t);
  const running = k.state === "running" || k.state === "restarting";
  const cpu = running && usage?.cpu !== undefined ? format(usage.cpu * 100, "percent") : undefined;
  const memory = running && usage?.memory !== undefined ? format(usage.memory, "bytes") : undefined;
  const limit = usage?.limit && usage.limit > 0 ? usage.limit : undefined;
  const memoryTitle = memory && limit && usage?.memory !== undefined ? t("containers.memory_of", { limit: format(limit, "bytes"), percent: format((usage.memory / limit) * 100, "percent") }) : undefined;
  const items: MenuItem[] = [{ label: t("containers.menu_charts"), to: containerPath(k.host, k.name) }];
  if (a.incident) items.push({ label: t("containers.menu_incident", { id: a.incident }), to: `/incidents/${a.incident}` });
  if (a.forget) items.push({ label: t("containers.menu_forget"), onClick: () => setAsking(true), danger: true });
  return (
    <>
      <tr className={c.row} data-attention={why.length > 0 ? "" : undefined} data-quiet={!running && why.length === 0 ? "" : undefined} data-container={usageKey(k.host, k.name)}>
        <td className={c.cellMain}>
          <span className={`${c.line1} ${m.line}`}>
            <Link to={containerPath(k.host, k.name)} className={c.name}>
              {title}
            </Link>
            {why.map((r) =>
              r === "incident" ? (
                <Link key={r} to={`/incidents/${k.incident}`} className={c.badge} data-level="critical">
                  {t("containers.why_incident")}
                </Link>
              ) : (
                <span key={r} className={c.badge} data-level={critical.includes(r) ? "critical" : undefined}>
                  {t("containers.why_" + r)}
                </span>
              ),
            )}
            <span className={m.state}>{stateText(k, now, t)}</span>
          </span>
          {(second.length > 0 || k.coolify || label.raw) && (
            <span className={c.sub}>
              {label.raw && (
                <>
                  {label.raw}
                  {(second.length > 0 || k.coolify) && " · "}
                </>
              )}
              {second.join(" · ")}
              {k.coolify && (
                <>
                  {second.length > 0 && " · "}
                  <Link to={`/hosts/${encodeURIComponent(k.coolify)}`}>{t("containers.fact_coolify", { host: k.coolify })}</Link>
                </>
              )}
            </span>
          )}
          {error && (
            <span className={m.error} role="alert">
              {error}
            </span>
          )}
        </td>
        <td className={m.num} data-none={cpu === undefined ? "" : undefined} aria-label={t("containers.col_cpu")}>
          {cpu ?? "–"}
        </td>
        <td className={m.num} data-none={memory === undefined ? "" : undefined} aria-label={t("containers.col_memory")} title={memoryTitle}>
          {memory ?? "–"}
        </td>
        <td className={c.cellActions}>
          <span className={c.actions}>
            {a.toggle && (
              <button type="button" className={f.secondary} aria-busy={expect.isPending} disabled={expect.isPending} title={t("containers.expect_tip")} onClick={() => expect.mutate(a.toggle === "expect")}>
                {t(a.toggle === "expect" ? "containers.expect" : "containers.unexpect")}
              </button>
            )}
            <RowMenu name={title} items={items} open={menu} onOpen={setMenu} />
          </span>
        </td>
      </tr>
      {a.forget && (
        <Confirm
          open={asking}
          title={forgetTitle(k, t)}
          body={t("containers.forget_body")}
          consequences={[t("containers.forget_row"), t("containers.forget_incident"), t("containers.forget_history"), t("containers.forget_back")]}
          action={t("containers.menu_forget")}
          danger
          busy={forget.isPending}
          error={forget.error ? (forget.error instanceof ApiError ? forget.error.message : t("common.network_error")) : null}
          onConfirm={() => forget.mutate(undefined, { onSuccess: () => setAsking(false) })}
          onCancel={() => setAsking(false)}
        />
      )}
    </>
  );
}

// ContainerHead is the columns of a containers table.
export function ContainerHead() {
  const { t } = useTranslation();
  return (
    <>
      <colgroup>
        <col />
        <col style={{ width: 84 }} />
        <col style={{ width: 104 }} />
        <col style={{ width: 210 }} />
      </colgroup>
      <thead>
        <tr>
          <th scope="col">{t("containers.col_container")}</th>
          <th scope="col" className={m.num}>
            {t("containers.col_cpu")}
          </th>
          <th scope="col" className={m.num}>
            {t("containers.col_memory")}
          </th>
          <th scope="col">
            <span className={c.sr}>{t("lists.col_actions")}</span>
          </th>
        </tr>
      </thead>
    </>
  );
}
