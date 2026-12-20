// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Keys and agents: one table of everything that can spend in the project, its live API keys and agents,
// the people the ledger names as callers, bobr's own callers and every caller with a quota, each with its
// spend this month and its calls in the last 7 days, from spend by caller (`GET /admin/v1/spend?by=caller`). Listing keys and every key write need
// the admin role on the server, so only an admin reads them and ticks rows to act on them (KeysBulk.tsx):
// anyone else sees the callers and their spend, of no known kind. Each row shows its quota too
// (`GET /admin/v1/quotas`), a budget limited to that caller. The API answers a key's first 12
// characters, never the key: a key is shown once, where it is made.
import { type ReactNode, useEffect, useMemo, useState } from 'react';
import type { APIKey, Change, SpendReport } from '../../api/types';
import { ago, count, dateShort, money, timeOfDay, utcStamp } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { useBulk } from '../../ui/BulkBar';
import type { Column } from '../../ui/DataTable';
import { DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { Button, Card, ErrorState, Pill, Segmented } from '../../ui/kit';
import { callerLink } from '../spend/data';
import { useAll } from '../tenants/tenants';
import { keyActions } from './KeysBulk';
import { GrantPill } from './grants';
import { type Quota, QuotaCell, useQuotas } from './quota';
import { monthStart, revokedOf, type Spender, type SpenderKind, spendersOf, weekStart } from './spenders';

// Authors is who created a key and who revoked it, from the key's change rows.
export interface Authors { created?: string; revoked?: string }

// authors reads key changes and answers who created and who revoked each key, by name. A key name is
// never reused in a project, so a name stands for one key. A create has no before; a revoke has no after.
export function authors(changes: Change[]): Map<string, Authors> {
  const out = new Map<string, Authors>();
  for (const c of changes) {
    if (c.kind !== 'key') continue;
    const a = out.get(c.name) ?? {};
    if (c.before == null) a.created = c.actor;
    else if (c.after == null) a.revoked = c.actor;
    out.set(c.name, a);
  }
  return out;
}

// stamp is when a key was made or revoked: "3 h ago" within a day, then the date, with the year when it
// isn't now's: "Nov 26", "Nov 26, 2025".
export function stamp(iso: string, now: Date = new Date()): string {
  const d = new Date(iso);
  if (now.getTime() - d.getTime() < 86_400_000 || d.getFullYear() === now.getFullYear()) return ago(iso, now);
  return `${dateShort(iso)}, ${d.getFullYear()}`;
}

// stampFull is the date and time in full, for the hover: "Nov 26, 2025, 14:03".
export function stampFull(iso: string): string {
  return `${dateShort(iso)}, ${new Date(iso).getFullYear()}, ${timeOfDay(iso).slice(0, 5)}`;
}

// when is a created or revoked cell: the date and who, and for the hover the full date and time and who.
function when(iso: string, by?: string): { text: string; title: string } {
  const who = by ? ` by ${by}` : '';
  return { text: stamp(iso) + who, title: stampFull(iso) + who };
}

function Bound({ k }: { k: APIKey }) {
  return (
    <>
      {k.tenant && <Pill tone="neutral" title="The tenant the key acts for">tenant <EntityLink kind="tenant" name={k.tenant} preview={false} /></Pill>}
      {k.grants?.map((g) => <GrantPill key={g} grant={g} />)}
    </>
  );
}

const KIND_WORD: Record<SpenderKind, string> = { key: 'API key', agent: 'Agent', person: 'Person', bobr: 'bobr itself' };

// BOBR_HINT is the hover of the kind of bobr's own callers.
const BOBR_HINT = 'Calls bobr makes on its own: evals for its eval runs, catalog for its catalog probes.';

// QUOTA_LINE is the line under the table when a row has a quota: why its bar and Spend differ.
export const QUOTA_LINE = "A quota counts only the calls this project pays for with its own vendor keys, in its own day or month. Spend counts every call this month, a tenant's own key included.";

// USED_HINT is the Last used header's hover.
const USED_HINT = 'The last request the key authenticated, to about a minute. People signed in to the app are not keys.';

// A value not known (undefined) sorts under every known one.
const num = (v: number | undefined) => v ?? -1;

// local and domain split an email at its @ for "by": the part before it shows, the rest only on a phone. A key's
// name has no @ and shows whole.
const local = (s: string) => (s.includes('@') ? s.slice(0, s.indexOf('@')) : s);
const domain = (s: string) => (s.includes('@') ? s.slice(s.indexOf('@')) : '');

// SPENDER_COLUMNS are the table's columns, in order. The Quota column follows Spend, this month's; it shows
// no value while the quotas load or when they could not be read. quotas are the callers' quotas by name.
// Last used stays for someone who is not an admin, who sees no keys, so the table is the same for
// everyone. who names who created and revoked each key; mine marks the key you are signed in with. Under
// Revoked, an admin's last column says when and by whom each key was revoked.
export const SPENDER_COLUMNS = (opts: {
  admin: boolean; who: Map<string, Authors>; mine?(k: APIKey): boolean; revoked?: boolean; quotas?: Map<string, Quota>;
}): Column<Spender>[] => {
  const cols: Column<Spender>[] = [
    {
      key: 'name', header: 'Name', sort: (a, b) => a.name.localeCompare(b.name),
      cell: (r) => (
        <span className="ky-name">
          <a className="ent mono ky-ell" href={callerLink(r.name, new Date())} title={r.key ? `${r.name}, ${r.key.prefix}…` : r.name}>{r.name}</a>
          {r.key && opts.mine?.(r.key) && <Pill tone="amber" title="You are signed in with this key">you</Pill>}
        </span>
      ),
    },
    { key: 'kind', header: 'Kind', cell: (r) => (r.kind ? <span title={r.kind === 'bobr' ? BOBR_HINT : undefined}>{KIND_WORD[r.kind]}</span> : '-'), sort: (a, b) => (a.kind ? KIND_WORD[a.kind] : '').localeCompare(b.kind ? KIND_WORD[b.kind] : '') },
    {
      key: 'role', header: 'Role',
      cell: (r) => r.key ? (
        <span className="ky-bound">
          <Pill tone="neutral">{r.key.role}</Pill>
          <Bound k={r.key} />
        </span>
      ) : '-',
    },
    {
      key: 'month', header: 'Spend', align: 'right', phoneAside: true,
      cell: (r) => (r.month_usd === undefined ? '-' : money(r.month_usd)), sort: (a, b) => num(a.month_usd) - num(b.month_usd),
    },
    {
      // Sorted by the share used, a row with no quota under every row with one.
      key: 'quota', header: 'Quota',
      cell: (r) => (opts.quotas ? <QuotaCell q={opts.quotas.get(r.name)} linkBudget /> : '-'),
      sort: (a, b) => num(opts.quotas?.get(a.name)?.share) - num(opts.quotas?.get(b.name)?.share),
    },
    {
      key: 'calls', header: 'Calls, 7 days', align: 'right',
      cell: (r) => (r.calls_7d === undefined ? '-' : count(r.calls_7d)), sort: (a, b) => num(a.calls_7d) - num(b.calls_7d),
    },
    {
      key: 'created', header: 'Created',
      // The date, and who under it, so the table keeps to its card at 1280 px with Last used beside it.
      cell: (r) => {
        if (!r.key) return '-';
        const by = opts.who.get(r.name)?.created;
        return (
          <span className="ky-when" title={when(r.key.created_at, by).title}>
            <span className="ky-ell">{stamp(r.key.created_at)}</span>
            {by && <> <span className="ky-ell ky-by">by {local(by)}{domain(by) && <span className="ky-at">{domain(by)}</span>}</span></>}
          </span>
        );
      },
      sort: (a, b) => (a.key?.created_at ?? '').localeCompare(b.key?.created_at ?? ''),
    },
    {
      // A key not used since the server started recording, and a person, have no last use: newest first
      // lists them last. stamp, as Created: a last use in another year gives its year.
      key: 'used', header: <span title={USED_HINT}>Last used</span>,
      cell: (r) => (r.key?.last_used_at ? <span className="ky-nw" title={`${utcStamp(r.key.last_used_at)} UTC`}>{stamp(r.key.last_used_at)}</span> : '-'),
      sort: (a, b) => (a.key?.last_used_at ?? '').localeCompare(b.key?.last_used_at ?? ''),
    },
  ];
  if (opts.admin && opts.revoked) {
    cols.push({
      key: 'revoked', header: '', align: 'right',
      cell: (r) => {
        if (!r.key?.revoked_at) return <span />;
        const v = when(r.key.revoked_at, opts.who.get(r.key.name)?.revoked);
        return <span className="ky-when muted" title={`Revoked ${v.title}`}>Revoked {v.text}</span>;
      },
    });
  }
  return cols;
};

// bobr's own callers show under All only.
type Show = 'all' | Exclude<SpenderKind, 'bobr'> | 'revoked';
const SHOW: { value: Show; label: string }[] = [
  { value: 'all', label: 'All' }, { value: 'key', label: 'API keys' }, { value: 'agent', label: 'Agents' },
  { value: 'person', label: 'People' }, { value: 'revoked', label: 'Revoked' },
];
const EMPTY: Record<Show, string> = {
  all: 'No live keys, and nobody made calls this month.', key: 'No live API keys.', agent: 'No live agents.',
  person: 'No person without a key made calls this month.', revoked: 'No revoked keys.',
};
const SORT = { key: 'month', dir: 'desc' } as const;

type Spend = { data?: SpendReport; error?: unknown; loading: boolean; reload(): void };
type Quotas = ReturnType<typeof useQuotas>;

const TOP = 1000; // the callers one spend answer names; the rest sum into its others row

const plural = (n: number, one: string, many: string) => `${count(n)} ${n === 1 ? one : many}`;

// spendLine says how many of the callers listed under All spent how much this month: "3 of 7 callers spent $9.00
// this month.", or "More than 3 callers" when callers past the top 1,000 spent too. It counts only the callers
// listed, so a revoked key that spent this month, which shows under Revoked, is not one of them; the amount is the
// month's whole spend, as Spend shows it.
function spendLine(r: SpendReport, listed: Set<string>): string {
  let named = 0;
  let total = 0;
  let rest = 0;
  for (const row of r.rows) {
    total += row.cost_usd;
    if (row.others) rest += row.cost_usd;
    else if (row.key && listed.has(row.key) && row.cost_usd > 0) named++;
  }
  const who = rest > 0 ? `More than ${plural(named, 'caller', 'callers')}` : `${count(named)} of ${plural(listed.size, 'caller', 'callers')}`;
  return `${who} spent ${money(total)} this month.`;
}

// Table draws the filter, the table and the lines under it. keys is undefined for someone who is not an
// admin. An admin ticks rows outside Revoked, and the bar above the table holds the list's actions.
function Table({ admin, keys, who, month, week, quotas, mine, reload }: {
  admin: boolean; keys?: APIKey[]; who: Map<string, Authors>; month: Spend; week: Spend; quotas: Quotas; mine?(k: APIKey): boolean; reload?(): void;
}) {
  const [show, setShow] = useState<Show>('all');
  // A caller's quota by name; none while the quotas load or when they could not be read. Each caller with
  // a quota has a row, with calls or not.
  const byCaller = useMemo(
    () => (quotas.data ? new Map(quotas.data.flatMap((q) => (q.caller !== undefined ? [[q.caller, q] as const] : []))) : undefined),
    [quotas.data],
  );
  const live = useMemo(() => spendersOf(keys, month.data, week.data, [...(byCaller?.keys() ?? [])]), [keys, month.data, week.data, byCaller]);
  const revoked = useMemo(() => revokedOf(keys, month.data, week.data), [keys, month.data, week.data]);
  const columns = useMemo(() => SPENDER_COLUMNS({ admin, who, mine, revoked: show === 'revoked', quotas: byCaller }), [admin, who, mine, show, byCaller]);
  const shown = show === 'revoked' ? revoked : show === 'all' ? live : live.filter((r) => r.kind === show);
  // A revoked key takes no action, so Revoked has no boxes.
  const selectable = admin && show !== 'revoked';
  const sel = useSelection(show, shown.map((r) => r.id));
  const actions = useMemo(() => keyActions({ admin, quotas: quotas.data }), [admin, quotas.data]);
  const bulk = useBulk({ noun: 'keys and agents', actions, picked: shown.filter((r) => sel.selected.has(r.id)), onClear: sel.clear, reload });
  const failed = month.error !== undefined || week.error !== undefined;
  const folded = (month.data?.rows ?? []).some((r) => r.others) || (week.data?.rows ?? []).some((r) => r.others);
  // All and People list callers too: an empty one says nobody made calls only once both answers came.
  const callers = show === 'all' || show === 'person';
  const reading = callers && (month.loading || week.loading);

  // One line of figures (who spent how much, the revoked keys), then what a quota counts.
  const lines: ReactNode[] = [];
  const figures = [
    month.data ? spendLine(month.data, new Set(live.map((r) => r.name))) : '',
    revoked.length > 0 && show !== 'revoked' ? `${plural(revoked.length, 'revoked key is', 'revoked keys are')} under Revoked.` : '',
  ].filter(Boolean).join(' ');
  if (figures) lines.push(figures);
  if (folded) lines.push(`Spend of callers past the top ${count(TOP)} is summed into one row.`);
  if (byCaller && byCaller.size > 0) lines.push(QUOTA_LINE);
  if (!admin) lines.push('Only an admin sees which callers are keys.');

  return (
    <>
      {bulk.banner}
      <div className="ky-filter">
        <Segmented<Show> label="Show" value={show} options={admin ? SHOW : SHOW.slice(0, 1)} onChange={setShow} />
      </div>
      <Card className="ky-card">
        {selectable && bulk.bar}
        <DataTable label="Keys and agents" rows={shown} columns={columns} rowKey={(r) => r.id} sort={SORT}
          selected={selectable ? sel.selected : undefined} onSelect={selectable ? sel.onSelect : undefined}
          empty={reading ? 'Reading spend...' : callers && failed ? 'Could not read the callers.' : EMPTY[show]} />
      </Card>
      {failed && (
        <p className="ky-foot ky-failed">
          Could not read spend.{' '}
          <Button size="xs" onClick={() => { if (month.error !== undefined) month.reload(); if (week.error !== undefined) week.reload(); }}>Try again</Button>
        </p>
      )}
      {quotas.error !== undefined && (
        <p className="ky-foot ky-failed">
          Could not read the quotas. <Button size="xs" onClick={quotas.reload}>Try again</Button>
        </p>
      )}
      {lines.map((l, i) => <p key={i} className="ky-foot">{l}</p>)}
      {bulk.drawer}
    </>
  );
}

// AdminTable reads the keys and who made them. A new round reads both again, keeping the rows it has until
// they answer. After a bulk write it reads the keys, their changes, both spend answers and the quotas again:
// a rename moves a key's spend and its quota to its new name.
function AdminTable({ month, week, quotas, round }: { month: Spend; week: Spend; quotas: Quotas; round: number }) {
  const me = useSession().principal;
  const keys = useApi<APIKey[]>('/admin/v1/keys');
  // Who created and revoked each key comes from the change log; without it the rows only lose their "by".
  const changes = useAll<Change>('/admin/v1/changes', 'changes', { kind: 'key' });
  const { reload: reloadKeys } = keys;
  const { reload: reloadChanges } = changes;
  useEffect(() => {
    if (!round) return;
    reloadKeys();
    reloadChanges();
  }, [round, reloadKeys, reloadChanges]);
  const who = useMemo(() => authors(changes.items), [changes.items]);
  const mine = useMemo(() => (k: APIKey) => me?.kind === 'key' && me.name === k.name, [me]);
  const reload = () => {
    keys.reload();
    changes.reload();
    month.reload();
    week.reload();
    quotas.reload();
  };

  if (keys.error !== undefined) return <ErrorState error={keys.error} onRetry={keys.reload} />;
  if (!keys.data) return <p className="ky-hint">Loading the keys...</p>;
  return <Table admin keys={Array.isArray(keys.data) ? keys.data : []} who={who} month={month} week={week} quotas={quotas} mine={mine} reload={reload} />;
}

const NO_AUTHORS = new Map<string, Authors>();

// KeysTable is the Keys and agents table: for an admin every key and person, else the callers and their spend.
// round counts the keys made since the page opened: each new one reads the keys again.
export function KeysTable({ round = 0 }: { round?: number }) {
  const admin = can(useSession(), 'admin');
  // The month and the week start where the page opened, so the two reads stay the same.
  const [since] = useState(() => {
    const now = new Date();
    return { month: monthStart(now), week: weekStart(now) };
  });
  const month = useApi<SpendReport>('/admin/v1/spend', { by: 'caller', since: since.month, limit: TOP });
  const week = useApi<SpendReport>('/admin/v1/spend', { by: 'caller', since: since.week, limit: TOP });
  const quotas = useQuotas();
  return (
    <div className="scroll">
      <div className="content">
        {admin
          ? <AdminTable month={month} week={week} quotas={quotas} round={round} />
          : <Table admin={false} who={NO_AUTHORS} month={month} week={week} quotas={quotas} />}
      </div>
    </div>
  );
}
