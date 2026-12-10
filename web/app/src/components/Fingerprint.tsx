// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { Fragment } from "react";

// Fingerprint writes a certificate's fingerprint (hex bytes joined by colons) so that a long one
// wraps only between bytes: a break opportunity after each colon, and none inside a byte. The
// container must not use `word-break: break-all` (it would allow a break anywhere). The text
// stays whole for copying and for a screen reader.
export function Fingerprint({ value }: { value: string }) {
  const bytes = value.split(":");
  return (
    <>
      {bytes.map((b, i) => (
        <Fragment key={i}>
          {i < bytes.length - 1 ? b + ":" : b}
          {i < bytes.length - 1 && <wbr />}
        </Fragment>
      ))}
    </>
  );
}
