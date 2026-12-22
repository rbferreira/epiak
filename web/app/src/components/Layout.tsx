// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import * as Menu from "@radix-ui/react-dropdown-menu";
import { useQuery } from "@tanstack/react-query";
import { useCallback, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, NavLink, useLocation, useNavigate } from "react-router";
import { useAgent } from "../api/agent";
import { get } from "../api/client";
import { refetchEvery, useLive } from "../api/live";
import { can, useLogout, useMe } from "../api/session";
import { activeAlerts, type Overview } from "../routes/overview-data";
import { useAlertsNow } from "./useAlertsNow";
import g from "./Glide.module.css";
import { GoTo, useGoKeys, useGoToShortcut } from "./GoTo";
import { Icon } from "./Icon";
import { placeText, shownPlaces, type Place } from "./places";
import { useGlide } from "./useGlide";
import s from "./Layout.module.css";

// The product name is a name, not a text to translate.
const NAME = "EPIAK";

// Layout is the frame of every screen of a signed-in user (ADR-0014): one L-shaped bar, across the
// top and down the left side, its ends cut at 45 degrees. The top bar carries the name, the live
// status, the alerts and the go-to field; the side bar the places and, at the bottom, the user.
export function Layout({ children, status }: { children: ReactNode; status?: ReactNode }) {
  const { t } = useTranslation();
  const me = useMe().data;
  const admin = can(me, "admin");
  const live = useLive();
  const [goTo, setGoTo] = useState(false);
  const openGoTo = useCallback(() => setGoTo(true), []);
  useGoToShortcut(openGoTo);
  const navigate = useNavigate();
  useGoKeys(navigate);
  // The same query as the overview's: the alert button and the go-to list read from it.
  const overview = useQuery({
    queryKey: ["overview"],
    queryFn: () => get<Overview>("/overview"),
    refetchInterval: refetchEvery(live),
  }).data;
  // `epiak demo` (spec 041): the data is generated, and every screen says so.
  const demo = useQuery({ queryKey: ["status"], queryFn: () => get<{ demo?: boolean }>("/status"), staleTime: Infinity }).data?.demo;
  const all = overview?.incidents ?? [];
  const open = activeAlerts(all, useAlertsNow(all));
  const agent = useAgent().data;
  const shown = shownPlaces(admin, agent?.on ? agent.name || "Epibot" : undefined);
  const link = ({ isActive }: { isActive: boolean }) => (isActive ? `${s.place} ${s.here}` : s.place);
  // The current place's mark slides along the rail, and a fainter one follows the mouse (DESIGN.md
  // §10); on a phone the bottom bar's mark slides the same way.
  const rail = useGlide<HTMLDivElement>({ items: "a", current: '[aria-current="page"]', follow: true });
  const tabs = useGlide<HTMLElement>({ items: "a, button", current: '[aria-current="page"], [data-here]' });

  return (
    <div className={s.shell}>
      <a className={s.skip} href="#main">
        {t("nav.skip")}
      </a>
      <header className={`${s.top} ${s.bar}`}>
        <Link to="/" className={s.corner} title={t("nav.overview")}>
          <span className={s.brand}>{NAME}</span>
        </Link>
        <div className={s.live}>{status}</div>
        <AlertButton incidents={open} />
        <button type="button" className={s.search} onClick={openGoTo} aria-keyshortcuts="Control+K /">
          <Icon name="search" size={15} />
          <span className={s.searchText}>{t("goto.placeholder")}</span>
          <kbd className={s.kbd} aria-hidden="true">
            {t("goto.shortcut")}
          </kbd>
        </button>
      </header>
      <span className={`${s.stripeTop} ${s.stripeA} ${s.bar}`} aria-hidden="true" />
      <span className={`${s.stripeTop} ${s.stripeB} ${s.bar}`} aria-hidden="true" />

      <nav className={`${s.rail} ${s.bar}`} aria-label={t("nav.main")}>
        <div className={s.places} ref={rail.box}>
          <span ref={rail.hover} className={`${g.follow} ${s.placeHover}`} aria-hidden="true" />
          <span ref={rail.mark} className={`${g.mark} ${s.placeMark}`} aria-hidden="true" />
          {shown.map((p) => (
            <NavLink key={p.to} to={p.to} end={p.end} className={link} title={p.go ? `${placeText(p, p.title, t)} (${t("goto.chord", { key: p.go.toUpperCase() })})` : placeText(p, p.title, t)}>
              {p.to === "/incidents" && open.length > 0 && <span className={s.count}>{open.length}</span>}
              <Icon name={p.icon} />
              <span>{placeText(p, p.label, t)}</span>
            </NavLink>
          ))}
        </div>
        <UserMenu />
      </nav>
      <span className={`${s.stripeSide} ${s.stripeA} ${s.bar}`} aria-hidden="true" />
      <span className={`${s.stripeSide} ${s.stripeB} ${s.bar}`} aria-hidden="true" />

      <nav className={`${s.tabbar} ${s.bar}`} aria-label={t("nav.main")} ref={tabs.box}>
        <span ref={tabs.mark} className={`${g.mark} ${s.tabMark}`} aria-hidden="true" />
        {shown
          .filter((p) => p.phone)
          .map((p) => (
            <NavLink key={p.to} to={p.to} end={p.end} className={link}>
              {p.to === "/incidents" && open.length > 0 && <span className={s.count}>{open.length}</span>}
              <Icon name={p.icon} />
              <span>{placeText(p, p.label, t)}</span>
            </NavLink>
          ))}
        <MoreMenu places={shown.filter((p) => !p.phone)} />
      </nav>

      <main id="main" className={s.main}>
        {demo && (
          <p className={s.demo} role="note">
            {t("demo.banner")}
          </p>
        )}
        {children}
      </main>
      <GoTo open={goTo} onOpenChange={setGoTo} overview={overview} admin={admin} operator={can(me, "operator")} />
    </div>
  );
}

const severities = ["critical", "high", "medium", "low", "info"] as const;

// AlertButton is the most important control of the frame: how many alerts are open, split by
// severity, and the way to them. With nothing open it is gray.
function AlertButton({ incidents }: { incidents: Overview["incidents"] }) {
  const { t } = useTranslation();
  const bySev = severities
    .map((sev) => ({ sev, n: incidents.filter((i) => i.severity === sev).length }))
    .filter((x) => x.n > 0);
  if (incidents.length === 0) {
    return (
      <Link to="/incidents" className={`${s.alerts} ${s.calm}`}>
        {t("alerts.none")}
      </Link>
    );
  }
  return (
    // The visible text is the name ("1 alert 1 high"): a separate aria-label would not contain it
    // (WCAG 2.5.3, label in name).
    <span className={s.alertGlow}>
    <Link to="/incidents" className={s.alerts}>
      <b className={s.alertCount}>{incidents.length}</b>
      <span className={s.alertWord}>{t("alerts.word", { count: incidents.length })}</span>
      <span className={s.split}>
        {bySev.map((x) => (
          <span key={x.sev}>
            <i className={s.diamond} aria-hidden="true" />
            {t("alerts.split." + x.sev, { count: x.n })}
          </span>
        ))}
      </span>
    </Link>
    </span>
  );
}

// UserMenu is the signed-in user, at the bottom of the side bar: the advanced screen and sign-out.
export function UserMenu() {
  const { t } = useTranslation();
  const me = useMe().data;
  const name = me?.username ?? "";
  const glide = useMenuGlide();
  return (
    <Menu.Root>
      <Menu.Trigger className={s.me} aria-label={name ? undefined : t("nav.account_menu")}>
        <span className={s.avatar} aria-hidden="true">
          {name.slice(0, 2).toUpperCase()}
        </span>
        <span className={s.meName}>{name}</span>
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content className={s.menu} side="right" align="end" sideOffset={8} ref={glide.box}>
          <span ref={glide.mark} className={`${g.follow} ${s.menuMark}`} aria-hidden="true" />
          <AccountItems />
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}

// AccountItems are the entries of the user menu: My settings, Explore (kept out of the way,
// ADR-0010) and sign-out. The phone's "More" menu ends with the same ones.
function AccountItems() {
  const { t } = useTranslation();
  const logout = useLogout();
  const navigate = useNavigate();
  const [logoutFailed, setLogoutFailed] = useState(false);
  return (
    <>
      <Menu.Item className={s.item} onSelect={() => navigate("/settings/me")}>
        <Icon name="settings" size={16} />
        {t("nav.my_settings")}
      </Menu.Item>
      <Menu.Item className={s.item} onSelect={() => navigate("/explore")}>
        <Icon name="explore" size={16} />
        {t("nav.explore")}
      </Menu.Item>
      <Menu.Separator className={s.sep} />
      <Menu.Item
        className={s.item}
        onSelect={async (e) => {
          e.preventDefault(); // stay open: if signing out fails, the menu is where it says so
          setLogoutFailed(false);
          try {
            await logout();
          } catch {
            setLogoutFailed(true);
            return;
          }
          navigate("/login", { replace: true });
        }}
      >
        <Icon name="logout" size={16} />
        {t("nav.logout")}
      </Menu.Item>
      {logoutFailed && (
        <p role="alert" className={s.menuError}>
          {t("nav.logout_failed")}
        </p>
      )}
    </>
  );
}

// MoreMenu is the phone's fifth tab: the places that have no tab of their own, then the user menu's
// entries, so nothing the side bar reaches on a desk is out of reach on a phone.
function MoreMenu({ places: rest }: { places: Place[] }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const here = useLocation().pathname;
  const inside = rest.some((p) => here === p.to || here.startsWith(p.to + "/"));
  const glide = useMenuGlide();
  return (
    <Menu.Root>
      <Menu.Trigger className={inside ? `${s.place} ${s.more} ${s.here}` : `${s.place} ${s.more}`} data-here={inside ? "" : undefined}>
        <Icon name="more" />
        <span>{t("rail.more")}</span>
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content className={s.menu} side="top" align="end" sideOffset={8} ref={glide.box}>
          <span ref={glide.mark} className={`${g.follow} ${s.menuMark}`} aria-hidden="true" />
          {rest.map((p) => (
            <Menu.Item key={p.to} className={s.item} onSelect={() => navigate(p.to)}>
              <Icon name={p.icon} size={16} />
              {placeText(p, p.title, t)}
            </Menu.Item>
          ))}
          {rest.length > 0 && <Menu.Separator className={s.sep} />}
          <AccountItems />
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  );
}

// useMenuGlide is the sliding highlight of a menu (DESIGN.md §10): it sits on the item Radix
// highlights, by the pointer or by the arrow keys, and glides to the next one.
function useMenuGlide() {
  return useGlide<HTMLDivElement>({ items: '[role="menuitem"]', current: "[data-highlighted]" });
}
