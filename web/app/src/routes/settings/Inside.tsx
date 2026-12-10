// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { get } from "../../api/client";
import { Chart } from "../../charts/Chart";
import { format } from "../../charts/query";
import { Meter } from "../../components/Meter";
import { RangePicker, type Range } from "../../components/RangePicker";
import { SettingsFrame } from "../../components/SettingsFrame";
import s from "./Inside.module.css";
import { meterOf, windowOf, type Inside as InsideData, type Measure } from "./insideModel";

// Inside is Epiak's own state against the budget of ADR-0011 (spec 018): each figure now, its
// limit, and its history. Everything comes from GET /status/inside and the stored series.
export default function Inside() {
  const { t } = useTranslation();
  const [range, setRange] = useState<Range>({ preset: "1d" });
  const q = useQuery({ queryKey: ["inside"], queryFn: () => get<InsideData>("/status/inside"), refetchInterval: 60_000 });
  const d = q.data;
  return (
    <SettingsFrame area="inside" description={t("inside.lead")} wide>
      {d && (
        <p className={s.note}>
          {t("inside.profile." + d.profile)}
          {d.profile_assumed ? " " + t("inside.assumed") : ""} {t("inside.change")}
        </p>
      )}
      <div className={s.toolbar} role="group" aria-label={t("inside.range")}>
        <RangePicker value={range} onChange={setRange} />
      </div>
      {q.isError && <p role="alert">{(q.error as Error).message}</p>}
      {q.isPending && <p role="status" data-motion="wait">{t("common.loading")}</p>}
      <div className={s.list}>
        {d?.measures.map((m) => (
          <MeasureCard key={m.id} m={m} range={range} />
        ))}
      </div>
    </SettingsFrame>
  );
}

function MeasureCard({ m, range }: { m: Measure; range: Range }) {
  const { t, i18n } = useTranslation();
  const lang = i18n.language;
  const name = t("inside.measure." + m.id + ".title");
  const meter = meterOf(m);
  const win = windowOf(range, Date.now());
  const valueText = format(m.value, m.unit, lang);
  return (
    <article className={s.measure} aria-label={name}>
      <div className={s.top}>
        <h2 className={s.name}>{name}</h2>
        <span className={s.value} data-over={m.over ? "true" : "false"}>
          {valueText}
        </span>
      </div>
      {meter && m.budget !== null ? (
        <>
          <Meter fill={meter.fill} tick={meter.tick} over={meter.over} label={name} valueText={valueText} />
          <span className={s.budget}>
            {t("inside.budget", { value: format(m.budget, m.unit, lang) })} · {t("inside.basis." + (m.basis ?? "derived"))}
            {m.over && <b className={s.state}> · {t("inside.over")}</b>}
          </span>
        </>
      ) : (
        <span className={s.budget}>{t("inside.no_budget")}</span>
      )}
      <p className={s.hint}>{t("inside.measure." + m.id + ".hint")}</p>
      <Chart title={t("inside.history", { name })} queries={[{ expr: m.query, label: "inside.measure." + m.id + ".series" }]} unit={m.unit} periodS={win.periodS} range={win.range} limit={m.budget ?? undefined} height={160} />
    </article>
  );
}
