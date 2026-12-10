// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, put } from "../../api/client";
import { useLabels } from "../../api/labels";
import { LabelChip } from "../../components/LabelChip";
import w from "../../components/LabelChip.module.css";
import { SettingsFrame } from "../../components/SettingsFrame";
import { hexStyle, isHexColor, labelColors, type LabelPair } from "../../forms/labels";
import { SaveBar } from "../../forms/SaveBar";
import { useUnsaved } from "../../forms/useUnsaved";
import f from "../Form.module.css";
import s from "./Settings.module.css";

const pairId = (p: { key: string; value: string }) => p.key + "=" + p.value;

// Labels is where an administrator gives a label a colour (spec 021, redesigned by spec 030): every
// key=value in use, how many hosts carry it, a swatch to pick its colour from the palette (or none),
// and the tag as it will look. Nothing is sent until Save; Cancel drops the choices.
export default function Labels() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const labels = useLabels();
  const pairs = labels.data?.labels ?? [];
  const palette = labels.data?.palette ?? [...labelColors];
  const keys = [...new Set(pairs.map((p) => p.key))];
  // What has been chosen and not saved yet: pair → colour. A choice equal to the saved colour is not one.
  const [chosen, setChosen] = useState<Record<string, string>>({});
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const changes = pairs.filter((p) => pairId(p) in chosen && (chosen[pairId(p)] ?? "") !== p.color);
  const dirty = changes.length > 0;
  const leave = useUnsaved(dirty);

  const choose = (p: LabelPair, color: string) => {
    setSaved(false);
    setChosen((c) => ({ ...c, [pairId(p)]: color }));
    setErrors((e) => Object.fromEntries(Object.entries(e).filter(([k]) => k !== pairId(p))));
  };
  const cancel = () => {
    setChosen({});
    setErrors({});
  };
  const save = async (ev: FormEvent) => {
    ev.preventDefault();
    setSaving(true);
    const failed: Record<string, string> = {};
    const left: Record<string, string> = {};
    for (const p of changes) {
      try {
        await put("/label-colors", { key: p.key, value: p.value, color: chosen[pairId(p)] ?? "" });
      } catch (e) {
        failed[pairId(p)] = e instanceof ApiError ? e.message : t("common.network_error");
        left[pairId(p)] = chosen[pairId(p)] ?? "";
      }
    }
    await qc.invalidateQueries({ queryKey: ["labels"] });
    setErrors(failed);
    setChosen(left);
    setSaved(Object.keys(failed).length === 0);
    setSaving(false);
  };

  return (
    <SettingsFrame area="labels">
      {labels.isPending ? (
        <p role="status" data-motion="wait">{t("common.loading")}</p>
      ) : labels.isError ? (
        <p className={f.error} role="alert">
          {t("common.network_error")}
        </p>
      ) : pairs.length === 0 ? (
        <p className={f.hint}>{t("labels.none_yet")}</p>
      ) : (
        <form onSubmit={save} aria-label={t("settings.area.labels.title")} className={s.labelsForm}>
          <div className={f.sections}>
            {keys.map((k) => (
              <section key={k} className={f.section} aria-labelledby={"key-" + k}>
                <div className={f.about}>
                  <h2 id={"key-" + k}>{k}</h2>
                  <p>{t("labels.values_of_key", { count: pairs.filter((p) => p.key === k).length })}</p>
                </div>
                <ul className={s.labelRows}>
                  {pairs
                    .filter((p) => p.key === k)
                    .map((p) => (
                      <PairRow key={p.value} pair={p} palette={palette} color={chosen[pairId(p)] ?? p.color} onChoose={(c) => choose(p, c)} error={errors[pairId(p)]} />
                    ))}
                </ul>
              </section>
            ))}
          </div>
          <SaveBar dirty={dirty} saving={saving} saved={saved} changes={changes.map(pairId)} onDiscard={cancel} />
        </form>
      )}
      {leave}
    </SettingsFrame>
  );
}

// PairRow is one key=value: its tag as it will look, how many hosts carry it, and the swatches.
function PairRow({ pair, palette, color, onChoose, error }: { pair: LabelPair; palette: string[]; color: string; onChoose: (c: string) => void; error?: string }) {
  const { t } = useTranslation();
  const group = useId();
  const name = pair.key + "=" + pair.value;
  const options = ["", ...palette];
  return (
    <li className={s.labelRow}>
      <span className={s.labelTag}>
        <LabelChip name={pair.key} value={pair.value} color={color} />
      </span>
      <span className={s.labelCount}>{pair.count === 0 ? t("labels.unused") : t("labels.hosts", { count: pair.count })}</span>
      <fieldset className={s.swatches} aria-label={t("labels.color_of", { name })}>
        <span className={s.palette}>
          {options.map((c) => (
            <label key={c} className={s.pick} title={c === "" ? t("labels.color_none") : t("labels.color_" + c)}>
              <input type="radio" name={group} value={c} checked={color === c} onChange={() => onChoose(c)} aria-label={c === "" ? t("labels.color_none") : t("labels.color_" + c)} />
              <span className={`${w.swatch} ${c === "" ? s.noColor : ""}`} data-color={c || undefined} />
            </label>
          ))}
        </span>
        <CustomColor color={color} onChoose={onChoose} name={name} />
        <span className={s.colorName} aria-hidden="true">
          {color === "" ? t("labels.color_none") : isHexColor(color) ? t("labels.color_custom") : t("labels.color_" + color)}
        </span>
      </fieldset>
      {error && (
        <p className={`${f.error} ${s.rowError}`} role="alert">
          {error}
        </p>
      )}
    </li>
  );
}

// CustomColor is any colour: the system's colour picker, and its #rrggbb code to type or paste
// (issue #190). A code that is not complete yet is kept here until it is.
function CustomColor({ color, onChoose, name }: { color: string; onChoose: (c: string) => void; name: string }) {
  const { t } = useTranslation();
  const hex = isHexColor(color) ? color.toLowerCase() : "";
  const [typed, setTyped] = useState(hex);
  useEffect(() => setTyped(hex), [hex]);
  return (
    <span className={s.custom}>
      <label className={`${s.pick} ${hex ? s.pickedCustom : ""}`} title={t("labels.color_custom")}>
        <input type="color" value={hex || "#7f8c9a"} onChange={(e) => onChoose(e.target.value.toLowerCase())} aria-label={t("labels.color_custom_of", { name })} />
        <span className={`${w.swatch} ${s.customSwatch}`} data-color={hex ? "custom" : undefined} style={hexStyle(hex)} />
      </label>
      <input
        className={s.hex}
        value={typed}
        placeholder={t("labels.color_hex_hint")}
        maxLength={7}
        spellCheck={false}
        aria-label={t("labels.color_hex_of", { name })}
        onChange={(e) => {
          const v = e.target.value.trim();
          setTyped(v);
          const full = v.startsWith("#") ? v : "#" + v;
          if (isHexColor(full)) onChoose(full.toLowerCase());
        }}
      />
    </span>
  );
}
