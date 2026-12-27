// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// EntityLink is how a screen names a thing that has a page of its own: an operation, a model, a prompt,
// a budget, a tenant, a run and the rest. The name links to that page, in the color of the text around
// it, or, as a tag beside a row or a step, as one outlined chip with the kind's icon. For the kinds people
// often need a fact or two about (an operation's group and model, a tenant's spend), a hover or a keyboard
// focus opens a small card with those facts, the last 7 days of calls and spend, and a link to those
// calls; a screen that knows more passes its own card. The card is HoverCard's (ui/HoverCard.tsx): the down
// arrow moves focus into it, and Escape or tabbing out of it brings focus back to the name. callsHref is
// the call list for a set of filters, the link a number takes to the calls behind it.
import { type AnchorHTMLAttributes, Fragment, type ReactNode } from 'react';
import type { ApiObject, ObjectKind, SpendReport } from '../api/types';
import { count, money } from '../lib/format';
import { useObjects, useSharedGet } from '../lib/objects';
import { href } from '../shell/route';
import { HoverCard, type HoverCardRow, useHoverCard } from './HoverCard';
import { Icon, type IconName } from './Icon';
import '../styles/chip.css';
import '../styles/entity.css';

export type EntityKind =
  | 'operation' | 'group' | 'model' | 'vendor' | 'tenant' | 'prompt' | 'budget' | 'experiment' | 'dataset'
  | 'run' | 'judge' | 'label' | 'trace' | 'batch' | 'alert'
  | 'agent' | 'user' | 'session' | 'suite' | 'family' | 'catalog';

const NOUN: Record<EntityKind, string> = {
  operation: 'Operation', group: 'Group', model: 'Model', vendor: 'Vendor', tenant: 'Tenant', prompt: 'Prompt',
  budget: 'Budget', experiment: 'Experiment', dataset: 'Dataset', run: 'Eval run', judge: 'Judge', label: 'Rubric',
  trace: 'Trace', batch: 'Batch job', alert: 'Alert',
  agent: 'Agent', user: 'User', session: 'Session', suite: 'Suite', family: 'Family', catalog: 'Catalog model',
};

// entityHref is the page of a thing. A group has no page of its own: it opens the operations list
// filtered to it. A vendor opens its page. An agent's name here is its key id, which is its address; the
// words a person reads are the link's children: <EntityLink kind="agent" name={key.id}>{key.name}</EntityLink>.
// A user and a session are the ones the traces carry. A suite has no page either: it opens its eval runs. A
// catalog model's name is its identity, a path ("fake/large-1"), each part a part of the address.
export function entityHref(kind: EntityKind, name: string): string {
  switch (kind) {
    case 'operation': return href('operations', name);
    case 'group': return `${href('operations')}?group=${encodeURIComponent(name)}`;
    case 'model': return href('models', name);
    case 'vendor': return href('vendors', name);
    case 'tenant': return href('tenants', name);
    case 'prompt': return href('prompts', name);
    case 'budget': return href('budget', name);
    case 'experiment': return href('experiments', name);
    case 'dataset': return href('datasets', name);
    case 'run': return href('evals', 'runs', name);
    case 'judge': return href('judges', name);
    case 'label': return href('labels', name);
    case 'trace': return href('traces', 't', name);
    case 'batch': return href('batch', name);
    case 'alert': return href('alerts', name);
    case 'agent': return href('agents', name);
    case 'user': return href('traces', 'users', name);
    case 'session': return href('traces', 'sessions', name);
    case 'suite': return `${href('evals')}?suite=${encodeURIComponent(name)}`;
    case 'family': return href('families', name);
    case 'catalog': return href('catalog', ...name.split('/'));
  }
}

// CallFilters are the call list's filters a link can carry; since and until are days ("2026-12-01") or
// moments. Empty values are left out.
export type CallFilters = Partial<Record<'operation' | 'group' | 'model' | 'vendor' | 'tenant' | 'status' | 'outcome' | 'payer' | 'job_id' | 'since' | 'until', string>>;

// callsHref is the call list with filters: callsHref({ operation: 'support.reply', since: '2026-12-01' }) is
// "#/calls?operation=support.reply&since=2026-12-01".
export function callsHref(filters: CallFilters = {}): string {
  const q = Object.entries(filters).filter(([, v]) => v).map(([k, v]) => `${k}=${encodeURIComponent(v!)}`).join('&');
  return href('calls') + (q ? `?${q}` : '');
}

// The kinds the call list can filter by, and the spend report can sum by.
const CALLS_BY: Partial<Record<EntityKind, keyof CallFilters>> = { operation: 'operation', group: 'group', model: 'model', vendor: 'vendor', tenant: 'tenant' };
// The kinds with a preview: those with facts a list often needs, or with calls to count.
const PREVIEW: EntityKind[] = ['operation', 'group', 'model', 'vendor', 'tenant', 'prompt'];

// KIND_ICON is the icon of each kind: in a tag, and in the tile of its card.
const KIND_ICON: Record<EntityKind, IconName> = {
  operation: 'ops', group: 'layers', model: 'model', vendor: 'vendor', tenant: 'users', prompt: 'prompt', budget: 'budget',
  experiment: 'flask', dataset: 'table', run: 'eval', judge: 'scale', label: 'label', trace: 'trace', batch: 'stack', alert: 'bell',
  agent: 'bot', user: 'user', session: 'timeline', suite: 'check-circle', family: 'graph', catalog: 'book',
};

const DAY = 86_400_000;
const PREVIEW_DAYS = 7;

// sinceDays is 00:00 UTC n-1 days back, so every preview on a page shares one request per kind.
function sinceDays(n: number): { iso: string; day: string } {
  const t = Math.floor(Date.now() / DAY) * DAY - (n - 1) * DAY;
  const iso = new Date(t).toISOString();
  return { iso: iso.replace(/\.\d+Z$/, 'Z'), day: iso.slice(0, 10) };
}

type Fact = [label: string, value: ReactNode];
const specOf = <T,>(o: ApiObject | undefined) => (o?.spec ?? {}) as unknown as T;
const byName = (list: ApiObject[] | undefined, name: string) => list?.find((o) => o.name === name);
// word is a type in sentence case, as the lists write it: "chat" is "Chat".
const word = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// useFacts are the preview's rows for a registry object: what a list beside it most often leaves out.
function useFacts(kind: EntityKind, name: string): { facts: Fact[]; missing: boolean; loading: boolean } {
  const objKind: ObjectKind | undefined = kind === 'operation' || kind === 'group' || kind === 'model' || kind === 'vendor' || kind === 'prompt' ? kind : undefined;
  const list = useObjects(objKind ?? 'operation');
  const groups = useObjects('group');
  const ops = useObjects('operation');
  if (!objKind) return { facts: [], missing: false, loading: false };
  const o = byName(list.data, name);
  const facts: Fact[] = [];
  if (kind === 'operation' && o) {
    const s = specOf<{ group?: string; type?: string; settings?: { model?: string } }>(o);
    if (s.group) facts.push(['Group', <EntityLink kind="group" name={s.group} preview={false} />]);
    if (s.type) facts.push(['Type', word(s.type)]);
    const own = s.settings?.model;
    const fromGroup = s.group ? specOf<{ settings?: { model?: string } }>(byName(groups.data, s.group)).settings?.model : undefined;
    const m = own ?? fromGroup;
    if (m) facts.push(['Model', <><EntityLink kind="model" name={m} preview={false} />{!own && <span className="faint"> from group</span>}</>]);
  } else if (kind === 'group' && o) {
    const m = specOf<{ settings?: { model?: string } }>(o).settings?.model;
    if (m) facts.push(['Model', <EntityLink kind="model" name={m} preview={false} />]);
    const n = (ops.data ?? []).filter((x) => specOf<{ group?: string }>(x).group === name).length;
    facts.push(['Operations', count(n)]);
  } else if (kind === 'model' && o) {
    const s = specOf<{ types?: string[]; route?: { vendors?: { vendor?: string }[] }[] }>(o);
    if (s.types?.length) facts.push([s.types.length > 1 ? 'Types' : 'Type', s.types.map(word).join(', ')]);
    const vendors = [...new Set((s.route?.[0]?.vendors ?? []).flatMap((v) => (v.vendor ? [v.vendor] : [])))];
    if (vendors.length) {
      facts.push([vendors.length > 1 ? 'Vendors' : 'Vendor', <>{vendors.map((v, i) => <Fragment key={v}>{i > 0 && ', '}<EntityLink kind="vendor" name={v} preview={false} /></Fragment>)}</>]);
    }
    if (s.route && s.route.length > 1) facts.push(['Fallback tiers', count(s.route.length - 1)]);
  } else if (kind === 'vendor' && o) {
    const a = specOf<{ adapter?: string }>(o).adapter;
    if (a) facts.push(['Adapter', a]);
  } else if (kind === 'prompt' && o) {
    const t = specOf<{ type?: string }>(o).type;
    if (t) facts.push(['Type', word(t)]);
  }
  return { facts, missing: !o && list.data !== undefined, loading: list.data === undefined && list.error === undefined };
}

// Usage is the 7-day calls and spend of a kind the spend report sums by, as the value of the card's row.
function Usage({ kind, name }: { kind: EntityKind; name: string }) {
  const since = sinceDays(PREVIEW_DAYS);
  const spend = useSharedGet<SpendReport>('/admin/v1/spend', { by: kind, since: since.iso, limit: 1000 });
  if (spend.error !== undefined) return <span className="faint">Could not be read</span>;
  if (spend.data === undefined) return <span className="faint">Loading</span>;
  const row = spend.data.rows.filter((r) => r.key === name && !r.others);
  const calls = row.reduce((n, r) => n + r.calls, 0);
  const cost = row.reduce((n, r) => n + r.cost_usd, 0);
  return calls ? <>{`${count(calls)} ${calls === 1 ? 'call' : 'calls'} · ${money(cost)}`}</> : <span className="faint">No calls</span>;
}

// MONO are the kinds whose name is an id: a model id, a catalog identity, and the ids of a run, a trace and a batch.
const MONO: EntityKind[] = ['model', 'run', 'trace', 'batch', 'catalog'];

// PreviewBody is the card of a kind that has one: its facts from the registry and its last 7 days.
function PreviewBody({ kind, name }: { kind: EntityKind; name: string }) {
  const { facts, missing } = useFacts(kind, name);
  const by = CALLS_BY[kind];
  const rows: HoverCardRow[] = by ? [...facts, ['Last 7 days', <Usage kind={kind} name={name} />]] : facts;
  return (
    <HoverCard
      title={name} mono={MONO.includes(kind)} icon={KIND_ICON[kind]} rows={rows}
      note={missing ? 'Not in the registry. Calls can still name it.' : undefined}
      links={[
        { label: kind === 'group' ? 'Its operations' : `Open ${NOUN[kind].toLowerCase()}`, href: entityHref(kind, name) },
        ...(by ? [{ label: 'Calls, last 7 days', href: callsHref({ [by]: name, since: sinceDays(PREVIEW_DAYS).day }) }] : []),
      ]}
    />
  );
}

type LinkProps = Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href'>;

// EntityLink names kind's name and links to its page. children replace the name as the text (the name
// stays the card's title). mono sets the name in the code font; by default only an id is (a model, a
// run, a trace, a batch), and the name of anything else is plain.
// variant "text" (default) is a link in the color of its text; "tag" is the record's tag beside a row or a
// step: one outlined chip, the kind's icon and the name, the whole chip the link.
// preview (default: the kinds that have one) opens the card on hover and on keyboard focus; Escape or
// leaving closes it, and it never opens on a touch screen. card is a screen's own card for this record: a
// <HoverCard title icon rows links /> with no children, or any node; it replaces the built-in one and
// gives a kind without one (a trace, an alert, a budget, an agent, a user, a session, a suite, a family, a
// catalog model) a card. With the card open, the down arrow moves
// focus to its first link, and Escape, Tab past its last link or Shift+Tab before its first brings focus
// back to the name and closes it. A link drawn inside another link's card has none.
export function EntityLink({ kind, name, children, mono = MONO.includes(kind), preview, variant = 'text', card, className, ...rest }:
  { kind: EntityKind; name: string; children?: ReactNode; mono?: boolean; preview?: boolean; variant?: 'text' | 'tag'; card?: ReactNode } & LinkProps) {
  const own = card !== undefined && card !== null && card !== false;
  const has = (preview ?? true) && (own || PREVIEW.includes(kind));
  const hover = useHoverCard<HTMLAnchorElement>({
    on: has, label: `${NOUN[kind]} ${name}`, card: own ? card : <PreviewBody kind={kind} name={name} />, own: rest,
  });
  const tag = variant === 'tag';
  const cls = tag ? ['chip', 'ol', className] : ['ent', mono && 'mono', className];
  return (
    <>
      <a {...rest} {...hover.events} ref={hover.ref} href={entityHref(kind, name)}
        className={cls.filter(Boolean).join(' ')}
        aria-describedby={hover.open ? hover.id : rest['aria-describedby']}>
        {tag && <Icon name={KIND_ICON[kind]} size={12} />}
        {tag && mono ? <span className="mono">{children ?? name}</span> : children ?? name}
      </a>
      {hover.portal}
    </>
  );
}
