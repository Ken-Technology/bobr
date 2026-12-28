// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// BulkDrawer is every bulk action's drawer: the action's fields, then a review of what the server's own
// dry run says each object becomes, then one button that applies them all as one change set. The review
// lists each object under its name in sentences (describeChange), what was already as asked, and the
// write's warnings: a thinking level a model lacks under its own heading, the rest under "bobr warns".
// It is a Sheet, as every create and edit is: Cancel and the step's one filled button (Review changes, then
// Back and Apply) are in its title bar, and the line about history stays in view at its foot. One row is
// titled by its name ("Revoke support-bot"), several by their count ("Revoke · 3 keys").
// After it closes the focus is never on the body: on what opened it, else on the table's first row or the
// page's heading.
import { createContext, type ReactElement, type ReactNode, useContext, useEffect, useId, useRef, useState } from 'react';
import { type ApiCheck, ApiError } from '../api/client';
import type { Change } from '../api/types';
import type { BulkResult, SendOptions } from '../lib/changeSets';
import { asReview, describeChange, namesIn } from '../lib/describeChange';
import { count } from '../lib/format';
import { mismatchText } from '../lib/mismatchText';
import { headerProblem } from '../lib/objects';
import { renameLine } from '../lib/renames';
import { ChangeLine } from './ChangeLine';
import type { EntityKind } from './EntityLink';
import { Button, Icon } from './kit';
import { NoteField } from './NoteField';
import { useBehalf } from './ObjectEditor';
import { Sheet, SheetExtra } from './Sheet';
import { landFocus } from './Toast';
import '../styles/form.css';
import '../styles/bulk.css';

// BulkOne is the name of the one row a bulk action was opened on, given by useBulk (ui/BulkBar.tsx) to the
// drawer it opens; undefined with several rows, or outside a list.
export const BulkOne = createContext<string | undefined>(undefined);

// title is what the action does ("Revoke", "Edit settings") and noun how many rows it is about ("1 key", "3
// keys"). name is the one row's name, for a drawer opened on one row: without it the drawer takes the name
// useBulk gives it. A noun that is no count of one (several rows, or a name the caller wrote there) is kept.
export interface BulkDrawerProps {
  title: string; noun: string; name?: string; children: ReactNode; problem?: string;
  send(o: SendOptions): Promise<BulkResult>;
  describe?(c: Change): string[] | undefined;
  applyLabel?(n: number): string;
  footnote?: string;
  danger?: boolean;
  onClose(): void; onApplied(res: BulkResult): void;
}

const FOOTNOTE = 'One entry in history, undone in one step';
const SHOWN = 50; // the review shows this many objects, then "Show N more"
const SAME_SHOWN = 10; // and names this many of the objects already as asked
const FIELD = 'input:not(:disabled), select:not(:disabled), textarea:not(:disabled), button:not(:disabled)';

const applyText = (n: number) => (n === 1 ? 'Apply 1 change' : `Apply ${count(n)} changes`);

// A refused write in words: the server's message, and the checks that refused it.
interface Refusal { text: string; checks: string[] }

// stale tells a write refused because an object changed after the list read it. The server answers that
// 409 conflict, worded "... is at version 6; the write expected version 5".
const stale = (e: ApiError) => e.code === 'version_conflict' || (e.status === 409 && /the write expected version \d+$/.test(e.message));

// refusal says why the server refused the set. Its message names a refusing check by its id ("checks failed:
// eval_gate: ..."), so with checks the note leads with a sentence and lists each check's own message.
function refusal(e: unknown): Refusal {
  if (!(e instanceof ApiError)) return { text: 'The server did not answer. Try again.', checks: [] };
  const checks = (e.checks ?? []).filter((c) => !c.ok).map(checkText);
  if (checks.length) return { text: 'Nothing was written: a check refused it.', checks };
  if (stale(e)) return { text: `${e.message}. Someone changed it after this page read it. Close this to read the list again, then start over.`, checks };
  return { text: e.message, checks };
}

// checkText is a check's message, else its name in words.
const checkText = (c: ApiCheck) => c.message || c.name.replace(/_/g, ' ');

// names are the objects of the project the change names, of every kind (namesIn, told the kind of the changed
// object, so a name its spec holds of itself, a key's, is one too): its sentences mix them with ids, values and
// fields, so ChangeLine sets only these in the text face. renamed: the first line is the rename's, which holds a
// name and nothing else.
export interface ReviewItem { key: string; kind: string; name: string; lines: string[]; names?: ReadonlyMap<string, EntityKind>; renamed?: boolean }

// reviewItems is each changed object with what changed, in sentences: describe's for a kind it knows (a key,
// a quota), else describeChange's. A rename comes first. Nothing is written yet, so they say what the write will do
// ("Sets the model to `large-1`."); with done, a set of the history, what it did.
export function reviewItems(r: BulkResult, describe?: (c: Change) => string[] | undefined, done = false): ReviewItem[] {
  return r.changes.map((c, i) => {
    let lines = describe?.(c) ?? describeChange(c.kind, c.before, c.after);
    const renamed = renameLine(c);
    if (renamed) lines = [renamed, ...lines];
    if (lines.length === 0) lines = [c.after === null || c.after === undefined ? 'Deleted.' : c.before === null || c.before === undefined ? 'Created.' : 'Changed.'];
    return { key: `${c.kind}/${c.name}/${i}`, kind: c.kind, name: c.name, lines: done ? lines : asReview(lines), names: namesIn(c.before, c.after, c.kind), renamed: renamed !== undefined };
  });
}

// ReviewList is the review: each object that changes, then the ones already as asked. A list of more than
// one kind names each object's kind. done says the changes are made: a set the history shows.
export function ReviewList({ result, describe, done }: { result: BulkResult; describe?: (c: Change) => string[] | undefined; done?: boolean }): ReactElement {
  const [all, setAll] = useState(false);
  const id = useId();
  const items = reviewItems(result, describe, done);
  const shown = all ? items : items.slice(0, SHOWN);
  const mixed = new Set(items.map((it) => it.kind)).size > 1;
  const same = (result.unchanged ?? []).map((s) => s.slice(s.indexOf(' ') + 1));
  return (
    <div className="bulk-rv">
      <p className="bulk-lbl" id={id}>What changes</p>
      {items.length === 0
        ? <p className="bulk-none">Nothing to change: each one is already as asked.</p>
        : (
          <ul className="bulk-items" aria-labelledby={id}>
            {shown.map((it) => (
              <li key={it.key}>
                <div className="bulk-obj"><span className="nm">{it.name}</span>{mixed && <span className="bulk-kind">{it.kind.replace(/_/g, ' ')}</span>}</div>
                <ul className="bulk-lines">{it.lines.map((l, i) => <li key={i}><ChangeLine text={l} names={it.renamed && i === 0 ? undefined : it.names} links={false} /></li>)}</ul>
              </li>
            ))}
          </ul>
        )}
      {items.length > shown.length && (
        <Button size="sm" variant="ghost" onClick={() => setAll(true)}>Show {count(items.length - shown.length)} more</Button>
      )}
      {items.length > 0 && same.length > 0 && (
        <p className="bulk-same">
          Already as asked, left as is: {same.slice(0, SAME_SHOWN).map((s, i) => <span key={s}>{i > 0 && ', '}<span className="nm">{s}</span></span>)}
          {same.length > SAME_SHOWN && ` and ${count(same.length - SAME_SHOWN)} more`}.
        </p>
      )}
    </div>
  );
}

// Warnings are the write's failed checks: the writes still apply. A thinking level a model lacks has its own
// heading, as a setting that reaches several models can ask some of them for a level they do not have.
function Warnings({ warnings }: { warnings: ApiCheck[] }) {
  const failed = warnings.filter((w) => !w.ok);
  const groups: [string, ApiCheck[]][] = [
    ['Thinking levels the model lacks', failed.filter((w) => w.name === 'thinking_level')],
    ['bobr warns', failed.filter((w) => w.name !== 'thinking_level')],
  ];
  return (
    <>
      {groups.filter(([, ws]) => ws.length > 0).map(([title, ws]) => (
        <section key={title} className="bulk-warn">
          <h3>{title}</h3>
          <ul>{ws.map((w, i) => <li key={i}><ChangeLine text={w.name === 'thinking_level' ? mismatchText(checkText(w)) : checkText(w)} /></li>)}</ul>
        </section>
      ))}
    </>
  );
}

function RefusalNote({ r }: { r: Refusal }) {
  return (
    <div className="bulk-err" role="alert">
      <p>{r.text}</p>
      {r.checks.length > 0 && <ul>{r.checks.map((c, i) => <li key={i}>{c}</li>)}</ul>}
    </div>
  );
}

// titleOf is the drawer's title: a verb and the one row's name as one phrase ("Revoke support-bot"), a longer
// title and the name around a dot ("Edit settings · support-errors"), else the title and the count.
function titleOf(title: string, noun: string, one: string | undefined): string {
  if (!one) return `${title} · ${noun}`;
  return /\s/.test(title.trim()) ? `${title} · ${one}` : `${title} ${one}`;
}

// LandsFocus keeps the focus off the body once the drawer is gone. The panel gives the focus back to what opened
// it; after an apply that is often gone (the bulk bar leaves with the selection) or takes none (a button turned
// off), and the focus would fall to the body: it goes to the table's first row, or the page's heading (landFocus).
// It is drawn inside the sheet, so React runs its cleanup after the panel's own, in the same pass: the panel has
// had its say, or has queued it, and this asks right behind it. No timer, which could run after React drew
// something else.
function LandsFocus(): null {
  useEffect(() => () => queueMicrotask(landFocus), []);
  return null;
}

export function BulkDrawer(p: BulkDrawerProps): ReactElement {
  const [review, setReview] = useState<BulkResult>();
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<Refusal>();
  // A change key names on whose behalf it writes: the dry run sends the app's word, the apply the name.
  const behalf = useBehalf();
  const step = useRef<HTMLDivElement>(null);
  // refocus moves the focus into the step drawn after a step change: the review's top, or the first field.
  const refocus = useRef(false);
  const noteProblem = note.trim() ? headerProblem(note.trim()) : undefined;
  // The one row's name: the caller's, else the list's when the caller counts one row or wrote that name itself.
  const picked = useContext(BulkOne);
  const one = p.name ?? (/^1\s/.test(p.noun) || p.noun === picked ? picked : undefined);

  useEffect(() => {
    if (!refocus.current) return;
    refocus.current = false;
    const el = step.current;
    (review ? el : el?.querySelector<HTMLElement>(`.bulk-fields :is(${FIELD})`) ?? el)?.focus();
  }, [review]);

  async function run(o: SendOptions, then: (r: BulkResult) => void) {
    setBusy(true);
    setError(undefined);
    try {
      then(await p.send(o));
    } catch (e) {
      if (!behalf.failed(e)) setError(refusal(e));
    } finally {
      setBusy(false);
    }
  }

  const n = review?.changes.length ?? 0;
  const ready = !busy && n > 0 && noteProblem === undefined;
  function apply() {
    if (ready && behalf.check()) void run({ dryRun: false, reason: note.trim() || undefined, onBehalfOf: behalf.value, changes: n }, p.onApplied);
  }
  const back = () => {
    if (busy) return;
    refocus.current = true;
    setReview(undefined);
    setError(undefined);
  };

  // The step's one filled button, in the sheet's bar after Cancel (the fields) or Back (the review).
  const primary = !review ? (
    <Button variant="primary" disabled={Boolean(p.problem)} held={busy}
      onClick={() => void run({ dryRun: true, onBehalfOf: behalf.value ?? behalf.dry }, (r) => {
        refocus.current = true;
        setReview(r);
      })}>Review <SheetExtra>changes</SheetExtra></Button>
  ) : (
    <Button variant="primary" className={p.danger ? 'danger' : undefined} disabled={!n || noteProblem !== undefined} held={busy}
      onClick={apply}>{n ? (p.applyLabel ?? applyText)(n) : 'Nothing to apply'}</Button>
  );

  // The fields stay mounted under the review, hidden, so a field that keeps its own state has it after Back.
  return (
    <Sheet title={titleOf(p.title, p.noun, one)} onClose={p.onClose} className="bulk-dr bulk-sht" aria-busy={busy || undefined}
      cancelLabel={review ? 'Back' : 'Cancel'} onCancel={review ? back : undefined} primary={primary}
      footer={review && n > 0 ? <span className="bulk-foot"><Icon name="hist" size={14} />{p.footnote ?? FOOTNOTE}</span> : undefined}>
      <div ref={step} className="bulk-step" tabIndex={-1}>
        <LandsFocus />
        <div className="bulk-fields" hidden={review !== undefined}>{p.children}</div>
        {!review ? (
          <>
            {p.problem && <p className="bulk-problem">{p.problem}</p>}
            {behalf.field}
            {error && <RefusalNote r={error} />}
          </>
        ) : (
          <>
            <ReviewList result={review} describe={p.describe} />
            <Warnings warnings={review.warnings ?? []} />
            {n > 0 && <NoteField value={note} onChange={setNote} error={noteProblem} onEnter={apply} />}
            {behalf.field}
            {error && <RefusalNote r={error} />}
          </>
        )}
      </div>
    </Sheet>
  );
}
