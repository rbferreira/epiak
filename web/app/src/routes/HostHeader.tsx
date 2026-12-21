// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { DependencyLink } from "../forms/DependsPicker";
import { StateBadge } from "../components/Status";
import s from "./HostHeader.module.css";

// HostHeader is the card at the top of a host's page: who the host is on one side, what is known
// about it in a grid of cells below, and its actions in a slot at the right. It only lays out;
// Host fills the cells and the slot, so a new action or fact is one more child (DESIGN.md §4).
export function HostHeader({
  name,
  state,
  belowPlan,
  host,
  address,
  dependsOn = [],
  labels,
  actions,
  actionsLabel,
  children,
}: {
  name: string;
  state: string;
  belowPlan?: boolean; // a check's page uses the same card (#277): a speed below plan is no outage (#276)
  host?: string; // a host's page: its restart is named by how the machine left (spec 116)
  address?: string;
  dependsOn?: string[];
  labels?: ReactNode; // the label tags, when the host has any
  actions?: ReactNode; // buttons, as they are; none when the person may not act
  actionsLabel?: string; // what the group of buttons is called; a host's by default
  children?: ReactNode; // <Fact> cells
}) {
  const { t } = useTranslation();
  return (
    <header className={s.card} data-state={state}>
      <div className={s.top}>
        <div className={s.identity}>
          <div className={s.titleRow}>
            <h1 className={s.title}>{name}</h1>
            <StateBadge state={state} belowPlan={belowPlan} host={host} />
          </div>
          {address && <p className={s.address}>{address}</p>}
          {dependsOn.length > 0 && (
            <p className={s.relation}>
              <span className={s.label}>{t("host.depends_on")}</span>
              {dependsOn.map((d) => (
                <DependencyLink key={d} reference={d} className={s.mono} />
              ))}
            </p>
          )}
          {labels}
        </div>
        {actions && (
          <div className={s.actions} role="group" aria-label={actionsLabel ?? t("host.header_actions")}>
            {actions}
          </div>
        )}
      </div>
      <dl className={s.facts}>{children}</dl>
    </header>
  );
}

// Fact is one cell of the grid: a small uppercase label over its value.
export function Fact({ label, children, title }: { label: string; children: ReactNode; title?: string }) {
  return (
    <div className={s.fact}>
      <dt>{label}</dt>
      <dd title={title}>{children}</dd>
    </div>
  );
}
