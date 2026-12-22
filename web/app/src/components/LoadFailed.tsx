// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import f from "../routes/Form.module.css";

// LoadFailed says a list could not be read, so that a failed load is not taken for an empty list.
// It shows only while there is nothing older to show.
export function LoadFailed({ query }: { query: { isError: boolean; data: unknown } }) {
  const { t } = useTranslation();
  if (!query.isError || query.data !== undefined) return null;
  return (
    <p className={f.error} role="alert">
      {t("common.load_failed")}
    </p>
  );
}
