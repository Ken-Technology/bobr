// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// EntityLink is how a screen names a thing that has a page of its own: an operation, a model, a prompt,
// a budget, a tenant, a run and the rest. The name links to that page, in the color of the text around
// it, and for the kinds people often need a fact or two about (an operation's group and model, a
// tenant's spend), a hover or a keyboard focus opens a small preview with those facts, the last 7 days of
// calls and spend, and a link to those calls. The card is a non-modal popover: the down arrow moves focus
// into it, and Escape or tabbing out of it brings focus back to the name. callsHref is the call list for
// a set of filters, the link a number takes to the calls behind it. Styled by styles/entity.css.
import { type AnchorHTMLAttributes, type FocusEvent, Fragment, type KeyboardEvent, type MouseEvent, type ReactNode, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type { ApiObject, ObjectKind, SpendReport } from '../api/types';
import { count, money } from '../lib/format';
import { useObjects, useSharedGet } from '../lib/objects';
import { href } from '../shell/route';
import '../styles/entity.css';

export type EntityKind =
  | 'operation' | 'group' | 'model' | 'vendor' | 'tenant' | 'prompt' | 'budget' | 'experiment' | 'dataset'
  | 'run' | 'judge' | 'label' | 'trace' | 'batch' | 'alert';

const NOUN: Record<EntityKind, string> = {
  operation: 'Operation', group: 'Group', model: 'Model', vendor: 'Vendor', tenant: 'Tenant', prompt: 'Prompt',
  budget: 'Budget', experiment: 'Experiment', dataset: 'Dataset', run: 'Eval run', judge: 'Judge', label: 'Rubric',
  trace: 'Trace', batch: 'Batch job', alert: 'Alert',
};

// entityHref is the page of a thing. A group has no page of its own: it opens the operations list
// filtered to it. A vendor opens its page.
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

const DAY = 86_400_000;
const PREVIEW_DAYS = 7;
const OPEN_MS = 350;
const CLOSE_MS = 150;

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

// Usage is the 7-day calls and spend of a kind the spend report sums by.
function Usage({ kind, name }: { kind: EntityKind; name: string }) {
  const since = sinceDays(PREVIEW_DAYS);
  const spend = useSharedGet<SpendReport>('/admin/v1/spend', { by: kind, since: since.iso, limit: 1000 });
  if (spend.error !== undefined) return <div className="hc-row"><span>Last 7 days</span><span className="faint">Could not be read</span></div>;
  if (spend.data === undefined) return <div className="hc-row"><span>Last 7 days</span><span className="faint">Loading</span></div>;
  const row = spend.data.rows.filter((r) => r.key === name && !r.others);
  const calls = row.reduce((n, r) => n + r.calls, 0);
  const cost = row.reduce((n, r) => n + r.cost_usd, 0);
  return (
    <div className="hc-row">
      <span>Last 7 days</span>
      <span>{calls ? `${count(calls)} ${calls === 1 ? 'call' : 'calls'} · ${money(cost)}` : <span className="faint">No calls</span>}</span>
    </div>
  );
}

function PreviewBody({ kind, name }: { kind: EntityKind; name: string }) {
  const { facts, missing } = useFacts(kind, name);
  const by = CALLS_BY[kind];
  return (
    <>
      <div className="hc-h">
        <span className="hc-k">{NOUN[kind]}</span>
        <span className="hc-n mono">{name}</span>
      </div>
      {missing && <p className="hc-note">Not in the registry. Calls can still name it.</p>}
      {(facts.length > 0 || by) && (
        <div className="hc-rows">
          {facts.map(([l, v]) => <div key={l} className="hc-row"><span>{l}</span><span>{v}</span></div>)}
          {by && <Usage kind={kind} name={name} />}
        </div>
      )}
      <div className="hc-f">
        {kind !== 'group' && <a href={entityHref(kind, name)}>Open {NOUN[kind].toLowerCase()}</a>}
        {kind === 'group' && <a href={entityHref(kind, name)}>Its operations</a>}
        {by && <a href={callsHref({ [by]: name, since: sinceDays(PREVIEW_DAYS).day })}>Calls, last 7 days</a>}
      </div>
    </>
  );
}

// place puts the card under the link, or over it when there is no room below, inside the window.
function place(anchor: DOMRect, card: { w: number; h: number }): { left: number; top: number } {
  const gap = 6;
  const left = Math.max(8, Math.min(anchor.left, window.innerWidth - card.w - 8));
  const below = anchor.bottom + gap;
  const top = below + card.h > window.innerHeight - 8 && anchor.top - gap - card.h > 8 ? anchor.top - gap - card.h : below;
  return { left, top };
}

type LinkProps = Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href'>;

// MONO are the kinds whose name is an id: a catalog model id, and the ids of a run, a trace and a batch.
const MONO: EntityKind[] = ['model', 'run', 'trace', 'batch'];

// EntityLink names kind's name and links to its page. children replace the name as the text (the name
// stays the preview's title). mono sets the name in the code font; by default only an id is (a model, a
// run, a trace, a batch), and the name of anything else is plain. preview (default: the kinds that have
// one) opens the preview card on hover and on keyboard focus; Escape or leaving closes it. With the card
// open, the down arrow moves focus to its first link, and Escape, Tab past its last link or Shift+Tab
// before its first brings focus back to the name and closes it. A link drawn inside another link's
// preview has none.
export function EntityLink({ kind, name, children, mono = MONO.includes(kind), preview, className, ...rest }:
  { kind: EntityKind; name: string; children?: ReactNode; mono?: boolean; preview?: boolean } & LinkProps) {
  const has = (preview ?? true) && PREVIEW.includes(kind);
  const [open, setOpen] = useState(false);
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null);
  const a = useRef<HTMLAnchorElement>(null);
  const card = useRef<HTMLDivElement>(null);
  const timer = useRef<number | undefined>(undefined);
  const id = useId();

  const later = (fn: () => void, ms: number) => {
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(fn, ms);
  };
  // inside is whether el is the link or in the card, where focus keeps the card open.
  const inside = (el: EventTarget | null) => el instanceof Node && (!!a.current?.contains(el) || !!card.current?.contains(el));
  // back brings focus from the card to the link and closes the card. Clearing the timer after the focus
  // keeps that focus from opening the card again.
  const back = () => {
    a.current?.focus();
    window.clearTimeout(timer.current);
    setOpen(false);
  };
  const shut = () => (card.current?.contains(document.activeElement) ? back() : setOpen(false));
  useEffect(() => () => window.clearTimeout(timer.current), []);
  useEffect(() => {
    if (!open) return;
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        shut();
      }
    };
    const onScroll = () => shut();
    document.addEventListener('keydown', onKey);
    window.addEventListener('scroll', onScroll, true);
    return () => {
      document.removeEventListener('keydown', onKey);
      window.removeEventListener('scroll', onScroll, true);
    };
  }, [open]);
  // The card is placed when it opens and again whenever its size changes (its rows load after it opens),
  // so a card flipped over the link stays over it and inside the window.
  useLayoutEffect(() => {
    const link = a.current;
    const c = card.current;
    if (!open || !link || !c) return setPos(null);
    const measure = () => setPos(place(link.getBoundingClientRect(), { w: c.offsetWidth, h: c.offsetHeight }));
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(measure);
    ro.observe(c);
    return () => ro.disconnect();
  }, [open]);

  // The preview's handlers call the caller's own too.
  const events = has ? {
    onMouseEnter: (e: MouseEvent<HTMLAnchorElement>) => {
      rest.onMouseEnter?.(e);
      later(() => setOpen(true), OPEN_MS);
    },
    onMouseLeave: (e: MouseEvent<HTMLAnchorElement>) => {
      rest.onMouseLeave?.(e);
      later(() => setOpen(false), CLOSE_MS);
    },
    onFocus: (e: FocusEvent<HTMLAnchorElement>) => {
      rest.onFocus?.(e);
      if (e.currentTarget.matches(':focus-visible')) later(() => setOpen(true), OPEN_MS);
    },
    onBlur: (e: FocusEvent<HTMLAnchorElement>) => {
      rest.onBlur?.(e);
      if (!inside(e.relatedTarget)) later(() => setOpen(false), CLOSE_MS);
    },
    onKeyDown: (e: KeyboardEvent<HTMLAnchorElement>) => {
      rest.onKeyDown?.(e);
      const first = open && e.key === 'ArrowDown' ? card.current?.querySelector<HTMLElement>('a[href]') : null;
      if (first) {
        e.preventDefault();
        window.clearTimeout(timer.current);
        first.focus();
      }
    },
  } : {};

  // Tab past the card's last link, or Shift+Tab before its first, goes back to the link: the card sits at
  // the end of the page, where Tab would go on from.
  const cardKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key !== 'Tab') return;
    const links = e.currentTarget.querySelectorAll<HTMLElement>('a[href]');
    if (e.target === links[e.shiftKey ? 0 : links.length - 1]) {
      e.preventDefault();
      back();
    }
  };

  return (
    <>
      <a {...rest} {...events} ref={a} href={entityHref(kind, name)}
        className={['ent', mono && 'mono', className].filter(Boolean).join(' ')}
        aria-describedby={open ? id : rest['aria-describedby']}>
        {children ?? name}
      </a>
      {open && createPortal(
        <div ref={card} id={id} role="dialog" aria-label={`${NOUN[kind]} ${name}`} className="hc"
          style={pos ? { left: pos.left, top: pos.top } : { visibility: 'hidden' }}
          onMouseEnter={() => window.clearTimeout(timer.current)} onMouseLeave={() => later(() => setOpen(false), CLOSE_MS)}
          onBlur={(e) => {
            if (!inside(e.relatedTarget)) later(() => setOpen(false), CLOSE_MS);
          }}
          onKeyDown={cardKeyDown}>
          <PreviewBody kind={kind} name={name} />
        </div>,
        document.body,
      )}
    </>
  );
}
