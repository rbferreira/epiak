// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Fragment, useEffect, useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, del, get, patch, post, put } from "../../api/client";
import { Empty } from "../../components/Empty";
import { SettingsFrame } from "../../components/SettingsFrame";
import { LoadFailed } from "../../components/LoadFailed";
import { useDebounced } from "../../components/useDebounced";
import { dayTime, stamp, useTimeZone } from "../../components/Time";
import { useNow } from "../../components/useNow";
import { When } from "../../components/When";
import { ChoiceRow, ChoiceRows } from "../../forms/ChoiceRow";
import { Confirm } from "../../forms/Confirm";
import { Conflict } from "../../forms/Conflict";
import { DurationField, formatDuration, Select, TextField } from "../../forms/fields";
import { SaveBar } from "../../forms/SaveBar";
import { useForm } from "../../forms/useForm";
import { useUnsaved } from "../../forms/useUnsaved";
import s from "../../forms/Forms.module.css";
import f from "../Form.module.css";
import {
  isBusy,
  parsePorts,
  percent,
  portsText,
  runningOn,
  scanErrorCode,
  scanFromBody,
  scanFromChoice,
  type DiscoveryAgent,
  type DiscoveryRange,
  type DiscoverySettings,
  type DiscoveryStatus,
} from "../discovery-data";
import { DiscoveryExclusions } from "./DiscoveryExclusions";
import { DiscoveryRules } from "./DiscoveryRules";
import { RowMenu } from "./ListParts";
import c from "./Lists.module.css";

interface Estimate {
  cidr: string;
  addresses: number;
  ports: number;
  seconds: number;
}

const message = (e: unknown, fallback: string) => (e instanceof ApiError ? e.message : fallback);

// Discovery is Settings › Discovery (spec 065, ADR-0018): the pace, ports and identification share
// one sticky SaveBar; ranges and rules are lists whose items edit below their row.
export default function Discovery() {
  const { t } = useTranslation();
  const settings = useQuery({ queryKey: ["discovery-settings"], queryFn: () => get<DiscoverySettings>("/settings/discovery") });
  const ranges = useQuery({ queryKey: ["discovery-ranges"], queryFn: () => get<{ ranges: DiscoveryRange[] }>("/discovery/ranges") });
  const status = useQuery({
    queryKey: ["discovery-status"],
    queryFn: () => get<DiscoveryStatus>("/discovery/status"),
    refetchInterval: (q) => (q.state.data && (q.state.data.running || q.state.data.queue.length > 0 || (q.state.data.agents?.length ?? 0) > 0) ? 2000 : 15000),
  });
  const [adding, setAdding] = useState(false);
  const [menu, setMenu] = useState<number | null>(null);
  const rangeList = ranges.data?.ranges ?? [];
  return (
    <SettingsFrame
      area="discovery"
      actions={
        <Link to="/discovery" className={f.secondary}>
          {t("discovery.open_found")}
        </Link>
      }
    >
      {settings.data && <DiscoverySettingsForm saved={settings.data} />}
      <div className={f.sections}>
        <section className={f.section} aria-labelledby="discovery-ranges">
          <div className={f.about}>
            <h2 id="discovery-ranges">{t("discovery.ranges_title")}</h2>
            <p>{t("discovery.ranges_explain")}</p>
          </div>
          <div className={f.form}>
            <ScanStatus status={status.data} />
            <LoadFailed query={ranges} />
            {ranges.isSuccess && rangeList.length === 0 && !adding ? (
              <Empty
                action={
                  <button type="button" className={f.secondary} onClick={() => setAdding(true)}>
                    {t("discovery.add_range")}
                  </button>
                }
              >
                {t("discovery.no_ranges")}
              </Empty>
            ) : (
              <>
                {rangeList.length > 0 && (
                  <div className={c.wrap}>
                    <table className={c.table} aria-label={t("discovery.ranges_title")}>
                      <colgroup>
                        <col />
                        <col style={{ width: 132 }} />
                        <col style={{ width: 170 }} />
                      </colgroup>
                      <tbody>
                        {rangeList.map((r) => (
                          <RangeRow
                            key={`${r.id}-${r.version}`}
                            range={r}
                            status={status.data}
                            menuOpen={menu === r.id}
                            onMenu={(o) => setMenu(o ? r.id : null)}
                          />
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
                {adding ? (
                  <RangeForm range={null} onDone={() => setAdding(false)} />
                ) : (
                  <div className={f.buttons}>
                    <button type="button" className={f.secondary} onClick={() => setAdding(true)}>
                      {t("discovery.add_range")}
                    </button>
                  </div>
                )}
              </>
            )}
          </div>
        </section>
        <DiscoveryRules />
        <DiscoveryExclusions />
      </div>
    </SettingsFrame>
  );
}

function ScanStatus({ status }: { status: DiscoveryStatus | undefined }) {
  const { t } = useTranslation();
  const agents = status?.agents ?? [];
  if (!status || (!status.running && status.queue.length === 0 && agents.length === 0)) return null;
  return (
    <div className={f.ok} role="status">
      {status.running && (
        <p>
          {t("discovery.scanning", { name: status.running.name, percent: percent(status.running), done: status.running.done, total: status.running.total })}
        </p>
      )}
      {agents.map((a) => (
        <p key={a.range_id}>
          {t("discovery.scanning_by_agent", { name: a.name, agent: a.agent, percent: percent(a), done: a.done, total: a.total })}
        </p>
      ))}
      {status.queue.length > 0 && (
        <p>{t("discovery.waiting", { names: status.queue.map((q) => (q.agent ? t("discovery.waiting_on_agent", { name: q.name, agent: q.agent }) : q.name)).join(", ") })}</p>
      )}
    </div>
  );
}

interface DiscoveryDraft {
  pace: DiscoverySettings["pace"];
  port_list: DiscoverySettings["port_list"];
  extra: string;
  oui_enabled: boolean;
  passive_enabled: boolean;
  version: number;
}

const toSettingsDraft = (v: DiscoverySettings): DiscoveryDraft => ({
  pace: v.pace,
  port_list: v.port_list,
  extra: portsText(v.extra_ports),
  oui_enabled: v.oui_enabled,
  passive_enabled: v.passive_enabled,
  version: v.version,
});

// DiscoverySettingsForm combines Pace & ports and Identification into one form with one sticky SaveBar.
function DiscoverySettingsForm({ saved }: { saved: DiscoverySettings }) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const now = useNow();
  const qc = useQueryClient();
  const form = useForm(toSettingsDraft(saved), async () => toSettingsDraft(await get<DiscoverySettings>("/settings/discovery")), t("common.network_error"));
  const { dirty, reset } = form;
  useEffect(() => {
    if (!dirty) reset(toSettingsDraft(saved));
  }, [saved, dirty, reset]);
  const leave = useUnsaved(form.dirty);
  const [savedOnce, setSavedOnce] = useState(false);
  const [portsError, setPortsError] = useState<string | null>(null);
  const d = form.draft;
  const oui = saved.oui;
  const rates = { quiet: 20, normal: 50, fast: 100 } as const;
  const waits = { quiet: 2, normal: 1, fast: 1 } as const;
  const parsed = parsePorts(d.extra);
  const ports = (d.port_list === "long" ? 100 : 25) + parsed.ports.length;
  const seconds = Math.ceil((254 * (1 + ports)) / rates[d.pace]);

  const setField = <K extends keyof DiscoveryDraft>(k: K, v: DiscoveryDraft[K]) => {
    setSavedOnce(false);
    form.set(k, v);
  };

  const changes = form.changes({
    pace: t("discovery.field_pace"),
    port_list: t("discovery.field_port_list"),
    extra: t("discovery.field_extra"),
    oui_enabled: t("discovery.field_oui_enabled"),
    passive_enabled: t("discovery.field_passive_enabled"),
  });

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    if (parsed.bad) {
      setPortsError(t("discovery.extra_ports_bad"));
      return;
    }
    setPortsError(null);
    const ok = await form.submit(async (draft) => {
      const out = await put<DiscoverySettings>(
        "/settings/discovery",
        {
          pace: draft.pace,
          port_list: draft.port_list,
          extra_ports: parsed.ports,
          oui_enabled: draft.oui_enabled,
          ...(saved.passive_supported ? { passive_enabled: draft.passive_enabled } : {}),
        },
        { ifMatch: draft.version },
      );
      // The answer becomes the saved settings at once: the form is not dirty any more, and until the
      // refresh lands it would take the old ones for the new.
      qc.setQueryData(["discovery-settings"], out);
      return toSettingsDraft(out);
    });
    if (ok) {
      setSavedOnce(true);
      await qc.invalidateQueries({ queryKey: ["discovery-settings"] });
      await qc.invalidateQueries({ queryKey: ["discovery-estimate"] });
    }
  };

  const discard = () => {
    setSavedOnce(false);
    setPortsError(null);
    form.revert();
  };

  return (
    <form onSubmit={save} aria-label={t("settings.area.discovery.title")}>
      {form.conflict && <Conflict mine={d} theirs={form.conflict} label={(k) => t("discovery.field_" + k)} onReload={form.takeTheirs} onOverwrite={form.keepMine} />}
      <fieldset className={f.sections} disabled={form.saving}>
        <section className={f.section} aria-labelledby="discovery-pace">
          <div className={f.about}>
            <h2 id="discovery-pace">{t("discovery.pace_title")}</h2>
            <p>{t("discovery.pace_explain")}</p>
          </div>
          <div className={`${f.form} ${f.box}`}>
            <Select
              label={t("discovery.field_pace")}
              hint={t("discovery.pace_hint", { duration: formatDuration(seconds) })}
              value={d.pace}
              onChange={(v) => setField("pace", v as DiscoverySettings["pace"])}
              error={form.errors.pace}
              options={(["quiet", "normal", "fast"] as const).map((p) => ({ value: p, label: t("discovery.pace_" + p, { rate: rates[p], wait: waits[p] }) }))}
            />
            <Select
              label={t("discovery.field_port_list")}
              value={d.port_list}
              onChange={(v) => setField("port_list", v as DiscoverySettings["port_list"])}
              error={form.errors.port_list}
              options={(["short", "long"] as const).map((p) => ({ value: p, label: t("discovery.list_" + p) }))}
            />
            <TextField
              label={t("discovery.field_extra")}
              hint={t("discovery.extra_hint")}
              example="2222, 8888"
              value={d.extra}
              onChange={(v) => setField("extra", v)}
              error={portsError ?? form.errors.extra_ports}
              spellCheck={false}
            />
          </div>
        </section>

        <section className={f.section} aria-labelledby="discovery-identify">
          <div className={f.about}>
            <h2 id="discovery-identify">{t("discovery.identify_title")}</h2>
            <p>{t("discovery.identify_explain")}</p>
          </div>
          <div className={`${f.form} ${f.box}`}>
            <ChoiceRows>
              <ChoiceRow label={t("discovery.field_oui_enabled")} hint={t("discovery.oui_hint")} checked={d.oui_enabled} onChange={(v) => setField("oui_enabled", v)} />
              {saved.passive_supported && (
                <ChoiceRow label={t("discovery.field_passive_enabled")} hint={t("discovery.passive_hint")} checked={d.passive_enabled} onChange={(v) => setField("passive_enabled", v)} />
              )}
            </ChoiceRows>
            {saved.oui_enabled && (
              <>
                <p className={f.hint} role="status" title={oui.updated_at ? stamp(oui.updated_at, i18n.language, tz) : undefined}>
                  {oui.updated_at
                    ? t("discovery.oui_ok", { when: dayTime(oui.updated_at, i18n.language, tz, now), count: oui.entries })
                    : t("discovery.oui_none")}
                </p>
                {oui.error && (
                  <p className={f.error} role="alert" title={oui.error_at ? stamp(oui.error_at, i18n.language, tz) : undefined}>
                    {t("discovery.oui_failed", { when: oui.error_at ? dayTime(oui.error_at, i18n.language, tz, now) : "", error: oui.error })}
                  </p>
                )}
              </>
            )}
            {!saved.passive_supported && (
              <p className={f.hint}>
                {t("discovery.field_passive_enabled")}: {t("discovery.passive_unsupported")}
              </p>
            )}
          </div>
        </section>
      </fieldset>
      {form.formError && (
        <p className={f.error} role="alert">
          {form.formError}
        </p>
      )}
      <SaveBar dirty={form.dirty} saving={form.saving} saved={savedOnce} changes={changes} onDiscard={discard} />
      {leave}
    </form>
  );
}

// RangeRow is one registered range: name (sans 600) over one muted mono line of facts, last scan at
// the right through When, "Scan now" as the row's action and Edit behind the toggle.
function RangeRow({
  range: r,
  status,
  menuOpen,
  onMenu,
}: {
  range: DiscoveryRange;
  status: DiscoveryStatus | undefined;
  menuOpen: boolean;
  onMenu: (open: boolean) => void;
}) {
  const { t, i18n } = useTranslation();
  // What an agent could not do comes as a code ("@scan_outside_segment"); the server's own errors are text.
  const scanErrorText = (error: string) => {
    const coded = scanErrorCode(error);
    return coded ? t("discovery.err_" + coded.code, { defaultValue: error, reason: coded.param }) : error;
  };
  const tz = useTimeZone();
  const now = useNow();
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const running = runningOn(status, r.id) !== undefined;
  const queued = isBusy(status, r.id) && !running;
  const byAgent = r.scan_from === "agent";
  const scan = async () => {
    setError(null);
    try {
      // An agent that is away cannot take the scan: it is skipped and shown on the range, not queued.
      const answer = await post<{ queued: boolean; skipped?: string }>(`/discovery/ranges/${r.id}/scan`);
      await qc.invalidateQueries({ queryKey: ["discovery-status"] });
      if (answer?.skipped) {
        setError(t("discovery.skipped_" + answer.skipped, { agent: r.agent ?? "" }));
        await qc.invalidateQueries({ queryKey: ["discovery-ranges"] });
      }
    } catch (e) {
      setError(message(e, t("common.network_error")));
    }
  };

  const scannedBy = byAgent ? (r.agent ? t("discovery.scanned_by_agent", { agent: r.agent }) : t("discovery.scanned_by_nobody")) : t("discovery.scanned_by_server");
  const summary = !r.last_scan_error
    ? r.last_scan_at
      ? t("discovery.last_scan_summary", { found: r.last_scan_found ?? 0, duration: formatDuration(r.last_scan_s ?? 0) })
      : t("discovery.never_scanned")
    : null;
  const schedule = r.schedule_enabled ? t("discovery.every", { interval: formatDuration(r.interval_s) }) : t("discovery.schedule_off");
  const addresses = [t("discovery.addresses", { count: r.addresses }), r.excluded ? t("discovery.never_scanned_count", { count: r.excluded }) : ""].filter(Boolean).join(", ");
  const facts = [r.cidr, addresses, scannedBy, summary, schedule].filter(Boolean).join(" · ");
  const items = open ? [] : [{ label: t("checkform.edit"), onClick: () => setOpen(true) }];

  return (
    <Fragment>
      <tr className={c.row}>
        <td className={c.cellMain}>
          <span className={c.line1}>
            <span className={c.name}>{r.name}</span>
          </span>
          <span className={`${c.sub} ${c.subWrap}`} title={facts}>
            {facts}
          </span>
          {r.last_skip_reason && r.last_skip_at && (!r.last_scan_at || r.last_skip_at > r.last_scan_at) && (
            <span className={f.error} title={stamp(r.last_skip_at, i18n.language, tz)}>
              {t("discovery.skipped_at", { when: dayTime(r.last_skip_at, i18n.language, tz, now), reason: t("discovery.skipped_" + r.last_skip_reason, { agent: r.agent ?? "" }) })}
            </span>
          )}
          {r.last_scan_error && <span className={f.error}>{t("discovery.scan_failed", { error: scanErrorText(r.last_scan_error) })}</span>}
          {error && (
            <span className={f.error} role="alert">
              {error}
            </span>
          )}
        </td>
        <td className={`${c.cellFact} ${c.right}`}>
          {r.last_scan_at ? <When at={r.last_scan_at} now={now} since /> : <span className={c.muted}>—</span>}
        </td>
        <td className={c.cellActions}>
          {!open && (
            <span className={c.actions}>
              <button type="button" className={f.secondary} onClick={() => void scan()} disabled={running || queued}>
                {running ? t("discovery.scanning_short") : queued ? t("discovery.queued") : t("discovery.scan_now")}
              </button>
              <RowMenu name={r.name} items={items} open={menuOpen} onOpen={onMenu} />
            </span>
          )}
        </td>
      </tr>
      {open && (
        <tr className={c.formRow}>
          <td colSpan={3}>
            <div data-motion="grow">
              <div>
                <RangeForm range={r} onDone={() => setOpen(false)} />
              </div>
            </div>
          </td>
        </tr>
      )}
    </Fragment>
  );
}

// useEstimate asks how long one scan of what is typed takes, once the typing pauses.
function useEstimate(cidr: string) {
  const typed = useDebounced(cidr.trim(), 400);
  return useQuery({
    queryKey: ["discovery-estimate", typed],
    enabled: typed !== "",
    retry: false,
    queryFn: () => get<Estimate>(`/discovery/estimate?cidr=${encodeURIComponent(typed)}`),
  });
}

interface RangeDraft {
  name: string;
  cidr: string;
  schedule_enabled: boolean;
  interval_s: number;
  scan: string; // "server", or "agent:<host>" (spec 070)
  version: number;
}

// useAgents asks which agents could scan what is typed: the ones whose host has an address inside it.
function useAgents(cidr: string) {
  const typed = useDebounced(cidr.trim(), 400);
  return useQuery({
    queryKey: ["discovery-agents", typed],
    enabled: typed !== "",
    retry: false,
    queryFn: () => get<{ agents: DiscoveryAgent[] }>(`/discovery/agents?cidr=${encodeURIComponent(typed)}`),
  });
}

// ScanFrom is who scans the range (spec 070): the server, or an agent whose host has an address inside
// the range. An agent too old to know the job is not offered, and the field says why. A range whose
// agent has gone keeps its choice shown, so it is not silently handed back to the server.
function ScanFrom({ draft, offered, onChange, error }: { draft: RangeDraft; offered: DiscoveryAgent[]; onChange: (v: string) => void; error?: string }) {
  const { t } = useTranslation();
  const eligible = offered.filter((a) => a.eligible);
  const tooOld = offered.filter((a) => !a.eligible);
  const chosen = draft.scan.startsWith("agent:") ? draft.scan.slice("agent:".length) : "";
  const options = [
    { value: "server", label: t("discovery.scan_from_server") },
    ...eligible.map((a) => ({ value: "agent:" + a.host, label: t("discovery.scan_from_agent", { host: a.host, address: a.address }) })),
  ];
  if (draft.scan.startsWith("agent:") && !eligible.some((a) => a.host === chosen)) {
    options.push({ value: draft.scan, label: chosen ? t("discovery.scan_from_agent_kept", { host: chosen }) : t("discovery.scan_from_nobody") });
  }
  return (
    <>
      <Select label={t("discovery.field_scan")} hint={t("discovery.scan_from_hint")} value={draft.scan} onChange={onChange} error={error} options={options} />
      {tooOld.length > 0 && (
        <p className={f.hint} role="status">
          {t("discovery.agents_too_old", { count: tooOld.length, hosts: tooOld.map((a) => a.host).join(", ") })}
        </p>
      )}
    </>
  );
}

// RangeForm creates a range (range null) or edits one below its row.
function RangeForm({ range, onDone }: { range: DiscoveryRange | null; onDone: () => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const id = useId();
  const toDraft = (r: DiscoveryRange | null): RangeDraft => ({ name: r?.name ?? "", cidr: r?.cidr ?? "", schedule_enabled: r?.schedule_enabled ?? false, interval_s: r?.interval_s ?? 3600, scan: scanFromChoice(r), version: r?.version ?? 0 });
  const path = range ? `/discovery/ranges/${range.id}` : "/discovery/ranges";
  const reload = async () => toDraft((await get<{ ranges: DiscoveryRange[] }>("/discovery/ranges")).ranges.find((x) => x.id === range?.id) ?? null);
  const form = useForm(toDraft(range), reload, t("common.network_error"));
  const leave = useUnsaved(form.dirty);
  const d = form.draft;
  const estimate = useEstimate(d.cidr);
  const agents = useAgents(d.cidr);
  const [removing, setRemoving] = useState(false);
  const [removeError, setRemoveError] = useState<string | null>(null);

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const ok = await form.submit(async (draft) => {
      const body = { name: draft.name, cidr: draft.cidr.trim(), schedule_enabled: draft.schedule_enabled, interval_s: draft.interval_s, ...scanFromBody(draft.scan) };
      const saved = range ? await patch<DiscoveryRange>(path, body, { ifMatch: draft.version }) : await post<DiscoveryRange>(path, body);
      return toDraft(saved);
    });
    if (ok) {
      await qc.invalidateQueries({ queryKey: ["discovery-ranges"] });
      onDone();
    }
  };
  const discard = () => {
    form.revert();
    onDone();
  };
  const remove = async () => {
    try {
      await del(path, { ifMatch: d.version });
      await qc.invalidateQueries({ queryKey: ["discovery-ranges"] });
      onDone();
    } catch (e) {
      setRemoveError(message(e, t("common.network_error")));
    }
  };

  return (
    <form className={`${f.form} ${f.box}`} onSubmit={save} aria-label={range ? t("discovery.edit_range", { name: range.name }) : t("discovery.add_range")}>
      {form.conflict && <Conflict mine={d} theirs={form.conflict} label={(k) => t("discovery.field_" + k)} onReload={form.takeTheirs} onOverwrite={form.keepMine} />}
      <TextField label={t("discovery.field_name")} example="lab" value={d.name} onChange={(v) => form.set("name", v)} error={form.errors.name} spellCheck={false} />
      <TextField label={t("discovery.field_cidr")} hint={t("discovery.cidr_hint")} example="192.168.1.0/24" value={d.cidr} onChange={(v) => form.set("cidr", v)} error={form.errors.cidr} spellCheck={false} />
      {estimate.data && (
        <p className={f.hint} id={id + "-estimate"} role="status">
          {t("discovery.estimate", { addresses: estimate.data.addresses, ports: estimate.data.ports, duration: formatDuration(estimate.data.seconds) })}
        </p>
      )}
      {estimate.isError && !form.errors.cidr && (
        <p className={s.fieldError} role="alert">
          {message(estimate.error, t("common.network_error"))}
        </p>
      )}
      <ScanFrom draft={d} offered={agents.data?.agents ?? []} onChange={(v) => form.set("scan", v)} error={form.errors.agent ?? form.errors.scan_from} />
      <ChoiceRow label={t("discovery.field_schedule_enabled")} hint={t("discovery.schedule_hint")} checked={d.schedule_enabled} onChange={(v) => form.set("schedule_enabled", v)} />
      {d.schedule_enabled && <DurationField label={t("discovery.field_interval_s")} hint={t("discovery.interval_hint")} value={d.interval_s} onChange={(v) => form.set("interval_s", v)} error={form.errors.interval_s} />}
      {form.formError && (
        <p className={f.error} role="alert">
          {form.formError}
        </p>
      )}
      <div className={f.buttons}>
        <button className={f.primary} aria-busy={form.saving} disabled={form.saving || !form.dirty}>
          {range ? t("form.save") : t("discovery.create_range")}
        </button>
        <button type="button" className={f.secondary} onClick={discard}>
          {range ? t("form.discard") : t("common.cancel")}
        </button>
        {range && (
          <button type="button" className={`${f.secondary} ${s.danger}`} onClick={() => setRemoving(true)}>
            {t("discovery.remove")}
          </button>
        )}
      </div>
      {range && (
        <Confirm
          open={removing}
          title={t("discovery.remove_title", { name: range.name })}
          consequences={[t("discovery.remove_devices"), t("discovery.remove_kept"), t("discovery.remove_rules")]}
          action={t("discovery.remove")}
          danger
          error={removeError}
          onConfirm={() => void remove()}
          onCancel={() => setRemoving(false)}
        />
      )}
      {leave}
    </form>
  );
}
