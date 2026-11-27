// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An evaluation call's verdicts as a table: one row per item, one column per question. Item ids,
// question ids, options and levels come from callers and vendors: they are only ever React text,
// never markup, a link, an attribute or an image source. bobr keeps no item text, so neither does this.
import type { components } from '../../api/schema';
import { ApiError } from '../../api/client';
import { percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { ErrorState } from '../../ui/kit';
import './verdicts.css';

type VerdictRow = components['schemas']['VerdictRow'];

// stated reports whether a cell shows a probability the model stated in its answer (a boolean's probability or
// a choice's confidence); that cell ends with " *".
const stated = (r: VerdictRow) =>
  !r.abstained && r.probability_source === 'stated' &&
  ((r.kind === 'boolean' && r.probability != null) || (r.kind === 'choice' && r.confidence != null));

function cell(r: VerdictRow): string {
  if (r.abstained) return 'abstained';
  switch (r.kind) {
    case 'boolean': {
      const yes = r.value_num === 1 ? 'yes' : 'no';
      return r.probability != null ? `${yes}, ${percent(r.probability)}${stated(r) ? ' *' : ''}` : yes;
    }
    case 'choice':
      return r.confidence != null ? `${r.value_text ?? ''}, ${percent(r.confidence)}${stated(r) ? ' *' : ''}` : (r.value_text ?? '');
    case 'score': {
      const s = r.value_num != null ? String(Math.round(r.value_num * 100) / 100) : '';
      return r.value_text ? (s ? `${r.value_text} (${s})` : r.value_text) : s;
    }
    default:
      return r.value_text ?? (r.value_num != null ? String(r.value_num) : '');
  }
}

// grid puts items and questions in the order they first appear, and each row under its pair.
function grid(rows: VerdictRow[]) {
  const items: string[] = [];
  const questions: string[] = [];
  const seenItems = new Set<string>();
  const seenQuestions = new Set<string>();
  const byPair = new Map<string, VerdictRow>();
  for (const r of rows) {
    if (!seenItems.has(r.item_id)) {
      seenItems.add(r.item_id);
      items.push(r.item_id);
    }
    if (!seenQuestions.has(r.question_id)) {
      seenQuestions.add(r.question_id);
      questions.push(r.question_id);
    }
    byPair.set(`${r.item_id}\u0000${r.question_id}`, r);
  }
  return { items, questions, byPair };
}

export function Verdicts({ callId }: { callId: string }) {
  const { data, error, reload } = useApi<{ verdicts: VerdictRow[] }>(`/admin/v1/calls/${encodeURIComponent(callId)}/verdicts`);

  if (error && !(error instanceof ApiError && error.status === 404)) {
    return <ErrorState className="cerr" error={error} onRetry={reload} />;
  }
  if (!data && !error) return null;
  const rows = data?.verdicts ?? [];
  if (!rows.length) {
    return (
      <p className="vd-none muted">
        No verdicts are kept for this call. bobr writes them a few seconds after the call and keeps them for the project's verdict_days.
      </p>
    );
  }

  const { items, questions, byPair } = grid(rows);
  const body = items.map((item) => (
    <tr key={item}>
      <th scope="row" className="mono">{item}</th>
      {questions.map((q) => {
        const r = byPair.get(`${item}\u0000${q}`);
        if (!r) return <td key={q} className="vd-no">-</td>;
        return <td key={q} className={r.abstained ? 'vd-abs' : undefined}>{cell(r) || '-'}</td>;
      })}
    </tr>
  ));

  return (
    <>
      <div className="vd-wrap">
        <table className="vd" aria-label="Verdicts by item and question">
          <thead>
            <tr>
              <th />
              {questions.map((q) => <th key={q} scope="col" className="mono">{q}</th>)}
            </tr>
          </thead>
          <tbody>{body}</tbody>
        </table>
      </div>
      {rows.some(stated) && (
        <p className="vd-note muted">Probabilities marked * were stated by the model in its answer, not read from the vendor's scores.</p>
      )}
    </>
  );
}
