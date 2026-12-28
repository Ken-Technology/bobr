// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ModelCard is the card a model's tag opens on the registry's lists (EntityLink's card): the model's types, the
// vendors of its first tier, how many tiers it falls back to and its price, from the registry the list already
// holds, and its calls of the last 24 hours as measure chips: how many, what they cost, and the p95 of a call's time
// with the clock. The three are short, so the card's line holds them and none wraps alone: the range they are of is
// said once, beside the model's name, and in each chip's tooltip. The card counts every call that ran on the model,
// also one under a name the project has no operation for (ingested from an app's own spans): the Operations list's
// footer says those apart from its rows (Operations.tsx, totals), so the two never disagree. The vendors and the
// tiers are of the route a live call runs on (effectiveRoute), as the row's Vendors column beside the card is: a
// vendor that takes batch or flex calls only is no vendor of a live call. The
// range is the one the Operations list's numbers are of (opsUse.ts), so a card over that list and the row under it
// count the same calls, those made under a name the model had too; its link to the calls starts at the same hour.
import { Fragment } from 'react';
import type { ModelSpec } from '../../api/types';
import { howMany } from '../../lib/changeSets';
import { count, duration, totalDecimals } from '../../lib/format';
import { Chip, CostChip } from '../../ui/Chip';
import { callsHref, EntityLink, entityHref } from '../../ui/EntityLink';
import { HoverCard, type HoverCardRow } from '../../ui/HoverCard';
import { OTHER, type QuerySpec, useQuery } from '../analytics/analytics';
import { dayStart, namesOf, RANGE, rowsAsOne } from './opsUse';
import { listPrices, priceText } from './price';
import { byName, effectiveRoute, type Registry, specOf } from './registry';

// The most keys one query answers (internal/analytics/limits.go); the rest fold into one row.
const TOP = 50;

// modelDaySpec is the query of the last 24 hours, of every model: one question for every card of a page.
export function modelDaySpec(now: number = Date.now()): QuerySpec {
  return { grain: 'calls', measures: ['calls', 'call_latency_p95_ms', 'cost_usd'], by: ['model'], since: dayStart(now), limit: TOP, order: '-calls' };
}

const PER_1M = ' per 1M tokens';
const word = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// note is a line the list adds under the chips: where an operation takes the model from.
export function ModelCard({ r, name, note }: { r: Pick<Registry, 'models'>; name: string; note?: string }) {
  const spec = modelDaySpec();
  const day = useQuery(spec);
  const o = byName(r.models, name);
  const m = specOf<ModelSpec>(o);
  const rows: HoverCardRow[] = [];
  if (m.types?.length) rows.push([m.types.length > 1 ? 'Types' : 'Type', m.types.map(word).join(', ')]);
  const { tiers } = effectiveRoute(m);
  const vendors = [...new Set((tiers[0]?.vendors ?? []).map((v) => v.vendor))];
  if (vendors.length) {
    rows.push([vendors.length > 1 ? 'Vendors' : 'Vendor', <>{vendors.map((v, i) => <Fragment key={v}>{i > 0 && ', '}<EntityLink kind="vendor" name={v} preview={false} /></Fragment>)}</>]);
  }
  if (tiers.length > 1) rows.push(['Fallback tiers', count(tiers.length - 1)]);
  const { prices } = listPrices(m);
  // A price per 1M tokens says its unit in the row's label, so the value keeps one line: "$3.00 in, $15.00 out".
  const price = prices.length ? priceText(prices) : '';
  if (price.endsWith(PER_1M)) rows.push(['Per 1M tokens', price.slice(0, -PER_1M.length)]);
  else if (price) rows.push(['Price', price]);
  if (day.error !== undefined) rows.push([`Last ${RANGE}`, <span className="faint">Could not be read</span>]);

  // The rows of the model's names, the ones it had too, are its calls. No row is no call, unless the answer folded
  // the rest into one row: then the model's numbers are not known.
  const names = namesOf(name, o?.former_names);
  const mine = (day.data?.rows ?? []).filter((x) => names.includes(x.keys[0]));
  const folded = !mine.length && day.data?.rows.some((x) => x.keys[0] === OTHER);
  const [calls, p95, cost] = rowsAsOne(mine, { p95: 1 });
  const n = calls ?? 0;
  const inRange = `in the last ${RANGE}`;
  const chips = day.data === undefined || folded ? undefined : n === 0 ? <Chip title={`No calls ${inRange}`}>No calls</Chip> : (
    <>
      <Chip title={`Calls ${inRange}`}>{howMany(n, 'call')}</Chip>
      {cost != null && <CostChip usd={cost} digits={totalDecimals([cost])} title={`What they cost ${inRange}`} />}
      {p95 != null && <Chip icon="clock" title={`The p95 of a call's time ${inRange}`}>{duration(p95)} p95</Chip>}
    </>
  );
  return (
    <HoverCard
      title={name} icon="model" rows={rows} chips={chips} aside={chips && <span className="muted">Last {RANGE}</span>}
      note={o ? note : 'Not in the registry. Calls can still name it.'}
      links={[
        { label: 'Open model', href: entityHref('model', name) },
        { label: `Calls, last ${RANGE}`, href: callsHref({ model: name, since: spec.since }) },
      ]}
    />
  );
}
