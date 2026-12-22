// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// A tab that outlived a release asks for a screen's code under a name the new build does not
// serve, and the screen cannot open (spec 004, FR-032a; #821). When the server's page names
// another build than the one running, loading the page again opens the screen: the address is
// already the screen's.

export interface Build {
  // The server's page as it is now, or "" when it cannot be had.
  page: () => Promise<string>;
  // The entry script of the build running in this tab, as its page named it.
  running: () => string | null;
  reload: () => void;
}

const browser: Build = {
  page: () => fetch("/", { cache: "no-store" }).then((r) => (r.ok ? r.text() : "")),
  running: () => document.querySelector('script[type="module"][src]')?.getAttribute("src") ?? null,
  reload: () => window.location.reload(),
};

// onNewBuild wraps the import of a screen's code. It reloads only when the server answers with a
// page of another build: a server that is away, or a build that is itself broken, shows the
// failure. Nothing can loop, since after the reload the two builds are the same.
export function onNewBuild<T>(load: () => Promise<T>, build: Build = browser): () => Promise<T> {
  return () =>
    load().catch(async (failure: unknown) => {
      const mine = build.running();
      const page = await build.page().catch(() => "");
      if (!mine || !page || page.includes(mine)) throw failure;
      build.reload();
      // The page is leaving: the wait stays on screen instead of the failure.
      return new Promise<T>(() => {});
    });
}
