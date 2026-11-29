// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import s from "./SortHead.module.css";

// SortHead is a column header that sorts its table: a button inside the th, with aria-sort on the
// th. sort is the column in use and whether it runs from high to low; null means no column, the
// table's own order.
export function SortHead<K extends string>({
  k,
  label,
  sort,
  onSort,
  className,
}: {
  k: K;
  label: string;
  sort: readonly [K, boolean] | null;
  onSort: (k: K) => void;
  className?: string;
}) {
  const on = sort !== null && sort[0] === k;
  return (
    <th scope="col" className={className} aria-sort={on ? (sort[1] ? "descending" : "ascending") : "none"}>
      <button type="button" className={s.sort} onClick={() => onSort(k)}>
        {label}
        {on ? (sort[1] ? " ↓" : " ↑") : ""}
      </button>
    </th>
  );
}
