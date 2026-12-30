// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The lines under an inbox item's sentence: marks (when it lands, a guess, a copied price, a price set by
// hand), what acting on it touches (when that names an object the sentence does not), by kind ("operations
// support.reply and agents.plan; group support"), and, first and in the text color, what last week's calls cost:
// for a price change, what the new price changes in a week.
import { Fragment, type ReactNode } from 'react';
import { count, money } from '../../lib/format';
import { Chip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import { type StatusRead, statusOf } from '../../ui/status';
import { LINKS, Sentence, sentenceParts } from './Sentence';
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
const GUESS_TIP = 'bobr matched the id by its name and a later stamp; no catalog names it the successor';
const PRICE_TIP = 'Copied from the model it replaces until a catalog lists a price';
const NO_PRICE_TIP = 'No catalog lists a price for it yet, so its calls would be recorded at no cost';

const upper = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// impactText is the week's use as a sentence. For a price change (newPrice) it leads with what the new price changes
// in a week: "$12.24 less a week: last week's 2,904 calls would have cost $48.96 in place of $61.20." The Touches line
// names the operations, so it leaves their count out. No other kind has a new price, so it says what the calls cost:
// "2 operations use it: last week's 1,840 calls cost $3.12."
export function impactText(i: NonNullable<InboxItem['impact']>, newPrice = true): string {
  const old = i.cost_usd_7d;
  const now = i.new_cost_usd_7d;
  if (newPrice) {
    const calls = i.calls_7d === 1 ? "last week's 1 call" : `last week's ${count(i.calls_7d)} calls`;
    if (i.calls_7d === 0) return 'No calls in the last 7 days, so the new price changes no cost yet.';
    if (old === null) return `${upper(calls)}; what the new price changes is unknown.`;
    if (now === null) return `${upper(calls)} cost ${money(old)}; what ${i.calls_7d === 1 ? 'it' : 'they'} would cost at the new price is unknown.`;
    if (Math.abs(now - old) < 0.005) return `The same cost: ${calls} would have cost ${money(old)} either way.`;
    return `${money(Math.abs(now - old))} ${now < old ? 'less' : 'more'} a week: ${calls} would have cost ${money(now)} in place of ${money(old)}.`;
  }
  const parts: string[] = [];
  if (i.operations > 0) parts.push(i.operations === 1 ? '1 operation uses it' : `${count(i.operations)} operations use it`);
  if (i.calls_7d === 0) parts.push('no calls in the last 7 days');
  else parts.push(old === null ? `${count(i.calls_7d)} calls last week` : `last week's ${count(i.calls_7d)} calls cost ${money(old)}`);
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

// Names are a group's names as a sentence, each a link when its kind has a page and plain words when it has none.
function Names({ kind, names, more }: { kind: string; names: string[]; more: number }) {
  const to = LINKS[kind];
  return (
    <>
      {names.map((n, i) => (
        <Fragment key={n}>
          {i > 0 && (i === names.length - 1 && !more ? ' and ' : ', ')}
          {to ? <EntityLink kind={to} name={n} preview={false} /> : n}
        </Fragment>
      ))}
      {more > 0 && ` and ${count(more)} more`}
    </>
  );
}

// FAILING is the word of an open item whose calls fail now: a vendor that refuses bobr's key, and a firing alert. An
// alert can watch cost or latency too, so its word says it is firing, not that calls fail.
const FAILING: Partial<Record<string, string>> = { vendor_key: 'Calls failing', alert: 'Firing' };
// FAILING_KINDS are the kinds whose open items fail now: the red ones, which Home lists before any other.
export const FAILING_KINDS: string[] = Object.keys(FAILING);

// failingWord is what fails now, for an open item whose mark is red: a plain word on the row's last line. The mark
// says the state once, so the word is no chip and has no color of its own. An item that is no longer open has none.
export function failingWord(it: InboxItem): string | undefined {
  return it.state === 'open' ? FAILING[it.kind] : undefined;
}

// itemStatus is an item's mark, first in its row here and on Home. An item that is no longer open reads as
// ui/status.ts reads its state: green once applied ("Applied", or "Applied automatically" by bobr), grey once
// dismissed or undone. status.ts reads "open" as an empty ring, and an open item here waits for a decision: amber
// (status.ts's "Waiting"), or red while its calls fail now ("Failing", the one read this screen adds).
export function itemStatus(it: InboxItem): StatusRead {
  if (it.state !== 'open') return statusOf(it.state);
  return FAILING[it.kind] ? { tone: 'fail', word: 'Failing' } : statusOf('waiting');
}

// saysMore: an item's Touches line shows only when it names an object its sentence does not name already. Project
// settings are never a name in a sentence, so they always count.
function saysMore(item: InboxItem): boolean {
  const named = new Set(sentenceParts(item.title).filter((p) => p.token).map((p) => p.text));
  return item.touches.some((t) => t.kind === 'settings' || !named.has(t.name));
}

export function ItemDetails({ item }: { item: InboxItem }): ReactNode {
  const due = item.due ? dueText(item.due, new Date()) : undefined;
  const marks = [
    due && <Chip key="due" size="sm" tone={due.soon ? 'warn' : 'neutral'}>{due.text}</Chip>,
    item.guess && <Chip key="guess" size="sm" outline title={GUESS_TIP}>A guess from its name</Chip>,
    item.price_confirmed === false && (item.kind === 'new_model'
      ? <Chip key="price" size="sm" tone="warn" title={NO_PRICE_TIP}>No price yet</Chip>
      : <Chip key="price" size="sm" tone="warn" title={PRICE_TIP}>Price not confirmed</Chip>),
    item.set_by_hand && <Chip key="hand" size="sm" outline>Price set by hand</Chip>,
  ].filter(Boolean);
  const groups = saysMore(item) ? touchGroups(item.touches) : [];
  return (
    <>
      {item.impact && <div className="ib-cost">{impactText(item.impact, item.kind === 'price_change')}</div>}
      {/* Only a held source's item carries lines: they read as one paragraph. */}
      {item.lines?.length ? <div className="ib-meta"><Sentence text={item.lines.join(' ')} item={item} /></div> : null}
      {marks.length > 0 && <div className="ib-marks">{marks}</div>}
      {groups.length > 0 && (
        <div className="ib-meta ib-touch">
          <span className="ib-k">Touches</span>
          {groups.map((g, gi) => (
            <Fragment key={g.kind}>
              {gi > 0 && '; '}
              {g.kind === 'settings' && g.names.length === 1 && g.names[0] === 'project'
                ? 'project settings'
                : <>{g.noun} <span className="ib-names"><Names kind={g.kind} names={g.names} more={g.more} /></span></>}
            </Fragment>
          ))}
        </div>
      )}
    </>
  );
}
