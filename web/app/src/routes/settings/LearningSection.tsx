// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Dialog from "@radix-ui/react-dialog";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError } from "../../api/client";
import { getStudyPreview, type LearningSettings, type NightsResponse, type StudyPreview } from "../../api/learning";
import { CopyButton } from "../../components/CopyText";
import { ChoiceRow } from "../../forms/ChoiceRow";
import { Conflict } from "../../forms/Conflict";
import { NumberField, Select } from "../../forms/fields";
import type { Form } from "../../forms/useForm";
import f from "../Form.module.css";
import {
  GUIDANCE_MAX_CHARS,
  HOURS,
  MAX_NIGHT_TOKENS,
  MIN_NIGHT_TOKENS,
  WEEKDAYS,
  formatBytes,
  hourLabel,
  prettyMaterial,
  validateLearningDraft,
} from "../learningModel";
import s from "./LearningSection.module.css";

interface LearningSectionProps {
  id: string;
  featuresId: string;
  form: Form<LearningSettings>;
  nights: NightsResponse | undefined;
  onEdit: <K extends keyof LearningSettings>(key: K, value: LearningSettings[K]) => void;
}

// LearningSection is the Learning mode block in Settings › AI (spec 115, ADR-0024). Its editable
// fields save through the screen's single SaveBar; "See what would be sent" opens the live preview
// in a dialog without saving.
export function LearningSection({ id, featuresId, form, nights, onEdit }: LearningSectionProps) {
  const { t, i18n } = useTranslation();
  const fieldId = useId();
  const [previewOpen, setPreviewOpen] = useState(false);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [preview, setPreview] = useState<StudyPreview | null>(null);
  const [previewError, setPreviewError] = useState<string | null>(null);

  const d = form.draft;
  const canStudy = nights?.can_study === true;
  const cannotStudy = nights !== undefined && nights.can_study === false;
  const whyNot = nights?.why_not ?? "feature_off";
  const clientErrors = validateLearningDraft(d);
  const guidanceOver = d.guidance.length > GUIDANCE_MAX_CHARS;

  const conflictLabel = (k: string) => {
    const labels: Record<string, string> = {
      enabled: t("learning.switch_label"),
      hour: t("learning.hour"),
      weekday: t("learning.weekday"),
      max_tokens: t("learning.max_tokens"),
      guidance: t("learning.guidance"),
    };
    return labels[k] ?? k;
  };

  const openPreview = async () => {
    setPreviewOpen(true);
    setPreviewLoading(true);
    setPreviewError(null);
    setPreview(null);
    try {
      setPreview(await getStudyPreview());
    } catch (e) {
      setPreviewError(e instanceof ApiError ? e.message : t("common.network_error"));
    } finally {
      setPreviewLoading(false);
    }
  };

  const formattedMaterial = preview ? prettyMaterial(preview.material) : "";

  return (
    <section className={f.section} aria-labelledby={id}>
      <div className={f.about}>
        <h2 id={id}>{t("learning.settings_title")}</h2>
        <p>{t("learning.settings_explain")}</p>
      </div>
      <div className={`${f.form} ${f.box}`}>
        {form.conflict && (
          <Conflict
            mine={d}
            theirs={form.conflict}
            label={conflictLabel}
            onReload={form.takeTheirs}
            onOverwrite={form.keepMine}
          />
        )}

        <div className={f.full}>
          <ChoiceRow
            label={t("learning.switch_label")}
            hint={t("learning.switch_hint")}
            checked={d.enabled}
            disabled={!canStudy && !d.enabled}
            onChange={(v) => onEdit("enabled", v)}
          />
        </div>

        {cannotStudy && (
          <p className={s.whyNot}>
            {whyNot === "no_agent" ? (
              <>
                {t("learning.why_not_no_agent_before")}{" "}
                <Link to="/settings/plugins">{t("settings.area.plugins.title")}</Link>
                {t("learning.why_not_no_agent_after")}
              </>
            ) : whyNot === "agent_cannot_study" ? (
              <>
                {t("learning.why_not_cannot_study_before")}{" "}
                <Link to="/settings/plugins">{t("settings.area.plugins.title")}</Link>
                {t("learning.why_not_cannot_study_after")}
              </>
            ) : (
              <>
                {t("learning.why_not_feature_off_before")}{" "}
                <a href={`#${featuresId}`}>{t("ai.features")}</a>
                {t("learning.why_not_feature_off_after")}
              </>
            )}
          </p>
        )}

        <Select
          label={t("learning.hour")}
          hint={t("learning.hour_hint")}
          value={String(d.hour)}
          onChange={(v) => onEdit("hour", Number(v))}
          error={clientErrors.hour ? t(clientErrors.hour) : form.errors.hour}
          options={HOURS.map((h) => ({ value: String(h), label: hourLabel(h) }))}
        />

        <Select
          label={t("learning.weekday")}
          hint={t("learning.weekday_hint")}
          value={String(d.weekday)}
          onChange={(v) => onEdit("weekday", Number(v))}
          error={clientErrors.weekday ? t(clientErrors.weekday) : form.errors.weekday}
          options={WEEKDAYS.map((w) => ({ value: String(w), label: t("learning.weekday_" + w) }))}
        />

        <NumberField
          label={t("learning.max_tokens")}
          hint={t("learning.max_tokens_hint")}
          value={d.max_tokens}
          onChange={(v) => onEdit("max_tokens", v ?? 0)}
          min={MIN_NIGHT_TOKENS}
          max={MAX_NIGHT_TOKENS}
          step={10_000}
          error={clientErrors.max_tokens ? t(clientErrors.max_tokens) : form.errors.max_tokens}
        />

        <div className={f.field}>
          <label htmlFor={fieldId + "-guidance"}>{t("learning.guidance")}</label>
          <textarea
            id={fieldId + "-guidance"}
            className={s.guidanceArea}
            rows={4}
            value={d.guidance}
            placeholder={t("learning.guidance_placeholder")}
            aria-invalid={guidanceOver || Boolean(form.errors.guidance) || undefined}
            aria-describedby={`${fieldId}-guidance-hint ${fieldId}-guidance-count`}
            onChange={(e) => onEdit("guidance", e.target.value)}
          />
          <div className={s.guidanceFoot}>
            <p id={fieldId + "-guidance-hint"} className={f.hint}>
              {t("learning.guidance_hint")}
            </p>
            <span id={fieldId + "-guidance-count"} className={s.counter} data-over={guidanceOver ? "" : undefined}>
              {t("learning.chars_count", { count: d.guidance.length, max: GUIDANCE_MAX_CHARS })}
            </span>
          </div>
          {(clientErrors.guidance || form.errors.guidance) && (
            <p className={f.error} role="alert">
              {clientErrors.guidance ? t(clientErrors.guidance, { max: GUIDANCE_MAX_CHARS }) : form.errors.guidance}
            </p>
          )}
        </div>

        {form.formError && (
          <p className={f.error} role="alert">
            {form.formError}
          </p>
        )}

        <div className={f.buttons}>
          <button type="button" className={f.secondary} onClick={() => void openPreview()}>
            {t("learning.preview_button")}
          </button>
        </div>
      </div>

      <Dialog.Root open={previewOpen} onOpenChange={setPreviewOpen}>
        <Dialog.Portal>
          <Dialog.Overlay data-motion="fade" className={s.overlay} />
          <Dialog.Content className={s.dialog}>
            <Dialog.Title asChild>
              <h2>{t("learning.preview_title")}</h2>
            </Dialog.Title>
            <Dialog.Description className={s.dialogDesc}>
              {preview
                ? t("learning.preview_meta", {
                    count: preview.groups,
                    size: formatBytes(preview.bytes, i18n.language),
                  })
                : t("learning.preview_explain")}
            </Dialog.Description>
            {previewLoading ? (
              <p className={f.hint} role="status" data-motion="wait">
                {t("common.loading")}
              </p>
            ) : previewError ? (
              <p className={f.error} role="alert">
                {previewError}
              </p>
            ) : (
              <pre className={s.material} tabIndex={0} role="region" aria-label={t("learning.preview_title")}>
                {formattedMaterial}
              </pre>
            )}
            <div className={s.dialogButtons}>
              {preview && <CopyButton text={formattedMaterial} className={f.secondary} />}
              <Dialog.Close className={f.secondary}>{t("common.close")}</Dialog.Close>
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </section>
  );
}
