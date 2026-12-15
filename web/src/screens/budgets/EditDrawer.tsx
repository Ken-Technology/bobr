// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The drawer that creates and edits a budget: the spec as JSON, an optional note, and a check that shows
// what the save changes (a dry run of the PUT) and what the budget would have done in its current
// and previous window (the preview). Save sends the whole spec with PUT and the version the drawer
// opened at, so a budget changed by someone else meanwhile is refused (409), not overwritten.
import { type JSX, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { ApiObject, NoChange, WriteResult } from '../../api/types';
import { dateShort, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { Button, ErrorState, Field, Panel } from '../../ui/kit';
import { changeLines, headerProblem, isNotBuilt, NAME } from '../registry/registry';
import { afterLimitText, amount, type BudgetPreview, type BudgetPreviewWindow, type BudgetSpec, dateTime, dateTimeYear, unit, windowTitle } from './budgets';

const TEMPLATE = { match: { vendor: [] }, limit: 100, window: 'month', alert_at: [0.8] };
const NEW_HINT = 'Name at least one vendor, model, group or operation, or leave match empty to cap everything';
const CONFLICT = 'This budget changed since you opened it. Close and open it again to see the new version.';
const BAD_NAME = 'A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.';
const MAX_BUCKETS = 10;

const path = (name: string) => `/admin/v1/objects/budget/${encodeURIComponent(name)}`;

type Answer = { lines: string[] } | { same: true } | { error: string };
type PreviewAnswer = { preview: BudgetPreview; spec: BudgetSpec } | { notBuilt: true } | { error: string };
interface Errors { name?: string; spec?: string; reason?: string; onBehalfOf?: string }
interface Checked { text: string; name: string; reason: string }

// EditDrawer edits the budget called name, or creates one when name is absent.
export function EditDrawer({ name, onClose, onSaved }: { name?: string; onClose(): void; onSaved(): void }): JSX.Element {
  const object = useApi<ApiObject>(name === undefined ? null : path(name));
  let body: JSX.Element;
  if (name === undefined) body = <Form onClose={onClose} onSaved={onSaved} />;
  else if (object.error) body = <ErrorState error={object.error} onRetry={object.reload} />;
  else if (!object.data) body = <p className="bud-note">Loading the budget</p>;
  else body = <Form object={object.data} onClose={onClose} onSaved={onSaved} />;
  return (
    <Panel title={name === undefined ? 'New budget' : `Edit budget ${name}`} onClose={onClose} className="bud-drawer">
      {body}
    </Panel>
  );
}

const message = (err: unknown) => (err instanceof ApiError ? err.message : 'Something went wrong.');

function Form({ object, onClose, onSaved }: { object?: ApiObject; onClose(): void; onSaved(): void }) {
  const [name, setName] = useState(object?.name ?? '');
  const [text, setText] = useState(() => JSON.stringify(object ? object.spec : TEMPLATE, null, 2));
  const [reason, setReason] = useState('');
  const [onBehalfOf, setOnBehalfOf] = useState('');
  const [errors, setErrors] = useState<Errors>({});
  const [answer, setAnswer] = useState<Answer | null>(null);
  const [preview, setPreview] = useState<{ answer: PreviewAnswer; text: string } | null>(null);
  const [checked, setChecked] = useState<Checked | null>(null);
  const [busy, setBusy] = useState(false);

  const fresh = checked !== null && checked.text === text && checked.name === name && checked.reason === reason;

  // read checks the form and returns the spec to send, or undefined with the errors shown.
  function read(): { spec: unknown } | undefined {
    const e: Errors = {};
    if (!object && !NAME.test(name)) e.name = BAD_NAME;
    let spec: unknown;
    try {
      spec = JSON.parse(text);
    } catch (err) {
      e.spec = `The spec is not valid JSON: ${(err as Error).message}`;
    }
    const r = reason.trim() ? headerProblem(reason) : undefined;
    if (r) e.reason = r;
    const b = headerProblem(onBehalfOf);
    if (b) e.onBehalfOf = b;
    setErrors(e);
    if (Object.keys(e).length) {
      setAnswer(null);
      setPreview(null);
      setChecked(null);
      return undefined;
    }
    return { spec };
  }

  // put sends the spec with the version the drawer opened at.
  const put = <T,>(spec: unknown, dryRun: boolean) =>
    api.send<T>('PUT', path(name), { spec, expected_version: object?.version ?? 0 }, {
      reason: reason.trim() || undefined, onBehalfOf: onBehalfOf.trim() || undefined, dryRun,
    });

  function failed(err: unknown) {
    setChecked(null);
    if (err instanceof ApiError && err.status === 409) {
      setAnswer({ error: object ? CONFLICT : `A budget named ${name} exists already. Pick another name, or edit that one.` });
    } else if (err instanceof ApiError && (err.status === 400 || err.status === 403)) {
      setAnswer(null);
      setErrors({ spec: err.message });
    } else {
      setAnswer({ error: message(err) });
    }
  }

  async function check() {
    const v = read();
    if (!v) return;
    const at: Checked = { text, name, reason };
    setBusy(true);
    const [dry, pre] = await Promise.allSettled([
      put<WriteResult | NoChange>(v.spec, true),
      api.send<BudgetPreview>('POST', '/admin/v1/budget-preview', v.spec),
    ]);
    setBusy(false);
    if (dry.status === 'rejected') {
      setPreview(null);
      failed(dry.reason);
      return;
    }
    const res = dry.value;
    if ('changed' in res && res.changed === false) {
      setAnswer({ same: true });
      setChecked(null);
    } else {
      const w = res as WriteResult;
      setAnswer({ lines: changeLines(w.change ? w.change.before : (object?.spec ?? null), w.change ? w.change.after : w.object.spec, w.change?.revert_of) });
      setChecked(at);
    }
    const shown: PreviewAnswer = pre.status === 'fulfilled'
      ? { preview: pre.value, spec: (v.spec ?? {}) as BudgetSpec }
      : isNotBuilt(pre.reason) ? { notBuilt: true } : { error: message(pre.reason) };
    setPreview({ answer: shown, text: at.text });
  }

  async function save() {
    const v = read();
    if (!v) return;
    setBusy(true);
    try {
      await put<WriteResult | NoChange>(v.spec, false);
    } catch (err) {
      setBusy(false);
      failed(err);
      return;
    }
    onSaved();
    onClose();
  }

  return (
    <form
      className="bud-form"
      onSubmit={(e) => {
        e.preventDefault();
        void check();
      }}
    >
      {!object && (
        <Field label="Name" error={errors.name}>
          <input className="input mono" value={name} autoComplete="off" spellCheck={false} onChange={(e) => setName(e.target.value)} />
        </Field>
      )}
      <Field label="Spec" error={errors.spec} hint={object ? `Version ${object.version}` : NEW_HINT}>
        <textarea className="input mono bud-spec" rows={16} spellCheck={false} value={text} onChange={(e) => setText(e.target.value)} />
      </Field>
      <ExemptTable text={text} />
      <Field label="Note (optional)" error={errors.reason}>
        <input className="input" value={reason} autoComplete="off" placeholder="Why, for whoever reads the history"
          onChange={(e) => setReason(e.target.value)} />
      </Field>
      <Field label="On behalf of" error={errors.onBehalfOf} hint="Optional: the person or ticket you act for">
        <input className="input" value={onBehalfOf} autoComplete="off" onChange={(e) => setOnBehalfOf(e.target.value)} />
      </Field>
      <div className="bud-acts-row">
        <Button type="submit" disabled={busy}>Check</Button>
        <Button variant="primary" disabled={!fresh || busy} onClick={() => void save()}>Save</Button>
      </div>
      {answer && 'lines' in answer && (
        <div className={fresh ? 'bud-answer' : 'bud-answer stale'}>
          <div className="bud-answer-h">{fresh ? 'Save makes this change' : 'The text changed since this check. Check again.'}</div>
          <ul className="bud-lines">
            {(answer.lines.length ? answer.lines : ['No change to the spec']).map((l, i) => <li key={i} className="mono">{l}</li>)}
          </ul>
        </div>
      )}
      {answer && 'same' in answer && <p className="bud-answer muted">Nothing to change: the spec is the same.</p>}
      {answer && 'error' in answer && <p className="bud-answer bud-err" role="alert">{answer.error}</p>}
      {preview && <PreviewView answer={preview.answer} stale={preview.text !== text} />}
    </form>
  );
}

// ExemptTable lists the spec's exempt entries, read from the text: the models, until when (with the year
// when it is not this one), and whether the entry is live or has expired. It shows nothing while the text does not parse or has no entry. It is
// read-only: the JSON text sets the list.
function ExemptTable({ text }: { text: string }) {
  let exempt: unknown;
  try {
    exempt = (JSON.parse(text) as { exempt?: unknown } | null)?.exempt;
  } catch {
    return null;
  }
  if (!Array.isArray(exempt) || exempt.length === 0) return null;
  const now = new Date();
  return (
    <section className="bud-exempt">
      <h3>Exempt models</h3>
      <table className="bud-exempt-table" aria-label="Exempt models">
        <thead>
          <tr><th>Models</th><th>Until</th><th>State</th></tr>
        </thead>
        <tbody>
          {exempt.map((e: unknown, i) => {
            const entry = (e ?? {}) as { models?: unknown; until?: unknown };
            const models = Array.isArray(entry.models) ? entry.models.map(String).join(', ') : '';
            const until = typeof entry.until === 'string' ? entry.until : '';
            const at = Date.parse(until);
            return (
              <tr key={i}>
                <td className="mono">{models}</td>
                <td>{Number.isNaN(at) ? until : dateTimeYear(until, now)}</td>
                <td>{Number.isNaN(at) ? '' : at < now.getTime() ? 'expired' : 'live'}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </section>
  );
}

function PreviewView({ answer, stale }: { answer: PreviewAnswer; stale: boolean }) {
  if ('notBuilt' in answer) return <p className="bud-answer muted">Preview not built yet</p>;
  if ('error' in answer) return <p className="bud-answer bud-err">Preview: {answer.error}</p>;
  return (
    <div className={stale ? 'bud-answer stale' : 'bud-answer'} aria-label="Preview">
      <div className="bud-answer-h">What this budget would have done</div>
      {answer.preview.windows.map((w, i) => <PreviewWindow key={w.start} w={w} index={i} spec={answer.spec} />)}
    </div>
  );
}

// PreviewWindow is one window of the preview: its buckets, most spent first, at most ten.
function PreviewWindow({ w, index, spec }: { w: BudgetPreviewWindow; index: number; spec: BudgetSpec }) {
  const buckets = [...w.buckets].sort((a, b) => b.spent - a.spent);
  const m = spec.metric;
  return (
    <section className="bud-pw">
      <h3>{windowTitle(spec, w, index)}</h3>
      {!buckets.length && <p className="muted">Nothing counted.</p>}
      <ul>
        {buckets.slice(0, MAX_BUCKETS).map((b) => (
          <li key={b.bucket}>
            <div className="bud-pl">
              {b.bucket && <span className="mono">{b.bucket}</span>}
              <span>{amount(m, b.spent)} of {amount(m, b.limit)}{unit(m)}</span>
            </div>
            <div className="muted">
              {b.exhausted_at ? `Limit reached ${dateTime(b.exhausted_at)}` : 'Limit not reached'}
              {b.crossed.length > 0 && `; alerts at ${b.crossed.map((c) => `${percent(c.fraction)} on ${dateShort(c.at)}`).join(', ')}`}
            </div>
            {b.calls_after_limit > 0 && <div>{afterLimitText(spec, b.calls_after_limit)}</div>}
          </li>
        ))}
      </ul>
      {buckets.length > MAX_BUCKETS && <p className="muted">and {buckets.length - MAX_BUCKETS} more</p>}
    </section>
  );
}
