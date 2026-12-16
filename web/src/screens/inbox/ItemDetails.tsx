// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The lines under an inbox item's sentence: marks (when it lands, a guess, a copied price, a price set by
// hand), what acting on it touches, by kind ("operations support.reply and agents.plan; group support"),
// and what last week's calls would have cost at the new price.
import { Fragment, type ReactNode } from 'react';
import { count, money } from '../../lib/format';
import { type EntityKind, EntityLink } from '../../ui/EntityLink';
import { Pill } from '../../ui/kit';
import type { InboxItem } from './types';

const SHOWN = 3;
const DAY = 86_400_000;

// NOUNS names each kind an item touches, singular and plural. A kind not here is its own word.
const NOUNS: Record<string, [string, string]> = {
  operation: ['operation', 'operations'], model: ['model', 'models'], vendor: ['vendor', 'vendors'], group: ['group', 'groups'],
  budget: ['budget', 'budgets'], alert: ['alert', 'alerts'], judge: ['judge', 'judges'], family: ['family', 'families'],
  override: ['override', 'overrides'], variant: ['variant', 'variants'], settings: ['settings', 'settings'],
  rate_limit: ['rate limit', 'rate limits'], eval_run: ['run', 'runs'], source: ['source', 'sources'],
};
// LINKS are the touched kinds with a page of their own.
const LINKS: Partial<Record<string, EntityKind>> = {
  operation: 'operation', group: 'group', model: 'model', vendor: 'vendor', budget: 'budget', alert: 'alert', judge: 'judge', eval_run: 'run',
};
const GUESS_TIP = 'bobr matched the id by its name and a later stamp; no catalog names it the successor';
const PRICE_TIP = 'Copied from the model it replaces until a catalog lists a price';
const NO_PRICE_TIP = 'No catalog lists a price for it yet, so its calls would be recorded at no cost';

const upper = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// impactText is the week's use as a sentence. For a price change (newPrice) it says what those calls would have
// cost at the new price: "2 operations use it: last week's 2,904 calls would have cost $48.96 in place of $61.20,
// $12.24 less." No other kind has a new price, so it says what they cost: "2 operations use it: last week's 1,840
// calls cost $3.12."
export function impactText(i: NonNullable<InboxItem['impact']>, newPrice = true): string {
  const parts: string[] = [];
  if (i.operations > 0) parts.push(i.operations === 1 ? '1 operation uses it' : `${count(i.operations)} operations use it`);
  const calls = `last week's ${count(i.calls_7d)} calls`;
  const old = i.cost_usd_7d;
  const now = i.new_cost_usd_7d;
  if (i.calls_7d === 0) parts.push('no calls in the last 7 days');
  else if (!newPrice) parts.push(old === null ? `${count(i.calls_7d)} calls last week` : `${calls} cost ${money(old)}`);
  else if (old === null || now === null) parts.push(`${calls}; what they would cost at the new price is unknown`);
  else if (Math.abs(now - old) < 0.005) parts.push(`${calls} would have cost the same, ${money(old)}`);
  else parts.push(`${calls} would have cost ${money(now)} in place of ${money(old)}, ${money(Math.abs(now - old))} ${now < old ? 'less' : 'more'}`);
  return `${upper(parts.join(': '))}.`;
}

// dueText is how far a date (YYYY-MM-DD) is from today, in whole UTC days: "In 31 days", "Tomorrow",
// "Today", "Yesterday", "3 days ago". soon is true for today and later.
export function dueText(due: string, now: Date): { text: string; soon: boolean } {
  const today = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate());
  const [y, m, d] = due.split('-').map(Number);
  const days = Math.round((Date.UTC(y, m - 1, d) - today) / DAY);
  const text = days > 1 ? `In ${count(days)} days` : days === 1 ? 'Tomorrow' : days === 0 ? 'Today'
    : days === -1 ? 'Yesterday' : `${count(-days)} days ago`;
  return { text, soon: days >= 0 };
}

// touchGroups puts what an item touches into one group per kind, in the order each kind first appears,
// with up to three names each and how many more there are.
export function touchGroups(t: InboxItem['touches']): { kind: string; noun: string; names: string[]; more: number }[] {
  const byKind = new Map<string, string[]>();
  for (const r of t) {
    const names = byKind.get(r.kind) ?? [];
    if (!names.includes(r.name)) names.push(r.name);
    byKind.set(r.kind, names);
  }
  return [...byKind].map(([kind, names]) => {
    const word = kind.replace(/_/g, ' ');
    const [one, many] = NOUNS[kind] ?? [word, `${word}s`];
    return { kind, noun: names.length === 1 ? one : many, names: names.slice(0, SHOWN), more: Math.max(0, names.length - SHOWN) };
  });
}

// Names are a group's names as a sentence, each a link when its kind has a page.
function Names({ kind, names, more }: { kind: string; names: string[]; more: number }) {
  const to = LINKS[kind];
  return (
    <>
      {names.map((n, i) => (
        <Fragment key={n}>
          {i > 0 && (i === names.length - 1 && !more ? ' and ' : ', ')}
          {to ? <EntityLink kind={to} name={n} preview={false} /> : <span className="mono">{n}</span>}
        </Fragment>
      ))}
      {more > 0 && ` and ${count(more)} more`}
    </>
  );
}

export function ItemDetails({ item }: { item: InboxItem }): ReactNode {
  const due = item.due ? dueText(item.due, new Date()) : undefined;
  const marks = [
    due && <Pill key="due" tone={due.soon ? 'amber' : 'neutral'}>{due.text}</Pill>,
    item.guess && <Pill key="guess" title={GUESS_TIP}>A guess from its name</Pill>,
    item.price_confirmed === false && (item.kind === 'new_model'
      ? <Pill key="price" tone="amber" title={NO_PRICE_TIP}>No price yet</Pill>
      : <Pill key="price" tone="amber" title={PRICE_TIP}>Price not confirmed</Pill>),
    item.set_by_hand && <Pill key="hand">Price set by hand</Pill>,
  ].filter(Boolean);
  const groups = touchGroups(item.touches);
  return (
    <>
      {item.lines?.map((line) => <div key={line} className="ib-meta">{line}</div>)}
      {marks.length > 0 && <div className="ib-marks">{marks}</div>}
      {groups.length > 0 && (
        <div className="ib-meta">
          <span className="ib-k">Touches</span>
          {groups.map((g, gi) => (
            <Fragment key={g.kind}>
              {gi > 0 && '; '}
              {g.kind === 'settings' && g.names.length === 1 && g.names[0] === 'project'
                ? 'project settings'
                : <>{g.noun} <Names kind={g.kind} names={g.names} more={g.more} /></>}
            </Fragment>
          ))}
        </div>
      )}
      {item.impact && <div className="ib-meta">{impactText(item.impact, item.kind === 'price_change')}</div>}
    </>
  );
}
