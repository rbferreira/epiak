// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { Trans } from "react-i18next";
import { Link } from "react-router";
import { useTimeZone } from "./Time";
import { zoneName } from "./RangePicker";
import s from "./TimeZoneNote.module.css";

// TimeZoneNote says which time zone the times of a page are in, and links to My settings where
// that is changed (spec 035, #103). It sits at the foot of a page that shows times.
export function TimeZoneNote() {
  const tz = useTimeZone();
  return (
    <p className={s.note}>
      <Trans i18nKey="times.line" values={{ zone: zoneName(tz) }} components={{ change: <Link to="/settings/me" /> }} />
    </p>
  );
}
