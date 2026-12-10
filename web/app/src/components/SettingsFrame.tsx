// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import f from "../routes/Form.module.css";
import { Icon } from "./Icon";
import s from "./SettingsFrame.module.css";

// SettingsFrame is the one frame of every Settings screen (spec 030, DESIGN.md §4 "Settings
// screens", §5): the way back (to Settings by default, or a custom back target such as Hosts, plus
// the parent list on a detail page), the title, a line on what the screen is for, the screen's main
// action on the right, and the content below. A form is capped at 920 px, its head included, so the
// main action stays beside what it acts on; a list (`wide`) takes the full width, head included.
export function SettingsFrame({
  area,
  title,
  description,
  back,
  parent,
  actions,
  wide = false,
  children,
}: {
  area?: string; // settings.area.<area>.title and .explain
  title?: string;
  description?: ReactNode;
  back?: { to: string; label: string }; // overrides the default ‹ Settings link
  parent?: { to: string; label: string }; // a detail page: the list it belongs to
  actions?: ReactNode;
  wide?: boolean; // full window width for data lists and tables
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const heading = title ?? (area ? t(`settings.area.${area}.title`) : "");
  const line = description === undefined ? (area ? t(`settings.area.${area}.explain`) : null) : description;
  const root = back ?? { to: "/settings", label: t("rail.settings") };
  return (
    <section className={`${f.page} ${s.frame}`} data-wide={wide ? "" : undefined}>
      <nav className={s.crumbs} aria-label={t("settings.breadcrumb")}>
        <Link to={root.to} className={s.back}>
          <Icon name="arrow" size={14} />
          {root.label}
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
      <div className={s.body}>{children}</div>
    </section>
  );
}
