// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Live load: what the gateway sees of each vendor's model now (GET /admin/v1/capacity, read again
// every 30 seconds), drawn next to the limits a model's route sets, with the circuits open now and a note on
// what each column is. Limits are edited in the route; this only shows them.
import { Fragment, type ReactNode, useEffect, useRef } from 'react';
import { ApiError } from '../../api/client';
import type { ModelSpec, RouteVendor } from '../../api/types';
import { circuitOf, circuitWords, type OpenCircuit } from '../../lib/breaker';
import { ago, count, NONE } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { type Column, DataTable } from '../../ui/DataTable';
import { Button } from '../../ui/kit';
import { StatusMark } from '../../ui/StatusIcon';
import {
  barScale, type CapacityList, type CapacityMember, holdLeft, holdOf, isNotBuilt, learned, type VendorHold,
} from '../capacity/capacity';
import './load.css';
import { syncRoute } from './registry';
import { limitsText } from '../../ui/RouteView';

const RELOAD_MS = 30_000;

// useCapacity reads the pool members and holds for a model or a vendor, and reads them again every 30 seconds
// while the caller is on screen. A refresh that fails keeps the last answer for the same filter in data, with
// the error beside it: one failed read does not empty the screen.
export function useCapacity(filter: { model?: string; vendor?: string }): { data?: CapacityList; error?: unknown; reload(): void } {
  const r = useApi<CapacityList>('/admin/v1/capacity', filter);
  const { reload } = r;
  const key = JSON.stringify(filter);
  const last = useRef<{ key: string; data: CapacityList } | undefined>(undefined);
  if (r.data) last.current = { key, data: r.data };
  const data = r.data ?? (last.current?.key === key ? last.current.data : undefined);
  useEffect(() => {
    const t = setInterval(reload, RELOAD_MS);
    return () => clearInterval(t);
  }, [reload]);
  return { data, error: r.error, reload };
}

// tierName is a route tier's place in words, as the route view and Used by count it: "Tier 0, first choice", "Tier 1, fallback".
export function tierName(i: number): string {
  return i === 0 ? 'Tier 0, first choice' : `Tier ${i}, fallback`;
}

// loadText is the calls in flight against the learned limit, in whole numbers: "9 in flight of 24 learned". The
// meter's title and value text keep the learned limit's decimal.
export function loadText(m: Pick<CapacityMember, 'concurrency' | 'in_flight'>): string {
  return `${count(m.in_flight)} in flight of ${count(m.concurrency)} learned`;
}

// LoadMeter is the learned limit as a bar scaled to barScale, with a line at the calls in flight and a tick at
// the ceiling when the bar reaches it, then text: loadText unless the caller says otherwise.
export function LoadMeter({ m, text = loadText(m) }: { m: CapacityMember; text?: string }) {
  const scale = barScale(m);
  const at = (n: number) => `${Math.min(100, Math.max(0, (n / scale) * 100))}%`;
  const value = `${learned(m.concurrency)} of ceiling ${count(m.ceiling)}, ${count(m.in_flight)} in flight`;
  return (
    <span className="ld-lim">
      <span
        className="ld-meter"
        role="meter"
        aria-label={`${m.vendor} learned limit`}
        aria-valuemin={0}
        aria-valuenow={m.concurrency}
        aria-valuemax={m.ceiling}
        aria-valuetext={value}
        title={`Learned limit ${value}`}
      >
        <span className="ld-track">
          <i style={{ width: at(m.concurrency) }} />
          {m.in_flight > 0 && <b style={{ left: at(m.in_flight) }} />}
          {m.ceiling <= scale && <span className="ld-ceil" />}
        </span>
      </span>
      <span className="ld-lt">{text}</span>
    </span>
  );
}

// whole keeps a part of a cell's words on one line: its spaces do not break.
const whole = (part: string) => part.replace(/ /g, '\u00a0');

// HoldText is a vendor's hold as a row shows it: the app's status mark in amber, as it ends on its own, with its
// words. "held, 8 min left", or "tenant key held, 4 min left" when the hold is on a tenant's key, which the title
// names. Where the table is tight, the time goes under the hold, each part whole, so the model page's table fits
// its card.
function HoldText({ hold, now }: { hold: VendorHold; now: Date }) {
  return (
    <StatusMark tone="warn" size={14} className="ld-hold" title={hold.key_id ? `Key ${hold.key_id}` : undefined}
      word={`${whole(hold.key_id ? 'tenant key held,' : 'held,')} ${whole(holdLeft(hold, now))}`} />
  );
}

// CircuitText is a route entry's open circuit as its Load now cell shows it, after the meter: the app's status mark
// with the circuit's words, red while bobr sends nothing there, amber once the next call tries the vendor again.
// Nothing when none is open.
export function CircuitText({ c, now }: { c?: OpenCircuit; now: Date }) {
  if (!c) return null;
  return <StatusMark tone={c.trial ? 'warn' : 'fail'} size={14} className="ld-circ" word={circuitWords(c, now.getTime())} />;
}

// rateLimit is the calls and tokens a minute bobr holds a member to, each part whole ("500 calls", "200,000 tokens"),
// and where that number came from: "from the vendor's headers" when the vendor's headers stated it in the last 10
// minutes, else "set on the route". Undefined when bobr holds the member to neither.
export function rateLimit(m: Pick<CapacityMember, 'rpm' | 'tpm' | 'limits_source'>): { parts: string[]; source: string } | undefined {
  const parts = [m.rpm > 0 && `${count(m.rpm)} calls`, m.tpm > 0 && `${count(m.tpm)} tokens`].filter((p): p is string => !!p);
  if (!parts.length) return undefined;
  return { parts, source: m.limits_source === 'vendor_header' ? "from the vendor's headers" : 'set on the route' };
}

// RateLimit is a Limit a minute cell: "500 calls · 200,000 tokens a minute", breaking only between its parts, then where
// it came from on a small grey line. A member bobr holds to neither is the dash every empty cell shows, never a blank.
export function RateLimit({ m }: { m: Pick<CapacityMember, 'rpm' | 'tpm' | 'limits_source'> }) {
  const r = rateLimit(m);
  if (!r) return <span className="none">{NONE}</span>;
  const last = r.parts.length - 1;
  return (
    <span className="ld-rate">
      <span>{r.parts.map((p, i) => <Fragment key={p}>{i > 0 && ' · '}<span className="ld-nw">{i === last ? `${p} a minute` : p}</span></Fragment>)}</span>
      <small>{r.source}</small>
    </span>
  );
}

// last429Text is when the vendor last answered 429 as a rate limit, then how many times in the last hour:
// "38 min ago, 1 in the last hour". The time has no bound and a restarted process forgets it, so with no time it
// is the count alone, or "None recorded".
export function last429Text(m: Pick<CapacityMember, 'last_rate_limit_at' | 'rate_limits_last_hour'>, now: Date): string {
  const n = m.rate_limits_last_hour;
  const hour = n > 0 ? `${count(n)} in the last hour` : '';
  if (!m.last_rate_limit_at) return hour || 'None recorded';
  return [ago(m.last_rate_limit_at, now), hour].filter(Boolean).join(', ');
}

// Whole keeps each part of a cell's words whole, so "None recorded" or "38 min ago" never breaks.
export function Whole({ text }: { text: string }) {
  return <>{text.split(', ').map((p, i) => <Fragment key={i}>{i > 0 && ', '}<span className="ld-nw">{p}</span></Fragment>)}</>;
}

// loadNote is the note under the model page's Load now table and the vendor page's Limits and load table: what Load
// now counts, then what each word the rows show means, and only those: a stopped or trying circuit (lib/breaker.ts),
// a billing hold (VendorHold), an entry with no reading. The other columns say what they are in their cells.
export function loadNote(shown: { stopped?: boolean; trying?: boolean; held?: boolean; unmeasured?: boolean }): string {
  return [
    'Load now is the calls in flight against how many at once bobr has learned the vendor takes.',
    shown.stopped && "Stopped means bobr sends the vendor none of this model's calls, or none of any model's, until the time shown, after it kept failing or asked bobr to wait.",
    shown.trying && 'Trying again means the next call tests the vendor.',
    shown.held && 'Held means the key bobr uses for the vendor ran out of money, so calls skip it until the time shown.',
    shown.unmeasured && 'Not measured means bobr has no live reading yet.',
  ].filter(Boolean).join(' ');
}

interface Row { tier: number; v: RouteVendor; m?: CapacityMember; hold?: VendorHold; c?: OpenCircuit }

// RouteLoad is one row per vendor of the model's live (sync) route, in route order: its place, the limits the
// route entry sets, and the load the gateway sees now, with the entry's open circuit after it. A route entry the
// gateway does not pool is not measured.
export function RouteLoad({ model, spec }: { model: string; spec: ModelSpec }) {
  const cap = useCapacity({ model });
  if (cap.error !== undefined && isNotBuilt(cap.error)) return <p className="ld-note">This server does not report live load.</p>;
  // With an earlier answer the table stays, under a line that says the refresh failed.
  const failed = cap.error !== undefined && (
    <p className="ld-note" role="alert">
      Could not {cap.data ? 'refresh' : 'read'} live load{cap.error instanceof ApiError ? `: ${cap.error.message}` : '.'}
      <Button size="xs" onClick={cap.reload}>Try again</Button>
    </p>
  );
  if (!cap.data) return failed || null;
  const { members, holds } = cap.data;
  const circuits = cap.data.circuits ?? []; // an older server sends none
  const rows: Row[] = syncRoute(spec.route ?? []).flatMap((t, tier) =>
    (t.vendors ?? []).map((v) => ({
      tier,
      v,
      m: members.find((x) => x.vendor === v.vendor && x.vendor_model === v.vendor_model),
      hold: holdOf(v.vendor, holds),
      c: circuitOf(circuits, model, v.vendor),
    })),
  );
  if (!rows.length) return null;
  const now = new Date();
  const columns: Column<Row>[] = [
    { key: 'vendor', header: 'Vendor', cell: (r) => <a className="ent" href={href('vendors', r.v.vendor)}>{r.v.vendor}</a> },
    // The Route card above names each tier's place; here its number is enough, and the table fits its card.
    { key: 'place', header: 'Place', cell: (r) => <span className="ld-nw">{`Tier ${r.tier}`}</span> },
    // Each limit keeps its unit: "600 a minute" breaks before or after, never inside.
    { key: 'limits', header: 'Route limits', cell: (r) => <Whole text={limitsText(r.v.limits)} /> },
    {
      key: 'load', header: 'Load now',
      cell: (r) => {
        const load = r.m ? <LoadMeter m={r.m} /> : <span className="muted">Not measured</span>;
        return r.c ? <span className="ld-load">{load}<CircuitText c={r.c} now={now} /></span> : load;
      },
    },
    // A cell with nothing to say gives the table nothing, so it draws its dash; no cell is left blank.
    { key: 'rates', header: 'Limit a minute', cell: (r) => (r.m && rateLimit(r.m) ? <RateLimit m={r.m} /> : undefined) },
    { key: '429', header: 'Last rate limit', cell: (r) => (r.m ? <Whole text={last429Text(r.m, now)} /> : undefined) },
    { key: 'hold', header: 'Hold', cell: (r) => (r.hold ? <HoldText hold={r.hold} now={now} /> : undefined) },
  ];
  return (
    <>
      <div className="ld">
        {failed}
        <DataTable label="Load now" rows={rows} columns={columns} rowKey={(r) => `${r.tier}/${r.v.vendor}/${r.v.vendor_model}`} />
      </div>
      <p className="ld-note">{loadNote({
        stopped: rows.some((r) => r.c && !r.c.trial), trying: rows.some((r) => r.c?.trial),
        held: rows.some((r) => r.hold), unmeasured: rows.some((r) => !r.m),
      })}</p>
    </>
  );
}

// holdFor is how long a hold has left, as its sentence says it: "for 8 more minutes", "for 1 more minute", or
// "for less than a minute more", also when held_until is not a time. Whole minutes rounded up, as holdLeft.
export function holdFor(h: Pick<VendorHold, 'held_until'>, now: Date): string {
  const ms = Date.parse(h.held_until) - now.getTime();
  if (!(ms >= 60_000)) return 'for less than a minute more';
  const n = Math.ceil(ms / 60_000);
  return n === 1 ? 'for 1 more minute' : `for ${count(n)} more minutes`;
}

// HoldList is a vendor's holds, one sentence each: which key bobr skips, for how long and why, then the caller's
// action for it. A key's id is in the code font and the vendor's name in the text face. "Tenant key tk_... is skipped for 4 more minutes: fake-a said its account has no money 6 min
// ago." billing is the only reason the server writes; another reads as bobr's own.
export function HoldList({ holds, now, action }: { holds: VendorHold[]; now: Date; action?: (h: VendorHold) => ReactNode }) {
  return (
    <ul className="ld-holds" aria-label="Holds">
      {holds.map((h) => (
        <li key={`${h.project}/${h.vendor}/${h.key_id}`}>
          <span>
            {h.key_id ? <>Tenant key <span className="mono">{h.key_id}</span></> : 'The operator key'} is skipped {holdFor(h, now)}:{' '}
            {h.reason === 'billing'
              ? <><span className="nm">{h.vendor}</span> said its account has no money {ago(h.set_at, now)}.</>
              : <>bobr held it ({h.reason}) {ago(h.set_at, now)}.</>}
          </span>
          {action?.(h)}
        </li>
      ))}
    </ul>
  );
}
