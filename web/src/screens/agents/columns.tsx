// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the Agents, API keys and People tabs add to the keys table: a key's state for its status icon, each
// caller's error rate over the last 7 days, and the role and the quota as cells of one line.
import type { ReactElement } from 'react';
import type { APIKey, CallRow, Change } from '../../api/types';
import { ago, count, dateTime, money, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { EntityLink, entityHref } from '../../ui/EntityLink';
import { HoverCard, type HoverCardRow } from '../../ui/HoverCard';
import { statusOf, type StatusTone } from '../../ui/status';
import type { QueryResult, QuerySpec } from '../analytics/analytics';
import { grantWords } from '../keys/grants';
import { ROLES, roleLabel } from '../keys/NewKey';
import { errorWords } from '../calls/calls';
import { atLimitWords, limitText, perWindow, type Quota, QuotaBar, quotaClass } from '../keys/quota';
import type { Spender } from '../keys/spenders';
import { callerTerm, callsHref, formerByKey } from './agent';

export type KeyStateName = 'active' | 'idle' | 'stale' | 'blocked' | 'unused' | 'revoked';
export interface KeyState { state: KeyStateName; tone: StatusTone; label: string }

const ACTIVE_MS = 15 * 60_000;
const STALE_MS = 7 * 86_400_000;

// stateOf is a key's state, for its status icon and the Status filter: the one rule the Agents list, an agent's
// page and Home's Agents table read. The API sends no status for a key: which state it is in is worked out from
// its last use and whether a spent quota blocks it, here and nowhere else. The tone and the word of each state
// are the kit's (statusOf); the label adds what the screen knows. last_used_at is the last request the key
// authenticated, on any route and to about a minute, so the words say "used", not "called". calls is how many
// calls the screen counted for the key, when it counted them: the server counts a call at once and may write the
// last use after it, so a key with calls and no last use has just made its first ones and is active, not unused.
export function stateOf(k: APIKey, blocked: boolean, now: Date, calls?: number): KeyState {
  const as = (state: KeyStateName, more: (word: string) => string): KeyState => {
    const { tone, word } = statusOf(state);
    return { state, tone, label: more(word) };
  };
  if (k.revoked_at) return as('revoked', (w) => `${w} ${ago(k.revoked_at!, now)}`);
  if (blocked) return as('blocked', (w) => `${w}: its quota is used up`);
  const used = k.last_used_at;
  if (!used && calls) return as('active', (w) => `${w}: made its first ${calls === 1 ? 'call' : 'calls'}`);
  if (!used) return as('unused', () => 'Not used yet');
  const since = now.getTime() - new Date(used).getTime();
  if (since <= ACTIVE_MS) return as('active', (w) => `${w}: used ${ago(used, now)}`);
  return as(since > STALE_MS ? 'stale' : 'idle', (w) => `${w}: last used ${ago(used, now)}`);
}

// keyState is stateOf for a screen that read the quotas: a quota that blocks and is used up blocks the key.
export function keyState(k: APIKey, quota: Quota | undefined, now: Date, calls?: number): KeyState {
  return stateOf(k, !!quota && quota.share >= 1 && quota.at_limit === 'block', now, calls);
}

export interface ErrorRate { calls: number; rate: number }

// The rate above which a row's error rate is its problem.
export const BAD_RATE = 0.05;
const TOP = 50; // the most callers one query names

// errorRateSpec asks for each caller's calls and error rate since `since`: the TOP callers with the most calls.
export function errorRateSpec(since: string): QuerySpec {
  return { grain: 'calls', measures: ['calls', 'error_rate'], by: ['caller'], since, limit: TOP, order: '-calls' };
}

// errorRates reads that answer by caller. A caller with no calls has no rate, and the row the server folds
// the callers past its limit into is no caller.
export function errorRates(r: QueryResult | undefined): Map<string, ErrorRate> {
  const out = new Map<string, ErrorRate>();
  if (!r) return out;
  const measures = r.columns.filter((c) => c.kind === 'measure').map((c) => c.name);
  const callsAt = measures.indexOf('calls');
  const rateAt = measures.indexOf('error_rate');
  for (const row of r.rows) {
    const calls = row.values[callsAt];
    const rate = row.values[rateAt];
    if (row.keys[0] === '_other' || !calls || rate === null || rate === undefined) continue;
    out.set(row.keys[0], { calls, rate });
  }
  return out;
}

// ratesByKey gives a renamed key the calls it made under its former names: the query counts a caller as its calls
// name it, and a call keeps the name its key had when it was made. changes are the key change rows. The rate of
// the sum is the failed calls of every name over the calls of every name.
export function ratesByKey(rates: Map<string, ErrorRate>, changes: Change[]): Map<string, ErrorRate> {
  const former = formerByKey(changes);
  if (!former.size) return rates;
  const out = new Map(rates);
  for (const [name, had] of former) {
    let calls = 0;
    let failed = 0;
    for (const n of [name, ...had]) {
      const r = rates.get(n);
      if (!r) continue;
      calls += r.calls;
      failed += r.calls * r.rate;
      out.delete(n);
    }
    if (calls > 0) out.set(name, { calls, rate: failed / calls });
  }
  return out;
}

// ErrorCell is a row's error rate: red when it is the row's problem, with the count behind it in its tooltip.
export function ErrorCell({ rate }: { rate?: ErrorRate }): ReactElement {
  if (!rate) return <>-</>;
  const failed = Math.round(rate.rate * rate.calls);
  return (
    <span className={rate.rate > BAD_RATE ? 'ky-err ky-bad' : 'ky-err'} title={`${count(failed)} of ${count(rate.calls)} calls failed`}>
      {percent(rate.rate)}
    </span>
  );
}

// RoleCell is a key's role as one soft tag that holds the role's word ("Change"), a link to Access. It is never
// ringed: a ring is a button's. Its card says what the role may do and lists what else binds the key, its tenant
// and its grants; the count after the chip says there is that much more to read.
export function RoleCell({ k }: { k: APIKey }): ReactElement {
  const grants = k.grants ?? [];
  const more = (k.tenant ? 1 : 0) + grants.length;
  const rows: HoverCardRow[] = [];
  if (k.tenant) rows.push(['Tenant', <EntityLink kind="tenant" name={k.tenant} preview={false} />]);
  if (grants.length) rows.push(['Grants', <>{grants.map((g) => <div key={g}>{grantWords(g)}</div>)}</>]);
  const bound = [k.tenant && `Bound to tenant ${k.tenant}`, grants.length > 0 && `${count(grants.length)} ${grants.length === 1 ? 'grant' : 'grants'}`].filter(Boolean).join(', ');
  return (
    <span className="ky-role">
      <HoverCard title={`Role ${roleLabel(k.role)}`} icon="shield" note={ROLES.find((r) => r.role === k.role)?.text} rows={rows} links={[{ label: 'Open access', href: href('access') }]}>
        <Chip size="sm" href={href('access')}>{roleLabel(k.role)}</Chip>
      </HoverCard>
      {more > 0 && <span className="ky-more" title={bound}>+{count(more)}</span>}
    </span>
  );
}

// What a quota past its limit does to its holder's calls now, in a word for the end of its line.
const OVER: Record<Quota['at_limit'], string> = { block: 'blocked', alert: 'over', switch: 'switched' };

// QuotaLine is a row's quota on one line: a thin bar over "82% of $5,000.00", amber from the quota's alert on,
// and past its limit with what that does to the calls: red only when it blocks them, amber when it lets them
// through, as Home's budgets are (keys/quota.tsx, quotaTone). The whole cell is the link to its budget, and the card
// behind it says the amounts and what happens at the limit. The bar is the quota cell's, the kit's Meter
// (keys/quota.tsx, QuotaBar).
export function QuotaLine({ q }: { q: Quota }): ReactElement {
  const over = q.share >= 1;
  const window = q.window === 'day' ? ` ${perWindow(q.window)}` : '';
  const text = `${percent(q.share)} of ${limitText(q.limit_usd)}${window}${over ? `, ${OVER[q.at_limit]}` : ''}`;
  const card = (
    <HoverCard title={q.budget} mono icon="budget"
      chips={<Chip size="sm">{money(q.spent_usd)} of {limitText(q.limit_usd)} {perWindow(q.window)}</Chip>}
      note={`At the limit: ${atLimitWords(q)}. Alerts at ${percent(q.alert_at)}.`}
      links={[{ label: 'Open budget', href: entityHref('budget', q.budget) }]} />
  );
  return (
    <EntityLink kind="budget" name={q.budget} mono={false} card={card} className="ky-quota">
      <span className={quotaClass(q)}>
        <QuotaBar q={q} />
        <span className="qt-t qt-nw">{text}</span>
      </span>
    </EntityLink>
  );
}

// How many of a caller's newest failed attempts the card asks for: it shows the first. More than one, so the read
// is a list's and not the one-row poll a first call is waited for with.
const FAILED_ROWS = 5;

// LastFailure is the caller's newest failed attempt, for its card: what failed and on which vendor, and when. It is
// read when the card opens and not before, since it is drawn only then. A caller with no failed attempt the ledger
// keeps says so.
function LastFailure({ name, former, now }: { name: string; former: string[]; now: Date }): ReactElement {
  const failed = useApi<{ calls: CallRow[] }>('/admin/v1/calls', { q: `${callerTerm(name, former)} -status:ok`, limit: FAILED_ROWS });
  if (!failed.data) return <span className="muted">{failed.error !== undefined ? 'Could not be read' : 'Loading'}</span>;
  const last = failed.data.calls[0];
  if (!last) return <>None kept</>;
  const what = last.error_kind ? errorWords(last.error_kind) : last.status === 'refused' ? 'Refused' : 'Failed';
  return (
    <>
      {what}{last.vendor ? ` on ${last.vendor}` : ''}
      {last.started_at && <>, <time className="ky-ct" dateTime={last.started_at} title={dateTime(last.started_at)}>{ago(last.started_at, now)}</time></>}
    </>
  );
}

// AgentLink is a key's name in a list: the link to its page, and on hover or keyboard focus a card with what the
// row does not say: its state in words (the row has the icon), its quota with the bar and the amounts behind the
// row's percent, what the quota does at its limit, and its last failure with its time. What the row's own cells
// say (the client, the role, the calls, the spend, the error rate) is not said again. Then the ways on. former are
// the names a renamed key had: its calls open under them too, and its last failure is looked for under them.
// quota is the caller's quota, when the list read one for it. rate is no longer drawn: the row's cell has it.
export function AgentLink({ row, state, now, former = [], quota }: { row: Spender; state: KeyState; rate?: ErrorRate; now: Date; former?: string[]; quota?: Quota }): ReactElement {
  const to = href('agents', row.name);
  const k = row.key;
  const rows: HoverCardRow[] = [
    // The label says the quota's window, so the amounts under the bar keep to one line of the card.
    [quota ? (quota.window === 'day' ? 'Daily quota' : 'Monthly quota') : 'Quota', quota
      ? <span className="ky-cq"><QuotaBar q={quota} /><span>{money(quota.spent_usd)} of {limitText(quota.limit_usd)}</span></span>
      : k?.revoked_at ? 'None' : 'None: it may spend without a limit of its own'],
    ...(quota ? [['At the limit', `${atLimitWords(quota)[0].toUpperCase()}${atLimitWords(quota).slice(1)}`] as HoverCardRow] : []),
    ['Last failure', <LastFailure name={row.name} former={former} now={now} />],
  ];
  return (
    <HoverCard title={row.name} icon="bot" note={state.label} rows={rows}
      links={[{ label: 'Open agent', href: to }, { label: 'Open its calls', href: callsHref(row.name, former, now) }]}>
      <a className="ent ky-ell" href={to} title={k ? `${row.name}, ${k.prefix}…` : row.name}>{row.name}</a>
    </HoverCard>
  );
}
