// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One operation's drawer: its calls by cache status for each UTC day of the window, its bypass
// reasons, a warning when every tenant shares its answers, and Purge for the change role.
import { type FormEvent, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { count, money, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { Button, Field, Icon, Panel } from '../../ui/kit';
import { type CrDay, crDays, type CrRow, entries, type Mix, mixOf } from './data';
import type { CachePurgeRequest, CachePurgeResult, CacheStats, Resolved } from './types';

const SHARED = 'Every tenant of this project shares these answers: a hit tells one tenant that another sent the same text.';

export function Drawer({ operation, range, row, loaded, onClose, onPurged }: {
  operation: string;
  range: { since: string; until: string };
  row?: CrRow; // the operation's row of the window, when it has one
  loaded: boolean; // the window's stats answered, so a missing row means no calls and no entries
  onClose(): void;
  onPurged(): void; // reads the screen's stats again
}) {
  const changer = can(useSession(), 'change');
  // A failed resolve says nothing: the warning shows only when the answer says project.
  const resolved = useApi<Resolved>('/admin/v1/resolve', { operation, fallback: true });
  const shared = resolved.data?.settings?.cache?.scope === 'project';

  return (
    <Panel title={operation} onClose={onClose} className="cr-panel">
      {shared && (
        <p className="cr-warn">
          <Icon name="info" size={14} />
          {SHARED}
        </p>
      )}
      <p className="cr-sum">
        {row
          ? `${count(row.calls)} calls · ${row.hitRate === null ? '-' : percent(row.hitRate)} hit rate · ${money(row.savedUSD)} saved`
          : loaded && 'No call of this operation in this window.'}
      </p>
      <h3 className="cr-h">Daily status mix</h3>
      <Days operation={operation} days={crDays(range.since, range.until)} />
      <h3 className="cr-h">Bypass reasons</h3>
      {/* Nothing is counted until the window's stats answer, and nothing when they fail: say nothing then. */}
      {loaded && (row?.reasons.length ? (
        <ul className="cr-reasons" aria-label="Bypass reasons">
          {row.reasons.map(([reason, n]) => (
            <li key={reason}>
              <span className="mono">{reason}</span>
              <span>{count(n)}</span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="cr-muted">No call bypassed the cache in this window.</p>
      ))}
      {changer && (
        <>
          <h3 className="cr-h">Purge</h3>
          <Purge operation={operation} onPurged={onPurged} />
        </>
      )}
    </Panel>
  );
}

const PARTS: { key: keyof Omit<Mix, 'calls'>; one: string; many: string }[] = [
  { key: 'hits', one: 'hit', many: 'hits' },
  { key: 'misses', one: 'miss', many: 'misses' },
  { key: 'bypasses', one: 'bypass', many: 'bypasses' },
  { key: 'refreshes', one: 'refresh', many: 'refreshes' },
  { key: 'partials', one: 'partial', many: 'partial' },
  { key: 'others', one: 'other', many: 'other' },
];

function words(m: Mix): string {
  return PARTS.map((p) => `${count(m[p.key])} ${m[p.key] === 1 ? p.one : p.many}`).join(', ');
}

const ZERO: Mix = { calls: 0, hits: 0, misses: 0, bypasses: 0, refreshes: 0, partials: 0, others: 0 };

// Days asks for each day's stats at once and draws one stacked bar per day.
function Days({ operation, days }: { operation: string; days: CrDay[] }) {
  const key = JSON.stringify([operation, days]);
  const [answer, setAnswer] = useState<{ key: string; mixes?: Mix[]; error?: unknown }>();

  useEffect(() => {
    let live = true;
    Promise.all(days.map((d) => api.get<CacheStats>('/admin/v1/cache/stats', { operation, since: d.since, until: d.until }))).then(
      (all) => live && setAnswer({ key, mixes: all.map((s) => {
        const o = s.operations.find((x) => x.operation === operation);
        return o ? mixOf(o) : ZERO;
      }) }),
      (error: unknown) => live && setAnswer({ key, error }),
    );
    return () => {
      live = false;
    };
    // key holds the operation and the days.
  }, [key]);

  const current = answer?.key === key ? answer : undefined;
  if (current?.error) {
    return <p className="cr-err">{current.error instanceof ApiError ? current.error.message : 'Something went wrong.'}</p>;
  }
  const mixes = current?.mixes;
  const max = Math.max(1, ...(mixes ?? []).map((m) => m.calls));
  const few = days.length <= 8;
  return (
    <>
      <div className={few ? 'cr-days' : 'cr-days many'}>
        {days.map((d, i) => {
          const m = mixes?.[i];
          // On a phone, 30 days leave room for every fifth label, counted back from the newest.
          return (
            <div key={d.since} className={(days.length - 1 - i) % 5 === 0 ? 'cr-day tick' : 'cr-day'}>
              <div className="cr-bar" role={m ? 'img' : undefined} aria-label={m ? `${d.label}: ${words(m)}` : undefined} title={m ? `${d.label}: ${words(m)}` : undefined}>
                {m && PARTS.map((p) => m[p.key] > 0 && <i key={p.key} className={`cr-${p.key}`} style={{ height: `${(m[p.key] / max) * 100}%` }} />)}
              </div>
              <span className="cr-dl">{few ? d.label : new Date(d.since).getUTCDate()}</span>
            </div>
          );
        })}
      </div>
      <div className="cr-legend">
        {PARTS.map((p) => <span key={p.key}><i className={`cr-${p.key}`} />{p.many}</span>)}
      </div>
    </>
  );
}

// Purge deletes the operation's entries: a dry run first counts them, then Purge N entries deletes.
function Purge({ operation, onPurged }: { operation: string; onPurged(): void }) {
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [would, setWould] = useState<number>();
  const [done, setDone] = useState<CachePurgeResult>();
  const [error, setError] = useState('');
  const ok = reason.trim() !== '' && !busy;

  const run = async (dryRun: boolean) => {
    setBusy(true);
    setError('');
    try {
      const body: CachePurgeRequest = { operation };
      const r = await api.send<CachePurgeResult>('POST', '/admin/v1/cache/purge', body, { reason: reason.trim(), dryRun });
      if (dryRun) {
        setWould(r.deleted);
        setDone(undefined);
      } else {
        setWould(undefined);
        setDone(r);
        setReason('');
        onPurged();
      }
    } catch (e) {
      setError(e instanceof ApiError ? e.message : 'Something went wrong.');
    } finally {
      setBusy(false);
    }
  };

  const check = (e: FormEvent) => {
    e.preventDefault();
    if (ok) void run(true);
  };

  return (
    <form className="cr-purge" onSubmit={check}>
      <p className="cr-muted">Deletes every stored answer of this operation, for every tenant. The next calls are misses.</p>
      <Field label="Reason" hint="Stored on the change row.">
        <input className="input" value={reason} onChange={(e) => setReason(e.target.value)} autoComplete="off" />
      </Field>
      <div className="cr-acts">
        <Button size="sm" type="submit" disabled={!ok}>Check</Button>
        {would !== undefined && would > 0 && (
          <Button size="sm" variant="primary" disabled={!ok} onClick={() => void run(false)}>Purge {entries(would)}</Button>
        )}
      </div>
      {would !== undefined && <p className="cr-msg">{entries(would)} would be deleted</p>}
      {done && <p className="cr-msg">Deleted {entries(done.deleted)} (change {done.change_id})</p>}
      {error && <p className="cr-err" role="alert">{error}</p>}
    </form>
  );
}
