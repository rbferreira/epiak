// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useId, type InputHTMLAttributes } from "react";
import s from "./Page.module.css";

type Props = InputHTMLAttributes<HTMLInputElement> & { label: string };

export function Field({ label, ...input }: Props) {
  const id = useId();
  return (
    <div className={s.field}>
      <label htmlFor={id}>{label}</label>
      <input id={id} {...input} />
    </div>
  );
}
