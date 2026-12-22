// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The containers view of Hosts (spec 081, FR-031, moved by spec 107): every container of every host,
// in the house list pattern (spec 077, DESIGN.md §4). It opens on what needs someone when something
// does; the views are the counters, the search and the view live in the address (?show= and ?q=,
// since ?view=containers is Hosts' own), and the rows are grouped by host, each group's heading
// linking to the host.
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useEffect, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import { get } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import { can, useMe } from "../api/session";
import { rememberList } from "../components/BackLink";
import { Mark } from "../components/Mark";
import { useNow } from "../components/useNow";
import { TextField } from "../forms/fields";
import { ContainerHead, ContainerRow } from "./ContainerRow";
import m from "./Containers.module.css";
import { containerViews, groupByHost, sharedReasons, type ContainerInfo, type ContainerView, type Counts } from "./containersModel";
import { useContainerUsage } from "./containersUsage";
import type { Overview } from "./overview-data";
import { GroupHead, useView, ViewCounters } from "./settings/ListParts";
import c from "./settings/Lists.module.css";

const COLUMNS = 5;

export function ContainersView({ switcher }: { switcher: ReactNode }) {
  const { t } = useTranslation();
  const live = useLive();
  const now = useNow();
  const operator = can(useMe().data, "operator");
  const [params, setParams] = useSearchParams();
  // The container's own page goes back to this list as it was left.
  useEffect(() => rememberList("/containers", params.toString()), [params]);
  // The search is typed at once and asked of the server a moment later; the address keeps it.
  const q = params.get("q") ?? "";
  const [typed, setTyped] = useState(q);
  const [asked, setAsked] = useState(q);
  useEffect(() => {
    const id = setTimeout(() => setAsked(typed), 200);
    return () => clearTimeout(id);
  }, [typed]);
  useEffect(() => {
    if (asked === q) return;
    const next = new URLSearchParams(params);
    if (asked) next.set("q", asked);
    else next.delete("q");
    setParams(next, { replace: true });
  }, [asked, q, params, setParams]);

  const every = refetchEvery(live);
  const counts = useQuery({
    queryKey: ["containers", "counts", asked],
    queryFn: () => get<Counts>(`/containers/counts?q=${encodeURIComponent(asked)}`),
    refetchInterval: every,
    placeholderData: keepPreviousData,
  });
  // Opens on what needs someone when it counts something (DESIGN.md §4: open on the question); on
  // everything when the counts could not be had, rather than waiting for them for good.
  const [view, choose] = useView<ContainerView>(
    containerViews,
    counts.isSuccess ? (counts.data.attention > 0 ? "attention" : "all") : counts.isError ? "all" : null,
    "show",
  );
  const list = useQuery({
    queryKey: ["containers", "list", view, asked],
    queryFn: () => get<ContainerInfo[]>(`/containers?view=${view}&q=${encodeURIComponent(asked)}`),
    enabled: view !== null,
    refetchInterval: every,
    placeholderData: keepPreviousData,
  });
  const overview = useQuery({
    queryKey: ["overview"],
    queryFn: () => get<Overview>("/overview"),
    refetchInterval: every,
    staleTime: 15_000,
    retry: 0,
  });
  const incidentSeverity = new Map((overview.data?.incidents ?? []).map((i) => [i.id, i.severity]));
  const usage = useContainerUsage();
  const n = counts.data;
  const groups = groupByHost(list.data ?? []);
  const none = n !== undefined && n.all === 0 && asked === "";

  return (
    <>
      {counts.isError && (
        <p className={c.notice} role="alert">
          {t("overview.load_failed")}
        </p>
      )}
      {none && n.omitted === 0 ? (
        <>
          <div className={c.tools}>
            <div className={m.switch}>{switcher}</div>
          </div>
          <p className={c.empty}>{t("containers.screen_empty")}</p>
        </>
      ) : (
        <>
          <ViewCounters<ContainerView>
            label={t("containers.views")}
            view={view}
            onChoose={choose}
            views={[
              { view: "attention", label: t("containers.view_attention"), count: n?.attention, alert: true, context: t("containers.ctx_attention") },
              { view: "running", label: t("containers.view_running"), count: n?.running, context: "" },
              { view: "stopped", label: t("containers.view_stopped"), count: n?.stopped, context: "" },
              { view: "all", label: t("containers.view_all"), count: n?.all, context: "" },
            ]}
          />
          <div className={c.tools}>
            <div className={c.search}>
              <TextField label={t("containers.search")} value={typed} onChange={setTyped} placeholder={t("containers.search_hint")} spellCheck={false} type="search" />
            </div>
            <div className={m.switch}>{switcher}</div>
          </div>
          {n !== undefined && n.omitted > 0 && <p className={c.notice}>{t("containers.omitted_all", { count: n.omitted })}</p>}
          {!view || list.isPending ? (
            <p role="status" className={c.empty}>
              {t("common.loading")}
            </p>
          ) : list.isError && !list.data ? (
            <p className={c.empty} role="alert">
              {t("common.load_failed")}
            </p>
          ) : groups.length === 0 ? (
            <p className={c.empty}>{asked ? t("containers.none_found") : t("containers.empty_" + view)}</p>
          ) : (
            <div className={c.wrap} role="region" aria-label={t("containers.list")} aria-live="polite">
              <table className={c.table}>
                <ContainerHead />
                {groups.map((g) => {
                  const shared = sharedReasons(g.containers);
                  return (
                    <tbody key={g.host}>
                      <GroupHead
                        cols={COLUMNS}
                        count={g.containers.length}
                        title={
                          <Link to={`/hosts/${encodeURIComponent(g.host)}`} className={m.hostLink}>
                            {g.host}
                          </Link>
                        }
                        marks={
                          shared.length > 0 ? (
                            <>
                              {shared.map((r) => (
                                <Mark key={r}>{t("containers.why_" + r)}</Mark>
                              ))}
                            </>
                          ) : undefined
                        }
                      />
                      {g.containers.map((k) => (
                        <ContainerRow
                          key={k.name}
                          container={k}
                          usage={usage.data?.get(k.host + "/" + k.name)}
                          incidentSeverity={k.incident ? incidentSeverity.get(k.incident) : undefined}
                          omitReasons={shared}
                          operator={operator}
                          now={now}
                        />
                      ))}
                    </tbody>
                  );
                })}
              </table>
            </div>
          )}
        </>
      )}
    </>
  );
}
