// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, PREFIX, upload } from "../../api/client";
import { SettingsFrame } from "../../components/SettingsFrame";
import f from "../Form.module.css";
import { type Diff, DiffView, isEmpty } from "./ConfigDiff";

// ConfigFile is the configuration as a file (spec 006 story 5, ADR-0007): exported to keep in git,
// imported after reading what it will add, change and remove. Nothing changes before "Apply".
export default function ConfigFile() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const id = useId();
  const [file, setFile] = useState<File | null>(null);
  const [removeMissing, setRemoveMissing] = useState(false);
  const [diff, setDiff] = useState<Diff | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [applied, setApplied] = useState(false);
  const query = (extra = "") => `?remove_missing=${removeMissing}${extra}`;

  const preview = async (f0: File | null, remove = removeMissing) => {
    setDiff(null);
    setApplied(false);
    setError(null);
    if (!f0) return;
    try {
      setDiff(await upload<Diff>(`/config/import/preview?remove_missing=${remove}`, f0, "application/yaml"));
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  const apply = async () => {
    if (!file || !diff) return;
    try {
      await upload(`/config/import/apply${query("&diff_hash=" + diff.diff_hash)}`, file, "application/yaml");
      setApplied(true);
      setDiff(null);
      await qc.invalidateQueries();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : t("common.network_error"));
    }
  };
  const nothing = diff && isEmpty(diff);

  return (
    <SettingsFrame area="config">
      <div className={f.sections}>
        <section className={f.section} aria-labelledby={id + "-export"}>
          <div className={f.about}>
            <h2 id={id + "-export"}>{t("config.export")}</h2>
            <p>{t("config.export_explain")}</p>
          </div>
          <div className={f.box}>
            <span>
              <a className={f.secondary} href={`${PREFIX}/config/export`} download="epiak-configuration.yaml">
                {t("config.download")}
              </a>
            </span>
          </div>
        </section>
        <section className={f.section} aria-labelledby={id + "-import"}>
          <div className={f.about}>
            <h2 id={id + "-import"}>{t("config.import")}</h2>
            <p>{t("config.import_explain")}</p>
          </div>
          <div className={`${f.form} ${f.box}`}>
            <div className={f.field}>
              <label htmlFor={id + "-file"}>{t("config.file")}</label>
              <input
                id={id + "-file"}
                type="file"
                accept=".yaml,.yml"
                onChange={(e) => {
                  const f0 = e.target.files?.[0] ?? null;
                  setFile(f0);
                  void preview(f0);
                }}
              />
            </div>
            <div className={f.rows}>
              <div className={f.row}>
                <div>
                  <strong>
                    <label htmlFor={id + "-remove"}>{t("config.remove_missing")}</label>
                  </strong>
                  <span>{t("config.remove_missing_hint")}</span>
                </div>
                <input
                  id={id + "-remove"}
                  type="checkbox"
                  checked={removeMissing}
                  onChange={(e) => {
                    setRemoveMissing(e.target.checked);
                    void preview(file, e.target.checked);
                  }}
                />
              </div>
            </div>
            {error && (
              <p className={f.error} role="alert">
                {error}
              </p>
            )}
            {applied && (
              <p className={f.ok} role="status">
                {t("config.applied")}
              </p>
            )}
            {diff && (
              <div aria-live="polite">
                <DiffView diff={diff} />
                {!nothing && (
                  <div className={f.buttons}>
                    <button type="button" className={f.primary} onClick={() => void apply()}>
                      {t("config.apply")}
                    </button>
                  </div>
                )}
              </div>
            )}
          </div>
        </section>
      </div>
    </SettingsFrame>
  );
}
