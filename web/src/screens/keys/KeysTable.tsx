// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Keys and agents: one table of everything that can spend in the project, its live API keys and agents
// and the people the ledger names as callers, each with its spend this month and its calls in the last
// 7 days, from spend by caller (`GET /admin/v1/spend?by=caller`). Listing and revoking keys need the
// admin role on the server (GET and DELETE /admin/v1/keys), so only an admin reads them: anyone else sees
// the callers and their spend, of no known kind. The API answers a key's first 12 characters, never the
// key: a key is shown once, where it is made.
import { type ReactNode, useEffect, useMemo, useState } from 'react';
import { api } from '../../api/client';
import type { APIKey, Change, Role4Key, SpendReport } from '../../api/types';
import { ago, count, dateShort, money, timeOfDay, utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import type { Column } from '../../ui/DataTable';
import { DataTable } from '../../ui/DataTable';
import { Button, Card, ErrorState, Field, Panel, Pill, Segmented } from '../../ui/kit';
import { headerProblem } from '../registry/registry';
import { refusal, useAll } from '../tenants/tenants';
import { monthStart, revokedOf, type Spender, type SpenderKind, spendersOf, weekStart } from './spenders';

// The role pills of the members list in Settings.
const ROLE_TONE: Record<Role4Key, 'violet' | 'neutral' | 'outline'> = { admin: 'violet', change: 'neutral', read: 'outline', call: 'outline' };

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
      {k.tenant && <Pill title="The tenant the key acts for">tenant {k.tenant}</Pill>}
      {k.grants?.map((g) => <Pill key={g} tone="neutral" title="A grant beyond the key's role">{g}</Pill>)}
    </>
  );
}

// Revoke names the key, says what revoking does, and asks why: the server stores the reason on the
// change. A refusal, such as for the project's last admin key, shows its message and keeps the panel open.
export function Revoke({ k, mine, onClose, onDone }: { k: APIKey; mine: boolean; onClose(): void; onDone(): void }) {
  const [reason, setReason] = useState('');
  const [problem, setProblem] = useState<string>();
  const [busy, setBusy] = useState(false);
  const go = async () => {
    const p = reason.trim() ? headerProblem(reason) : 'Say why you revoke this key.';
    setProblem(p);
    if (p) return;
    setBusy(true);
    try {
      await api.send<APIKey>('DELETE', `/admin/v1/keys/${encodeURIComponent(k.id)}`, undefined, { reason: reason.trim() });
      onDone();
    } catch (e) {
      setProblem(refusal(e));
      setBusy(false);
    }
  };
  return (
    <Panel title={`Revoke key ${k.name}`} onClose={onClose} className="ky-dialog">
      <form className="ky-form" onSubmit={(e) => { e.preventDefault(); void go(); }} noValidate>
        <p className="ky-plain">
          Revoking <span className="mono">{k.name}</span> (<span className="mono">{k.prefix}…</span>, role{' '}
          <span className="mono">{k.role}</span>) stops it at once: its next request gets 401. This cannot be undone, and the
          name is never used again.
        </p>
        {mine && <p className="ky-warn">You are signed in with this key. Revoking it signs you out.</p>}
        <Field label="Reason" error={problem}>
          <input className="input" value={reason} autoComplete="off" autoFocus onChange={(e) => setReason(e.target.value)} />
        </Field>
        <div className="ky-acts">
          <Button variant="primary" type="submit" disabled={busy}>{busy ? 'Revoking...' : 'Revoke key'}</Button>
          <Button onClick={onClose}>Cancel</Button>
        </div>
      </form>
    </Panel>
  );
}

const KIND_WORD: Record<SpenderKind, string> = { key: 'API key', agent: 'Agent', person: 'Person' };

// USED_HINT is the Last used header's hover.
const USED_HINT = 'The last request the key authenticated, to about a minute. People signed in to the app are not keys.';

// A value not known (undefined) sorts under every known one.
const num = (v: number | undefined) => v ?? -1;

// SPENDER_COLUMNS are the table's columns, in order. The quota track adds its column after "Spend this
// month". Last used stays for someone who is not an admin, who sees no keys, so the table is the same for
// everyone. who names who created and revoked each key; mine marks the key you are signed in with. Only an
// admin has the last column: Revoke on a live key, and when a revoked key was revoked.
export const SPENDER_COLUMNS = (opts: { admin: boolean; who: Map<string, Authors>; onRevoke(k: APIKey): void; mine?(k: APIKey): boolean }): Column<Spender>[] => {
  const cols: Column<Spender>[] = [
    {
      key: 'name', header: 'Name', sort: (a, b) => a.name.localeCompare(b.name),
      cell: (r) => (
        <span className="ky-name">
          <span className="mono ky-ell" title={r.key ? `${r.name}, ${r.key.prefix}…` : r.name}>{r.name}</span>
          {r.key && opts.mine?.(r.key) && <Pill tone="amber" title="You are signed in with this key">you</Pill>}
        </span>
      ),
    },
    { key: 'kind', header: 'Kind', cell: (r) => (r.kind ? <span className="ky-nw">{KIND_WORD[r.kind]}</span> : '-'), sort: (a, b) => (a.kind ? KIND_WORD[a.kind] : '').localeCompare(b.kind ? KIND_WORD[b.kind] : '') },
    {
      key: 'role', header: 'Role',
      cell: (r) => r.key ? (
        <span className="ky-bound">
          <Pill tone={ROLE_TONE[r.key.role]}>{r.key.role}</Pill>
          <Bound k={r.key} />
        </span>
      ) : '-',
    },
    {
      key: 'month', header: 'Spend this month', align: 'right', phoneAside: true,
      cell: (r) => (r.month_usd === undefined ? '-' : money(r.month_usd)), sort: (a, b) => num(a.month_usd) - num(b.month_usd),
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
            {by && <> <span className="ky-ell ky-by">by {by}</span></>}
          </span>
        );
      },
      sort: (a, b) => (a.key?.created_at ?? '').localeCompare(b.key?.created_at ?? ''),
    },
    {
      // A key not used since the server started recording, and a person, have no last use: newest first
      // lists them last. stamp, as Created: a last use in another year gives its year.
      key: 'used', header: <span title={USED_HINT}>Last used</span>, hidePhone: true,
      cell: (r) => (r.key?.last_used_at ? <span className="ky-nw" title={`${utcStamp(r.key.last_used_at)} UTC`}>{stamp(r.key.last_used_at)}</span> : '-'),
      sort: (a, b) => (a.key?.last_used_at ?? '').localeCompare(b.key?.last_used_at ?? ''),
    },
  ];
  if (opts.admin) {
    cols.push({
      key: 'actions', header: '', align: 'right',
      cell: (r) => {
        const k = r.key;
        if (!k) return <span />;
        if (k.revoked_at) {
          const v = when(k.revoked_at, opts.who.get(k.name)?.revoked);
          return <span className="ky-when muted" title={`Revoked ${v.title}`}>Revoked {v.text}</span>;
        }
        return <Button size="xs" aria-label={`Revoke key ${k.name}`} onClick={() => opts.onRevoke(k)}>Revoke</Button>;
      },
    });
  }
  return cols;
};

type Show = 'all' | SpenderKind | 'revoked';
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

const TOP = 1000; // the callers one spend answer names; the rest sum into its others row

const plural = (n: number, one: string, many: string) => `${count(n)} ${n === 1 ? one : many}`;

// spendLine says how many callers spent how much this month: the named callers with spend, and more
// when callers past the top 1,000 are summed into the others row and spent too.
function spendLine(r: SpendReport): string {
  let named = 0;
  let total = 0;
  let rest = 0;
  for (const row of r.rows) {
    total += row.cost_usd;
    if (row.others) rest += row.cost_usd;
    else if (row.key && row.cost_usd > 0) named++;
  }
  const who = rest > 0 ? `More than ${plural(named, 'caller', 'callers')}` : plural(named, 'caller', 'callers');
  return `${who} spent ${money(total)} this month.`;
}

// Table draws the filter, the table and the lines under it. keys is undefined for someone who is not an admin.
function Table({ admin, keys, who, month, week, onRevoke, mine }: {
  admin: boolean; keys?: APIKey[]; who: Map<string, Authors>; month: Spend; week: Spend; onRevoke(k: APIKey): void; mine?(k: APIKey): boolean;
}) {
  const [show, setShow] = useState<Show>('all');
  const live = useMemo(() => spendersOf(keys, month.data, week.data), [keys, month.data, week.data]);
  const revoked = useMemo(() => revokedOf(keys, month.data, week.data), [keys, month.data, week.data]);
  const columns = useMemo(() => SPENDER_COLUMNS({ admin, who, onRevoke, mine }), [admin, who, onRevoke, mine]);
  const shown = show === 'revoked' ? revoked : show === 'all' ? live : live.filter((r) => r.kind === show);
  const failed = month.error !== undefined || week.error !== undefined;
  const folded = (month.data?.rows ?? []).some((r) => r.others) || (week.data?.rows ?? []).some((r) => r.others);
  // All and People list callers too: an empty one says nobody made calls only once both answers came.
  const callers = show === 'all' || show === 'person';
  const reading = callers && (month.loading || week.loading);

  const lines: ReactNode[] = [];
  if (month.data) lines.push(spendLine(month.data));
  if (folded) lines.push(`Spend of callers past the top ${count(TOP)} is summed into one row.`);
  if (revoked.length > 0 && show !== 'revoked') lines.push(`${plural(revoked.length, 'revoked key is', 'revoked keys are')} under Revoked.`);
  if (!admin) lines.push('Only an admin sees which callers are keys.');

  return (
    <>
      <div className="ky-filter">
        <Segmented<Show> label="Show" value={show} options={admin ? SHOW : SHOW.slice(0, 1)} onChange={setShow} />
      </div>
      <Card className="ky-card">
        <DataTable label="Keys and agents" rows={shown} columns={columns} rowKey={(r) => r.id} sort={SORT} empty={reading ? 'Reading spend...' : callers && failed ? 'Could not read the callers.' : EMPTY[show]} />
      </Card>
      {failed && (
        <p className="ky-foot ky-failed">
          Could not read spend.{' '}
          <Button size="xs" onClick={() => { if (month.error !== undefined) month.reload(); if (week.error !== undefined) week.reload(); }}>Try again</Button>
        </p>
      )}
      {lines.map((l, i) => <p key={i} className="ky-foot">{l}</p>)}
    </>
  );
}

// AdminTable reads the keys and who made them, and opens the revoke panel from a row. A new round reads
// both again, keeping the rows it has until they answer.
function AdminTable({ month, week, round }: { month: Spend; week: Spend; round: number }) {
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
  const [open, setOpen] = useState<APIKey | null>(null);
  const who = useMemo(() => authors(changes.items), [changes.items]);
  const mine = useMemo(() => (k: APIKey) => me?.kind === 'key' && me.name === k.name, [me]);

  if (keys.error !== undefined) return <ErrorState error={keys.error} onRetry={keys.reload} />;
  if (!keys.data) return <p className="ky-hint">Loading the keys...</p>;
  return (
    <>
      <Table admin keys={Array.isArray(keys.data) ? keys.data : []} who={who} month={month} week={week} onRevoke={setOpen} mine={mine} />
      <p className="ky-hint">
        Create a <span className="mono">change</span> key for an agent on <a className="link" href={href('keys', 'connect')}>Connect an agent</a>,
        and a key of any role with New key.
      </p>
      {open && (
        <Revoke
          key={open.id}
          k={open}
          mine={mine(open)}
          onClose={() => setOpen(null)}
          onDone={() => {
            setOpen(null);
            keys.reload();
            changes.reload();
          }}
        />
      )}
    </>
  );
}

const NO_AUTHORS = new Map<string, Authors>();
const noRevoke = () => {};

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
  return (
    <div className="scroll">
      <div className="content">
        {admin ? <AdminTable month={month} week={week} round={round} /> : <Table admin={false} who={NO_AUTHORS} month={month} week={week} onRevoke={noRevoke} />}
      </div>
    </div>
  );
}
