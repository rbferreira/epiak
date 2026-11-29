// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useMemo } from "react";
import { encodeQR } from "./qr";
import s from "./QRCode.module.css";

// QRCode draws text as a QR code, in the browser (spec 089): one path of dark modules on a light
// square with the standard's four-module quiet zone.
export function QRCode({ text, label }: { text: string; label: string }) {
  const { size, path } = useMemo(() => {
    const m = encodeQR(text);
    let d = "";
    m.forEach((row, y) =>
      row.forEach((dark, x) => {
        if (dark) d += `M${x + 4} ${y + 4}h1v1h-1z`;
      }),
    );
    return { size: m.length + 8, path: d };
  }, [text]);
  return (
    <svg className={s.qr} viewBox={`0 0 ${size} ${size}`} role="img" aria-label={label} shapeRendering="crispEdges">
      <rect width={size} height={size} className={s.paper} />
      <path d={path} className={s.ink} />
    </svg>
  );
}
