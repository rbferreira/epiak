// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { Link } from "react-router";
import { Icon } from "./Icon";
import s from "./BackLink.module.css";

// BackLink is the way back from a detail page to the list it belongs to (#238, as Settings'
// crumbs, spec 030): an arrow and the list's name, above the page's title. A list that keeps its
// search in the URL remembers it with rememberList, so going back finds the list as it was left.
//
// `remembered` names the list whose search was kept when it is not the page `to` itself: the
// containers view of Hosts keeps its search under "/containers" (spec 107), so the way back finds
// it as it was, and without one it opens the view.
export function BackLink({ to, label, remembered }: { to: string; label: string; remembered?: string }) {
  const kept = rememberedSearch(remembered ?? to);
  return (
    <nav className={s.back} aria-label={label}>
      <Link to={kept && remembered ? to.split("?")[0] + kept : to + kept}>
        <Icon name="arrow" size={14} />
        {label}
      </Link>
    </nav>
  );
}

const key = (path: string) => "epiak.back:" + path;

// rememberList keeps a list's search (its filters, sort and view in the URL) for BackLink, on this
// tab only. Storage that is off or full only loses the convenience.
export function rememberList(path: string, search: string) {
  try {
    if (search) sessionStorage.setItem(key(path), search);
    else sessionStorage.removeItem(key(path));
  } catch {
    // no storage: BackLink goes to the list as it opens
  }
}

function rememberedSearch(path: string): string {
  try {
    const v = sessionStorage.getItem(key(path)) ?? "";
    return v && !v.startsWith("?") ? "?" + v : v;
  } catch {
    return "";
  }
}
