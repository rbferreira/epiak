// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import f from "../routes/Form.module.css";
import { Icon } from "./Icon";
import s from "./SettingsFrame.module.css";

// SettingsFrame is the one frame of every Settings screen (spec 030, DESIGN.md §4 "Settings
// screens"): the way back (to Settings, and to the list a detail page belongs to), the title, a line
// on what the screen is for, the screen's main action on the right, and the content below, in the
// width the page grid gives it. A screen names its area; a detail page names its own title and its
// parent list.
export function SettingsFrame({
  area,
  title,
  description,
  parent,
  actions,
  children,
}: {
  area?: string; // settings.area.<area>.title and .explain
  title?: string;
  description?: ReactNode;
  parent?: { to: string; label: string }; // a detail page: the list it belongs to
  actions?: ReactNode;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const heading = title ?? (area ? t(`settings.area.${area}.title`) : "");
  const line = description === undefined ? (area ? t(`settings.area.${area}.explain`) : null) : description;
  return (
    <section className={`${f.page} ${s.frame}`}>
      <nav className={s.crumbs} aria-label={t("settings.breadcrumb")}>
        <Link to="/settings" className={s.back}>
          <Icon name="arrow" size={14} />
          {t("rail.settings")}
        </Link>
        {parent && (
          <>
            <span aria-hidden="true">/</span>
            <Link to={parent.to}>{parent.label}</Link>
          </>
        )}
      </nav>
      <header className={s.head}>
        <div className={s.title}>
          <h1>{heading}</h1>
          {line && <p>{line}</p>}
        </div>
        {actions && <div className={s.actions}>{actions}</div>}
      </header>
      {children}
    </section>
  );
}
