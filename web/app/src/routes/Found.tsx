// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Fragment, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import { ApiError, get, patch, post } from "../api/client";
import { serverNow } from "../api/clock";
import g from "../components/Glide.module.css";
import { Icon } from "../components/Icon";
import { Mark } from "../components/Mark";
import { SettingsFrame } from "../components/SettingsFrame";
import { Tick } from "../components/Tick";
import { ago, formatTime, useTimeZone } from "../components/Time";
import { useGlide } from "../components/useGlide";
import { TextField } from "../forms/fields";
import f from "./Form.module.css";
import c from "./Found.module.css";
import { FoundDetails } from "./FoundDetails";
import {
  absent,
  adoptSummary,
  asView,
  canAdd,
  displayName,
  grouped,
  inView,
  isExposed,
  isNew,
  matching,
  percent,
  portsShort,
  sharedZone,
  shortVendor,
  viewCounts,
  views,
  type Adopted,
  type Device,
  type DeviceState,
  type DiscoveryStatus,
  type View,
} from "./discovery-data";

// Found is the list of what discovery's scans answered from (spec 065, redesigned by spec 077). It
// opens on the devices nobody decided about; a row of counters is the list's views. Devices are
// grouped by kind, two lines each, with one action in the row and the rest in the details.
export default function Found() {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const qc = useQueryClient();
  const [params, setParams] = useSearchParams();
  const view = asView(params.get("view"));
  const [query, setQuery] = useState(params.get("q") ?? ""); // the network map links here with ?q=<address>
  const [picked, setPicked] = useState<Set<number>>(new Set());
  const [opened, setOpened] = useState<number | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<ReturnType<typeof adoptSummary> | null>(null);
  const viewsGlide = useGlide<HTMLDivElement>({ items: "button", current: '[aria-pressed="true"]' });
  const listRef = useRef<HTMLDivElement>(null); // takes the focus when the row acted on leaves the view
  const list = useQuery({
    queryKey: ["discovery-devices", "all"],
    queryFn: () => get<{ devices: Device[] }>("/discovery/devices?show=all"),
    refetchInterval: 15000,
  });
  const status = useQuery({
    queryKey: ["discovery-status"],
    queryFn: () => get<DiscoveryStatus>("/discovery/status"),
    refetchInterval: (q) => (q.state.data?.running ? 2000 : 15000),
  });
  const all = useMemo(() => list.data?.devices ?? [], [list.data]);
  const counts = useMemo(() => viewCounts(all), [all]);
  const zone = useMemo(() => sharedZone(all), [all]);
  // A search looks through every device, whatever the view; otherwise the view filters.
  const rows = query.trim() ? matching(all, query) : all.filter((d) => inView(d, view));
  const groups = grouped(rows);
  const chosen = rows.filter((d) => picked.has(d.id));
  const exposedNames = [...new Set(all.filter((d) => inView(d, "exposed")).flatMap((d) => d.exposed ?? []))];
  const now = serverNow();

  const choose = (v: View) => {
    setPicked(new Set());
    setOpened(null);
    setQuery("");
    setParams(v === "review" ? {} : { view: v }, { replace: false });
  };
  const run = async (work: () => Promise<void>, refocus = false) => {
    setBusy(true);
    setError(null);
    try {
      await work();
      if (refocus) listRef.current?.focus();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };
  // Refetch the list alone, never a prefix (spec 006, FR-010).
  const refresh = async () => {
    await qc.refetchQueries({ queryKey: ["discovery-devices", "all"], exact: true });
  };
  const adopt = (devices: Device[]) =>
    run(async () => {
      const ids = devices.filter(canAdd).map((d) => d.id);
      if (ids.length === 0) return;
      const r = await post<{ results: Adopted[] }>("/discovery/devices/hosts", { ids });
      setResult(adoptSummary(r.results));
      setPicked(new Set());
      setOpened(null);
      await refresh();
      void qc.invalidateQueries({ queryKey: ["hosts"] });
    }, true);
  // A decision is for devices nobody monitors: a host is not "known" or "ignored".
  const mark = (devices: Device[], state: DeviceState) =>
    run(async () => {
      setResult(null);
      await Promise.all(devices.filter((d) => !d.host).map((d) => patch(`/discovery/devices/${d.id}`, { state })));
      setPicked(new Set());
      setOpened(null);
      await refresh();
    }, true);
  const toggle = (id: number) =>
    setPicked((p) => {
      const next = new Set(p);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  // Opening a device (spec 066, issue #125) takes the *new* highlight off it.
  const toggleDetails = (d: Device) =>
    run(async () => {
      if (opened === d.id) {
        setOpened(null);
        return;
      }
      setOpened(d.id);
      if (isNew(d)) {
        await patch(`/discovery/devices/${d.id}`, { seen: true });
        await refresh();
      }
    });
  const allPicked = rows.length > 0 && rows.every((d) => picked.has(d.id));
  const context = (v: View): string => {
    if (v === "exposed") return counts.exposed > 0 ? exposedNames.join(", ") : t("found.ctx_exposed_none");
    return t("found.ctx_" + v);
  };

  return (
    <SettingsFrame
      title={t("found.title")}
      description={t("found.explain")}
      parent={{ to: "/settings/discovery", label: t("settings.area.discovery.title") }}
      wide
      actions={
        <>
          <Link to="/network-map" className={f.secondary}>
            {t("found.map")}
          </Link>
          <Link to="/settings/discovery" className={f.secondary}>
            {t("found.ranges")}
          </Link>
        </>
      }
    >
      <div className={c.counters} role="group" aria-label={t("found.views")} ref={viewsGlide.box}>
        <span ref={viewsGlide.mark} className={`${g.mark} ${c.counterMark}`} aria-hidden="true" />
        {views.map((v) => (
          <button
            key={v}
            type="button"
            aria-pressed={!query.trim() && view === v}
            className={c.counter}
            data-alert={v === "exposed" && counts.exposed > 0 ? "" : undefined}
            onClick={() => choose(v)}
          >
            <span className={c.label}>{t("found.view_" + v)}</span>
            <Tick className={counts[v] === 0 ? `${c.big} ${c.zero}` : c.big} value={counts[v]} />
            <span className={c.context} title={context(v)}>
              {context(v)}
            </span>
          </button>
        ))}
      </div>

      <div className={c.tools}>
        <div className={c.grow}>
          <TextField label={t("found.search")} value={query} onChange={setQuery} placeholder={t("found.search_hint")} spellCheck={false} />
        </div>
        {rows.length > 0 && (
          <button type="button" className={`${c.textButton} ${c.pickAll}`} onClick={() => setPicked(allPicked ? new Set() : new Set(rows.map((d) => d.id)))}>
            {allPicked ? t("found.clear_selection") : t("found.select_all")}
          </button>
        )}
        {status.data?.running && (
          <p className={c.scanning} role="status">
            {t("discovery.scanning", { name: status.data.running.name, percent: percent(status.data.running), done: status.data.running.done, total: status.data.running.total })}
          </p>
        )}
      </div>

      {chosen.length > 0 && (
        <div className={c.bar} role="group" aria-label={t("found.bulk")}>
          <strong>{t("found.selected", { count: chosen.length })}</strong>
          <button type="button" className={f.primary} aria-busy={busy} disabled={busy || !chosen.some(canAdd)} onClick={() => void adopt(chosen)}>
            {t("found.add_selected")}
          </button>
          <button type="button" className={f.secondary} aria-busy={busy} disabled={busy || !chosen.some(canAdd)} onClick={() => void mark(chosen, "known")}>
            {t("found.mark_known")}
          </button>
          <button type="button" className={f.secondary} aria-busy={busy} disabled={busy || !chosen.some(canAdd)} onClick={() => void mark(chosen, "ignored")}>
            {t("found.ignore")}
          </button>
          <button type="button" className={c.textButton} onClick={() => setPicked(new Set())}>
            {t("found.clear_selection")}
          </button>
        </div>
      )}
      {error && (
        <p className={f.error} role="alert">
          {error}
        </p>
      )}
      {result && (
        <div className={`${f.ok} ${c.result}`} role="status">
          {result.made.length > 0 && (
            <>
              <strong>{t("found.made", { count: result.made.length })}</strong>
              <ul>
                {result.made.map((m) => (
                  <li key={m.id}>
                    <Link to={`/hosts/${encodeURIComponent(m.host)}`}>{m.host}</Link>
                  </li>
                ))}
              </ul>
            </>
          )}
          {result.failed.length > 0 && <strong className={f.error}>{t("found.failed", { count: result.failed.length })}</strong>}
          {result.failed.map((x) => (
            <span key={x.id}>{t("found.failed_" + x.error, { defaultValue: t("found.failed_generic") })}</span>
          ))}
        </div>
      )}

      {list.isPending ? (
        <p className={f.hint} role="status">
          {t("common.loading")}
        </p>
      ) : list.isError && !list.data ? (
        <p className={f.error} role="alert">
          {t("common.load_failed")}
        </p>
      ) : all.length === 0 ? (
        <p className={f.hint}>{t("found.none")}</p>
      ) : rows.length === 0 ? (
        <p className={c.empty}>{query.trim() ? t("found.none_matching") : t("found.empty_" + view)}</p>
      ) : (
        <div className={c.wrap} role="region" aria-label={t("found.title")} ref={listRef} tabIndex={-1}>
          <table className={c.table}>
            <colgroup>
              <col className={c.colCheck} />
              <col />
              <col className={c.colKind} />
              <col className={c.colPorts} />
              <col className={c.colSeen} />
              <col className={c.colActions} />
            </colgroup>
            <thead>
              <tr>
                <th scope="col">
                  <label className={c.pick}>
                    <input
                      type="checkbox"
                      aria-label={t("found.select_all")}
                      checked={allPicked}
                      onChange={() => setPicked(allPicked ? new Set() : new Set(rows.map((d) => d.id)))}
                    />
                  </label>
                </th>
                <th scope="col">{t("found.col_device")}</th>
                <th scope="col">{t("found.col_kind")}</th>
                <th scope="col">{t("found.col_ports")}</th>
                <th scope="col">{t("found.col_seen")}</th>
                <th scope="col">
                  <span className={c.sr}>{t("found.col_actions")}</span>
                </th>
              </tr>
            </thead>
            {groups.map((g) => (
              <tbody key={g.kind}>
                <tr className={c.group}>
                  <th colSpan={6} scope="rowgroup">
                    {t("found.group_" + g.kind)} <span className={c.count}>{g.devices.length}</span>
                  </th>
                </tr>
                {g.devices.map((d) => {
                  const name = displayName(d, zone);
                  const vendor = shortVendor(d.vendor);
                  const gone = absent(d, now);
                  const { shown, more } = portsShort(d.ports);
                  const open = opened === d.id;
                  return (
                    <Fragment key={d.id}>
                      <tr
                        className={c.row}
                        data-new={isNew(d) ? "" : undefined}
                        data-exposed={isExposed(d) ? "" : undefined}
                        data-absent={gone ? "" : undefined}
                        data-open={open ? "" : undefined}
                      >
                        <td className={c.cellCheck}>
                          <label className={c.pick}>
                            <input type="checkbox" aria-label={t("found.select", { address: d.address })} checked={picked.has(d.id)} onChange={() => toggle(d.id)} />
                          </label>
                        </td>
                        <td className={c.cellDevice}>
                          <span className={c.line1}>
                            <button
                              type="button"
                              className={c.name}
                              aria-expanded={open}
                              aria-label={`${name || t("found.no_name")}, ${d.address}`}
                              onClick={() => void toggleDetails(d)}
                              title={d.names.join("\n") || undefined}
                            >
                              {name || <span className={c.noName}>{t("found.no_name")}</span>}
                            </button>
                            {isNew(d) && (
                              <Mark title={t("found.new_hint")}>
                                {t("found.badge_new")}
                              </Mark>
                            )}
                            {isExposed(d) && (
                              <Mark tone="medium" upper title={t("found.exposed_explain")}>
                                {`${t("found.badge_exposed")} · ${(d.exposed ?? []).join(", ")}`}
                              </Mark>
                            )}
                          </span>
                          <span className={c.meta}>
                            <span>{d.address}</span>
                            {d.mac && <span className={c.mac}>{d.mac}</span>}
                            {vendor && <span title={d.vendor}>{vendor}</span>}
                          </span>
                        </td>
                        <td className={c.cellKind}>
                          {d.os && <span className={c.sub}>{t("found.os_short_" + d.os)}</span>}
                        </td>
                        <td className={c.cellPorts}>
                          {shown.length > 0 ? (
                            <span className={c.ports} title={d.ports.join(", ")}>
                              {shown.join(" ")}
                              {more > 0 && <span className={c.more}> +{more}</span>}
                            </span>
                          ) : (
                            <span className={c.none}>—</span>
                          )}
                        </td>
                        <td className={c.cellSeen}>
                          <time dateTime={d.last_seen} title={formatTime(d.last_seen, i18n.language, tz)} className={c.line1}>
                            {gone ? t("found.gone", { ago: ago(d.last_seen, now, i18n.language) }) : ago(d.last_seen, now, i18n.language)}
                          </time>
                          <span className={c.sub}>{t("found.since", { day: dayOf(d.first_seen, i18n.language, tz) })}</span>
                        </td>
                        <td className={c.cellActions}>
                          <span className={c.actions}>
                            {d.host ? (
                              <Link to={`/hosts/${encodeURIComponent(d.host)}`} className={c.act}>
                                {t("found.open_host")}
                              </Link>
                            ) : d.state === "ignored" ? (
                              <button type="button" className={c.act} aria-busy={busy} disabled={busy} onClick={() => void mark([d], "")}>
                                {t("found.restore")}
                              </button>
                            ) : (
                              <button type="button" className={c.act} aria-busy={busy} disabled={busy} onClick={() => void adopt([d])}>
                                {t("found.monitor")}
                              </button>
                            )}
                            <button
                              type="button"
                              className={c.toggle}
                              aria-expanded={open}
                              aria-label={t(open ? "found.details_hide" : "found.details_of", { name: name || d.address })}
                              title={t(open ? "found.details_hide" : "found.details")}
                              onClick={() => void toggleDetails(d)}
                            >
                              <Icon name="more" size={16} />
                            </button>
                          </span>
                        </td>
                      </tr>
                      {open && (
                        <tr className={c.detailsRow}>
                          <td colSpan={6}>
                            <div data-motion="grow">
                              <div>
                                <FoundDetails key={d.id} device={d} busy={busy} onChanged={refresh} onAdopt={() => void adopt([d])} onMark={(s) => void mark([d], s)} />
                              </div>
                            </div>
                          </td>
                        </tr>
                      )}
                    </Fragment>
                  );
                })}
              </tbody>
            ))}
          </table>
        </div>
      )}
    </SettingsFrame>
  );
}

// dayOf is a day without the year, "20/11", for "since" under a relative time.
function dayOf(iso: string, lang: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(lang, { day: "2-digit", month: "2-digit", timeZone }).format(new Date(iso));
}
