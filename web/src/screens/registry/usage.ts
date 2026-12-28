// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// usageSince is where a week of use starts: the 7 days an inbox item's impact sums (its calls_7d and cost_7d), as
// whole UTC days, the way the spend report sums them. The demo's spend fixtures read it, so the demo's inbox and its
// spend report agree. The registry's own pages say the last 24 hours instead, as its lists do (opsUse.ts:
// useOpsUse, useDayUse), and the entity previews ask for their own window (ui/EntityLink.tsx).
const DAY = 86_400_000;
export const USAGE_DAYS = 7;

// usageSince is 00:00 UTC six days back: the moment the request asks from, and its day for the calls link.
export function usageSince(): { iso: string; day: string } {
  const t = Math.floor(Date.now() / DAY) * DAY - (USAGE_DAYS - 1) * DAY;
  const iso = new Date(t).toISOString();
  return { iso: iso.replace(/\.\d+Z$/, 'Z'), day: iso.slice(0, 10) };
}
