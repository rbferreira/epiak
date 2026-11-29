// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { can, useMe } from "../../api/session";
import f from "../Form.module.css";
import s from "./Settings.module.css";
import { grouped, sections } from "./sections";

// Index is the Settings area: a card per section, grouped, with what it holds and a link (spec 006, R13).
export default function Index() {
  const { t } = useTranslation();
  const me = useMe().data;
  const shown = sections.filter((x) => (!x.admin || can(me, "admin")) && (!x.operator || can(me, "operator")));
  return (
    <section className={`${f.page} ${s.indexPage}`}>
      <h1>{t("nav.settings")}</h1>
      <p className={f.hint}>{t("settings.index_explain")}</p>
      {me?.role === "admin" && me.kind === "user" && !me.two_factor && (
        // An administrator who signs in with a password only, as every upgraded installation starts
        // (spec 089): said where they look first, with the way to change it.
        <p className={s.prompt} role="note">
          {t("twofactor.prompt")} <Link to="/settings/me#security">{t("twofactor.prompt_link")}</Link>
        </p>
      )}
      {grouped(shown).map((g) => (
        <div key={g.group ?? "top"} className={s.indexGroup}>
          {g.group && <h2 className={s.indexHeading}>{t(`settings.group.${g.group}`)}</h2>}
          <ul className={s.index}>
            {g.items.map((x) => (
              <li key={x.to}>
                <Link to={x.to} className={s.entry}>
                  <strong>{t(`settings.area.${x.key}.title`)}</strong>
                  <span>{t(`settings.area.${x.key}.explain`)}</span>
                </Link>
              </li>
            ))}
          </ul>
        </div>
      ))}
    </section>
  );
}
