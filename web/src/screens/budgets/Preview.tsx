// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The preview in a budget's review: what the budget as drafted would have done in its current and its
// previous window, from POST /admin/v1/budget-preview. For a stored budget it also replays the budget as
// it is, so a bucket the change makes different shows both side by side, a row per fact.
// A preview that fails says so and never blocks Save.
import { type JSX, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { dateShort, percent } from '../../lib/format';
import { specKey } from '../../lib/objects';
import { isNotBuilt } from '../registry/registry';
import { afterLimitText, amount, type BudgetPreview, type BudgetPreviewWindow, type BudgetSpec, dateTime, unit, windowTitle } from './budgets';
import './preview.css';

const MAX_BUCKETS = 10;

// was, when set, is the stored budget's own replay, and wasSpec that budget.
export type PreviewAnswer = { preview: BudgetPreview; spec: BudgetSpec; was?: BudgetPreview; wasSpec?: BudgetSpec } | { notBuilt: true } | { error: string };

const message = (err: unknown) => (err instanceof ApiError ? err.message : 'Something went wrong.');

// ReviewPreview asks for the preview of spec, again whenever spec changes, and draws its answer. With
// before, the stored budget, it asks for that one's too, after spec's; when only that one fails, the
// preview shows without it.
export function ReviewPreview({ spec, before }: { spec: BudgetSpec; before?: BudgetSpec }): JSX.Element {
  const key = specKey(spec);
  const beforeKey = before ? specKey(before) : '';
  const [shown, setShown] = useState<{ key: string; answer: PreviewAnswer } | null>(null);
  useEffect(() => {
    let live = true;
    const both = `${key}\u0000${beforeKey}`;
    const asked = JSON.parse(key) as BudgetSpec;
    const was = beforeKey && beforeKey !== key ? JSON.parse(beforeKey) as BudgetSpec : undefined;
    const ask = (s: BudgetSpec) => api.send<BudgetPreview>('POST', '/admin/v1/budget-preview', s);
    ask(asked).then(
      async (preview) => {
        const old = was ? await ask(was).catch(() => undefined) : undefined;
        if (live) setShown({ key: both, answer: { preview, spec: asked, ...(old && was ? { was: old, wasSpec: was } : {}) } });
      },
      (err: unknown) => live && setShown({ key: both, answer: isNotBuilt(err) ? { notBuilt: true } : { error: message(err) } }),
    );
    return () => {
      live = false;
    };
  }, [key, beforeKey]);
  const both = `${key}\u0000${beforeKey}`;
  if (!shown || shown.key !== both) return <p className="bud-answer muted">Loading what it would have done</p>;
  return <PreviewView answer={shown.answer} stale={false} />;
}

export function PreviewView({ answer, stale }: { answer: PreviewAnswer; stale: boolean }): JSX.Element {
  if ('notBuilt' in answer) return <p className="bud-answer muted">Preview not built yet</p>;
  if ('error' in answer) return <p className="bud-answer bud-err">Preview: {answer.error}</p>;
  return (
    <div className={stale ? 'bud-answer stale' : 'bud-answer'} aria-label="Preview">
      <div className="bud-answer-h">What it would have done</div>
      {answer.preview.windows.map((w, i) => (
        <PreviewWindow key={w.start} w={w} index={i} spec={answer.spec}
          was={answer.was?.windows.find((x) => x.start === w.start)} wasSpec={answer.wasSpec} />
      ))}
    </div>
  );
}

// PreviewWindow is one window of the preview: its buckets, most spent first, at most ten.
function PreviewWindow({ w, index, spec, was, wasSpec }: {
  w: BudgetPreviewWindow; index: number; spec: BudgetSpec; was?: BudgetPreviewWindow; wasSpec?: BudgetSpec;
}) {
  const buckets = [...w.buckets].sort((a, b) => b.spent - a.spent);
  const m = spec.metric;
  return (
    <section className="bud-pw">
      <h3>{windowTitle(spec, w, index)}</h3>
      {!buckets.length && <p className="muted">Nothing counted.</p>}
      <ul>
        {buckets.slice(0, MAX_BUCKETS).map((b) => (
          <li key={b.bucket}>
            {(() => {
              const old = differs(b, was, wasSpec);
              if (old && wasSpec) return <Compare b={b} old={old} spec={spec} wasSpec={wasSpec} />;
              return (
                <>
                  <div className="bud-pl">
                    {b.bucket && <span className="mono">{b.bucket}</span>}
                    <span>{amount(m, b.spent)} of {amount(m, b.limit)}{unit(m)}</span>
                  </div>
                  <div className="muted">{outcome(b)}</div>
                  {b.calls_after_limit > 0 && <div>{afterLimitText(spec, b.calls_after_limit)}</div>}
                </>
              );
            })()}
          </li>
        ))}
      </ul>
      {buckets.length > MAX_BUCKETS && <p className="muted">and {buckets.length - MAX_BUCKETS} more</p>}
    </section>
  );
}

type Bucket = BudgetPreviewWindow['buckets'][number];

// outcome is what a bucket's limit and alerts did in a window: "Limit reached Nov 27, 14:02; alerts at 80% on Nov 20".
function outcome(b: Bucket): string {
  const crossed = b.crossed.length > 0 ? `; alerts at ${b.crossed.map((c) => `${percent(c.fraction)} on ${dateShort(c.at)}`).join(', ')}` : '';
  return `${b.exhausted_at ? `Limit reached ${dateTime(b.exhausted_at)}` : 'Limit not reached'}${crossed}`;
}

// differs is the stored budget's replay of bucket b, when the change makes a difference there: another limit, or
// another outcome. Nothing otherwise.
function differs(b: Bucket, was?: BudgetPreviewWindow, wasSpec?: BudgetSpec): Bucket | undefined {
  const old = was?.buckets.find((x) => x.bucket === b.bucket);
  if (!old || !wasSpec || (old.limit === b.limit && outcome(old) === outcome(b) && old.calls_after_limit === b.calls_after_limit)) return undefined;
  return old;
}

// Compare sets a bucket as it is beside the change, a row per fact, so each fact reads across: the spend against
// its limit, when the limit was reached, the alerts, and the calls after the limit. A fact the change moves is in
// the text color, one it leaves alone muted.
function Compare({ b, old, spec, wasSpec }: { b: Bucket; old: Bucket; spec: BudgetSpec; wasSpec: BudgetSpec }) {
  const used = (x: Bucket, s: BudgetSpec) => `${amount(s.metric, x.spent)} of ${amount(s.metric, x.limit)}${unit(s.metric)}`;
  const reached = (x: Bucket) => (x.exhausted_at ? dateTime(x.exhausted_at) : 'Not reached');
  const alerts = (x: Bucket) => (x.crossed.length ? x.crossed.map((c) => `${percent(c.fraction)} on ${dateShort(c.at)}`).join(', ') : 'None');
  const after = (x: Bucket, s: BudgetSpec) => (x.calls_after_limit > 0 ? afterLimitText(s, x.calls_after_limit) : 'None');
  const rows: [string, string, string][] = [
    ['Spent', used(old, wasSpec), used(b, spec)],
    ['Limit reached', reached(old), reached(b)],
    ['Alerts', alerts(old), alerts(b)],
    ['After the limit', after(old, wasSpec), after(b, spec)],
  ];
  return (
    <table className="bud-cmp" aria-label={b.bucket ? `${b.bucket}, as it is and after the change` : 'As it is and after the change'}>
      <thead>
        <tr>
          <th scope="col">{b.bucket && <span className="mono">{b.bucket}</span>}</th>
          <th scope="col">As it is, {amount(wasSpec.metric, old.limit)}{unit(wasSpec.metric)}</th>
          <th scope="col">After, {amount(spec.metric, b.limit)}{unit(spec.metric)}</th>
        </tr>
      </thead>
      <tbody>
        {rows.map(([k, was, now]) => (
          <tr key={k}>
            <th scope="row">{k}</th>
            <td className={was === now ? 'same' : undefined}>{was}</td>
            <td className={was === now ? 'same' : undefined}>{now}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
