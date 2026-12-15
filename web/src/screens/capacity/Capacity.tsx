// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The capacity screen: the members of every pool tier with what bobr learned of their limits, by
// model or by vendor, and the billing holds in force. It reads GET /admin/v1/capacity again every
// 30 seconds while open; a reload that fails keeps the last answer on screen, under a note. It is
// read-only: an admin changes capacity and holds with the CLI.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { ApiError } from '../../api/client';
import { ago, count, percent, timeOfDay } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { FilterBar } from '../../ui/FilterBar';
import { type Facet, type Filters, filterHref, filtersFrom } from '../../ui/filter';
import { Button, Card, CardHeader, EmptyState, ErrorState, Pill, Segmented, Status } from '../../ui/kit';
import {
  barScale, byModel, byVendor, type CapacityList, type CapacityMember, holdLeft, holdOf, isNotBuilt, keyText, learned,
  limitText, newestSave, rateText, ratesLine, sourceLabel, type VendorHold,
} from './capacity';

type View = 'model' | 'vendor';
const VIEWS: { value: View; label: string }[] = [
  { value: 'model', label: 'By model' },
  { value: 'vendor', label: 'By vendor' },
];
const FACETS: Facet[] = [
  { key: 'model', label: 'model' },
  { key: 'vendor', label: 'vendor' },
];
const RELOAD_MS = 30_000;

export function Capacity({ query }: { query: URLSearchParams }) {
  const view: View = query.get('view') === 'vendor' ? 'vendor' : 'model';
  const filters = filtersFrom(query, FACETS);
  const [free, setFree] = useState('');
  const list = useApi<CapacityList>('/admin/v1/capacity', filters);
  const { reload } = list;
  // The last answer for these filters, which a failed reload leaves on screen.
  const key = JSON.stringify(filters);
  const last = useRef<{ key: string; data: CapacityList } | undefined>(undefined);
  if (list.data) last.current = { key, data: list.data };
  const data = list.data ?? (last.current?.key === key ? last.current.data : undefined);

  useEffect(() => {
    const t = setInterval(reload, RELOAD_MS);
    return () => clearInterval(t);
  }, [reload]);

  const go = (v: View, f: Filters) => navigate(filterHref('capacity', v === 'vendor' ? { view: v, ...f } : f));
  const onFilter = (next: Filters, text: string) => {
    setFree(text);
    go(view, next);
  };

  const now = new Date();
  let body: ReactNode = null;
  if (data) {
    body = (
      <>
        {list.error !== undefined && (
          <p className="cap-stale" role="alert">
            Could not refresh: {list.error instanceof ApiError ? list.error.message : 'Something went wrong.'}{' '}
            <Button size="xs" onClick={reload}>Try again</Button>
          </p>
        )}
        <Lists data={data} view={view} filtered={Object.keys(filters).length > 0} now={now} />
      </>
    );
  } else if (list.error) {
    body = isNotBuilt(list.error) ? (
      <EmptyState title="Capacity is not available yet">This bobr does not report learned limits yet.</EmptyState>
    ) : (
      <ErrorState error={list.error} onRetry={reload} />
    );
  }
  const saved = data ? newestSave(data.members ?? []) : undefined;

  return (
    <div className="cap">
      <SectionHeader tab="capacity" />
      <div className="scroll">
        <div className="content">
          {data && (
            <p className="cap-saved">
              {saved && <>Numbers saved {ago(saved, now)}. </>}
              Each bobr process saves its learned limits every 30 seconds.
            </p>
          )}
          <div className="cap-bar">
            <FilterBar facets={FACETS} value={filters} free={free} onChange={onFilter} placeholder="Filter capacity" />
            <Segmented<View> label="View" value={view} options={VIEWS} onChange={(v) => go(v, filters)} />
          </div>
          {free.trim() !== '' && <p className="cap-hint">Filter with model: or vendor:.</p>}
          {body}
        </div>
      </div>
    </div>
  );
}

function Lists({ data, view, filtered, now }: { data: CapacityList; view: View; filtered: boolean; now: Date }) {
  // The contract says arrays; a null from the server shows as none, not a blank page.
  const members = data.members ?? [];
  const holds = data.holds ?? [];
  // A filter keeps the holds on the vendors of the members it shows: the server answers every hold to
  // a model filter, and a hold on a vendor no shown member uses is not about them.
  const shownHolds = filtered ? holds.filter((h) => members.some((m) => m.vendor === h.vendor)) : holds;
  const none = filtered ? (
    <EmptyState title="No pool members match these filters." />
  ) : (
    <EmptyState title="No learned limits yet">
      A model's pool is set with <code className="mono">bobr set model &lt;model&gt; --patch</code> and a route tier that has a
      pool block. Limits appear after its first calls.
    </EmptyState>
  );
  if (!members.length && !shownHolds.length) return none;
  const groups = view === 'vendor' ? byVendor(members) : byModel(members);
  return (
    <>
      {shownHolds.length > 0 && <Holds holds={shownHolds} now={now} />}
      {groups.map((g) => (
        <Card key={g.key} className="cap-card">
          <CardHeader title={<span className="mono">{g.key}</span>} />
          <Members members={g.members} view={view} holds={holds} now={now} />
        </Card>
      ))}
      {members.length > 0 ? (
        <p className="cap-note">
          A bar is scaled to four times the larger of the learned limit and the tries in flight, so a small limit still
          shows. When the ceiling is lower, the bar ends at the ceiling and a tick marks it. The fill is the learned limit,
          the line the tries in flight.
        </p>
      ) : none}
    </>
  );
}

function Holds({ holds, now }: { holds: VendorHold[]; now: Date }) {
  return (
    <Card className="cap-card">
      <CardHeader title="Holds" />
      <ul className="cap-holds" aria-label="Holds">
        {holds.map((h) => (
          <li key={`${h.project}/${h.vendor}/${h.key_id}`}>
            <span className="mono cap-hv">{h.vendor}</span>
            <span className={h.key_id ? 'mono' : 'cap-muted'}>{keyText(h)}</span>
            <span className="cap-muted">{h.reason}</span>
            <span className="cap-muted">since {timeOfDay(h.set_at)}</span>
            <Status tone="fail">{holdLeft(h, now)}</Status>
          </li>
        ))}
      </ul>
      <p className="cap-release">
        An admin ends a hold early with <code className="mono">bobr capacity release --vendor &lt;vendor&gt; --reason &lt;why&gt;</code>.
      </p>
    </Card>
  );
}

function Members({ members, view, holds, now }: { members: CapacityMember[]; view: View; holds: VendorHold[]; now: Date }) {
  return (
    <div className="cap-t">
      <div className="cap-r cap-th">
        <span>{view === 'vendor' ? 'Vendor model' : 'Vendor'}</span>
        <span>Learned limit</span>
        <span className="r">In flight</span>
        <span>RPM and TPM</span>
        <span className="r">429s</span>
        <span className="r">Share</span>
      </div>
      {members.map((m, i) => (
        <Member key={`${m.model}/${m.vendor}/${m.vendor_model}/${i}`} m={m} view={view} hold={holdOf(m.vendor, holds)} now={now} />
      ))}
    </div>
  );
}

function Member({ m, view, hold, now }: { m: CapacityMember; view: View; hold?: VendorHold; now: Date }) {
  // By model, a row is a vendor, with the vendor's model name under it when it differs from the model's.
  // By vendor, a row is a vendor model, with the model under it when the names differ.
  const name = view === 'vendor' ? m.vendor_model : m.vendor;
  const sub = m.vendor_model === m.model ? '' : view === 'vendor' ? `model ${m.model}` : m.vendor_model;
  return (
    <div className="cap-r">
      <span className="cap-nm">
        <span className="mono cap-name">{name}</span>
        {sub && <span className="mono cap-sub">{sub}</span>}
        {hold && (
          // A tenant key's id is long: the Holds card names it, the badge only says whose key is held.
          <Status tone="fail" className="cap-held" title={hold.key_id ? `Key ${hold.key_id}` : undefined}>
            {hold.key_id ? 'tenant key ' : ''}held, {holdLeft(hold, now)}
          </Status>
        )}
      </span>
      <Meter m={m} />
      <span className="r cap-fl">{count(m.in_flight)}<span className="cap-u"> in flight</span></span>
      <span className="cap-rates">
        {m.rpm > 0 || m.tpm > 0 ? (
          <span className="cap-rt">
            <span>{rateText(m.rpm, 'rpm')}</span>
            <span>{rateText(m.tpm, 'tpm')}</span>
          </span>
        ) : (
          <span className="cap-rt cap-muted">-</span>
        )}
        <Pill tone={m.limits_source === 'vendor_header' ? 'violet' : 'neutral'} title="Where the limits came from">{sourceLabel(m.limits_source)}</Pill>
      </span>
      <span className="r cap-429">
        {count(m.rate_limits_last_hour)}
        {m.last_rate_limit_at && <span className="cap-sub">last {ago(m.last_rate_limit_at, now)}</span>}
      </span>
      <span className="r cap-share">{percent(m.share_last_hour)}</span>
      <span className="cap-ph">{ratesLine(m)}</span>
    </div>
  );
}

// Meter is the learned limit as a bar scaled to barScale, with a line at the tries in flight, and a
// tick at the ceiling when the bar reaches it.
function Meter({ m }: { m: CapacityMember }) {
  const scale = barScale(m);
  const at = (n: number) => `${Math.min(100, Math.max(0, (n / scale) * 100))}%`;
  const text = `${learned(m.concurrency)} of ceiling ${count(m.ceiling)}, ${count(m.in_flight)} in flight`;
  return (
    <span className="cap-lim">
      <span
        className="cap-meter"
        role="meter"
        aria-label={`${m.vendor} learned limit`}
        aria-valuemin={0}
        aria-valuenow={m.concurrency}
        aria-valuemax={m.ceiling}
        aria-valuetext={text}
        title={`Learned limit ${text}`}
      >
        <span className="cap-track">
          <i style={{ width: at(m.concurrency) }} />
          {m.in_flight > 0 && <b style={{ left: at(m.in_flight) }} />}
          {m.ceiling <= scale && <span className="cap-ceil" />}
        </span>
      </span>
      <span className="cap-lt">{limitText(m)}</span>
    </span>
  );
}
