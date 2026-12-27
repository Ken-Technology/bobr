// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One operation beside the list: its calls by cache status for each UTC day of the range (the newest 30 of a
// longer one, which the chart then says), its bypass reasons, a warning when every tenant shares its answers,
// and Purge for the change role.
import { type FormEvent, Fragment, type ReactNode, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { count, money, NONE, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { ChartCard } from '../../ui/ChartCard';
import { BarChart } from '../../ui/charts/BarChart';
import { entityHref } from '../../ui/EntityLink';
import { Section } from '../../ui/form';
import { Button, Icon } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { Peek } from '../../ui/Peek';
import { toast } from '../../ui/Toast';
import { crCut, type CrDay, crDays, type CrRow, entries, knownReason, type Mix, mixOf, reasonWords } from './data';
import type { CachePurgeRequest, CachePurgeResult, CacheStats, Resolved } from './types';

const SHARED = 'Every tenant of this project shares these answers: a hit tells one tenant that another sent the same text.';

// copyLink puts the address of the page, which holds the open operation, on the clipboard and answers the
// clipboard's promise: the peek says "Copied the link." or that it could not (ui/Peek.tsx, onCopyLink). Both
// cache peeks use it.
export function copyLink(): Promise<void> {
  return navigator.clipboard.writeText(location.href);
}

export function OperationPeek({ operation, range, row, loaded, position, onPrev, onNext, onClose, onPurged, actions }: {
  operation: string;
  range: { since: string; until: string };
  row?: CrRow; // the operation's row of the range, when it has one
  loaded: boolean; // the range's stats answered, so a missing row means no calls and no entries
  position?: string; // "2 of 5" among the table's rows; none for an operation the table does not list
  onPrev?(): void;
  onNext?(): void;
  onClose(): void;
  onPurged(): void; // reads the list's stats again
  // The page's range chip: the toolbar's is hidden beside a peek. It heads the chart, which is drawn per day of
  // the range. In the peek's bar it would push the position out of a 452px bar, and cut the name on a phone.
  actions?: ReactNode;
}) {
  const changer = can(useSession(), 'change');
  // A failed resolve says nothing: the warning shows only when the answer says project.
  const resolved = useApi<Resolved>('/admin/v1/resolve', { operation, fallback: true });
  const shared = resolved.data?.settings?.cache?.scope === 'project';
  const days = crDays(range.since, range.until);

  return (
    // The operation's own page is the peek's full page: the bar's link, as a trace's peek has its trace page. A
    // button with words there would take the room of the position ("2 of 5") in a 452px bar.
    <Peek title={operation} position={position} onPrev={onPrev} onNext={onNext} onClose={onClose} onCopyLink={copyLink}
      expandHref={entityHref('operation', operation)}>
      {shared && <p className="note warn cr-shared"><Icon name="warn" size={14} /><span>{SHARED}</span></p>}
      <p className="cr-sum">
        {row
          ? `${count(row.calls)} calls · ${row.hitRate === null ? NONE : percent(row.hitRate)} hit rate · ${money(row.savedUSD)} saved`
          : loaded && 'No call of this operation in this range.'}
      </p>
      <Days operation={operation} days={days} cut={crCut(range.since, days)} actions={actions} />
      <Section className="cr-after" title="Bypass reasons">
        {/* Nothing is counted until the range's stats answer, and nothing when they fail: say nothing then. */}
        {loaded && (row?.reasons.length ? (
          // The kit's rows of a key and a value: the reason in words, its code on hover, then its count. A reason
          // this build has no words for is a code, in the code font.
          <dl className="kv plain">
            {row.reasons.map(([reason, n]) => (
              <Fragment key={reason}>
                <dt><span className={knownReason(reason) ? undefined : 'mono'} title={reason}>{reasonWords(reason)}</span></dt>
                <dd>{count(n)}</dd>
              </Fragment>
            ))}
          </dl>
        ) : (
          <p className="cr-muted">No call bypassed the cache in this range.</p>
        ))}
      </Section>
      {changer && (
        <Section title="Purge">
          {/* keyed: the note and the dry run's count are one operation's */}
          <Purge key={operation} operation={operation} onPurged={onPurged} />
        </Section>
      )}
    </Peek>
  );
}

// The six parts of a day's calls, in the order the chart stacks them and its legend lists them. They take the
// kit's series colors by their place; what the screen does not name is the faint one.
const PARTS: { key: keyof Omit<Mix, 'calls'>; label: string; tone?: 'other' }[] = [
  { key: 'hits', label: 'Hits' },
  { key: 'misses', label: 'Misses' },
  { key: 'bypasses', label: 'Bypasses' },
  { key: 'refreshes', label: 'Refreshes' },
  { key: 'partials', label: 'Partial' },
  { key: 'others', label: 'Other', tone: 'other' },
];

const ZERO: Mix = { calls: 0, hits: 0, misses: 0, bypasses: 0, refreshes: 0, partials: 0, others: 0 };

// Days asks for each day's stats at once and draws one stacked bar per day in a chart card, the range chip in
// its head. Each legend entry holds its part's total over the days drawn, summed from the same answers as the
// bars, so the two always agree. cut says the days are the newest 30 of a longer range: the card says so under
// its title, as its bars and its legend are then less than the range's line above it.
function Days({ operation, days, cut, actions }: { operation: string; days: CrDay[]; cut: boolean; actions?: ReactNode }) {
  const key = JSON.stringify([operation, days]);
  const [tick, setTick] = useState(0);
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
    // key holds the operation and the days; tick is a retry.
  }, [key, tick]);

  const current = answer?.key === key ? answer : undefined;
  const mixes = current?.mixes ?? [];
  const again = () => {
    setAnswer(undefined);
    setTick((t) => t + 1);
  };
  return (
    <ChartCard title="Daily status mix" subtitle={cut ? 'Newest 30 days' : undefined} actions={actions} loading={!current} error={current?.error} onRetry={again}>
      <BarChart label="Daily status mix" buckets={days.map((d) => d.label)} format={count}
        series={PARTS.map((p) => {
          const points = mixes.map((m) => m[p.key]);
          return { key: p.key, label: p.label, tone: p.tone, points, value: current?.mixes && count(points.reduce((a, b) => a + b, 0)) };
        })} />
    </ChartCard>
  );
}

// Purge deletes the operation's entries: a dry run first counts them, then Purge N entries deletes and the
// page says so in a toast. A failure stays in the form.
function Purge({ operation, onPurged }: { operation: string; onPurged(): void }) {
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [would, setWould] = useState<number>();
  // What failed, and at which step: the dry run ("Check") or the purge itself.
  const [error, setError] = useState<{ step: 'Check' | 'Purge'; message: string }>();
  const ok = !busy;

  const run = async (dryRun: boolean) => {
    setBusy(true);
    setError(undefined);
    try {
      const body: CachePurgeRequest = { operation };
      const r = await api.send<CachePurgeResult>('POST', '/admin/v1/cache/purge', body, { reason: reason.trim() || undefined, dryRun });
      if (dryRun) {
        setWould(r.deleted);
      } else {
        setWould(undefined);
        setReason('');
        onPurged();
        toast(`Purged ${entries(r.deleted)} of ${operation} (change ${r.change_id}).`);
      }
    } catch (e) {
      setError({ step: dryRun ? 'Check' : 'Purge', message: e instanceof ApiError ? e.message : 'Something went wrong.' });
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
      <NoteField value={reason} onChange={setReason} />
      <div className="cr-acts">
        <Button size="sm" type="submit" disabled={!ok}>Check</Button>
        {would !== undefined && would > 0 && (
          <Button size="sm" variant="danger" disabled={!ok} onClick={() => void run(false)}>Purge {entries(would)}</Button>
        )}
      </div>
      {would !== undefined && <p className="cr-msg">{entries(would)} would be deleted</p>}
      {error && <p className="note fail" role="alert"><Icon name="x-circle" size={14} /><span><b>{error.step} failed:</b> {error.message}</span></p>}
    </form>
  );
}
