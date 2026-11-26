// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The verdict drift screen: per operation and question, each vendor's daily value against its
// baseline (the 14 days before), the days each flag fell on, and the same numbers as a table. It
// reads GET /admin/v1/verdicts/drift and writes nothing, so every role sees all of it.
import { type ReactNode, useRef, useState } from 'react';
import type { OperationSpec } from '../../api/types';
import { useApi } from '../../lib/useApi';
import { navigate } from '../../shell/route';
import { Card, CardHeader, EmptyState, ErrorState, Field, PageHeader, Pill } from '../../ui/kit';
import { specOf, useRegistry } from '../registry/registry';
import { DriftChart, short } from './DriftChart';
import { type DriftAnswer, type DriftGroup, type DriftPoint, type DriftSeries, driftQuery, flagDays, groupDrift, valid } from './drift';

const DAYS = [7, 14, 30, 90];
const FLAGS = ['shift', 'abstain', 'disagree'];
const TONE: Record<string, 'amber' | 'neutral' | 'violet'> = { shift: 'amber', abstain: 'neutral', disagree: 'violet' };
const SHOWN_DAYS = 6;

const byFlag = (a: string, b: string) => (FLAGS.indexOf(a) + 1 || 99) - (FLAGS.indexOf(b) + 1 || 99) || a.localeCompare(b);
const num = (v: number | null) => (v === null ? '-' : v.toFixed(2));
const sorted = (s: Iterable<string>) => [...new Set(s)].sort();
const wait = <div className="dr-wait" aria-busy="true" aria-label="Loading" />;

export function DriftPage({ query }: { query: URLSearchParams }) {
  const r = useRegistry();
  const f = driftQuery(query);
  const ops = r.operations.filter((o) => specOf<OperationSpec>(o).type === 'evaluation').map((o) => o.name);
  // The report needs an operation: with none in the address, the first evaluation operation.
  const operation = f.operation || ops[0] || '';
  const drift = useApi<DriftAnswer>(!r.loading && !r.error && ops.length ? '/admin/v1/verdicts/drift' : null, {
    operation, question: f.question || undefined, days: f.days, min: f.min, threshold: f.threshold,
  });

  // The questions each operation's answers held, so one picked question keeps the others in its list.
  const seen = useRef(new Map<string, Set<string>>());
  if (drift.data) {
    const known = seen.current.get(operation) ?? new Set<string>();
    for (const row of drift.data.rows) known.add(row.question);
    seen.current.set(operation, known);
  }
  const questions = sorted([...(seen.current.get(operation) ?? []), ...(f.question ? [f.question] : [])]);

  // go writes changes into the address; undefined removes a parameter. The route's new query asks again.
  const go = (changes: Record<string, string | undefined>) => {
    const q = new URLSearchParams(query);
    for (const [k, v] of Object.entries(changes)) {
      if (v === undefined || v === '') q.delete(k);
      else q.set(k, v);
    }
    navigate(`#/drift${q.size ? `?${q}` : ''}`);
  };

  let body: ReactNode;
  if (r.error) body = <ErrorState error={r.error} onRetry={r.reload} />;
  else if (r.loading) body = wait;
  else if (!ops.length) body = <EmptyState title="No evaluation operations yet." />;
  else if (drift.error) body = <ErrorState error={drift.error} onRetry={drift.reload} />;
  else if (!drift.data) body = wait;
  else if (!drift.data.rows.length) body = <EmptyState title="No verdicts in these days." />;
  else body = groupDrift(drift.data.rows).map((g) => <GroupCard key={`${g.operation} ${g.question} ${g.kind}`} group={g} threshold={f.threshold} />);

  return (
    <div className="dr">
      <PageHeader icon="vendor" title="Verdict drift" crumbs={[{ label: 'Vendors', href: '#/vendors' }]} />
      <div className="scroll">
        <div className="content">
          {ops.length > 0 && (
            <>
              <div className="dr-filters">
                <Field label="Operation">
                  <select className="input mono" value={operation} onChange={(e) => go({ operation: e.target.value, question: undefined })}>
                    {(ops.includes(operation) ? ops : [...ops, operation]).map((o) => <option key={o} value={o}>{o}</option>)}
                  </select>
                </Field>
                <Field label="Question">
                  <select className="input" value={f.question} onChange={(e) => go({ question: e.target.value })}>
                    <option value="">All questions</option>
                    {questions.map((q) => <option key={q} value={q}>{q}</option>)}
                  </select>
                </Field>
                <Field label="Days">
                  <select className="input" value={f.days} onChange={(e) => go({ days: e.target.value })}>
                    {[...new Set([...DAYS, f.days])].sort((a, b) => a - b).map((d) => <option key={d} value={d}>{d} days</option>)}
                  </select>
                </Field>
                <NumberField label="Min answers" value={f.min} step="1" ok={(n) => valid('min', n)} onCommit={(n) => go({ min: String(n) })} />
                <NumberField label="Threshold" value={f.threshold} step="0.01" ok={(n) => valid('threshold', n)} onCommit={(n) => go({ threshold: String(n) })} />
              </div>
              <p className="dr-note">
                A flag needs {f.min} answers on the day and in its baseline, the 14 days before. Shift: the value moved {f.threshold} or
                more from the baseline. Abstain: the abstain rate rose by 0.1 or more. Disagree: two vendors differ by {f.threshold} or more.
              </p>
            </>
          )}
          {body}
        </div>
      </div>
    </div>
  );
}

// NumberField keeps what is typed and writes it on Enter or on leaving the field, when the report
// accepts it; otherwise it goes back to the value in use.
function NumberField({ label, value, step, ok, onCommit }: { label: string; value: number; step: string; ok(n: number): boolean; onCommit(n: number): void }) {
  const [text, setText] = useState(String(value));
  const [was, setWas] = useState(value);
  if (was !== value) {
    setWas(value);
    setText(String(value));
  }
  const commit = () => {
    const n = Number(text);
    if (text.trim() !== '' && ok(n)) {
      if (n !== value) onCommit(n);
    } else setText(String(value));
  };
  return (
    <Field label={label}>
      <input
        className="input"
        type="number"
        inputMode="decimal"
        step={step}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => e.key === 'Enter' && commit()}
      />
    </Field>
  );
}

function GroupCard({ group, threshold }: { group: DriftGroup; threshold: number }) {
  const rows = group.series
    .flatMap((s) => s.points.map((p) => ({ vendor: s.vendor, ...p })))
    .sort((a, b) => b.day.localeCompare(a.day) || a.vendor.localeCompare(b.vendor));
  return (
    <Card className="dr-card">
      <CardHeader title={<span className="mono">{`${group.operation} / ${group.question}`}</span>}>
        <Pill tone="neutral">{group.kind}</Pill>
      </CardHeader>
      <div className="dr-body">
        <DriftChart group={group} threshold={threshold} />
        <ul className="dr-flags" aria-label={`Flags of ${group.question}`}>
          {group.series.map((s) => <VendorFlags key={s.vendor} series={s} />)}
        </ul>
      </div>
      <div className="dr-tbl-wrap">
        <table className="dr-tbl">
          <thead>
            <tr><th>Vendor</th><th>Day</th><th>Value</th><th>Baseline</th><th>Flags</th></tr>
          </thead>
          <tbody>
            {rows.map((p) => (
              <tr key={`${p.vendor} ${p.day}`}>
                <td className="mono">{p.vendor}</td>
                <td><time dateTime={p.day}>{short(p.day)}</time></td>
                <td>{num(p.value)}</td>
                <td>{num(p.baseline)}</td>
                <td>{flagText(p)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

// flagText is a table row's flags: "shift, disagree with fake-w2".
function flagText(p: DriftPoint): string {
  return [...p.flags].sort(byFlag).map((f) => (f === 'disagree' && p.disagreeWith.length ? `disagree with ${p.disagreeWith.join(', ')}` : f)).join(', ');
}

// VendorFlags is one vendor's flags as pills, each with its latest days.
function VendorFlags({ series }: { series: DriftSeries }) {
  const days = flagDays(series);
  const flags = Object.keys(days).sort(byFlag);
  return (
    <li>
      <span className="dr-v mono">{series.vendor}</span>
      {flags.length === 0 && <span className="dr-days">No flags</span>}
      {flags.map((f) => {
        const all = days[f];
        const more = all.length - SHOWN_DAYS;
        return (
          <span key={f} className="dr-flag">
            <Pill tone={TONE[f] ?? 'outline'}>{f}</Pill>
            <span className="dr-days">
              {all.slice(-SHOWN_DAYS).map((d) => short(d).replace(' ', '\u00a0')).join(', ')}
              {more > 0 && ` and ${more} earlier`}
            </span>
          </span>
        );
      })}
    </li>
  );
}
