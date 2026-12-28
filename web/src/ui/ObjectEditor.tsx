// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ObjectEditor is the sheet (ui/Sheet.tsx) every registry object is created and edited in. It hosts the object's
// typed form, checks the change with the server's dry run and says it as sentences (describeChange, asReview),
// then takes an optional note and saves. Save writes the whole spec with the version the drawer opened
// at, so a change someone made meanwhile is refused (409), not overwritten: the editor then offers the
// latest version with the person's edits on top.
//
// The sheet's bar holds the collapse chevron, the title, the More menu (Copy as JSON, read only, for the
// API, and Delete), an outline Cancel and the step's one filled button. On the form that button is Review
// changes for a stored object, off until something changed (or on at once when the stored object came with
// a problem, which the press then says), and Review and create for a new one, off until its required
// fields are filled (its name, and what the form's ready names). The review step has
// three controls: the chevron, which closes and asks first when there are unsaved changes, Back, and the
// filled Save or Create. Every error and server answer shows in a footer, which is drawn only while there
// is something to say and is then always in view. A new object's Name is the first row of the sheet's
// label-left grid. It never shows a spec as JSON. Styled by styles/object-editor.css.
import {
  Component, Fragment, type KeyboardEvent, type ReactElement, type ReactNode, type Ref, useCallback, useEffect, useId,
  useLayoutEffect, useMemo, useRef, useState,
} from 'react';
import { type ApiCheck, ApiError } from '../api/client';
import type { ApiObject, ObjectKind, Principal } from '../api/types';
import { asReview, describeChange, namesIn } from '../lib/describeChange';
import { dateShort } from '../lib/format';
import { deleteObject, editRole, getObject, headerProblem, isNoChange, NAME, rebase, specKey, writeObject } from '../lib/objects';
import { can, useOptionalSession, useSession } from '../session/session';
import { guardNavigation } from '../shell/route';
import '../styles/object-editor.css';
import { ChangeLine } from './ChangeLine';
import type { EntityKind } from './EntityLink';
import { copyText } from './copyByField';
import { ConfirmDialog, Term } from './form';
import { type FormContext, Holds, type Problem, type Problems } from './formContext';
import { Button, ErrorState, Field, Icon } from './kit';
import { type MoreItem, MoreMenu } from './MoreMenu';
import { NoteField } from './NoteField';
import { Sheet, SheetExtra } from './Sheet';
import { toast } from './Toast';

export { type FormContext, Holds, type Problem, type Problems, ProblemScope, useFormProblem } from './formContext';

export interface ObjectEditorProps<S> {
  kind: ObjectKind;
  noun: string; // "budget", "operation": used in the title and the buttons
  object?: ApiObject; // the stored object; absent for a new one
  name?: string; // fixes a new object's name; without it a new object shows a Name field
  nameHint?: string; // the help beside the Name field, under its label, in place of the editor's own
  // nameRowHint is the line under the label in place of that help, what the name is used for: the help then goes
  // under the field.
  nameRowHint?: ReactNode;
  // savedNoun is what the save toast calls what was saved, in place of the noun, for a form that edits one part
  // of its object: "privacy and picks of" says "Saved the privacy and picks of support.private.", where the
  // noun alone would say the whole operation was. The title, the buttons and the review keep the noun.
  savedNoun?: string;
  initial: S; // the spec a new object starts from
  // The form. It draws draft and calls set with the next spec (use patch). Mark each field's wrapper with
  // data-field="<key>" and pass ctx.errorFor("<key>") as its error.
  children(draft: S, set: (next: S) => void, ctx: FormContext<S>): ReactNode;
  // The form's own check, run before the dry run. stored is the saved spec the draft is based on (the latest
  // one after Load the latest version), absent for a new object.
  problem?(draft: S, name: string, stored?: S): Problems | undefined;
  summary?(draft: S): ReactNode; // drawn at the top, above the version line: the draft in words
  describe?(before: S | undefined, after: S): string[] | undefined; // the change in the form's words; default describeChange
  // shown first in the review ("this starts a recount"); version is the stored object's the draft is based on (the
  // latest one after Load the latest version), 0 for a new object
  notice?(before: S | undefined, after: S, version: number): ReactNode;
  extra?(before: S | undefined, after: S): ReactNode; // more of the review, under the change lines ("what it would have done")
  wide?: boolean;
  // title replaces the drawer's title (the noun and the name) on the form; the review keeps its own. It is
  // for an object edited in parts, such as the observability settings inside the project settings.
  title?: ReactNode;
  // newPart: the drawer adds a new part to the stored object (Add a channel to the project settings). A new
  // thing has no version line: the version is the larger object's. The review still names it.
  newPart?: boolean;
  tag?: ReactNode; // drawn after a stored object's name in the title, outside the drawer's name: its group, say
  // sub is a muted line beside the title while the form shows, the sheet's sub: where a new object came from
  // ("From the template Support reply"). A stored object's version line comes first. It is no part of the
  // dialog's name, the review step does not draw it, and a phone has no room for it.
  sub?: ReactNode;
  // suggestedName fills a new object's Name field, which stays editable: a template's name. It is ignored
  // for a stored object and where name fixes the name.
  suggestedName?: string;
  // preview draws the draft beside the form, in the sheet's preview slot: the chart an alert would watch. It
  // is called while the editor draws, so it returns what to draw and calls no hook itself. When it returns
  // nothing (undefined, null, false, '') the sheet is not split; when it throws, or what it returned does,
  // its place says the preview could not be drawn.
  preview?(draft: S): ReactNode;
  // ready says a new object's required fields are filled, so Review and create can run: without it only the
  // Name the editor asks for is required. It is not asked for a stored object, which waits for a change.
  ready?(draft: S, name: string): boolean;
  onClose(): void;
  onSaved(saved: ApiObject): void;
  onDeleted?(): void; // when set, a stored object shows Delete in the More menu
  // reload reads the stored object again, for a Delete the server refused because the object was changed since
  // the editor read it: it answers the object as it is now, or nothing when it only renews what the page shows,
  // and then the editor reads the object itself, as it does with no reload.
  reload?(): Promise<ApiObject | undefined | void> | void;
}

// A change key must say on whose behalf on every write, a dry run too, though a dry run stores nothing:
// a review sends the On behalf of typed so far, or this.
const DRY_RUN_BEHALF = 'Checked from the app';
const BAD_NAME = 'A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.';
const NAME_HINT = 'Lowercase letters, digits, dots, dashes and underscores. It cannot change later.';
export const NO_BEHALF = 'Name the person or issue this change is for: a change key has to.';
// The example id has a word joiner after its hyphen: it draws nothing, and a line never breaks inside "OPS-142"
// (a browser may break after a hyphen, and did in a 380px dialog).
export const BEHALF_HINT = 'The person or issue you make this change for, such as OPS-\u2060142.';
const BEHALF_HEADER = 'X-Bobr-On-Behalf-Of';
// changedText is what the Delete confirm says of an object that was changed since the editor read it, and is at
// version now: what the next press of its button does. The words of the Delete on an object's own page.
const changedText = (noun: string, version: number) =>
  `This ${noun} changed since the page read it, and is at version ${version} now. Delete ${noun} deletes that version.`;
// revertHelp explains "reverted" in the Delete confirm. A deleted object has no page, so no Changes tab:
// the CLI brings it back.
const revertHelp = (kind: string, name: string) =>
  `A revert undoes an object's newest change from the change history. After a delete, bobr revert ${kind} ${name} on the CLI brings it back.`;

// A review is the dry run's answer for one draft: key says which draft and name, so an edit makes it stale.
// names are the objects of the project the save names, of every kind (namesIn, told the editor's kind): the lines
// mix them with ids, values and fields, and only a name is in the text face.
interface Review<S> { key: string; draft: S; lines: string[]; names: ReadonlyMap<string, EntityKind>; notice?: ReactNode; warnings: ApiCheck[] }
interface Note { tone: 'err' | 'muted'; text: string; checks?: ApiCheck[]; more?: string[] }
// shown: the part draws the line under itself (a key-value row), so the field is not marked with it again.
interface FieldError { field: string; message: string; shown?: boolean }

const messageOf = (err: unknown) => (err instanceof ApiError ? err.message : 'Something went wrong.');
// refusal says a 409 conflict that is bobr refusing the change, not someone else's change meanwhile.
const refusal = (message: string) => `bobr refused this change: ${message}`;
// usable is the trimmed text when it can travel in a header, else undefined.
const usable = (s: string) => (s.trim() && !headerProblem(s) ? s.trim() : undefined);
// checkText is a check in words: its message, which names its subject, else its name in words. The name is bobr's
// internal one ("thinking_level", "eval_gate").
const checkText = (c: ApiCheck) => c.message || c.name.replace(/_/g, ' ');
// FOCUSABLE is what the editor puts the focus in when it shows a field's problem.
const FOCUSABLE = 'input:not(:disabled):not([type="hidden"]), select:not(:disabled), textarea:not(:disabled), button:not(:disabled), [tabindex]:not([tabindex="-1"])';
// PENDING is an input that holds text typed but not added (a MultiSelect with allowCustom), or a row the
// draft does not hold (a KeyValueRows row with a key used twice): data-pending is what to do about it, the
// line it shows under itself. With data-pending-shown that line is drawn by the part itself already.
const PENDING = '[data-pending]:not(:disabled)';

// attempt runs one of the form's functions on a draft it may not expect (a stored spec the form does not
// expect, one the CLI wrote): when it throws, the editor goes on with fallback, so the dry run, not the
// form, says what is wrong.
function attempt<T>(run: () => T, fallback: T): T {
  try {
    return run();
  } catch {
    return fallback;
  }
}

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
// breakable is a name for the sheet's title, with a place to break a line after each dot, dash and slash: a long
// name wraps between its parts on a phone, never inside one. The text is the name, unchanged.
const breakable = (name: string): ReactNode => name.split(/(?<=[./-])(?=.)/).map((part, i) => (
  // Keyed by place: the parts of a name are never reordered.
  <Fragment key={i}>{i > 0 && <wbr />}{part}</Fragment>
));

// isChangeKey says the signed-in principal is a change key (role change, not a signed-in person): every
// write it makes, a dry run too, must say on whose behalf. A person who leaves it out acts for themselves.
export const isChangeKey = (me: Principal | undefined): boolean => me?.role === 'change' && me.kind !== 'user';

// asksBehalf says the server refused a write for want of X-Bobr-On-Behalf-Of.
export const asksBehalf = (err: unknown): boolean => err instanceof ApiError && err.message.includes(BEHALF_HEADER);

// BehalfField is the editor's On behalf of field, for a write outside the editor too (useBehalf).
export function BehalfField({ value, onChange, required, error, inputRef }: {
  value: string;
  onChange(value: string): void;
  required?: boolean;
  error?: string;
  inputRef?: Ref<HTMLInputElement>;
}): ReactElement {
  return (
    <Field label="On behalf of" hint={BEHALF_HINT} error={error}>
      <input ref={inputRef} className="input" value={value} autoComplete="off" aria-required={required || undefined} onChange={(e) => onChange(e.target.value)} />
    </Field>
  );
}

// Behalf is the On behalf of of a write outside the editor: a prompt's Bind, an alert's Mute.
export interface Behalf {
  needed: boolean; // a change key, or the server asked for it: the field shows and must be filled
  field: ReactNode; // the field while needed, else null
  value?: string; // what a write sends as onBehalfOf
  dry?: string; // what a dry run sends: the server asks a change key on a dry run too, which stores nothing
  check(): boolean; // false, with the problem under the field and the focus in it, when the write cannot go yet
  failed(err: unknown): boolean; // true when err is about it: the field shows, marked, and takes the focus
}

// useBehalf holds the On behalf of of one write outside the editor, on the editor's rule: shown for a
// change key or once the server asks, with the editor's label, hint and problem.
export function useBehalf(): Behalf {
  const changeKey = isChangeKey(useOptionalSession()?.principal);
  const [value, setValue] = useState('');
  const [asked, setAsked] = useState(false);
  const [error, setError] = useState<string>();
  const [focus, setFocus] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const needed = changeKey || asked;
  // A field the server just asked for is drawn in the next render: the focus goes to it then, in the
  // commit that draws it.
  useLayoutEffect(() => {
    if (focus) input.current?.focus();
  }, [focus]);
  return {
    needed,
    field: needed ? (
      <BehalfField value={value} required error={error} inputRef={input}
        onChange={(v) => {
          setValue(v);
          setError(undefined);
        }} />
    ) : null,
    value: value.trim() || undefined,
    dry: needed ? DRY_RUN_BEHALF : undefined,
    check() {
      const p = needed && !value.trim() ? NO_BEHALF : headerProblem(value);
      setError(p);
      if (p) setFocus((n) => n + 1);
      return !p;
    },
    failed(err) {
      if (!asksBehalf(err)) return false;
      setAsked(true);
      // An empty field gets the editor's problem; a value the server refused, the server's word.
      setError(value.trim() ? (err as ApiError).message : NO_BEHALF);
      setFocus((n) => n + 1);
      return true;
    },
  };
}

// cannotDraw stands in place of a part of the form (the form, its summary, the review's extra) that cannot
// draw the stored spec, with the error that stopped it.
const cannotDraw = (noun: string, error: string) =>
  `This form cannot show the stored ${noun} as it is (${error}). Press Review changes to let bobr say what is wrong, or copy it as JSON from the More menu.`;
// PREVIEW_FAILED stands in the preview's place when it cannot be drawn: the form beside it is whole.
const PREVIEW_FAILED = 'The preview could not be drawn.';
// nothing says a part drew nothing: what React draws as no element at all.
const nothing = (node: ReactNode) => node === undefined || node === null || node === false || node === true || node === '';

// FormBoundary catches a part of the form that cannot draw the draft (a spec of a shape the form does not
// expect, written by the CLI), so the drawer and the page stay and the draft is kept: it says so in that
// part's place, or fallback when the part has words of its own for it. A new draft (reset) draws the part
// again. onFail hears of each failure.
interface BoundaryProps { reset: string; noun: string; children: ReactNode; fallback?: ReactNode; onFail?(): void }
class FormBoundary extends Component<BoundaryProps, { failed: string | null; reset: string }> {
  constructor(props: BoundaryProps) {
    super(props);
    this.state = { failed: null, reset: props.reset };
  }

  static getDerivedStateFromProps(props: BoundaryProps, state: { reset: string }) {
    return props.reset === state.reset ? null : { failed: null, reset: props.reset };
  }

  static getDerivedStateFromError(err: unknown) {
    return { failed: err instanceof Error ? err.message : String(err) };
  }

  componentDidCatch() {
    this.props.onFail?.();
  }

  render() {
    if (this.state.failed === null) return this.props.children;
    return this.props.fallback ?? <p className="oe-note err">{cannotDraw(this.props.noun, this.state.failed)}</p>;
  }
}

// Draw calls a part of the form inside FormBoundary, so an error in the function itself is caught too.
function Draw({ form }: { form(): ReactNode }) {
  return <>{form()}</>;
}

// scrollBox is the box that scrolls around el: the nearest one, el included, whose overflow-y scrolls. The
// sheet scrolls its own body, so the editor asks instead of assuming. Where no box says it scrolls (a test,
// which loads no stylesheet) it is el.
export function scrollBox(el: HTMLElement | null): HTMLElement | null {
  for (let at = el; at; at = at.parentElement) {
    const o = getComputedStyle(at).overflowY;
    if (o === 'auto' || o === 'scroll') return at;
  }
  return el;
}

// EditorPlace holds a stored object's place while a form reads it, or says why it could not be read: the sheet
// the editor opens on, under the title the editor gives the object once it is there, so nothing moves when the
// object arrives. A form that reads its object itself draws this until it has it, in place of a frame of its own.
// error is what the read answered; onRetry reads again.
export function EditorPlace({ noun, name, error, onRetry, onClose }: {
  noun: string; name: string; error?: unknown; onRetry?(): void; onClose(): void;
}): ReactElement {
  return (
    <Sheet initialFocus="title" className="oe oe-sheet" cancelLabel="Close" onClose={onClose}
      title={<span className="oe-title"><span className="oe-kind">{noun}</span> <span className="oe-name">{breakable(name)}</span></span>}>
      <div className="oe-scroll">
        {error !== undefined && error !== null
          ? <ErrorState error={error} onRetry={onRetry} />
          : <p className="oe-wait" role="status">Loading the {noun}</p>}
      </div>
    </Sheet>
  );
}

export function ObjectEditor<S extends object>(p: ObjectEditorProps<S>): ReactElement {
  const { kind, noun } = p;
  const session = useSession();
  const me = session.principal;
  const role = editRole(kind);
  const editable = can(session, role);
  // A change key (not a signed-in person) must name who each write is for.
  const changeKey = isChangeKey(me);
  // base is the stored object the draft is based on: the one the drawer opened, or the latest one loaded
  // after a version conflict.
  const [base, setBase] = useState<ApiObject | undefined>(p.object);
  const stored = base ? (base.spec as unknown as S) : undefined;
  const isNew = !base;
  const askName = isNew && p.name === undefined;
  const suggested = askName ? p.suggestedName ?? '' : '';
  const version = base?.version ?? 0;

  const [start, setStart] = useState<S>(() => stored ?? p.initial);
  const [draft, setDraft] = useState<S>(start);
  const [name, setName] = useState(base?.name ?? p.name ?? p.suggestedName ?? '');
  const [formKey, setFormKey] = useState(0);
  const [step, setStep] = useState<'form' | 'review'>('form');
  const [review, setReview] = useState<Review<S> | null>(null);
  const [note, setNote] = useState<Note | null>(null);
  const [fieldErrors, setFieldErrors] = useState<FieldError[]>([]);
  // conflict is the server's message for a 409 conflict on a stored object: a version clash, unless Load the
  // latest version reads the same version (then bobr refused the change itself).
  const [conflict, setConflict] = useState<string | null>(null);
  // gone: someone deleted the stored object since the drawer opened; the draft can create it again.
  const [gone, setGone] = useState(false);
  const [reason, setReason] = useState('');
  const [behalf, setBehalf] = useState('');
  const [serverAsked, setServerAsked] = useState(false);
  const [behalfOpen, setBehalfOpen] = useState(false);
  const [errors, setErrors] = useState<{ reason?: string; behalf?: string }>({});
  const [busy, setBusy] = useState<'review' | 'save' | 'load' | null>(null);
  const [confirm, setConfirm] = useState<'close' | 'delete' | 'leave' | null>(null);
  const [away, setAway] = useState<string>();
  const [deleting, setDeleting] = useState<{ busy: boolean; error?: string }>({ busy: false });
  // changedTo is the version the object was at when a refused Delete read it again. The draft stays on the
  // version it was written on, so the form's own save still says the object changed; only Delete names this one.
  const [changedTo, setChangedTo] = useState(0);
  // focusNext is the footer button that takes the focus once the next render draws it, after an answer
  // that removed or turned off the one that had it. When that button is off itself (Review changes with
  // nothing left to review) or not drawn, the sheet's title takes it: the focus never falls to the page
  // behind the sheet.
  const [focusNext, setFocusNext] = useState<string | null>(null);
  // broken: the form could not draw the stored spec, so nothing in it can change: the review still runs, for
  // bobr to say what is wrong.
  const [broken, setBroken] = useState(false);

  const uid = useId();
  const nameId = `${uid}-name`;
  const titleId = `${uid}-title`;
  const waitId = `${uid}-wait`;
  const scroll = useRef<HTMLDivElement>(null);
  const fields = useRef<HTMLFieldSetElement>(null);
  const reasonRef = useRef<HTMLInputElement>(null);
  // The filled button of a step is drawn by the sheet, in its bar: found from the dialog, not from the footer.
  const inSheet = (selector: string) => scroll.current?.closest('[role="dialog"]')?.querySelector<HTMLElement>(selector) ?? null;
  const body = () => scrollBox(scroll.current);
  const formTop = useRef(0);
  const cameBack = useRef(false);
  // closing: Discard, Save or Delete closes the editor, so no address it goes to asks again. pass: the one
  // address "Leave the page" lets through. writing: a save or a delete is on its way.
  const closing = useRef(false);
  const pass = useRef<string | null>(null);
  const writing = useRef(false);
  // refused: the messages of 409 conflicts Load the latest version found to be refusals, not version
  // clashes. The same message again is a refusal at once; a version clash says other words.
  const refused = useRef(new Set<string>());
  const holds = useRef(new Map<string, Problem>());
  // holding: each problem the parts of the form hold (useFormProblem), as text, so a new or changed one
  // draws the editor again. typed: a field holds input the draft does not, text typed but not added
  // (data-pending). brought: what the parts held when the person first typed in the form, problems the
  // stored object brought with it (a judge that names a model that cannot grade holds its review from the
  // start), which are not their input; null until then. It is a ref: a render on the input event would put
  // a controlled select back to its old value before its change event comes.
  const [holding, setHolding] = useState<string[]>([]);
  const [typed, setTyped] = useState(false);
  const brought = useRef<string[] | null>(null);
  const heldNow = () => [...holds.current.values()].map((q) => JSON.stringify(q));
  const hold = useCallback((id: string, problem: Problem | undefined) => {
    if (problem === undefined) holds.current.delete(id);
    else holds.current.set(id, problem);
    setHolding([...holds.current.values()].map((q) => JSON.stringify(q)));
  }, []);
  // heldInput: a part holds a problem that came after the person typed, so it is their input.
  const heldInput = (list: string[]) => brought.current !== null && list.some((q) => !brought.current!.includes(q));

  const key = useMemo(() => `${specKey(draft)}\n${name}`, [draft, name]);
  const startKey = useMemo(() => specKey(start), [start]);
  const dirty = specKey(draft) !== startKey || (askName && name !== suggested);
  // unsaved is what closing or leaving would lose: a changed draft, or input the editor will not review yet.
  const unsaved = dirty || typed || heldInput(holding);
  const fresh = review !== null && review.key === key;
  // now is the draft and name as they are, for an answer that comes back after the person edited on.
  const now = useRef(key);
  now.current = key;
  const needsBehalf = changeKey || serverAsked;
  // A stored object someone deleted meanwhile (gone) has nothing left to delete.
  const canDelete = !!p.onDeleted && !!base && editable && !gone;
  const locked = !editable || busy !== null;
  // canReview is what the form's filled button waits for: a new object's required fields (its name, and what
  // the form's ready names), a stored object's first change. A stored object that came with a problem can be
  // reviewed at once: the press says the problem and goes to its field.
  const named = !askName || name.trim() !== '';
  const brokenAsStored = () => {
    const q = attempt(() => p.problem?.(draft, name, stored), undefined);
    return holding.length > 0 || (q !== undefined && (!Array.isArray(q) || q.length > 0));
  };
  const canReview = isNew
    ? named && attempt(() => p.ready?.(draft, name) ?? true, true)
    : unsaved || broken || brokenAsStored();

  // Entering the review puts the focus on the note, with the review read from the top; going back
  // puts the form where it was and the focus on Review changes.
  useEffect(() => {
    if (step === 'review') {
      body()?.scrollTo?.({ top: 0 });
      reasonRef.current?.focus({ preventScroll: true });
    } else if (cameBack.current) {
      body()?.scrollTo?.({ top: formTop.current });
      inSheet('.oe-go')?.focus();
    }
    cameBack.current = false;
  }, [step]);

  // Text typed but not added lives in its field, not in the draft, so the fields are watched for it.
  useEffect(() => {
    const root = fields.current;
    if (!root) return;
    const read = () => setTyped(root.querySelector(PENDING) !== null);
    read();
    const watch = new MutationObserver(read);
    watch.observe(root, { subtree: true, childList: true, attributes: true, attributeFilter: ['data-pending', 'disabled'] });
    return () => {
      watch.disconnect();
      setTyped(false);
    };
  }, []);

  useEffect(() => {
    if (!focusNext) return;
    const next = inSheet(focusNext);
    (next && !next.matches(':disabled') ? next : inSheet('.ph-t'))?.focus();
    setFocusNext(null);
  }, [focusNext]);

  // A problem about one field: the field is marked (ctx.errorFor), scrolled to and focused: the text not
  // added in it if there is some, else its first input.
  useLayoutEffect(() => {
    const first = fieldErrors[0];
    if (!first) return;
    const at = first.field === 'name'
      ? scroll.current?.querySelector<HTMLElement>('.oe-name')
      : [...(fields.current?.querySelectorAll<HTMLElement>('[data-field]') ?? [])].find((el) => el.dataset.field === first.field);
    if (!at) return;
    // Only the body scrolls, to put the field's middle at its middle as far as it can go. scrollIntoView would
    // scroll every box around the field too: the drawer's own box, which is meant not to scroll (a field near the
    // end slid the header out of view and left a blank band under the footer), and the page behind.
    const box = body();
    if (box) {
      const [a, b] = [at.getBoundingClientRect(), box.getBoundingClientRect()];
      box.scrollTop += a.top - b.top - Math.max(0, (b.height - a.height) / 2);
    }
    const typed = at.querySelector<HTMLElement>(PENDING);
    (typed ?? (at.matches(FOCUSABLE) ? at : at.querySelector<HTMLElement>(FOCUSABLE)))?.focus({ preventScroll: true });
  }, [fieldErrors]);

  // Leaving the page with unsaved changes (input held back from the review counts too) asks first: a reload
  // or a closed tab through the browser's own question, a link, the sidebar or Back through the router's
  // guard, which puts the address back and lets this ask. "Leave the page" lets that one address through:
  // an editor the next page still draws (the same screen, another filter) asks again. While a save or a
  // delete is on its way the address stays, with no question: its answer must land where the person sees
  // it. Discard, Save and Delete close the editor, so the address they change is never asked about.
  useEffect(() => {
    if (!unsaved || !editable) return;
    const lift = guardNavigation((to) => {
      if (closing.current) return false;
      if (pass.current === to) {
        pass.current = null;
        return false;
      }
      if (writing.current) return true;
      setAway(to);
      setConfirm('leave');
      return true;
    });
    const onUnload = (e: BeforeUnloadEvent) => {
      if (closing.current) return;
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', onUnload);
    return () => {
      lift();
      window.removeEventListener('beforeunload', onUnload);
    };
  }, [unsaved, editable]);

  // set takes the next draft. A form cannot change while a check runs (the fieldset is disabled then), but
  // a draft that changes anyway, from an effect of the form, drops that check's answer.
  const set = (next: S) => {
    if (!editable) return;
    setDraft(next);
    setNote(null);
    setFieldErrors([]);
  };

  // showProblem shows the form's problems: the first in the footer with how many more, the ones with no
  // field in a list under it, and a mark on every field named, with the focus in the first.
  const showProblem = (problems: Problems) => {
    const list = Array.isArray(problems) ? problems : [problems];
    if (!list.length) return;
    const text = (q: Problem) => (typeof q === 'string' ? q : q.message);
    const n = list.length - 1;
    setNote({
      tone: 'err',
      text: n ? `${text(list[0])} ${n} more ${n === 1 ? 'problem' : 'problems'} to fix.` : text(list[0]),
      more: list.slice(1).filter((q): q is string => typeof q === 'string'),
    });
    setFieldErrors(list.filter((q): q is FieldError => typeof q !== 'string'));
  };

  // deleted: the stored object is gone (a 404 to its review, its save or Load the latest version). The
  // draft stays, and Create it again makes it a new object of the same name.
  const deleted = () => {
    setGone(true);
    setConflict(null);
    setFocusNext('.oe-again');
    setNote({ tone: 'err', text: `Someone deleted this ${noun} since you opened it. Your changes are still here: create it again from them, or cancel.` });
  };

  function failed(err: unknown) {
    if (err instanceof ApiError && err.status === 404 && base) {
      deleted();
      return;
    }
    if (err instanceof ApiError && err.status === 409 && err.code === 'check_failed') {
      setNote({ tone: 'err', text: err.message, checks: err.checks?.filter((c) => !c.ok) });
      return;
    }
    if (err instanceof ApiError && err.status === 409 && err.code === 'conflict') {
      if (isNew) {
        // A new object's conflict is a name in use, which the server's message says.
        showProblem(askName ? { field: 'name', message: err.message } : err.message);
      } else if (refused.current.has(err.message)) {
        setNote({ tone: 'err', text: refusal(err.message) });
      } else {
        setConflict(err.message);
        // Save turns off, so the focus goes to what to do next.
        setFocusNext('.oe-load');
        setNote({
          tone: 'err',
          text: `Someone changed this ${noun} since you opened it (${err.message}). Load the latest version: your changes stay, on top of it.`,
        });
      }
      return;
    }
    if (err instanceof ApiError && err.message.includes(BEHALF_HEADER)) setServerAsked(true);
    setNote({ tone: 'err', text: messageOf(err) });
  }

  // typedNotAdded is a problem for each multi-value field that holds text typed but not added, about the
  // field it sits in, so no form has to check its own: saving would drop the text without a word.
  const typedNotAdded = (): (string | FieldError)[] => [...(fields.current?.querySelectorAll<HTMLElement>(PENDING) ?? [])].map((el) => {
    const field = el.closest<HTMLElement>('[data-field]')?.dataset.field;
    const message = el.dataset.pending!;
    return field ? { field, message, shown: el.dataset.pendingShown !== undefined } : message;
  });

  async function runReview() {
    if (busy !== null || !editable || conflict !== null || gone || !canReview) return;
    setNote(null);
    setFieldErrors([]);
    const mine = attempt(() => p.problem?.(draft, name, stored), undefined);
    // Every problem at once, the name's first, as it is the first field.
    const own = [
      ...(askName && !NAME.test(name) ? [{ field: 'name', message: BAD_NAME }] : []),
      ...typedNotAdded(), ...holds.current.values(), ...(mine === undefined ? [] : Array.isArray(mine) ? mine : [mine]),
    ];
    if (own.length) {
      showProblem(own);
      return;
    }
    const at = { key, draft };
    formTop.current = body()?.scrollTop ?? 0;
    setBusy('review');
    try {
      const res = await writeObject(kind, name, draft, {
        expectedVersion: version,
        onBehalfOf: usable(behalf) ?? (needsBehalf ? DRY_RUN_BEHALF : undefined),
        dryRun: true,
      });
      if (now.current !== at.key) {
        setNote({ tone: 'muted', text: 'You changed the form while bobr checked it. Review it again.' });
        return;
      }
      if (isNoChange(res)) {
        setReview(null);
        setNote({ tone: 'muted', text: `Nothing to change: this matches the stored ${noun}.` });
        return;
      }
      // The server's spec after the write (its defaults filled in), said as sentences; the form's describe
      // wins when it says something.
      const after = res.change ? res.change.after : res.object.spec;
      const words = attempt(() => p.describe?.(stored, at.draft), undefined);
      const lines = words?.length ? words : attempt(() => asReview(describeChange(kind, stored ?? null, after)), [] as string[]);
      setReview({ key: at.key, draft: at.draft, lines, names: attempt(() => namesIn(stored ?? null, after, kind), new Map<string, EntityKind>()), notice: attempt(() => p.notice?.(stored, at.draft, version), undefined), warnings: res.warnings ?? [] });
      setStep('review');
    } catch (err) {
      failed(err);
    } finally {
      setBusy(null);
    }
  }

  async function save() {
    if (!fresh || busy !== null || conflict !== null || gone || !review) return;
    const e = {
      reason: reason.trim() ? headerProblem(reason) : undefined,
      behalf: needsBehalf && !behalf.trim() ? NO_BEHALF : headerProblem(behalf),
    };
    setErrors(e);
    if (e.reason || e.behalf) return;
    setNote(null);
    setBusy('save');
    writing.current = true;
    let saved: ApiObject;
    try {
      const res = await writeObject(kind, name, review.draft, {
        expectedVersion: version, reason: reason.trim() || undefined, onBehalfOf: behalf.trim() || undefined,
      });
      saved = (res.object ?? base) as ApiObject;
    } catch (err) {
      writing.current = false;
      setBusy(null);
      failed(err);
      return;
    }
    writing.current = false;
    setBusy(null);
    closing.current = true;
    toast({ message: <ChangeLine text={doneText(isNew && kind !== 'settings' ? 'Created' : 'Saved', name)} /> });
    p.onSaved(saved);
  }

  // loadLatest reads the object as it is now and puts the person's edits on top of it. When the latest
  // version already holds them (someone saved the same change), it says so: there is nothing to review.
  async function loadLatest() {
    if (!base || busy !== null) return;
    setBusy('load');
    let latest: ApiObject;
    try {
      latest = await getObject(kind, base.name);
    } catch (err) {
      setBusy(null);
      if (err instanceof ApiError && err.status === 404) deleted();
      else setNote({ tone: 'err', text: `The latest version could not be read: ${messageOf(err)}` });
      return;
    }
    setBusy(null);
    if (latest.version === base.version) {
      // Nobody changed it: the 409 was bobr refusing the change itself (a running experiment's control, say),
      // which the server words as it does a version clash. The draft stays, to change and review again.
      setConflict(null);
      setReview(null);
      setStep('form');
      setFocusNext('.oe-go');
      if (conflict !== null) refused.current.add(conflict);
      setNote({ tone: 'err', text: refusal(conflict ?? '') });
      return;
    }
    const latestSpec = latest.spec as unknown as S;
    const rebased = rebase(start, draft, latestSpec);
    const already = specKey(rebased) === specKey(latestSpec);
    setDraft(rebased);
    setStart(latestSpec);
    setBase(latest);
    setConflict(null);
    setReview(null);
    setStep('form');
    setFormKey((k) => k + 1);
    setBroken(false);
    setFocusNext('.oe-go');
    const by = [latest.updated_at && `changed ${dateShort(latest.updated_at)}`, latest.updated_by && `by ${latest.updated_by}`].filter(Boolean).join(' ');
    const then = already ? 'It already holds your changes: nothing is left to save.' : 'Your changes are on top of it: review them again.';
    setNote({ tone: 'muted', text: `Loaded version ${latest.version}${by ? `, ${by}` : ''}. ${then}` });
  }

  // recreate turns the draft of a deleted object into a new object of the same name, to review and create.
  const recreate = () => {
    setBase(undefined);
    setGone(false);
    setReview(null);
    setStep('form');
    setFocusNext('.oe-go');
    setNote({ tone: 'muted', text: `Your changes are a new ${noun} now. Review them to create it.` });
  };

  async function remove(note: string) {
    if (!base || deleting.busy) return;
    const bad = (note.trim() ? headerProblem(note) : undefined) ?? (needsBehalf && !behalf.trim() ? NO_BEHALF : headerProblem(behalf));
    if (bad) {
      setDeleting({ busy: false, error: bad });
      return;
    }
    setDeleting({ busy: true });
    writing.current = true;
    const version = Math.max(base.version, changedTo);
    try {
      await deleteObject(kind, base.name, { expectedVersion: version, reason: note.trim() || undefined, onBehalfOf: behalf.trim() || undefined });
    } catch (err) {
      if (err instanceof ApiError && err.message.includes(BEHALF_HEADER)) setServerAsked(true);
      // The server answers a change made meanwhile as it answers an object something still uses, a 409 conflict,
      // so the object is read again to tell them apart. Versions only go up: a newer one is a change, and the
      // next press deletes it; the same one is a refusal. A read that fails leaves the server's own answer.
      if (err instanceof ApiError && err.status === 409 && err.code === 'conflict') {
        const name = base.name;
        const now = await Promise.resolve().then(() => p.reload?.()).then((o) => o ?? getObject(kind, name)).catch(() => undefined);
        if (now && now.version > version) {
          writing.current = false;
          setChangedTo(now.version);
          setDeleting({ busy: false, error: changedText(noun, now.version) });
          return;
        }
      }
      writing.current = false;
      // A refusal (the object is still used) names the users: shown as the server says it.
      setDeleting({ busy: false, error: messageOf(err) });
      return;
    }
    writing.current = false;
    setDeleting({ busy: false });
    setConfirm(null);
    closing.current = true;
    toast({ message: <ChangeLine text={doneText('Deleted', base.name)} /> });
    p.onDeleted?.();
  }

  // A save on its way lands whether the drawer is open or not, so closing waits for its answer.
  // Input the draft does not hold is read as it is now, also when it came in a moment ago.
  const requestClose = () => {
    if (busy === 'save' || deleting.busy) return;
    const held = !!fields.current?.querySelector(PENDING) || heldInput(heldNow());
    if ((unsaved || held) && editable) setConfirm('close');
    else p.onClose();
  };

  const back = () => {
    cameBack.current = true;
    setNote(null);
    setStep('form');
  };

  const onEnter = (run: () => void) => (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key !== 'Enter') return;
    e.preventDefault();
    run();
  };

  // copyJson puts the stored spec (a new object's draft) on the clipboard as JSON, for someone who scripts
  // against the API. The JSON is never drawn: the footer says it is copied. Where the browser gives the page no
  // clipboard (plain http) a field nobody sees takes it, as the id chip's (copyByField.ts).
  const copyJson = () => {
    void copyText(JSON.stringify(stored ?? draft, null, 2)).then((ok) => setNote(ok
      ? { tone: 'muted', text: `Copied the ${noun} as JSON.` }
      : { tone: 'err', text: 'The browser did not let bobr copy it.' }));
  };
  const moreItems: MoreItem[] = [
    { key: 'copy', label: 'Copy as JSON', hint: 'A read-only copy, for the API', icon: 'copy' as const, run: copyJson },
    ...(canDelete ? [{ key: 'delete', label: `Delete ${noun}`, icon: 'trash' as const, danger: true, run: () => setConfirm('delete') }] : []),
  ];

  const inReview = step === 'review' && review !== null;
  // which is the object in words: its noun, then its name ("Budget team-a"), or for settings, which are
  // named for what they set, that and the word settings ("Project settings").
  const which = kind === 'settings' ? <>{isNew ? `New ${name} settings` : `${cap(name)} settings`}</>
    : <>{isNew ? `New ${noun}` : cap(noun)} <span className="oe-name">{name}</span></>;
  // doneText is what the toast says after a write, with the article as every toast names its object: "Created
  // the budget `team-a`.", "Saved the project settings."
  // A save of one part of the object names the part (savedNoun).
  const doneText = (verb: 'Created' | 'Saved' | 'Deleted', of: string) => {
    const what = verb === 'Saved' && p.savedNoun ? p.savedNoun : noun;
    return kind === 'settings' ? `${verb} the ${of} settings.` : `${verb} the ${what} \`${of}\`.`;
  };
  // A version 0 object was never written (the server reads settings that way before their first write).
  const stamped = base && base.version > 0 ? base : undefined;
  // The review of a new object reviews the object ("Review the alert"): nothing of it changes yet. A stored one's
  // reviews its changes.
  const reviewTitle = !isNew ? 'Review changes' : kind === 'settings' ? `Review the ${name} settings` : `Review the ${noun}`;
  const title = inReview ? <span id={titleId} className="oe-title">{reviewTitle}</span> : (
    <span id={titleId} className="oe-title">
      {p.title !== undefined ? p.title : base ? (
        <>
          <span className="oe-kind">{noun}</span> <span className="oe-name">{breakable(base.name)}</span>
        </>
      ) : (
        <>
          New {noun}
          {p.name !== undefined && <> <span className="oe-name">{p.name}</span></>}
        </>
      )}
    </span>
  );
  // A tag sits beside the name, outside the element that names the drawer.
  const titled = !inReview && base && p.tag ? <span className="oe-title">{title}{p.tag}</span> : title;

  // The footer's line: what went wrong or what the server said, else what the bar's buttons cannot say. Where
  // the draft stands (nothing changed yet, a check on its way) is the filled button's own state and words.
  // waits is what the form's filled button waits for while it is off. A new object waits for a required field,
  // which a person cannot see from a grey button: waiting says which in the footer, in the form's own words
  // when its problem names the field, so it is read without a pointer to hover. A stored object waits for a
  // change, which needs no sentence.
  const waits = canReview ? undefined : !isNew ? 'Nothing changed yet.' : named ? 'Fill in the required fields first.' : 'Give it a name first.';
  const missing = (): string | undefined => {
    const q = attempt(() => p.problem?.(draft, name, stored), undefined);
    const first = Array.isArray(q) ? q[0] : q;
    return first === undefined ? undefined : typeof first === 'string' ? first : first.message;
  };
  const waiting = editable && isNew && !canReview && !inReview && !gone && conflict === null ? (named ? missing() ?? waits : waits) : undefined;
  let status = '';
  if (!editable) status = `You can read this ${noun}. Changing it needs the ${role} role.`;
  else if (inReview && !fresh) status = 'Changed since your review. Go back and review it again to save.';
  else if (!inReview && busy !== 'review' && review && !fresh) status = 'Changed since your review. Review it again to save.';
  const statusView = note ? (
    <div className={`oe-status ${note.tone}`} role={note.tone === 'err' ? 'alert' : 'status'}>
      <span>{note.text}</span>
      {note.checks && note.checks.length > 0 && <ul className="oe-checks">{note.checks.map((c, i) => <li key={i}>{checkText(c)}</li>)}</ul>}
      {note.more && note.more.length > 0 && <ul className="oe-checks">{note.more.map((m, i) => <li key={i}>{m}</li>)}</ul>}
    </div>
  ) : <span id={waiting && !status ? waitId : undefined} className="oe-status">{status || waiting}</span>;

  const behalfField = <BehalfField value={behalf} onChange={setBehalf} required={needsBehalf} error={errors.behalf} />;
  const ctxError = (f: string) => fieldErrors.find((e) => e.field === f && !e.shown)?.message;
  // The Name field's help, which a line of the caller's own takes the place of beside the field, and what is wrong with it.
  const nameHelp = p.nameHint ?? NAME_HINT;
  const rowHint = !nothing(p.nameRowHint);
  const nameError = ctxError('name');
  const ctx: FormContext<S> = {
    isNew, stored, name, readOnly: !editable,
    errorFor: ctxError,
  };

  // The step's one filled button, which the sheet draws in its bar beside Cancel.
  let primary: ReactNode;
  if (inReview) {
    primary = (
      <Button variant="primary" disabled={!fresh || conflict !== null || gone} aria-disabled={busy !== null || undefined}
        onClick={() => void save()}>
        {busy === 'save' ? 'Saving' : <>{isNew ? 'Create' : 'Save'} <SheetExtra>{noun}</SheetExtra></>}
      </Button>
    );
  } else if (!editable) {
    primary = undefined;
  } else if (gone) {
    primary = <Button variant="primary" className="oe-again" onClick={recreate}>Create it again</Button>;
  } else if (conflict !== null) {
    primary = (
      <Button variant="primary" className="oe-load" aria-disabled={busy !== null || undefined} onClick={() => void loadLatest()}>
        {busy === 'load' ? 'Loading' : 'Load the latest version'}
      </Button>
    );
  } else {
    // Off until there is something to review; its title says what it waits for, and for a new object the
    // footer says it in words (waiting, above), which the button is described by.
    primary = (
      <Button variant="primary" className="oe-go" disabled={!canReview} title={waits} aria-disabled={busy !== null || undefined}
        aria-describedby={waiting ? waitId : undefined} onClick={() => void runReview()}>
        {busy === 'review' ? 'Checking' : <>Review <SheetExtra>{isNew ? 'and create' : 'changes'}</SheetExtra></>}
      </Button>
    );
  }

  // The footer: what went wrong or what the server said, always in view, then the review's other ways on after
  // an answer that turned Save off. It is in the page from the start and hidden while it has nothing to say.
  const quiet = !note && status === '' && !waiting && !(inReview && (conflict !== null || gone));
  const footer = (
    <div className="oe-foot" hidden={quiet}>
      {statusView}
      {inReview && conflict !== null && (
        <Button className="oe-load" aria-disabled={busy !== null || undefined} onClick={() => void loadLatest()}>
          {busy === 'load' ? 'Loading' : 'Load the latest version'}
        </Button>
      )}
      {inReview && gone && <Button className="oe-again" onClick={recreate}>Create it again</Button>}
    </div>
  );

  // The stored version, said beside the title while the form shows. A part of a larger object (title set: a
  // channel of the project settings) says whose version it is; a new part, a new thing, shows none.
  const versionLine = !inReview && stamped && !p.newPart ? (
    <span className="oe-meta">
      {p.title !== undefined ? <>{which}, version {stamped.version}</> : <>Version {stamped.version}</>}
      {stamped.updated_at && <>, changed {dateShort(stamped.updated_at)}</>}
      {stamped.updated_by && <> by {stamped.updated_by}</>}
    </span>
  ) : undefined;
  // The caller's own line follows it: where a new object came from.
  const subLine = !inReview && !nothing(p.sub) ? <span className="oe-sub">{p.sub}</span> : undefined;
  const sub = versionLine && subLine ? <>{versionLine} {subLine}</> : versionLine ?? subLine;

  // The preview of the draft. Its function is called here, so one that returns nothing leaves the sheet whole,
  // and one that throws gets its own short line; what it returns is drawn inside a boundary with the same line.
  let preview: ReactNode;
  if (p.preview) {
    const failed = <p className="oe-note muted">{PREVIEW_FAILED}</p>;
    let drawn: ReactNode = failed;
    try {
      drawn = p.preview(draft);
    } catch {
      preview = failed;
    }
    if (preview === undefined && !nothing(drawn)) preview = <FormBoundary reset={key} noun={noun} fallback={failed}>{drawn}</FormBoundary>;
  }

  return (
    <Sheet initialFocus={base ? 'title' : 'field'} title={titled} sub={sub} onClose={requestClose}
      cancelLabel={inReview ? 'Back' : editable ? 'Cancel' : 'Close'} onCancel={inReview ? back : undefined}
      more={inReview ? undefined : <MoreMenu items={moreItems} />} primary={primary} footer={footer} size={p.wide ? 'wide' : 'md'}
      className="oe oe-sheet" aria-labelledby={titleId} preview={preview}>
      <div ref={scroll} className="oe-scroll">
        {/* The form stays drawn under the review, so going back finds it as it was. */}
        <div className="oe-form" hidden={inReview}>
          {/* The draft in words, in the fields' column. */}
          {p.summary && (
            <div className="oe-sum">
              <FormBoundary reset={key} noun={noun}>
                <Draw form={() => p.summary!(draft)} />
              </FormBoundary>
            </div>
          )}
          {/* Name is a row of the sheet's grid like the form's own sections, laid out as a settings field is: the
              label and one line of help at the left, on the field's line, and the field at the right with what is
              wrong with it (object-editor.css). */}
          {askName && (
            <div className="fsec oe-name-sec">
              <Field layout="left" label="Name" control={nameId} hint={rowHint ? p.nameRowHint : nameHelp} error={nameError} className="oe-name">
                {/* While a check runs the field takes no key, and keeps its look: readonly is how a field that
                    only shows a value is drawn (form.css), which this one is not for the half second. */}
                <input className="input mono" id={nameId} value={name} autoComplete="off" spellCheck={false} readOnly={!editable}
                  aria-describedby={[`${nameId}-what`, rowHint && `${nameId}-help`, nameError && `${nameId}-err`].filter(Boolean).join(' ')}
                  aria-invalid={nameError ? true : undefined}
                  onChange={(e) => {
                    if (locked) return;
                    setName(e.target.value);
                    setNote(null);
                    setFieldErrors([]);
                  }}
                  onKeyDown={onEnter(() => void runReview())} />
                {rowHint && <div className="field-hint" id={`${nameId}-help`}>{nameHelp}</div>}
              </Field>
            </div>
          )}
          <fieldset ref={fields} className="oe-fields" disabled={locked} onInput={() => { brought.current ??= heldNow(); }}>
            <Holds.Provider value={hold}>
              <FormBoundary key={formKey} reset={key} noun={noun} onFail={() => setBroken(true)}>
                <Draw form={() => p.children(draft, set, ctx)} />
              </FormBoundary>
            </Holds.Provider>
          </fieldset>
        </div>
        {inReview && (
          <div className="oe-review">
            <p className="oe-meta oe-which">
              {which}{stamped && `, version ${stamped.version}`}
            </p>
            {review.notice && <div className="oe-notice">{review.notice}</div>}
            {/* Two rows of the sheet's grid: what the save does, then the note it is saved with. */}
            <div className="fsec oe-rsec">
              <div className="fsec-h"><h3 className="oe-h">{isNew ? 'What it creates' : 'What changes'}</h3></div>
              <p className="fsec-d oe-dry">
                <Icon name="check" size={14} />
                bobr checked this with a dry run. Nothing is saved yet.
              </p>
              <div className="fsec-body">
                <ul className="oe-lines">
                  {(review.lines.length ? review.lines : ['Nothing in its settings changes.']).map((l, i) => <li key={i}><ChangeLine text={l} names={review.names} links={false} /></li>)}
                </ul>
                {p.extra && (
                  <div className="oe-extra">
                    <FormBoundary reset={review.key} noun={noun}>
                      <Draw form={() => p.extra!(stored, review.draft)} />
                    </FormBoundary>
                  </div>
                )}
                {review.warnings.length > 0 && (
                  <div className="oe-warn" role="status">
                    <b>bobr warns, but would save:</b>
                    <ul>{review.warnings.map((w, i) => <li key={i}>{checkText(w)}</li>)}</ul>
                  </div>
                )}
              </div>
            </div>
            <div className="fsec oe-rsec">
              <div className="fsec-h"><h3 aria-hidden="true">Note</h3></div>
              <div className="fsec-body">
                <NoteField value={reason} error={errors.reason} inputRef={reasonRef} onEnter={() => void save()}
                  onChange={(v) => {
                    setReason(v);
                    setErrors((e) => ({ ...e, reason: undefined }));
                  }} />
                {needsBehalf || behalfOpen ? behalfField : (
                  <Button size="sm" variant="ghost" icon="plus" className="oe-add" onClick={() => setBehalfOpen(true)}>Add who this change is for</Button>
                )}
              </div>
            </div>
          </div>
        )}
      </div>
      {confirm === 'close' && (
        <ConfirmDialog title="Discard your changes?" confirmLabel="Discard changes" onClose={() => setConfirm(null)}
          onConfirm={() => {
            setConfirm(null);
            closing.current = true;
            p.onClose();
          }}>
          <p>Nothing you changed in this {noun} is saved yet.</p>
        </ConfirmDialog>
      )}
      {confirm === 'leave' && (
        <ConfirmDialog title="Leave without saving?" confirmLabel="Leave the page" onClose={() => setConfirm(null)}
          onConfirm={() => {
            setConfirm(null);
            if (!away) return;
            pass.current = away;
            location.replace(away);
          }}>
          <p>Nothing you changed in this {noun} is saved yet. Stay to review and save it.</p>
        </ConfirmDialog>
      )}
      {confirm === 'delete' && base && (
        <ConfirmDialog title={`Delete ${noun} ${base.name}?`} confirmLabel={`Delete ${noun}`} danger note busy={deleting.busy}
          error={deleting.error} below={needsBehalf ? behalfField : undefined} onConfirm={(note) => void remove(note)}
          onClose={() => {
            if (deleting.busy) return;
            setConfirm(null);
            setDeleting({ busy: false });
          }}>
          <p>
            bobr keeps the deleted version in the change history, so it can be <Term help={revertHelp(kind, base.name)}>reverted</Term>. An object that others
            still use is not deleted.
          </p>
        </ConfirmDialog>
      )}
    </Sheet>
  );
}
