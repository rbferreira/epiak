// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The services of a host (spec 118): which run, which failed, which a timer starts, and which a
// person left out of monitoring. An operator switches one off so its failure raises nothing, or on
// again; that is the only write here, and the incident's page sends the same one (StopMonitoring).
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, get, put } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import { Confirm } from "../forms/Confirm";
import { TextField } from "../forms/fields";
import f from "../routes/Form.module.css";
import c from "../routes/Found.module.css";
import p from "../routes/HostPorts.module.css";
import { facts, FOLD, needsSomeone, openingView, serviceName, shown, summary, viewCounts, VIEWS, type ServicesAnswer, type ServiceView } from "../routes/hostServicesModel";
import { LoadFailed } from "./LoadFailed";
import { Mark } from "./Mark";
import s from "./HostServices.module.css";
import sw from "./Switch.module.css";
import { Tick } from "./Tick";
import { useNow } from "./useNow";

const key = (host: string) => ["host", host, "services"];

// useWatch sends the choice for one service of host, and refreshes what shows it.
function useWatch(host: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ unit, watched }: { unit: string; watched: boolean }) =>
      put(`/hosts/${encodeURIComponent(host)}/services/${encodeURIComponent(unit)}/watched`, { watched }),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: key(host) });
      void qc.invalidateQueries({ queryKey: ["incident"] });
      void qc.invalidateQueries({ queryKey: ["overview"] });
    },
  });
}

export function HostServices({ host, operator, hasAgent }: { host: string; operator: boolean; hasAgent: boolean }) {
  const { t } = useTranslation();
  const live = useLive();
  const now = useNow();
  const [search, setSearch] = useState("");
  const [picked, setPicked] = useState<ServiceView | null>(null);
  const [all, setAll] = useState(false);
  const q = useQuery({
    queryKey: key(host),
    queryFn: () => get<ServicesAnswer>(`/hosts/${encodeURIComponent(host)}/services`),
    refetchInterval: refetchEvery(live),
    staleTime: 15_000,
    retry: 0,
  });
  const watch = useWatch(host);
  const a = q.data;
  if (!a && q.isError) return <LoadFailed query={q} />;
  // A host with no agent and no choice made: no section, not an empty one.
  if (!a || (!a.has_report && a.services.length === 0 && !hasAgent)) return null;
  const counts = viewCounts(a.services);
  const view = picked ?? openingView(a.services);
  const rows = shown(a.services, view, search);
  const visible = all ? rows : rows.slice(0, FOLD);
  const searching = search.trim() !== "";
  return (
    <section id="services" className={p.panel} aria-labelledby="host-services">
      <div className={p.head}>
        <h2 id="host-services" className={p.heading}>
          {t("services.title")}
        </h2>
        {a.has_report && <p className={p.summary}>{summary(a, t, now)}</p>}
      </div>
      {!a.has_report && <p className={p.note}>{t("services.no_report")}</p>}
      {a.services.length > 0 && (
        <>
          <div className={c.counters} data-n="4" role="group" aria-label={t("services.views")}>
            {VIEWS.map((v) => (
              <button
                key={v}
                type="button"
                aria-pressed={!searching && view === v}
                className={c.counter}
                data-alert={v === "failed" && a.services.some(needsSomeone) ? "high" : undefined}
                onClick={() => {
                  setPicked(v);
                  setSearch("");
                }}
              >
                <span className={c.label}>{t("services.view_" + v)}</span>
                <Tick className={counts[v] === 0 ? `${c.big} ${c.zero}` : c.big} value={counts[v]} />
              </button>
            ))}
          </div>
          <div className={s.tools}>
            <TextField label={t("services.search")} value={search} onChange={setSearch} placeholder={t("services.search_hint")} spellCheck={false} type="search" />
          </div>
          <p className={p.note}>{t(operator ? "services.note_operator" : "services.note_reader")}</p>
          {rows.length === 0 ? (
            <p className={p.note}>{t(searching ? "services.none" : "services.empty")}</p>
          ) : (
            <ul className={s.list} aria-label={t("services.list")}>
              {visible.map((r) => {
                const name = serviceName(r.unit);
                const busy = watch.isPending && watch.variables?.unit === r.unit;
                return (
                  <li key={r.unit} className={s.row} data-state={needsSomeone(r) ? "failed" : undefined} data-unit={r.unit}>
                    <span className={s.what}>
                      <span className={s.name}>{name}</span>
                      <span className={s.facts}>{facts(r, t, now)}</span>
                    </span>
                    <span className={s.side}>
                      {r.reported && r.state === "failed" && <Mark tone={r.watched ? "high" : "plain"}>{t("services.failed")}</Mark>}
                      {r.scheduled && <Mark>{t("services.scheduled")}</Mark>}
                      {r.incident !== undefined && <Link to={`/incidents/${r.incident}`}>{t("services.incident")}</Link>}
                      <label className={s.toggle}>
                        <input
                          type="checkbox"
                          className={sw.switch}
                          checked={r.watched}
                          disabled={!operator || watch.isPending}
                          aria-busy={busy}
                          aria-label={t("services.monitor_aria", { name })}
                          onChange={(e) => {
                            setPicked(view); // the view stays where the person is, though what needs someone changed
                            watch.mutate({ unit: r.unit, watched: e.target.checked });
                          }}
                        />
                      </label>
                    </span>
                  </li>
                );
              })}
            </ul>
          )}
          {rows.length > FOLD && (
            <p className={s.fold}>
              <button type="button" className={f.secondary} onClick={() => setAll(!all)}>
                {all ? t("services.show_less") : t("services.show_all", { count: rows.length })}
              </button>
            </p>
          )}
        </>
      )}
      {watch.isError && (
        <p className={f.error} role="alert">
          {watch.error instanceof ApiError ? watch.error.message : t("services.error")}
        </p>
      )}
    </section>
  );
}

// StopMonitoring is the incident page's way out for a failed service or scheduled task (FR-015):
// one confirmation that says what will happen, then the same choice as the host's switch.
export function StopMonitoring({ host, unit, task }: { host: string; unit: string; task: boolean }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const watch = useWatch(host);
  const name = serviceName(unit);
  if (watch.isSuccess) {
    return (
      <p role="status" className={p.note}>
        {t("services.stopped", { name, host })}
      </p>
    );
  }
  return (
    <>
      <button type="button" className={f.secondary} onClick={() => setOpen(true)}>
        {t(task ? "services.stop_task" : "services.stop")}
      </button>
      <Confirm
        open={open}
        title={t("services.stop_title", { name })}
        body={t("services.stop_body", { name, host })}
        action={t("services.stop_action")}
        busy={watch.isPending}
        error={watch.isError ? (watch.error instanceof ApiError ? watch.error.message : t("services.error")) : null}
        onConfirm={() => watch.mutate({ unit, watched: false }, { onSuccess: () => setOpen(false) })}
        onCancel={() => setOpen(false)}
      />
    </>
  );
}
