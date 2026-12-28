// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > General, #/settings: the project's settings as one form on the page. A section of the project settings
// form (registry/ProjectForm.tsx) is a title and its fields, each a row: the label and a line of help at the left,
// the control at the right (PageForm in registry/SettingLine.tsx). The groups few projects set start folded, each
// with a line that says what is inside and how much of it is set (FOLDED). The header's Save changes is the page's
// one filled button: off until something changed, it checks the change with the server's dry run, says it as
// sentences in a small dialog that takes a note, and saves. Discard stands beside it while something is unsaved, and
// puts back what is stored. The members and what only admins may change are on Members and roles, whose Edit opens
// those two sections in a sheet.
//
// The form keeps a draft. A problem of the form's own names its field and puts the focus there; a change someone
// else saved meanwhile is read again and the person's edits are kept on top of it; leaving with unsaved changes
// asks first. Someone below admin reads the same rows, with every field off. It never shows the settings as JSON:
// the More menu copies them for the API.
import { Component, type ReactNode, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { type ApiCheck, ApiError } from '../../api/client';
import type { ApiObject, SettingsSpec } from '../../api/types';
import { asReview, describeChange, namesIn } from '../../lib/describeChange';
import { dateShort } from '../../lib/format';
import { editRole, headerProblem, isNoChange, rebase, specKey, writeObject } from '../../lib/objects';
import { can, useSession } from '../../session/session';
import { guardNavigation } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { ChangeLine } from '../../ui/ChangeLine';
import { ConfirmDialog, Section } from '../../ui/form';
import { Holds, type Problem } from '../../ui/formContext';
import { Button, ErrorState, landing } from '../../ui/kit';
import { type MoreItem, MoreMenu } from '../../ui/MoreMenu';
import { useBehalf } from '../../ui/ObjectEditor';
import { toast } from '../../ui/Toast';
import { PROJECT_SECTIONS, type ProjectContext, type ProjectSection } from '../registry/ProjectForm';
import type { Registry } from '../registry/registry';
import { PageForm } from '../registry/SettingLine';
import { FoldSection } from '../registry/SettingsForm';
import './settings.css';

// GENERAL_SECTIONS are the sections the page draws, in the order it draws them: every section of the project
// settings but the two the sheet of Members and roles holds (SHEET_SECTIONS in registry/ProjectForm.tsx). They are
// written out, not read from the form's lists: this file and the form's load each other, so the form's lists are
// read only while a page draws.
export const GENERAL_SECTIONS: ProjectSection[] = ['defaults', 'retention', 'webhook', 'tests', 'ab', 'batch', 'catalog', 'prompts', 'cache'];

// FOLDED are the sections that start closed: limits and rules most projects leave as they are. CACHE_KEY is what the
// keys of the cache section, which has no block of its own in the settings, start with.
const FOLDED = new Set<ProjectSection>(['ab', 'batch', 'catalog', 'prompts', 'cache']);
const CACHE_KEY = 'cache_';
const inSection = (s: ProjectSection, field: string) => (s === 'cache' ? field.startsWith(CACHE_KEY) : field.startsWith(`${s}.`));
// setIn is how many fields of a folded section the draft sets. drawn are the keys of its block the section draws,
// when it says them: a key another page writes into the same block (the upstream rules, in the catalog's) is not one
// of its fields.
function setIn(s: ProjectSection, draft: SettingsSpec, drawn?: readonly string[]): number {
  const all = draft as Record<string, unknown>;
  const block = (all[s] ?? {}) as Record<string, unknown>;
  const keys = s === 'cache' ? Object.keys(all).filter((k) => k.startsWith(CACHE_KEY)).map((k) => all[k])
    : Object.keys(block).filter((k) => !drawn || drawn.includes(k)).map((k) => block[k]);
  return keys.filter((v) => v !== undefined && v !== null).length;
}

const READ_ONLY = 'You can read these settings. Changing them needs the admin role.';
const NO_CHANGE = 'Nothing to change: this matches the stored project settings.';
// CHANGED is why a save met a conflict. CONFLICT adds what the page did about it, true once the latest version is read.
const CHANGED = 'Someone changed the project settings since you opened them.';
const CONFLICT = `${CHANGED} Your changes are on top of the latest version: save them again.`;
// PENDING is an input that holds text typed but not added, or a row the draft does not hold: data-pending is
// what to do about it, and with data-pending-shown the part draws that line itself (ui/ObjectEditor.tsx).
const PENDING = '[data-pending]:not(:disabled)';
const FOCUSABLE = 'input:not(:disabled):not([type="hidden"]), select:not(:disabled), textarea:not(:disabled), button:not(:disabled), [tabindex]:not([tabindex="-1"])';

interface Note { tone: 'err' | 'muted'; text: string; more?: string[] }
// shown: the part draws the line under itself, so the field is not marked with it again.
interface FieldError { field: string; message: string; shown?: boolean }
// A review is the dry run's answer for one draft: what a save of it changes, in sentences.
// names are the objects of the project the save names (namesIn: a model, the channels it notifies): only those
// parts of a line are names, in the text face.
interface Review { draft: SettingsSpec; lines: string[]; names: ReturnType<typeof namesIn>; warnings: ApiCheck[] }

const messageOf = (err: unknown) => (err instanceof ApiError ? err.message : 'Something went wrong. Nothing changed.');
// readError is why a read failed, as a sentence: the server's message with its period.
const readError = (err: unknown) => (err instanceof ApiError ? `${err.message.replace(/\.$/, '')}.` : 'Something went wrong.');
const isConflict = (err: unknown) => err instanceof ApiError && err.status === 409 && err.code === 'conflict';
const checkText = (c: ApiCheck) => c.message || c.name.replace(/_/g, ' ');
// refused is a refused write in one line: the server's message, then each check that failed.
function refused(err: unknown): string {
  const checks = err instanceof ApiError && err.code === 'check_failed' ? (err.checks ?? []).filter((c) => !c.ok).map(checkText) : [];
  return [messageOf(err), ...checks].join(' ');
}

// attempt runs one of the form's functions on settings it may not expect (written by the CLI): when it throws,
// the page goes on with fallback, so the dry run, not the form, says what is wrong.
function attempt<T>(run: () => T, fallback: T): T {
  try {
    return run();
  } catch {
    return fallback;
  }
}

// Guard catches a section that cannot draw the stored settings (a value of a shape the form does not expect), so
// the other sections and the page stay: it says so in the section's place. A new draft draws the section again.
class Guard extends Component<{ reset: string; children: ReactNode }, { failed: string | null; reset: string }> {
  state = { failed: null as string | null, reset: this.props.reset };

  static getDerivedStateFromProps(props: { reset: string }, state: { reset: string }) {
    return props.reset === state.reset ? null : { failed: null, reset: props.reset };
  }

  static getDerivedStateFromError(err: unknown) {
    return { failed: err instanceof Error ? err.message : String(err) };
  }

  render() {
    if (this.state.failed === null) return this.props.children;
    return <p className="stg-broken">This section cannot show the stored settings as they are ({this.state.failed}). Copy them as JSON from the More menu to read them.</p>;
  }
}

// Draw calls a section's draw inside its Guard, so an error in the function itself is caught too.
function Draw({ form }: { form(): ReactNode }) {
  return <>{form()}</>;
}

export function GeneralSettings({ r }: { r: Registry }) {
  const session = useSession();
  const admin = can(session, editRole('settings'));
  const me = session.principal?.kind === 'user' ? session.principal.name : undefined;
  // Once the settings were read the form stays, whatever a later read answers: it holds the person's edits, and a
  // read that fails after a save was refused (someone else saved meanwhile) must not drop them. The form says
  // that read failed itself (unread), with the retry.
  const read = useRef(false);
  if (!r.error && !r.loading) read.current = true;
  if (!read.current) {
    return (
      <>
        <SectionHeader tab="settings" />
        {r.error ? <ErrorState error={r.error} onRetry={r.reload} /> : null}
      </>
    );
  }
  return <GeneralForm object={r.settings} admin={admin} me={me} reload={r.reload} unread={r.error} />;
}

// unread is why the last read of the stored settings failed, when it did: the form keeps what it has and says so.
function GeneralForm({ object, admin, me, reload, unread }: { object?: ApiObject; admin: boolean; me?: string; reload(): void; unread?: unknown }) {
  // start is the stored settings the draft is based on, at version seen: the ones the page opened on, the ones a
  // save here answered, or the latest ones read after someone else's save.
  const [start, setStart] = useState<SettingsSpec>(() => (object?.spec ?? {}) as SettingsSpec);
  const [draft, setDraft] = useState<SettingsSpec>(start);
  const [seen, setSeen] = useState(object?.version ?? 0);
  const [stamp, setStamp] = useState(object);
  const [note, setNote] = useState<Note | null>(null);
  const [fieldErrors, setFieldErrors] = useState<FieldError[]>([]);
  const [busy, setBusy] = useState<'check' | 'save' | null>(null);
  const [review, setReview] = useState<Review | null>(null);
  const [saveError, setSaveError] = useState<string>();
  const [away, setAway] = useState<string>();
  const [holding, setHolding] = useState(0);
  const [typed, setTyped] = useState(false);
  // drawn counts the times the fields were drawn anew: Discard draws them again, from what is stored.
  const [drawn, setDrawn] = useState(0);
  const behalf = useBehalf();

  // The stored settings moved on under the form (someone else saved them): the person's edits stay, on top of the
  // latest version. An older answer than the one a save here got is not a newer version, and changes nothing.
  if (object && object.version > seen) {
    const latest = object.spec as SettingsSpec;
    setDraft(rebase(start, draft, latest));
    setStart(latest);
    setSeen(object.version);
    setStamp(object);
    setReview(null);
  }

  const fields = useRef<HTMLFieldSetElement>(null);
  const holds = useRef(new Map<string, Problem>());
  const hold = useCallback((id: string, problem: Problem | undefined) => {
    if (problem === undefined) holds.current.delete(id);
    else holds.current.set(id, problem);
    setHolding(holds.current.size);
  }, []);
  // pass: the one address "Leave the page" lets through. writing: a save is on its way.
  const pass = useRef<string | null>(null);
  const writing = useRef(false);

  // A version 0 object was never written: the server reads the settings that way before their first write.
  const stored = stamp ? start : undefined;
  const key = useMemo(() => specKey(draft), [draft]);
  const dirty = key !== specKey(start);
  const unsaved = dirty || typed;
  const problems = (): Problem[] => GENERAL_SECTIONS.flatMap((s) => attempt(() => PROJECT_SECTIONS[s].problem?.(draft, stored) ?? [], []));
  // Save changes waits for a change. Settings that came with a problem can be checked at once: the press says the
  // problem and goes to its field.
  const canSave = unsaved || holding > 0 || problems().length > 0;

  // Text typed but not added lives in its field, not in the draft, so the fields are watched for it.
  useEffect(() => {
    const root = fields.current;
    if (!root) return;
    const read = () => setTyped(root.querySelector(PENDING) !== null);
    read();
    const watch = new MutationObserver(read);
    watch.observe(root, { subtree: true, childList: true, attributes: true, attributeFilter: ['data-pending', 'disabled'] });
    return () => watch.disconnect();
  }, []);

  // A problem about one field: the field is marked (ctx.errorFor), scrolled to and focused: the text not added in
  // it if there is some, else its first input.
  useLayoutEffect(() => {
    const first = fieldErrors[0];
    if (!first) return;
    const at = [...(fields.current?.querySelectorAll<HTMLElement>('[data-field]') ?? [])].find((el) => el.dataset.field === first.field);
    if (!at) return;
    at.scrollIntoView?.({ block: 'center' });
    // A row's control side: a help mark beside the label takes the focus too, and is not the field.
    const box = at.querySelector<HTMLElement>('.field-c') ?? at;
    (at.querySelector<HTMLElement>(PENDING) ?? (at.matches(FOCUSABLE) ? at : box.querySelector<HTMLElement>(FOCUSABLE)))?.focus({ preventScroll: true });
  }, [fieldErrors]);

  // Leaving the page with unsaved changes asks first: a reload or a closed tab through the browser's own question,
  // a link, the Settings menu or Back through the router's guard, which puts the address back and lets this ask.
  // While a save is on its way the address stays, with no question: its answer must land where the person sees it.
  useEffect(() => {
    if (!unsaved || !admin) return;
    const lift = guardNavigation((to) => {
      if (pass.current === to) {
        pass.current = null;
        return false;
      }
      if (!writing.current) setAway(to);
      return true;
    });
    const onUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', onUnload);
    return () => {
      lift();
      window.removeEventListener('beforeunload', onUnload);
    };
  }, [unsaved, admin]);

  const set = (next: SettingsSpec) => {
    if (!admin) return;
    setDraft(next);
    setNote(null);
    setFieldErrors([]);
  };

  // discard puts back what is stored: the draft, and the fields themselves, so text typed in one and not added
  // goes too, with any problem said about it. It asks nothing: the press is the answer. The button leaves with the
  // changes, so the focus goes to where a lost focus lands, the page's heading.
  const discard = () => {
    if (busy !== null) return;
    landing()?.focus();
    setDraft(start);
    setNote(null);
    setFieldErrors([]);
    setDrawn((n) => n + 1);
  };

  // showProblem shows the form's problems: the first in the line over the form with how many more, the ones with
  // no field in a list under it, and a mark on every field named, with the focus in the first.
  const showProblem = (list: Problem[]) => {
    const text = (q: Problem) => (typeof q === 'string' ? q : q.message);
    const n = list.length - 1;
    setNote({
      tone: 'err',
      text: n ? `${text(list[0])} ${n} more ${n === 1 ? 'problem' : 'problems'} to fix.` : text(list[0]),
      more: list.slice(1).filter((q): q is string => typeof q === 'string'),
    });
    setFieldErrors(list.filter((q): q is FieldError => typeof q !== 'string'));
  };

  // typedNotAdded is a problem for each field that holds text typed but not added: saving would drop it without
  // a word.
  const typedNotAdded = (): Problem[] => [...(fields.current?.querySelectorAll<HTMLElement>(PENDING) ?? [])].map((el) => {
    const field = el.closest<HTMLElement>('[data-field]')?.dataset.field;
    const message = el.dataset.pending!;
    return field ? { field, message, shown: el.dataset.pendingShown !== undefined } : message;
  });

  // check asks the server what a save of the draft changes (a dry run), then opens the review.
  async function check() {
    if (busy !== null || !admin || !canSave) return;
    setNote(null);
    setFieldErrors([]);
    const own = [...typedNotAdded(), ...holds.current.values(), ...problems()];
    if (own.length) {
      showProblem(own);
      return;
    }
    const at = draft;
    setBusy('check');
    try {
      const res = await writeObject('settings', 'project', at, { expectedVersion: seen, onBehalfOf: behalf.dry, dryRun: true });
      if (isNoChange(res)) {
        setNote({ tone: 'muted', text: NO_CHANGE });
        return;
      }
      const after = res.change ? res.change.after : res.object.spec;
      setSaveError(undefined);
      setReview({ draft: at, lines: attempt(() => asReview(describeChange('settings', stored ?? null, after)), [] as string[]), names: attempt(() => namesIn(stored ?? null, after, 'settings'), new Map()), warnings: res.warnings ?? [] });
    } catch (err) {
      if (isConflict(err)) {
        setNote({ tone: 'err', text: CONFLICT });
        reload();
      } else {
        setNote({ tone: 'err', text: refused(err) });
      }
    } finally {
      setBusy(null);
    }
  }

  async function save(reason: string) {
    if (!review || busy !== null) return;
    const bad = reason ? headerProblem(reason) : undefined;
    if (bad) {
      setSaveError(bad);
      return;
    }
    if (!behalf.check()) return;
    setSaveError(undefined);
    setBusy('save');
    writing.current = true;
    try {
      const res = await writeObject('settings', 'project', review.draft, { expectedVersion: seen, reason: reason || undefined, onBehalfOf: behalf.value });
      if (!isNoChange(res)) {
        const saved = res.object as ApiObject;
        setStart(saved.spec as SettingsSpec);
        setDraft(saved.spec as SettingsSpec);
        setSeen(saved.version);
        setStamp(saved);
      }
    } catch (err) {
      if (behalf.failed(err)) return;
      if (isConflict(err)) {
        // The latest version is read again, and the edits go on top of it: the next press checks them against it.
        setReview(null);
        setNote({ tone: 'err', text: CONFLICT });
        reload();
      } else {
        setSaveError(refused(err));
      }
      return;
    } finally {
      writing.current = false;
      setBusy(null);
    }
    setReview(null);
    toast('Saved the project settings.');
    reload();
  }

  const closeReview = () => {
    if (busy === 'save') return;
    setReview(null);
    setSaveError(undefined);
  };

  const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard;
  const copyJson = () => {
    clipboard?.writeText(JSON.stringify(stored ?? draft, null, 2)).then(
      () => toast('Copied the project settings as JSON.'),
      () => toast({ message: 'The settings were not copied: the browser did not let bobr.', tone: 'fail' }),
    );
  };
  const more: MoreItem[] = clipboard?.writeText ? [{ key: 'copy', label: 'Copy as JSON', hint: 'A read-only copy, for the API', icon: 'copy', run: copyJson }] : [];

  const ctx: ProjectContext = {
    isNew: !stamp, stored, name: 'project', readOnly: !admin, admin, me,
    errorFor: (f) => fieldErrors.find((e) => e.field === f && !e.shown)?.message,
  };
  const waits = canSave ? undefined : 'Nothing changed yet.';
  const written = stamp && stamp.version > 0 ? stamp : undefined;
  // The form's own message: what a check or a refused save said. That the edits are on top of the latest version
  // waits for that version to be read.
  const said = note && (
    <div className={note.tone === 'err' ? 'stg-note err' : 'stg-note'} role={note.tone === 'err' ? 'alert' : 'status'}>
      <span>{unread !== undefined && note.text === CONFLICT ? CHANGED : note.text}</span>
      {note.more && note.more.length > 0 && <ul>{note.more.map((m, i) => <li key={i}>{m}</li>)}</ul>}
    </div>
  );
  // When the read of the latest version failed, the line that says so comes first and the form's message under it,
  // so a save refused meanwhile still says why; the two stay in view as one.
  const notes = unread === undefined ? (said ?? (!admin && <p className="stg-note">{READ_ONLY}</p>)) : (
    <div className="stg-notes">
      <div className="stg-note err stale" role="alert">
        <span>The latest version of the project settings did not load: {readError(unread)} {unsaved ? 'Your changes are still here.' : 'The page shows the last version it has.'}</span>
        <Button size="sm" onClick={reload}>Try again</Button>
      </div>
      {said}
    </div>
  );

  return (
    <>
      <SectionHeader
        tab="settings"
        actions={admin && (
          <>
            {more.length > 0 && <MoreMenu items={more} />}
            {unsaved && <Button aria-disabled={busy !== null || undefined} onClick={discard}>Discard</Button>}
            <Button variant="primary" disabled={!canSave} title={waits} aria-disabled={busy !== null || undefined} onClick={() => void check()}>
              {busy === 'check' ? 'Checking' : 'Save changes'}
            </Button>
          </>
        )}
      />
      <div className="scroll">
        <div className="content">
          {notes}
          <fieldset ref={fields} className="stg-form pf" aria-label="Project settings" disabled={!admin || busy !== null}>
            <Holds.Provider value={hold}>
              <PageForm.Provider value={true}>
                {GENERAL_SECTIONS.map((s) => {
                  const { title, hint, draw, keys } = PROJECT_SECTIONS[s];
                  // Discard draws the fields anew, not the section: a fold a person opened stays open.
                  const body = <Guard key={drawn} reset={key}><Draw form={() => draw(draft, set, ctx)} /></Guard>;
                  return FOLDED.has(s)
                    ? <FoldSection key={s} title={title} hint={hint} held={setIn(s, draft, keys)} wrong={fieldErrors.some((e) => inSection(s, e.field))}>{body}</FoldSection>
                    : <Section key={s} title={title} hint={hint}>{body}</Section>;
                })}
              </PageForm.Provider>
            </Holds.Provider>
          </fieldset>
          {written && (
            <p className="stg-ver">
              Version {written.version}
              {written.updated_at && <>, changed {dateShort(written.updated_at)}</>}
              {written.updated_by && <> by {written.updated_by}</>}
            </p>
          )}
        </div>
      </div>
      {review && (
        <ConfirmDialog title="Save the project settings?" confirmLabel="Save project settings" note busy={busy === 'save'} error={saveError}
          below={behalf.field} onConfirm={(reason) => void save(reason)} onClose={closeReview}>
          <p className="stg-dry">bobr checked this with a dry run. Nothing is saved yet.</p>
          <ul className="stg-lines" aria-label="What changes">
            {(review.lines.length ? review.lines : ['Nothing in the settings changes.']).map((l, i) => <li key={i}><ChangeLine text={l} names={review.names} links={false} /></li>)}
          </ul>
          {review.warnings.length > 0 && (
            <div className="stg-warn" role="status">
              <b>bobr warns, but would save:</b>
              <ul>{review.warnings.map((w, i) => <li key={i}>{checkText(w)}</li>)}</ul>
            </div>
          )}
        </ConfirmDialog>
      )}
      {away !== undefined && (
        <ConfirmDialog title="Leave without saving?" confirmLabel="Leave the page" danger onClose={() => setAway(undefined)}
          onConfirm={() => {
            const to = away;
            setAway(undefined);
            pass.current = to;
            location.replace(to);
          }}>
          <p>Nothing you changed in the project settings is saved yet. Stay to save it.</p>
        </ConfirmDialog>
      )}
    </>
  );
}
