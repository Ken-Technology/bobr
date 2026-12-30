// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's ticked cases: two bulk actions for the role change. Ask people to label puts every candidate's answer to
// the ticked cases into a call rubric's label queue (POST /admin/v1/eval/labels/enqueue with the run and the case
// ids). Add to a dataset copies the ticked cases, as the run read them (its dataset at its dataset_as_of), into
// another cases dataset of the run's operation: the dataset write's own dry run first, then the write with an
// optional note. A copy keeps its id, so a case the dataset holds under that id is replaced, and so its split,
// which follows the id: a held-out case stays held out. Each opens the kit's sheet (ui/Sheet.tsx): Cancel, then the
// one filled button, in its title bar. Neither is a change set of objects with a history entry, so neither is the
// kit's BulkDrawer, which reviews one.
import { type ReactElement, type ReactNode, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject } from '../../api/types';
import { count } from '../../lib/format';
import { headerProblem } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { useSession } from '../../session/session';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { ChangeLine } from '../../ui/ChangeLine';
import { Select } from '../../ui/form';
import { Button, Field } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { Sheet } from '../../ui/Sheet';
import { landFocus } from '../../ui/Toast';
import { type EvalRunDetail, operationOf, plural, seesHoldout } from './evals';
import '../../styles/form.css';

type S = components['schemas'];
type Case = S['Case'];

const DATASETS = '/admin/v1/eval/datasets';
const casesPath = (name: string) => `${DATASETS}/${encodeURIComponent(name)}/cases`;
// MAX_LABEL_CASES is how many case ids the enqueue route takes at once.
const MAX_LABEL_CASES = 1000;
// PAGE is how many cases one read of the run's dataset asks for, the most the route answers.
const PAGE = 5000;
const messageOf = (err: unknown) => (err instanceof ApiError ? err.message : 'The server did not answer. Try again.');

// queuedText is the banner after Ask people to label.
export function queuedText(r: S['EnqueueLabelsResult'], rubric: string): string {
  const parts = [`Queued ${plural(r.added, 'answer')} for \`${rubric}\``];
  if (r.duplicates > 0) parts.push(`${count(r.duplicates)} already queued`);
  if (r.skipped > 0) parts.push(`${count(r.skipped)} with no stored answer left out`);
  return `${parts.join('; ')}.`;
}

// addedText is the banner after Add to a dataset.
export function addedText(c: S['CaseCounts'], dataset: string): string {
  return `Added ${plural(c.added, 'case')} to \`${dataset}\`${c.changed > 0 ? `, replaced ${count(c.changed)}` : ''}.`;
}

// runCaseActions are the bulk bar's actions on a run's ticked cases, by case id.
export function runCaseActions(run: EvalRunDetail): ListAction<string>[] {
  return [
    {
      key: 'dataset', label: 'Add to a dataset', icon: 'layers',
      why: () => (run.dataset ? undefined : 'This run read no dataset'),
      Drawer: (p) => <AddToDataset run={run} {...p} />,
    },
    {
      key: 'labels', label: 'Ask people to label', icon: 'label',
      why: (picked) => (picked.length > MAX_LABEL_CASES ? `Tick at most ${count(MAX_LABEL_CASES)} cases` : undefined),
      Drawer: (p) => <AskToLabel run={run} {...p} />,
    },
  ];
}

// LandsFocus keeps the focus off the body once the sheet is gone, as the kit's BulkDrawer does. The panel gives
// the focus back to what opened it; after the cases are queued or added that is gone (the bar leaves with the
// ticks) or takes none (a button turned off), and the focus goes to the page's first row, or its heading
// (landFocus). It is drawn inside the sheet, so React runs its cleanup after the panel's own, in the same pass,
// and this asks right behind it. No timer, which could run after React drew something else.
function LandsFocus(): null {
  useEffect(() => () => queueMicrotask(landFocus), []);
  return null;
}

// Step is one step of an action, in a sheet: its fields, then the server's refusal. primary is the sheet's one
// filled button; back, in a second step, takes Cancel's place and goes to the first. After the sheet closes the
// focus is never left on the body (LandsFocus).
function Step({ title, onClose, error, primary, back, busy, children }: {
  title: string; onClose(): void; error?: string; primary: ReactNode; back?(): void; busy?: boolean; children: ReactNode;
}): ReactElement {
  return (
    <Sheet title={title} onClose={onClose} primary={primary} cancelLabel={back ? 'Back' : 'Cancel'} onCancel={back} aria-busy={busy || undefined}>
      <LandsFocus />
      <div className="rcb-step">
        {children}
        {error && <div className="bulk-err" role="alert">{error}</div>}
      </div>
    </Sheet>
  );
}

function AskToLabel({ run, picked, onClose, onApplied }: { run: EvalRunDetail } & ActionProps<string>): ReactElement {
  const rubrics = useApi<ApiObject[]>('/admin/v1/objects/rubric');
  // A call rubric is one with no subject, or subject call: only those take a run's answers.
  const names = (rubrics.data ?? []).filter((o) => ((o.spec as { subject?: string }).subject ?? 'call') === 'call').map((o) => o.name);
  const [chosen, setChosen] = useState('');
  const rubric = chosen || (names.length === 1 ? names[0] : '');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const send = async () => {
    if (!rubric || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const r = await api.send<S['EnqueueLabelsResult']>('POST', '/admin/v1/eval/labels/enqueue',
        { rubric, run: run.id, cases: picked } satisfies S['EnqueueLabelsRequest']);
      onApplied({ changes: [] }, queuedText(r, rubric));
    } catch (err) {
      setError(messageOf(err));
      setBusy(false);
    }
  };
  return (
    <Step title={`Ask people to label · ${plural(picked.length, 'case')}`} onClose={onClose} error={error} busy={busy}
      primary={<Button variant="primary" disabled={!rubric} held={busy} onClick={() => void send()}>Queue for labels</Button>}>
      <p className="rcb-lede">
        Every candidate's answer to these cases goes into the rubric's queue, for people to label on the Label queues tab. An answer
        already queued, or with no stored output, is left out.
      </p>
      {rubrics.error !== undefined ? (
        <div className="bulk-err" role="alert">{messageOf(rubrics.error)}</div>
      ) : rubrics.data && names.length === 0 ? (
        <p className="rcb-none">No rubric for calls yet.</p>
      ) : (
        <Field label="Rubric">
          <Select value={rubric} placeholder={rubrics.data ? 'Pick a rubric' : 'Loading'} disabled={!rubrics.data}
            options={names.map((n) => ({ value: n, label: n }))} onChange={setChosen} />
        </Field>
      )}
    </Step>
  );
}

// readCases reads the ticked cases from the run's dataset as the run read it, a page of up to 5,000 at a time,
// until every one is found or no page is left. holdout asks for the held-out cases too, which only a principal who
// sees them may.
async function readCases(run: EvalRunDetail, ids: Set<string>, holdout: boolean): Promise<Case[]> {
  const found: Case[] = [];
  let cursor: string | undefined;
  do {
    const page = await api.get<S['CaseList']>(casesPath(run.dataset!), {
      limit: PAGE, cursor, as_of: run.dataset_as_of ?? undefined, include_holdout: holdout || undefined,
    });
    found.push(...page.cases.filter((c) => ids.has(c.id)));
    cursor = page.next_cursor || undefined;
  } while (cursor && found.length < ids.size);
  return found;
}

// copyOf is a case as the dataset write takes it: its valid_from is the write's own.
function copyOf(c: Case): Case {
  const copy = { ...c };
  delete copy.valid_from;
  return copy;
}

interface Review { dataset: string; copies: Case[]; counts: S['CaseCounts']; missing: number }

// reviewLines are the dry run's counts in words, each only when above 0.
function reviewLines(r: Review, source: string): string[] {
  const { added, changed, unchanged } = r.counts;
  const lines: string[] = [];
  if (added > 0) lines.push(`Adds ${plural(added, 'case')} to \`${r.dataset}\`.`);
  if (changed > 0) lines.push(`Replaces ${plural(changed, 'case')} \`${r.dataset}\` already holds under the same id.`);
  if (unchanged > 0) lines.push(`${plural(unchanged, 'case')} ${unchanged === 1 ? 'is' : 'are'} already there as ${unchanged === 1 ? 'it is' : 'they are'}.`);
  if (r.missing > 0) lines.push(`${plural(r.missing, 'ticked case')} ${r.missing === 1 ? 'was' : 'were'} not found in \`${source}\` as the run read it.`);
  return lines;
}

function AddToDataset({ run, picked, onClose, onApplied }: { run: EvalRunDetail } & ActionProps<string>): ReactElement {
  const session = useSession();
  const op = operationOf(run);
  const source = run.dataset ?? '';
  const list = useApi<S['DatasetList']>(DATASETS);
  // Another cases dataset of calls, on the run's operation or on none: the run's cases fit it.
  const names = (list.data?.datasets ?? [])
    .filter((d) => d.kind === 'cases' && (d.subject ?? 'call') === 'call' && (!d.operation || d.operation === op) && d.name !== source)
    .map((d) => d.name);
  const [dataset, setDataset] = useState('');
  const [review, setReview] = useState<Review>();
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const noteProblem = note.trim() ? headerProblem(note.trim()) : undefined;
  const n = review ? review.counts.added + review.counts.changed : 0;
  const ofOp = op ? ` of \`${op}\`` : '';

  const check = async () => {
    if (!dataset || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const found = await readCases(run, new Set(picked), seesHoldout(session.principal));
      const copies = found.map(copyOf);
      const counts = copies.length > 0
        ? await api.send<S['CaseCounts']>('POST', casesPath(dataset), copies, { dryRun: true })
        : { added: 0, changed: 0, unchanged: 0 };
      setReview({ dataset, copies, counts, missing: picked.length - found.length });
    } catch (err) {
      setError(messageOf(err));
    } finally {
      setBusy(false);
    }
  };
  const apply = async () => {
    if (!review || n === 0 || busy || noteProblem) return;
    setBusy(true);
    setError(undefined);
    try {
      const c = await api.send<S['CaseCounts']>('POST', casesPath(review.dataset), review.copies, { reason: note.trim() || undefined });
      onApplied({ changes: [] }, addedText(c, review.dataset));
    } catch (err) {
      setError(messageOf(err));
      setBusy(false);
    }
  };
  const title = `Add to a dataset · ${plural(picked.length, 'case')}`;
  if (review) {
    return (
      <Step title={title} onClose={onClose} error={error} busy={busy}
        back={() => {
          if (busy) return;
          setReview(undefined);
          setError(undefined);
        }}
        primary={
          <Button variant="primary" disabled={n === 0 || noteProblem !== undefined} held={busy} onClick={() => void apply()}>
            {n === 0 ? 'Nothing to add' : `Add ${plural(n, 'case')}`}
          </Button>
        }>
        <ul className="rcb-review" aria-label="What changes">
          {reviewLines(review, source).map((l) => <li key={l}><ChangeLine text={l} /></li>)}
        </ul>
        {n > 0 && <NoteField value={note} onChange={setNote} error={noteProblem} onEnter={() => void apply()} />}
      </Step>
    );
  }
  return (
    <Step title={title} onClose={onClose} error={error} busy={busy}
      primary={<Button variant="primary" disabled={!dataset} held={busy} onClick={() => void check()}>Review</Button>}>
      <p className="rcb-lede">
        <ChangeLine text={`Copies the ticked cases, as this run read them from \`${source}\`, into another cases dataset${ofOp}. Each keeps its id and its split.`} />
      </p>
      {list.error !== undefined ? (
        <div className="bulk-err" role="alert">{messageOf(list.error)}</div>
      ) : list.data && names.length === 0 ? (
        <p className="rcb-none"><ChangeLine text={`No other cases dataset${ofOp} yet. Create one on the Datasets tab.`} /></p>
      ) : (
        <Field label="Dataset">
          <Select value={dataset} placeholder={list.data ? 'Pick a dataset' : 'Loading'} disabled={!list.data}
            options={names.map((d) => ({ value: d, label: d }))} onChange={setDataset} />
        </Field>
      )}
    </Step>
  );
}
