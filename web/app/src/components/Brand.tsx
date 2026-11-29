// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import s from "./Page.module.css";

// The product name is a name, not a text to translate.
const NAME = "Epiak";

// BrandBand tops the card of the screens before a session: the name in a piece of the frame, as
// in the top bar, so the screen's heading never competes with it.
export function BrandBand() {
  return <div className={s.band}>{NAME.toUpperCase()}</div>;
}

export function Brand() {
  return (
    <div className={s.brand}>
      <img src="/favicon.svg" alt="" />
      <span>{NAME}</span>
    </div>
  );
}
