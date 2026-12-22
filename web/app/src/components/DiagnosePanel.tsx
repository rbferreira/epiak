// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, get, post } from "../api/client";
import { finished, readiness, runnable, validUnit, type AgentView, type DiagnosticName } from "./diagnose-data";
import s from "./DiagnosePanel.module.css";

interface Run {
  id: number;
  state: string;
  exit_code: number | null;
  output: string;
}

// DiagnosePanel runs one of the agent's shipped, read-only diagnostics (spec 045) from an
// incident's page: disk usage, a service's status, the last log lines of a unit, the busiest
// processes. The output shows here and joins the incident's timeline.
export function DiagnosePanel({ host, incident }: { host: string; incident: number }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const enc = encodeURIComponent(host);
  const agent = useQuery({
    queryKey: ["host", host, "agent"],
    queryFn: () => get<AgentView>(`/hosts/${enc}/agent`),
    retry: (n, e) => !(e instanceof ApiError && e.status === 404) && n < 1,
  });
  const [name, setName] = useState<DiagnosticName>("disk");
  const [unit, setUnit] = useState("");
  const badUnit = useId();
  const [runId, setRunId] = useState<number | null>(null);
  const offered = runnable(agent.data);
  const chosen = offered.find((d) => d.name === name) ?? offered[0];
  const status = readiness(agent.isError ? null : agent.data);

  const run = useMutation({
    mutationFn: (d: { name: string; unit: boolean }) =>
      post<Run>(`/hosts/${enc}/diagnostics/${encodeURIComponent(d.name)}/run`, {
        ...(d.unit ? { param: unit.trim() } : {}),
        incident,
      }),
    onSuccess: (r) => setRunId(r.id),
  });
  const result = useQuery({
    queryKey: ["run", runId],
    queryFn: () => get<Run>(`/action-runs/${runId}`),
    enabled: runId !== null,
    refetchInterval: (q) => (finished(q.state.data?.state) ? false : 1000),
  });
  const ended = finished(result.data?.state);
  useEffect(() => {
    if (ended) void qc.invalidateQueries({ queryKey: ["incident", String(incident)] });
  }, [ended, incident, qc]);

  if (agent.isPending) return null;
  // A poll that fails is not "still running": Run is free again, and the failure is said.
  const waiting = run.isPending || (runId !== null && !ended && !result.isError);
  const needsUnit = chosen?.unit === true;
  const unitWrong = needsUnit && unit.trim() !== "" && !validUnit(unit.trim());
  return (
    <section className={s.panel} aria-labelledby="diagnose">
      <div className={s.head}>
        <h2 id="diagnose">{t("diagnose.title")}</h2>
        <span className={s.hint}>{t("diagnose.read_only")}</span>
      </div>
      <div className={s.body}>
        {status !== "ready" || !chosen ? (
          <p className={s.calm}>{t("diagnose.unavailable." + (status === "ready" ? "unsupported" : status))}</p>
        ) : (
          <div className={s.controls}>
            <label>
              {t("diagnose.what")}
              <select value={chosen.name} onChange={(e) => setName(e.target.value as DiagnosticName)}>
                {offered.map((d) => (
                  <option key={d.name} value={d.name}>
                    {t("diagnose.kind." + d.name)}
                  </option>
                ))}
              </select>
            </label>
            {needsUnit && (
              <label>
                {t("diagnose.unit")}
                <input value={unit} onChange={(e) => setUnit(e.target.value)} aria-invalid={unitWrong || undefined} aria-describedby={unitWrong ? badUnit : undefined} placeholder={t("diagnose.unit_placeholder")} spellCheck={false} autoCapitalize="off" />
              </label>
            )}
            <button type="button" className={s.run} aria-busy={waiting} disabled={waiting || (needsUnit && !validUnit(unit.trim()))} onClick={() => run.mutate(chosen)}>
              {t("diagnose.run")}
            </button>
          </div>
        )}
        {unitWrong && (
          <p id={badUnit} className={s.error} role="alert">
            {t("diagnose.bad_unit")}
          </p>
        )}
        {run.error && (
          <p className={s.error} role="alert">
            {(run.error as Error).message}
          </p>
        )}
        {result.isError && (
          <p className={s.error} role="alert">
            {(result.error as Error).message}
          </p>
        )}
        {waiting && !result.data && (
          <p className={s.calm} role="status">
            {t("common.loading")}
          </p>
        )}
        {result.data && (
          <div className={s.result} role="status">
            <p>{t("run." + result.data.state)}</p>
            {result.data.output && <pre>{result.data.output}</pre>}
          </div>
        )}
      </div>
    </section>
  );
}
