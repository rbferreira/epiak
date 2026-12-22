// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, getText, upload } from "../../api/client";
import { SettingsFrame } from "../../components/SettingsFrame";
import { ChoiceRow } from "../../forms/ChoiceRow";
import { Confirm } from "../../forms/Confirm";
import { useUnsaved } from "../../forms/useUnsaved";
import f from "../Form.module.css";
import { type Diff, DiffView, isEmpty } from "./ConfigDiff";
import { lineOf, offsetOfLine } from "./yamlError";

interface Preview {
  text: string; // the text that was previewed: what Apply sends, with the hash of its preview
  diff: Diff;
}

interface Failure {
  message: string;
  line: number | null;
}

// YamlConfig is the whole configuration as one YAML document, for administrators who want to edit it
// directly (spec 050, Principle V: advanced, and out of the way of the basic settings). It is the
// export, edited; Preview and Apply are the import's endpoints, with the same difference and the same
// all-or-nothing apply, so nothing here parses or applies on its own.
export default function YamlConfig() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const id = useId();
  const area = useRef<HTMLTextAreaElement>(null);
  const [text, setText] = useState<string | null>(null); // null until the export has loaded
  const [loaded, setLoaded] = useState<string | null>(null); // what Epiak held when it was read
  const [asking, setAsking] = useState(false);
  const dirty = text !== null && text !== loaded;
  const leave = useUnsaved(dirty);
  const [removeMissing, setRemoveMissing] = useState(false);
  const [preview, setPreview] = useState<Preview | null>(null);
  const [failure, setFailure] = useState<Failure | null>(null);
  const [applied, setApplied] = useState(false);
  const [applying, setApplying] = useState(false);
  const applyingRef = useRef(false);

  const fail = useCallback(
    (e: unknown): Failure => {
      if (e instanceof ApiError) return { message: e.message, line: lineOf(e.fields.detail) };
      return { message: t("common.network_error"), line: null };
    },
    [t],
  );

  // reload replaces the text with what Epiak holds now.
  const reload = useCallback(async () => {
    try {
      const fresh = await getText("/config/export");
      setText(fresh);
      setLoaded(fresh);
      setFailure(null);
    } catch (e) {
      setFailure(fail(e));
    }
  }, [fail]);

  useEffect(() => {
    void reload();
  }, [reload]);

  // Failures that name a line put the caret there, so the message and the place agree.
  const showFailure = (src: string, e: Failure) => {
    setFailure(e);
    const el = area.current;
    if (e.line !== null && el) {
      const at = offsetOfLine(src, e.line);
      el.focus();
      el.setSelectionRange(at, at);
    }
  };

  const previewText = async (src: string, remove: boolean) => {
    setPreview(null);
    setApplied(false);
    setFailure(null);
    try {
      const diff = await upload<Diff>(`/config/import/preview?remove_missing=${remove}`, new Blob([src]), "application/yaml");
      setPreview({ text: src, diff });
    } catch (e) {
      showFailure(src, fail(e));
    }
  };

  const apply = async () => {
    if (!preview || applyingRef.current) return;
    applyingRef.current = true;
    setApplying(true);
    const q = `remove_missing=${removeMissing}&diff_hash=${preview.diff.diff_hash}`;
    try {
      await upload(`/config/import/apply?${q}`, new Blob([preview.text]), "application/yaml");
      setPreview(null);
      await qc.invalidateQueries();
      await reload();
      setApplied(true);
    } catch (e) {
      showFailure(preview.text, fail(e));
    } finally {
      applyingRef.current = false;
      setApplying(false);
    }
  };

  const nothing = preview !== null && isEmpty(preview.diff);

  return (
    <SettingsFrame area="yaml">
      <div className={f.sections}>
        <section className={f.section} aria-labelledby={id + "-doc"}>
          <div className={f.about}>
            <h2 id={id + "-doc"}>{t("config.yaml_document")}</h2>
            <p>{t("config.yaml_explain")}</p>
          </div>
          <div className={`${f.form} ${f.box}`}>
            <div className={f.field}>
              <label htmlFor={id + "-text"}>{t("config.yaml_label")}</label>
              <textarea
                id={id + "-text"}
                ref={area}
                rows={28}
                wrap="off"
                spellCheck={false}
                autoComplete="off"
                disabled={text === null}
                value={text ?? ""}
                onChange={(e) => {
                  setText(e.target.value);
                  setPreview(null);
                  setApplied(false);
                }}
              />
            </div>
            <ChoiceRow
              label={t("config.yaml_remove_missing")}
              hint={t("config.yaml_remove_missing_hint")}
              checked={removeMissing}
              onChange={(checked) => {
                setRemoveMissing(checked);
                setPreview(null);
              }}
            />
            {failure && (
              <p className={f.error} role="alert">
                {failure.message}
                {failure.line !== null ? ` ${t("config.yaml_line", { line: failure.line })}` : ""}
              </p>
            )}
            {applied && (
              <p className={f.ok} role="status">
                {t("config.applied")}
              </p>
            )}
            {preview && (
              <div aria-live="polite">
                <DiffView diff={preview.diff} />
              </div>
            )}
            <div className={f.buttons}>
              <button type="button" className={f.secondary} disabled={applying} onClick={() => (dirty ? setAsking(true) : void reload())}>
                {t("config.yaml_reload")}
              </button>
              <button
                type="button"
                className={f.secondary}
                disabled={text === null || applying}
                onClick={() => void previewText(text ?? "", removeMissing)}
              >
                {t("config.yaml_preview")}
              </button>
              {preview && !nothing && (
                <button type="button" className={f.primary} aria-busy={applying} disabled={applying} onClick={() => void apply()}>
                  {t("config.apply")}
                </button>
              )}
            </div>
          </div>
        </section>
      </div>
      <Confirm
        open={asking}
        title={t("config.yaml_reload_title")}
        body={t("config.yaml_reload_body")}
        action={t("config.yaml_reload_confirm")}
        danger
        onConfirm={() => {
          setAsking(false);
          void reload();
        }}
        onCancel={() => setAsking(false)}
      />
      {leave}
    </SettingsFrame>
  );
}
