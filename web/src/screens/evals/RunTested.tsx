// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What a run tested. For now the facts line (kind, split, dataset, repeats, executor, spend and
// dates) and, for an imported run, where its results came from.
import type { ReactElement } from 'react';
import { dateShort, money } from '../../lib/format';
import { type EvalRun, type EvalRunDetail, importOf, plural } from './evals';

function Facts({ run }: { run: EvalRun }) {
  const facts: string[] = [run.kind, `split ${run.split}`];
  if (run.dataset) facts.push(`dataset ${run.dataset}${run.dataset_as_of ? ` as of ${dateShort(run.dataset_as_of)}` : ''}`);
  facts.push(plural(run.repeats, 'repeat'), `executor ${run.executor}`);
  if (run.cap_usd > 0) facts.push(`${money(run.spent_usd)} of ${money(run.cap_usd)}`);
  facts.push(`created ${dateShort(run.created_at)}`);
  if (run.finished_at) facts.push(`finished ${dateShort(run.finished_at)}`);
  return <div className="ev-facts">{facts.map((f) => <span key={f}>{f}</span>)}</div>;
}

export function RunTested({ run }: { run: EvalRunDetail }): ReactElement | null {
  const imp = importOf(run);
  return (
    <>
      <Facts run={run} />
      {imp && (
        <p className="ev-imp">
          {`Imported from ${imp.format} (${imp.source}). Imported runs show in history and never decide a gate.`}
        </p>
      )}
    </>
  );
}
