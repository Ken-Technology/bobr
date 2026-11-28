// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The retirement map: each model of the project that retires within the window, soonest first, with
// what names it, what it cost over 30 days and its family's newest member. An operation that names a
// model directly never moves by itself, so this is where its owners see what is coming.
import { count, money } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { Card, EmptyState, ErrorState, Segmented, Status } from '../../ui/kit';
import { catalogHref, cut, daysTone, objectHref, signedMoney, sortRetiring, WITHIN, withinOf } from './review';
import type { NamedBy, RetiringList, RetiringRow } from './types';

const LABEL: Record<number, string> = { 30: '30 days', 90: '90 days', 365: '1 year' };
const CHOICES = WITHIN.map((n) => ({ value: String(n), label: LABEL[n] }));

export function WithinControl({ query, go }: { query: URLSearchParams; go(changes: Record<string, string | undefined>): void }) {
  return (
    <Segmented label="Within" value={String(withinOf(query))} options={CHOICES} onChange={(v) => go({ within: v === '90' ? undefined : v })} />
  );
}

function Identity({ id }: { id: string }) {
  return id ? <a className="mono rv-link" href={catalogHref(id)}>{cut(id)}</a> : <span className="faint">-</span>;
}

function Named({ o }: { o: NamedBy }) {
  const link = objectHref(o.kind, o.name);
  return (
    <span className="rv-obj">
      <span className="muted">{cut(o.kind)}</span>{' '}
      {link ? <a className="mono rv-link" href={link}>{cut(o.name)}</a> : <span className="mono">{cut(o.name)}</span>}
    </span>
  );
}

function Successor({ s }: { s: RetiringRow['successor'] }) {
  if (!s) return <span className="faint">-</span>;
  const d = s.delta_monthly_usd;
  return (
    <span className="rv-succ">
      <span className="muted rv-ph">Successor: </span>
      <Identity id={s.identity} /><span className="rv-ph">,</span>{' '}
      <span className="muted">{typeof d === 'number' ? `${signedMoney(d)} a month` : 'unknown'}</span>
    </span>
  );
}

// Row is one retiring model. Its days and successor carry their labels, which only a phone shows: there
// the table has no header.
function Row({ r }: { r: RetiringRow }) {
  return (
    <div className="rv-tr rv-ret">
      <a className="mono rv-link rv-ell" href={href('models', r.model)}>{cut(r.model)}</a>
      <span className="rv-ell rv-id"><Identity id={r.catalog} /></span>
      <span className="rv-days">
        <Status tone={daysTone(r.days_left)}>{r.days_left}<span className="rv-ph">{r.days_left === 1 ? ' day left' : ' days left'}</span></Status>
        <span className="muted">{r.retires_at.slice(0, 10)}</span>
      </span>
      <span className="rv-named">
        {r.named_by.length ? r.named_by.map((o, i) => <Named key={i} o={o} />) : <span className="faint">Nothing</span>}
      </span>
      <span className="rv-num rv-calls">{count(r.calls)}</span>
      <span className="rv-num">{money(r.spend_usd)}</span>
      <Successor s={r.successor} />
    </div>
  );
}

export function Retiring({ query }: { query: URLSearchParams }) {
  const within = withinOf(query);
  const list = useApi<RetiringList>('/admin/v1/catalog/retiring', { within_days: within });
  if (list.error) return <ErrorState error={list.error} onRetry={list.reload} />;
  if (!list.data) return null;
  const rows = sortRetiring(list.data.models ?? []);
  if (!rows.length) return <EmptyState title={`Nothing this project uses retires within ${within} days.`} />;
  return (
    <>
      <p className="muted rv-plain rv-hint">Operations that name a model directly never move by themselves. Move them, or let them name a family.</p>
      <Card className="rv-table">
        <div className="rv-tr rv-ret th">
          <span>Model</span>
          <span className="rv-id">Identity</span>
          <span>Days left</span>
          <span>Named by</span>
          <span className="rv-num rv-calls">Calls (30 days)</span>
          <span className="rv-num">Spend (30 days)</span>
          <span>Successor</span>
        </div>
        {rows.map((r) => <Row key={r.model} r={r} />)}
      </Card>
    </>
  );
}
