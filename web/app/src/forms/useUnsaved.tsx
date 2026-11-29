// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import { useBlocker } from "react-router";
import { Confirm } from "./Confirm";

// useUnsaved holds a navigation away from a form with unsaved changes and asks first (spec 006
// edge case, R4); closing or reloading the tab gets the browser's own question. It returns the
// dialog to render.
export function useUnsaved(dirty: boolean) {
  const { t } = useTranslation();
  const blocker = useBlocker(({ currentLocation, nextLocation }) => dirty && currentLocation.pathname !== nextLocation.pathname);
  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);
  return (
    <Confirm
      open={blocker.state === "blocked"}
      title={t("form.leave_title")}
      body={t("form.leave_body")}
      action={t("form.leave")}
      danger
      onConfirm={() => blocker.proceed?.()}
      onCancel={() => blocker.reset?.()}
    />
  );
}
