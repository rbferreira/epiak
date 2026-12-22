// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// A container's own page (spec 081, T030): its state in words and its charts (CPU, memory with its
// limit, network, exits), from the host package's charts for a container.
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link, useParams, useSearchParams } from "react-router";
import { ApiError, get } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import { BackLink } from "../components/BackLink";
import { Segmented } from "../components/Segmented";
import { useNow } from "../components/useNow";
import { Chart } from "../charts/Chart";
import { hostPlotHeight, periods, toQueries, type PackageChart, type PeriodId } from "../charts/host";
import m from "./Containers.module.css";
import h from "./Host.module.css";
import { imageShort, labelOf, reasons, stateText, type HostContainers } from "./containersModel";

// Container is the page of one container of one host.
export default function Container() {
  const { name = "", container = "" } = useParams();
  const { t } = useTranslation();
  const live = useLive();
  const now = useNow();
  const [params, setParams] = useSearchParams();
  const period = (periods.find((p) => p.id === params.get("period")) ?? periods[0]).id as PeriodId;
  const periodS = periods.find((p) => p.id === period)?.s ?? 3600;
  const hostPath = encodeURIComponent(name);
  const list = useQuery({
    queryKey: ["host", name, "containers"],
    queryFn: () => get<HostContainers>(`/hosts/${hostPath}/containers`),
    refetchInterval: refetchEvery(live),
    retry: 0,
  });
  const charts = useQuery({
    queryKey: ["host", name, "containers", container, "charts"],
    queryFn: () => get<PackageChart[]>(`/hosts/${hostPath}/containers/${encodeURIComponent(container)}/charts`),
    retry: 0,
  });
  const k = list.data?.containers.find((x) => x.name === container);
  if (list.isPending || charts.isPending) return <p role="status">{t("common.loading")}</p>;
  // Only a 404 means there is no such container; any other failure of the list, with nothing to show, is said as one.
  if (list.isError && !list.data && !(list.error instanceof ApiError && list.error.status === 404)) {
    return (
      <section>
        <p className={h.error} role="alert">
          {t("common.load_failed")}
        </p>
        <button type="button" className={h.secondary} onClick={() => void list.refetch()}>
          {t("common.retry")}
        </button>
      </section>
    );
  }
  if (!k || (charts.error instanceof ApiError && charts.error.status === 404)) {
    return (
      <section>
        <h1>{t("containers.not_found", { name: container })}</h1>
        <Link to={`/hosts/${hostPath}`}>{name}</Link>
      </section>
    );
  }
  const why = reasons(k);
  const label = labelOf(k);
  return (
    <article className={m.page}>
      <BackLink to="/hosts?view=containers" remembered="/containers" label={t("hosts.view_containers")} />
      <div>
        <h1 className={m.title}>{label.title}</h1>
        {label.raw && <p className={m.rawName}>{label.raw}</p>}
        <p className={m.lead}>
          <Link to={`/hosts/${hostPath}`}>{name}</Link>
          {" · "}
          {stateText(k, now, t)}
          {why.length > 0 && ` · ${why.map((r) => t("containers.why_" + r)).join(", ")}`}
          {k.incident && (
            <>
              {" · "}
              <Link to={`/incidents/${k.incident}`}>{t("containers.menu_incident", { id: k.incident })}</Link>
            </>
          )}
        </p>
      </div>
      <dl className={m.facts}>
        <div className={m.fact}>
          <dt>{t("containers.fact_image")}</dt>
          <dd title={k.image}>{imageShort(k.image)}</dd>
        </div>
        {k.compose_project && (
          <div className={m.fact}>
            <dt>{t("containers.fact_project")}</dt>
            <dd>{k.compose_service ? `${k.compose_project} / ${k.compose_service}` : k.compose_project}</dd>
          </div>
        )}
        {k.health && (
          <div className={m.fact}>
            <dt>{t("containers.fact_health")}</dt>
            <dd>{t("containers.health_" + k.health)}</dd>
          </div>
        )}
        <div className={m.fact}>
          <dt>{t("containers.fact_restarts_total")}</dt>
          <dd data-zero={k.restart_count === 0 ? "" : undefined}>{k.restart_count}</dd>
        </div>
        {k.coolify && (
          <div className={m.fact}>
            <dt>{t("containers.fact_coolify_label")}</dt>
            <dd>
              <Link to={`/hosts/${encodeURIComponent(k.coolify)}`}>{k.coolify}</Link>
            </dd>
          </div>
        )}
      </dl>
      <section aria-labelledby="container-charts" className={h.section}>
        <div className={h.sectionHead}>
          <h2 id="container-charts" className={h.heading}>
            {t("host.charts")}
          </h2>
          <Segmented
            dense
            label={t("host.period")}
            value={period}
            options={periods.map((p) => ({ value: p.id, label: t("period." + p.id) }))}
            onChange={(id) =>
              setParams(
                (q) => {
                  const next = new URLSearchParams(q);
                  next.set("period", id);
                  return next;
                },
                { replace: true },
              )
            }
          />
        </div>
        {(charts.data ?? []).length === 0 ? (
          <p className={h.muted}>{t("containers.no_charts")}</p>
        ) : (
          <div className={h.grid}>
            {(charts.data ?? []).map((c) => (
              <Chart key={c.id} title={t("chart.host." + c.id)} queries={toQueries(c)} unit={c.unit} periodS={periodS} height={hostPlotHeight} />
            ))}
          </div>
        )}
      </section>
    </article>
  );
}
