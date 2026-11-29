// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useTranslation } from "react-i18next";
import { Link } from "react-router";

export default function NotFound() {
  const { t } = useTranslation();
  return (
    <section>
      <h1>{t("notfound.heading")}</h1>
      <p>
        <Link to="/">{t("notfound.back")}</Link>
      </p>
    </section>
  );
}
