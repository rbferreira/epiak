// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, patch } from "../api/client";
import { Mark } from "../components/Mark";
import { formatTime, useTimeZone } from "../components/Time";
import { Select, TextField } from "../forms/fields";
import f from "./Form.module.css";
import c from "./Found.module.css";
import { deviceTypes, isExposed, type Device, type DeviceState } from "./discovery-data";

// FoundDetails opens under a device's row (spec 077): what Epiak knows and where each guess came
// from, what monitoring it would create, the decisions (known, ignored), and the form to correct the
// name, the vendor and the type (spec 066, issue #124). What is written in the form wins over the
// IEEE registry and the guesses and is kept across scans; a field left empty gives it back to them.
export function FoundDetails({
  device: d,
  busy,
  onChanged,
  onAdopt,
  onMark,
}: {
  device: Device;
  busy: boolean;
  onChanged: () => Promise<void>;
  onAdopt: () => void;
  onMark: (state: DeviceState) => void;
}) {
  const { t, i18n } = useTranslation();
  const tz = useTimeZone();
  const edited = d.edited ?? [];
  const start = {
    name: edited.includes("name") ? (d.name ?? "") : "",
    vendor: edited.includes("vendor") ? (d.vendor ?? "") : "",
    type: edited.includes("type") ? (d.type ?? "") : "",
  };
  const [draft, setDraft] = useState(start);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const dirty = draft.name !== start.name || draft.vendor !== start.vendor || draft.type !== start.type;
  const when = (iso: string) => formatTime(iso, i18n.language, tz);
  // The service a port is known by, from the checks it suggests.
  const service = new Map(d.suggested.checks.filter((k) => k.type === "tcp").map((k) => [k.port, k.name]));

  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    const body: Record<string, string> = {};
    for (const k of ["name", "vendor", "type"] as const) if (draft[k] !== start[k]) body[k] = draft[k].trim();
    setSaving(true);
    setError(null);
    setSaved(false);
    try {
      await patch(`/discovery/devices/${d.id}`, body);
      setSaved(true);
      await onChanged();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setSaving(false);
    }
  };

  const fact = (label: string, value: ReactNode) => (
    <div className={c.fact}>
      <dt>{label}</dt>
      <dd>{value}</dd>
    </div>
  );

  return (
    <div className={c.details}>
      <section className={c.pane} aria-label={t("found.known_title")}>
        <h2>{t("found.known_title")}</h2>
        <dl className={c.facts}>
          {fact(
            t("found.f_address"),
            <span className={c.mono}>
              {d.address}
              {d.range && <span className={c.muted}> · {d.range}</span>}
            </span>,
          )}
          {(d.previous ?? []).length > 0 &&
            fact(
              t("found.f_previous"),
              <span className={c.list}>
                {(d.previous ?? []).map((p) => (
                  <span key={p.address} className={c.mono}>
                    {p.address} <span className={c.muted}>{t("found.until", { when: when(p.last_seen) })}</span>
                  </span>
                ))}
              </span>,
            )}
          {(d.same_mac ?? []).length > 0 && fact(t("found.f_same_mac"), <span className={c.mono}>{(d.same_mac ?? []).join(", ")}</span>)}
          {fact(t("found.f_mac"), d.mac ? <span className={c.mono}>{d.mac}</span> : <span className={c.muted}>{t("found.mac_none")}</span>)}
          {fact(
            t("found.f_vendor"),
            d.vendor ? (
              <span>
                {d.vendor} <span className={c.muted}>· {d.vendor_source === "edited" ? t("found.vendor_edited") : t("found.vendor_ieee")}</span>
              </span>
            ) : (
              <span className={c.muted}>{t("found.vendor_none")}</span>
            ),
          )}
          {fact(
            t("found.f_kind"),
            <span>
              {t("found.type_" + (d.type ?? "unknown"))}
              {d.os && <>, {t("found.os_" + d.os)}</>}{" "}
              <span className={c.muted}>· {edited.includes("type") ? t("found.vendor_edited") : t("found.guess_from")}</span>
            </span>,
          )}
          {d.names.length > 0 && (
            fact(
              t("found.f_names"),
              <span className={c.list}>
                {d.names.map((n) => (
                  <span key={n} className={c.mono}>
                    {n}
                  </span>
                ))}
              </span>,
            )
          )}
          {fact(
            t("found.f_ports"),
            d.ports.length > 0 ? (
              <span className={c.portList}>
                {d.ports.map((p) => (
                  <span key={p}>
                    <span className={c.mono}>{p}</span>
                    {service.has(p) && <span className={c.muted}> {service.get(p)}</span>}
                  </span>
                ))}
              </span>
            ) : (
              <span className={c.muted}>{d.pingable ? t("found.ports_none_ping") : t("found.ports_none")}</span>
            ),
          )}
          {fact(
            t("found.f_seen"),
            <span className={c.list}>
              <span>{t("found.first_seen", { when: when(d.first_seen) })}</span>
              <span>{t("found.last_seen", { when: when(d.last_seen) })}</span>
            </span>,
          )}
          {d.scanned_by && fact(t("found.f_scanned_by"), <span>{d.scanned_by}</span>)}
          {d.rule && fact(t("found.f_rule"), <span>{d.rule}</span>)}
          {d.ipv6 && d.ipv6.length > 0 && fact("IPv6", <span className={c.mono}>{d.ipv6.join(", ")}</span>)}
        </dl>
      </section>

      <section className={c.pane} aria-label={t("found.decide_title")}>
        <h2>{t("found.decide_title")}</h2>
        {isExposed(d) && (
          <p className={c.exposedNote} role="note">
            <Mark tone="medium" upper>
              {`${t("found.badge_exposed")} · ${(d.exposed ?? []).join(", ")}`}
            </Mark>
            <span>{t("found.exposed_explain")}</span>
          </p>
        )}
        {d.host ? (
          <p className={c.text}>
            {t("found.monitored_by")}{" "}
            <Link to={`/hosts/${encodeURIComponent(d.host)}`} className={c.mono}>
              {d.host}
            </Link>
          </p>
        ) : (
          <div className={c.plan}>
            <p className={c.text}>{t("found.would_create")}</p>
            <ul>
              {d.suggested.checks.length > 0 ? (
                d.suggested.checks.map((k) => (
                  <li key={k.type + k.port}>
                    <span className={c.mono}>{k.name}</span> <span className={c.muted}>{k.type === "tls" ? t("found.check_tls", { port: k.port }) : t("found.check_tcp", { port: k.port })}</span>
                  </li>
                ))
              ) : (
                <li className={c.muted}>{t("found.check_ping_only")}</li>
              )}
            </ul>
            {d.suggested.packages.length > 0 && (
              <p className={c.muted}>{t("found.package_hint", { packages: d.suggested.packages.map((p) => t("found.package_" + p, { defaultValue: p })).join(", ") })}</p>
            )}
          </div>
        )}
        {!d.host && (
          <>
            <div className={c.decide}>
              {d.state !== "ignored" && (
                <button type="button" className={f.primary} aria-busy={busy} disabled={busy} onClick={onAdopt}>
                  {t("found.monitor")}
                </button>
              )}
              {d.state === "known" ? (
                <button type="button" className={f.secondary} aria-busy={busy} disabled={busy} onClick={() => onMark("")}>
                  {t("found.back_to_review")}
                </button>
              ) : (
                d.state !== "ignored" && (
                  <button type="button" className={f.secondary} aria-busy={busy} disabled={busy} onClick={() => onMark("known")}>
                    {t("found.mark_known")}
                  </button>
                )
              )}
              {d.state !== "ignored" ? (
                <button type="button" className={f.secondary} aria-busy={busy} disabled={busy} onClick={() => onMark("ignored")}>
                  {t("found.ignore")}
                </button>
              ) : (
                <button type="button" className={f.secondary} aria-busy={busy} disabled={busy} onClick={() => onMark("")}>
                  {t("found.restore")}
                </button>
              )}
            </div>
            <p className={c.muted}>{t("found.decide_explain")}</p>
          </>
        )}
      </section>

      <form className={c.pane} onSubmit={save} aria-label={t("found.edit_title", { address: d.address })}>
        <h2>{t("found.edit_title", { address: d.address })}</h2>
        <p className={f.hint}>{t("found.edit_explain")}</p>
        <TextField label={t("found.field_name")} value={draft.name} onChange={(v) => setDraft({ ...draft, name: v })} placeholder={d.names[0] ?? ""} spellCheck={false} />
        <TextField
          label={t("found.field_vendor")}
          value={draft.vendor}
          onChange={(v) => setDraft({ ...draft, vendor: v })}
          placeholder={d.vendor_source === "ieee" ? (d.vendor ?? "") : ""}
          spellCheck={false}
        />
        <Select
          label={t("found.field_type")}
          value={draft.type}
          onChange={(v) => setDraft({ ...draft, type: v })}
          options={[{ value: "", label: t("found.type_auto") }, ...deviceTypes.map((v) => ({ value: v, label: t("found.type_" + v) }))]}
        />
        {error && (
          <p className={f.error} role="alert">
            {error}
          </p>
        )}
        {saved && !dirty && (
          <p className={f.ok} role="status">
            {t("found.edit_saved")}
          </p>
        )}
        <div className={f.buttons}>
          <button className={f.secondary} aria-busy={saving} disabled={saving || !dirty}>
            {t("form.save")}
          </button>
        </div>
      </form>
    </div>
  );
}
