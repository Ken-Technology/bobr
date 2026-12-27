// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The verdict drift screen: per operation and question, each vendor's daily value against its
// baseline (the 14 days before), the days each flag fell on, and the same numbers as a table. It
// reads GET /admin/v1/verdicts/drift and writes nothing, so every role sees all of it.
import { type ReactNode, useEffect, useState } from 'react';
import type { OperationSpec } from '../../api/types';
import { NONE } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { ChartCard } from '../../ui/ChartCard';
import { Chip } from '../../ui/Chip';
import { Select } from '../../ui/form';
import { Button, EmptyState, ErrorState, Field, PageHeader } from '../../ui/kit';
import { specOf, useRegistry } from '../registry/registry';
import { dayNumber, DriftChart, short } from './DriftChart';
import { type DriftAnswer, type DriftGroup, type DriftPoint, type DriftSeries, driftQuery, flagDays, groupDrift, valid } from './drift';

const DAYS = [7, 14, 30, 90];
const FLAGS = ['shift', 'abstain', 'disagree'];
const SHOWN_DAYS = 6;
const DAY = 86_400_000;

const byFlag = (a: string, b: string) => (FLAGS.indexOf(a) + 1 || 99) - (FLAGS.indexOf(b) + 1 || 99) || a.localeCompare(b);
const num = (v: number | null) => (v === null ? NONE : v.toFixed(2));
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
  const [seen, setSeen] = useState(() => new Map<string, string[]>());
  useEffect(() => {
    const rows = drift.data?.rows;
    if (!rows?.length) return;
    setSeen((m) => {
      const known = sorted([...(m.get(operation) ?? []), ...rows.map((r) => r.question)]);
      return known.length === m.get(operation)?.length ? m : new Map(m).set(operation, known);
    });
  }, [drift.data, operation]);
  const questions = sorted([...(seen.get(operation) ?? []), ...(f.question ? [f.question] : [])]);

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
  else if (!ops.length) {
    body = (
      <EmptyState icon="eval" title="No evaluation operations yet" action={<Button href={href('operations')}>Open Operations</Button>}>
        Verdict drift follows the answers of operations of the type evaluation, day by day.
      </EmptyState>
    );
  }
  else if (drift.error) body = <ErrorState error={drift.error} onRetry={drift.reload} />;
  else if (!drift.data) body = wait;
  else if (!drift.data.rows.length) {
    // One way on: every question again, else a longer look back, else the operation itself.
    let action;
    if (f.question) action = <Button onClick={() => go({ question: undefined })}>Show all questions</Button>;
    else if (f.days < 90) action = <Button onClick={() => go({ days: '90' })}>Look at 90 days</Button>;
    else action = <Button href={href('operations', operation)}>Open {operation}</Button>;
    body = (
      <EmptyState icon="chart" title="No verdicts in these days" action={action}>
        <span className="mono">{operation}</span> recorded no verdict{f.question ? ' on this question' : ''} in the last {f.days} {f.days === 1 ? 'day' : 'days'}.
      </EmptyState>
    );
  }
  else {
    // Every card spans the days asked for, ending today (UTC), and any day the answer holds outside them; every
    // card colors a vendor the same.
    const rows = drift.data.rows;
    const range: [number, number] = [Math.floor(Date.now() / DAY) - f.days + 1, Math.floor(Date.now() / DAY)];
    for (const row of rows) {
      const d = dayNumber(row.day);
      if (d < range[0]) range[0] = d;
      if (d > range[1]) range[1] = d;
    }
    const vendors = sorted(rows.map((row) => row.vendor));
    body = groupDrift(rows).map((g) => <GroupCard key={`${g.operation} ${g.question} ${g.kind}`} group={g} threshold={f.threshold} range={range} vendors={vendors} />);
  }

  return (
    <div className="dr">
      <PageHeader icon="eval" title="Verdict drift" crumbs={[{ label: 'Evals', href: href('evals') }]} />
      <div className="scroll">
        <div className="content">
          {ops.length > 0 && (
            <>
              <div className="dr-filters">
                <Field label="Operation">
                  <Select className="mono" value={operation} options={(ops.includes(operation) ? ops : [...ops, operation]).map((o) => ({ value: o, label: o }))}
                    onChange={(v) => go({ operation: v, question: undefined })} />
                </Field>
                <Field label="Question">
                  <Select value={f.question} options={[{ value: '', label: 'All questions' }, ...questions.map((q) => ({ value: q, label: q }))]}
                    onChange={(v) => go({ question: v })} />
                </Field>
                <Field label="Days">
                  <Select value={String(f.days)}
                    options={[...new Set([...DAYS, f.days])].sort((a, b) => a - b).map((d) => ({ value: String(d), label: `${d} ${d === 1 ? 'day' : 'days'}` }))}
                    onChange={(v) => go({ days: v })} />
                </Field>
                <NumberField label="Min answers" value={f.min} step="1" inputMode="numeric" ok={(n) => valid('min', n)} onCommit={(n) => go({ min: String(n) })} />
                <NumberField label="Threshold" value={f.threshold} step="0.01" inputMode="decimal" ok={(n) => valid('threshold', n)} onCommit={(n) => go({ threshold: String(n) })} />
              </div>
              <p className="dr-note">
                Shift needs {f.min} answered verdicts on the day and in its baseline, the 14 days before; abstain needs {f.min} answers
                on both; disagree needs {f.min} answered verdicts from each vendor that day. Shift: the value moved {f.threshold} or more
                from the baseline. Abstain: the abstain rate rose by 0.1 or more. Disagree: two vendors differ by {f.threshold} or more.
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
function NumberField({ label, value, step, inputMode, ok, onCommit }: {
  label: string; value: number; step: string; inputMode: 'numeric' | 'decimal'; ok(n: number): boolean; onCommit(n: number): void;
}) {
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
        inputMode={inputMode}
        step={step}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => e.key === 'Enter' && commit()}
      />
    </Field>
  );
}

function GroupCard({ group, threshold, range, vendors }: { group: DriftGroup; threshold: number; range: [number, number]; vendors: string[] }) {
  const rows = group.series
    .flatMap((s) => s.points.map((p) => ({ vendor: s.vendor, ...p })))
    .sort((a, b) => b.day.localeCompare(a.day) || a.vendor.localeCompare(b.vendor));
  return (
    <ChartCard className="dr-card" title={`${group.operation} / ${group.question}`} actions={<Chip size="sm">{group.kind}</Chip>}>
      <div className="dr-body">
        <DriftChart group={group} threshold={threshold} range={range} vendors={vendors} />
        <ul className="dr-flags" aria-label={`Flags of ${group.question}`}>
          {group.series.map((s) => <VendorFlags key={s.vendor} series={s} />)}
        </ul>
      </div>
      {/* The vendor-days are many (28 for two vendors over 14 days), so the table starts closed under the chart. */}
      <details className="dr-daily">
        <summary>Daily numbers, {rows.length} {rows.length === 1 ? 'row' : 'rows'}</summary>
        <div className="dr-tbl-wrap">
          <table className="dr-tbl" aria-label="Daily numbers">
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
      </details>
    </ChartCard>
  );
}

// flagText is a table row's flags: "shift, disagree with fake-b".
function flagText(p: DriftPoint): string {
  return [...p.flags].sort(byFlag).map((f) => (f === 'disagree' && p.disagreeWith.length ? `disagree with ${p.disagreeWith.join(', ')}` : f)).join(', ');
}

// VendorFlags is one vendor's flags as chips, each with its latest days: amber for shift (the value moved: a
// warning), neutral for abstain and disagree, outlined for a flag the screen does not know.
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
            <Chip size="sm" tone={f === 'shift' ? 'warn' : 'neutral'} outline={!FLAGS.includes(f)}>{f}</Chip>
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
