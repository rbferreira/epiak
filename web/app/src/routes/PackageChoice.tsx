// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, get, patch } from "../api/client";
import { type NoPackage } from "./host-package";
import s from "./Host.module.css";

// What another package would cost the host (contracts: package-preview).
interface Preview {
  series_now: number;
  series_after: number;
  container_series?: number; // of series_now: the host's containers' (spec 081)
  disk_now_bytes: number;
  disk_after_bytes: number;
  asks_confirmation: boolean;
}

// The choices an administrator has: Epiak's, a host package, or none.
export const choices = ["auto", "linux", "windows", "none"] as const;
type Choice = (typeof choices)[number];

export function gigabytes(b: number, lang = "en"): string {
  const digits = b < 1e9 ? 2 : 1;
  return new Intl.NumberFormat(lang, { minimumFractionDigits: digits, maximumFractionDigits: digits }).format(b / 1e9);
}

// PackageChoice changes a host's package (spec 005, FR-006): the cost in series and disk first,
// and a confirmation when it grows.
export function PackageChoice({ host, current, version, noPackage = "none" }: { host: string; current: Choice; version: number; noPackage?: NoPackage }) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const [want, setWant] = useState<Choice>(current);
  const latest = useRef<Choice>(current); // the answer of an earlier choice must not replace this one's
  const [preview, setPreview] = useState<Preview | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const enc = encodeURIComponent(host);

  const choose = async (c: Choice) => {
    latest.current = c;
    setWant(c);
    setPreview(null);
    setError("");
    if (c === current || c === "auto") return;
    try {
      const p = await get<Preview>(`/hosts/${enc}/package-preview?package=${c}`);
      if (latest.current === c) setPreview(p);
    } catch (e) {
      if (latest.current === c) setError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  const apply = async () => {
    setBusy(true);
    try {
      await patch(`/hosts/${enc}`, { package: want === "none" ? null : want }, { ifMatch: version });
      void qc.invalidateQueries({ queryKey: ["host", host] });
      setPreview(null);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className={s.packageChoice}>
      <label>
        <span className="visually-hidden">{t("host.package")}</span>
        <select value={want} onChange={(e) => void choose(e.target.value as Choice)} disabled={busy}>
          {choices.map((c) => (
            <option key={c} value={c}>
              {t("host.package_choice_" + (c === "none" && noPackage !== "none" ? "none_" + noPackage : c))}
            </option>
          ))}
        </select>
      </label>
      {preview && (
        <p className={preview.asks_confirmation ? s.grows : s.costs}>
          {t("host.package_cost", {
            now: preview.series_now,
            after: preview.series_after,
            disk_now: gigabytes(preview.disk_now_bytes, i18n.language),
            disk_after: gigabytes(preview.disk_after_bytes, i18n.language),
          })}
          {(preview.container_series ?? 0) > 0 && ` ${t("host.package_cost_containers", { count: preview.container_series })}`}
        </p>
      )}
      {want !== current && (
        <button type="button" className={s.applyBtn} onClick={() => void apply()} aria-busy={busy} disabled={busy}>
          {preview?.asks_confirmation ? t("host.package_confirm_grow") : t("host.package_apply")}
        </button>
      )}
      {error && (
        <p className={s.error} role="alert">
          {error}
        </p>
      )}
    </div>
  );
}
