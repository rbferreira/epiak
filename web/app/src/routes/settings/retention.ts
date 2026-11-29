// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What the server keeps, as GET /status describes its storage.
export interface Storage {
  raw_oldest: string | null;
  levels: { resolution: string; oldest: string | null }[];
}

export interface Retention {
  raw_retention_days: number;
  total_retention_days: number;
  history_retention_days: number | null; // null follows the total retention
}

export interface Loss {
  what: "raw" | "total" | "history";
  before: Date; // data older than this goes
}

const day = 86_400_000;

// retentionLoss says what a change of retention will delete (spec 006 story 4, AS3; research R11):
// metrics only when data that old exists, history whenever its retention shrinks (the server does
// not say how old its oldest incident is).
export function retentionLoss(cur: Retention, next: Retention, storage: Storage | undefined, now: Date): Loss[] {
  const out: Loss[] = [];
  const cut = (days: number) => new Date(now.getTime() - days * day);
  const older = (iso: string | null | undefined, before: Date) => !!iso && Date.parse(iso) < before.getTime();
  if (next.raw_retention_days < cur.raw_retention_days) {
    const before = cut(next.raw_retention_days);
    if (older(storage?.raw_oldest, before)) out.push({ what: "raw", before });
  }
  if (next.total_retention_days < cur.total_retention_days) {
    const before = cut(next.total_retention_days);
    if ((storage?.levels ?? []).some((l) => older(l.oldest, before))) out.push({ what: "total", before });
  }
  const history = (r: Retention) => r.history_retention_days ?? r.total_retention_days;
  if (history(next) < history(cur)) out.push({ what: "history", before: cut(history(next)) });
  return out;
}
