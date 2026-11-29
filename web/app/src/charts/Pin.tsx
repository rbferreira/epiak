// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { ApiError, post } from "../api/client";
import s from "./Chart.module.css";
import { ShowOnPanel } from "./ShowOnPanel";

// PinnedInput is what a pinned chart stores (research R9): a definition, not data.
export type PinnedInput =
  | { title: string; kind: "host"; host: string; chart: string; period: string }
  | { title: string; kind: "query"; expr: string; unit: string; period: string };

// Pin puts a chart on the user's "My charts" (FR-023); beside it an administrator can show the
// chart on a panel (spec 024).
export function Pin({ chart }: { chart: PinnedInput }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const pin = useMutation({
    mutationFn: () => post("/me/charts", chart),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["mycharts"] }),
  });
  const label = pin.isSuccess ? t("pin.done") : pin.error ? (pin.error instanceof ApiError ? pin.error.message : t("pin.failed")) : t("pin.pin");
  return (
    <>
      <button
        type="button"
        className={s.reset}
        onClick={() => pin.mutate()}
        disabled={pin.isPending || pin.isSuccess}
        title={pin.error instanceof ApiError ? pin.error.message : undefined}
      >
        {pin.error && !(pin.error instanceof ApiError) ? t("pin.failed") : label}
      </button>
      <ShowOnPanel charts={[chart]} />
    </>
  );
}
