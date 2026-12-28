// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ViewPicker is the saved views of a list, the first control of its toolbar: a button that names the open view, and
// a popover that lists the views in two groups (presets and shared views, which have no owner, and the person's
// own), opens one, deletes one after asking, and saves the page as a new one. It calls no API: the page gives it
// the list, and onSave and onDelete do the request and reject with what the server said. It hides what the role
// cannot do (deleting or sharing needs canChange) and what no one can (deleting a preset). Only Calls, Traces and
// the dashboards have saved views.
//
// With no view open the button reads the default view's name, which the screen passes as defaultLabel ("All
// traces"); with onDefault the menu lists that view first, and picking it calls onDefault. A person types a
// plain name, "Failed traces": the picker writes it as the name the store keeps (viewSlug, "failed-traces")
// and shows it back as words (viewWords), on the button, the rows, their tooltips and the delete buttons alike.
// taken is asked with that name before a save and refuses it with the sentence it answers: a name another
// page's view has. dirty says the page was changed since its view was opened: the view stays lit, with the
// word "changed" on the button (also on the bare "Views" of a screen with no defaultLabel) and on its row, and
// the menu offers Save changes, which writes over the open view without asking its name again (the person's
// own, or a shared one with canChange, never a preset), and Save as new. Beside an open peek the button is
// hidden (class pk-hide).
//
// onSave is told how the person asked (SaveHow), so the page can send the write with what it expects to find
// stored: a new view only where none is, Save changes only over the view that was read. A new view the server
// refuses because one was stored under the name since the page read the list (409) is said in a sentence. Nothing
// else changes by itself: the next Save, once the page's list holds that view, asks whether to replace it, as it
// does for any name the list holds. That question is a confirm of its own, as the one before a delete is: Save
// only asks, and Replace is another button in another place, so two fast presses never replace a view.
//
// A page's address names its open view by name alone, and a name may be two views: the person's own and the
// project's. useOpenView is the page's memory of which of the two it opened, by owner and name, and the picker
// takes it as currentOwner: Save changes then writes that view or nothing, whatever the list holds under the name.
import { type FormEvent, type ReactElement, useEffect, useRef, useState } from 'react';
import { ApiError } from '../api/client';
import { Button, Field, Icon, IconButton } from './kit';
import { Popover } from './Popover';
import { toast } from './Toast';
import '../styles/views.css';

interface View { name: string; owner: string; preset?: boolean }

// SaveHow is how a save was asked for. 'new': the list the picker has holds no view of that name and group, so
// the page stores it only if none is stored. 'replace': the list holds one and the person agreed to replace it.
// 'changes': Save changes, over the open view as the page read it.
export type SaveHow = 'new' | 'replace' | 'changes';

// ViewRefused is what onSave or onDelete rejects with when the page knows, in a sentence for the person, why the
// view was not written: the picker shows the message as it is.
export class ViewRefused extends Error {}

interface Props {
  views: View[];
  me: string; // the signed-in principal's name
  canChange: boolean;
  current?: string; // the open view's name
  // Whose the open view is, '' for the project's, from a page that remembers it (useOpenView). Without it a name
  // in both groups is open as the person's own.
  currentOwner?: string;
  dirty?: boolean; // the page was changed since that view was opened
  defaultLabel?: string; // the name of the view the page shows with none open: "All traces"
  onDefault?(): void; // opens that view; with it the menu lists the default view first
  taken?(name: string): string | undefined; // why a name cannot be saved: another page's view has it
  error?: unknown; // the list did not load
  onPick(name: string, shared: boolean): void;
  // Both resolve when the view is as the person asked, and reject with what the server said (an ApiError) or with
  // the page's own sentence (a ViewRefused). how says which save it is.
  onSave?(name: string, shared: boolean, how?: SaveHow): Promise<void>;
  onDelete?(name: string, shared: boolean): Promise<void>;
}

// The stored name holds a to z and digits only, so "Ошибки" has nothing to keep: the sentence says which letters.
const NO_NAME = 'A view name needs at least one letter a to z or a digit: it is stored as a short name.';

const messageOf = (e: unknown, fallback: string) => (e instanceof ApiError || e instanceof ViewRefused ? e.message : fallback);

// viewWords is a view's name as words: - and _ as spaces, ttft in capitals, the first letter upper case.
// "cost-by-operation" is "Cost by operation".
export function viewWords(name: string): string {
  const w = name.replace(/[-_]/g, ' ').replace(/\bttft\b/g, 'TTFT');
  return w.charAt(0).toUpperCase() + w.slice(1);
}

// viewSlug is what a person typed as the name the store keeps: 1 to 128 characters of a-z, 0-9, dot, dash and
// underscore that start with a letter or a digit. Capitals become small letters, an accent is dropped, and
// anything else between two kept characters is one dash: "Failed, last 24 hours" is "failed-last-24-hours". A
// name that already follows the rule is kept as it is. '' when the text has no letter and no digit.
export function viewSlug(text: string): string {
  return text.trim().toLowerCase()
    .normalize('NFKD').replace(/[\u0300-\u036f]/g, '')
    .replace(/[^a-z0-9._-]+/g, '-')
    .replace(/^[^a-z0-9]+/, '')
    .slice(0, 128)
    .replace(/-+$/, '');
}

// OpenView is the view a page has open, as useOpenView answers it.
export interface OpenView<V> {
  view?: V; // the view as the list last read holds it; one saved here a moment ago may not be in it yet
  name?: string; // its name, for the picker's current: undefined when the address names no view, or one let go
  owner?: string; // whose it is, for the picker's currentOwner: '' is the project's
  saved(v: { name: string; owner: string }): void; // the page stored v a moment ago and opens it
  forget(): void; // the page deleted the open view itself and takes its name away: no line says it a second time
}

// useOpenView is the view a page has open under the name its address holds, remembered by its owner and its
// name. An address names a view by name alone, and the person's own view opens before the project's of that
// name, so the list alone does not say which one the page opened: read again, it may hold only the other one.
//
// name is the view the address names. found is the view the list last read opens under it (the person's own
// before the project's), list that list as it was answered, undefined until it was, and settled false while it is
// read again. letGo takes the name out of the address, in place. words is how the page's lines name a view.
//
// The first view found under a name is the one the page opened. From then on only that view is open: its owner
// and its name. When the list read again holds no view under the name, or only the other owner's, the page lets
// go of the name and says so in one line, and what the page shows stays as it is: nothing takes the place of the
// view that is gone, so Save changes is no longer offered and the page can only be saved as a new view. A name
// the page never had a view under (a link to a deleted view, a mistyped one) is let go without a word.
//
// A view the page stored itself (saved) is open before a list holds it, but only until the list is read again:
// from then on the list decides. Stored as the project's while the person has their own of that name, the open
// view is still their own.
export function useOpenView<V extends View>({ name, found, list, settled = true, letGo, words = (n) => n }: {
  name: string | undefined;
  found: V | undefined;
  list: unknown;
  settled?: boolean;
  letGo(): void;
  words?(name: string): string;
}): OpenView<V> {
  const had = useRef<{ name: string; owner: string }>(undefined);
  // made is the view stored here a moment ago, with the list as it was then; landed says the address named it since.
  const made = useRef<{ name: string; owner: string; before: unknown; landed?: boolean }>(undefined);
  // The memory is of the name in the address: another name, or none, starts again.
  if (had.current && had.current.name !== name) had.current = undefined;
  const stored = made.current;
  let fresh = false;
  if (stored && stored.name === name) {
    // The view stored here is the open one, whatever the list holds; the person's own of its name opens before it.
    fresh = stored.before === list;
    if (fresh || !had.current) had.current = { name, owner: found && found.owner !== '' ? found.owner : stored.owner };
    stored.landed = true;
    if (!fresh) made.current = undefined;
  } else {
    if (stored?.landed) made.current = undefined;
    if (name !== undefined && found && !had.current) had.current = { name, owner: found.owner };
  }
  const held = had.current;
  const view = held && found?.owner === held.owner ? found : undefined;
  const lost = name !== undefined && !view && !fresh && list !== undefined && settled;
  useEffect(() => {
    if (!lost || name === undefined) return;
    letGo();
    if (!held) return;
    had.current = undefined;
    const label = words(name);
    // The list holds the project's views and the person's own, so a view with an owner is theirs.
    if (!found) toast(`The view ${label} was deleted.`);
    else if (held.owner !== '') toast(`Your own view ${label} was deleted.`);
    else toast(`Your own view ${label} now opens in place of the project's.`);
  }, [lost, name]);
  return {
    view, name: lost ? undefined : name, owner: lost ? undefined : held?.owner,
    saved: (v) => {
      made.current = { name: v.name, owner: v.owner, before: list };
    },
    forget: () => {
      had.current = undefined;
    },
  };
}

// Save is the form that keeps the page as a view.
function Save({ views, me, canChange, taken, onSave, close, back }: Pick<Props, 'views' | 'me' | 'canChange' | 'taken'> & {
  onSave(name: string, shared: boolean, how?: SaveHow): Promise<void>; close(): void; back(): void;
}) {
  const form = useRef<HTMLFormElement>(null);
  const [typed, setTyped] = useState('');
  // The name the store keeps, and the words it is shown as everywhere after the save.
  const name = viewSlug(typed);
  const words = viewWords(name);
  const [shared, setShared] = useState(false);
  const [problem, setProblem] = useState<string>();
  const [replace, setReplace] = useState(false);
  const [message, setMessage] = useState<string>();
  const [busy, setBusy] = useState(false);
  // The server runs the caller's own view of a name before the shared one, so a name taken in the other group
  // means the shared one of the two never opens for the caller.
  const mine = (v: View) => v.owner !== '' && v.owner === me;
  const hides = views.some((v) => v.name === name && (shared ? mine(v) : v.owner === ''));
  // there says the list holds a view of this name in the group the save is for: saving replaces that one.
  const there = views.some((v) => v.name === name && (shared ? v.owner === '' : mine(v)));
  // refused is the name and group the server would not store as a new view: one was stored there since the page
  // read the list. The sentence stays while the form still names it. The button stays Save: no press of it
  // replaces that view before the form has asked, which the next Save does once the page's list holds the view.
  const id = `${shared ? 'shared' : 'mine'}:${name}`;
  const [refused, setRefused] = useState<string>();
  const since = refused === id ? `A view named ${words} was saved since this page read the list: pick another name or replace it.` : undefined;
  // A name that cannot be kept as typed (a comma, a capital inside it) says how it will read.
  const reads = name !== '' && words.toLowerCase() !== typed.trim().toLowerCase() ? `It will read "${words}".` : undefined;
  const hint = !hides ? reads : shared
    ? `A view of yours is named ${words}: it will open in place of this one for you.`
    : `A shared view is named ${words}: yours will open in its place for you.`;

  // save is Save, the form's own button and Enter in its field, and with agreed the question's Replace.
  const save = async (agreed: boolean) => {
    if (busy) return;
    // What the last save was refused with is not said beside what this one is refused with.
    setMessage(undefined);
    if (name === '') return setProblem(NO_NAME);
    const why = taken?.(name);
    if (why) {
      setRefused(undefined);
      return setProblem(why);
    }
    // A name taken in the same group asks before it replaces that view. Save never replaces one: a second Save
    // (a double-click, Enter twice) finds the question open and leaves it so.
    if (there && !agreed) return setReplace(true);
    // Only a view the list holds is replaced. Any other name is saved as new, which the server stores only if no
    // view has it: one stored since the page read the list is not replaced unseen.
    const how: SaveHow = there ? 'replace' : 'new';
    setBusy(true);
    setRefused(undefined);
    try {
      await onSave(name, shared, how);
      // The popover may have been closed while the request ran: then the focus stays where the person put it.
      if (form.current) close();
    } catch (err) {
      if (how === 'new' && err instanceof ApiError && err.status === 409) setRefused(id);
      else setMessage(messageOf(err, 'The view was not saved.'));
      setReplace(false);
    } finally {
      setBusy(false);
    }
  };
  const edit = (f: () => void) => {
    f();
    setProblem(undefined);
    setReplace(false);
  };
  // A question that closes takes its buttons, and the focus one of them had, with it: the focus goes back to Save,
  // which asked. It stays where a person put it since, in the name they are typing.
  const asked = useRef(false);
  useEffect(() => {
    if (replace) asked.current = true;
    else if (asked.current) {
      asked.current = false;
      if (!document.activeElement || document.activeElement === document.body) form.current?.querySelector<HTMLElement>('[type="submit"]')?.focus();
    }
  }, [replace]);

  // The question takes the place of Cancel and Save, as the one before a delete takes its row's: its Replace is
  // no button of the form, and Cancel, the last one, stands where Save was and has the focus. So neither the
  // second press of a double-click nor a second Enter is a yes. The group is named by the question, which a
  // screen reader says with the button the focus lands on.
  return (
    <form ref={form} className="views-save" aria-label="Save view" onSubmit={(e: FormEvent) => { e.preventDefault(); void save(false); }} noValidate>
      <div className="pop-lbl">Save current as a view</div>
      <Field label="Name" error={problem} hint={hint}>
        <input className="input" value={typed} placeholder="Failed traces" autoFocus autoComplete="off"
          onChange={(e) => edit(() => setTyped(e.target.value))} />
      </Field>
      {canChange && (
        <label className="views-check">
          <input type="checkbox" checked={shared} onChange={(e) => edit(() => setShared(e.target.checked))} />
          Shared
        </label>
      )}
      {(since ?? message) && <p className="views-err" role="alert">{since ?? message}</p>}
      {/* Two keys: React would else keep Save's own button and make it Replace, under a press on its way. */}
      {replace ? (
        <div key="ask" className="views-foot" role="group" aria-label={`Replace ${words}?`}>
          <span title={words}>Replace {words}?</span>
          <Button size="sm" variant="primary" disabled={busy} onClick={() => void save(true)}>Replace</Button>
          <Button size="sm" variant="ghost" autoFocus onClick={() => setReplace(false)}>Cancel</Button>
        </div>
      ) : (
        <div key="save" className="views-foot">
          <Button size="sm" variant="ghost" onClick={back}>Cancel</Button>
          <Button size="sm" variant="primary" type="submit" disabled={busy}>Save</Button>
        </div>
      )}
    </form>
  );
}

// Body is the popover's content: the two groups, or the save form.
function Body({ views, me, canChange, current, currentOwner, dirty, defaultLabel, onDefault, taken, error, onPick, onSave, onDelete, close }: Props & { close(): void }) {
  const box = useRef<HTMLDivElement>(null);
  // What the focus goes back to when a question or the form closes: a row's id, or "save".
  const back = useRef<string>(undefined);
  const [saving, setSaving] = useState(false);
  const [ask, setAsk] = useState<string>(); // the row that asks before it deletes, as "<group>:<name>"
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string>();
  const shared = views.filter((v) => v.owner === '');
  const mine = views.filter((v) => v.owner !== '' && v.owner === me);
  // A name in both groups opens as the person's own, unless the page says whose the open view is. A view the
  // list does not hold in that group (one saved a moment ago) is open and no row: nothing is lit or written over.
  const currentShared = current !== undefined && (currentOwner === undefined ? !mine.some((v) => v.name === current) : currentOwner === '');
  const open = current === undefined ? undefined : (currentShared ? shared : mine).find((v) => v.name === current);
  // Save changes writes over the open view: the person's own, or a shared one with the role for it, never a preset.
  const overwrite = !!dirty && !!onSave && !!open && !open.preset && (!currentShared || canChange);

  // A button that had the focus and is gone (a closed question, the form's Cancel, a deleted row) leaves the focus
  // on the page, out of the popover: it goes back to where it came from, else to the open view's row.
  useEffect(() => {
    const p = box.current;
    if (!p || (document.activeElement && document.activeElement !== document.body)) return;
    const from = [...p.querySelectorAll<HTMLElement>('[data-back]')].find((b) => b.dataset.back === back.current);
    (from ?? p.querySelector<HTMLElement>('[data-autofocus]') ?? p.querySelector<HTMLElement>('button'))?.focus();
  }, [ask, saving, views]);

  if (saving && onSave) return <div className="views"><Save views={views} me={me} canChange={canChange} taken={taken} onSave={onSave} close={close} back={() => setSaving(false)} /></div>;

  const saveChanges = async () => {
    if (busy || !onSave || current === undefined) return;
    setBusy(true);
    setMessage(undefined);
    try {
      await onSave(current, currentShared, 'changes');
      // The popover may have been closed while the request ran: then the focus stays where the person put it.
      if (box.current) close();
    } catch (e) {
      setMessage(messageOf(e, 'The view was not saved.'));
    } finally {
      setBusy(false);
    }
  };

  const remove = async (v: View, isShared: boolean) => {
    setBusy(true);
    setMessage(undefined);
    try {
      await onDelete?.(v.name, isShared);
    } catch (e) {
      setMessage(messageOf(e, 'The view was not deleted.'));
    } finally {
      setBusy(false);
      setAsk(undefined);
    }
  };

  const group = (title: string, items: View[], isShared: boolean, deletable: boolean, empty: string) => (
    <fieldset className="views-group" aria-label={title}>
      <div className="pop-lbl" role="presentation">{title}</div>
      {!items.length && <p className="views-none">{empty}</p>}
      {items.map((v) => {
        const id = `${isShared ? 'shared' : 'mine'}:${v.name}`;
        const on = v.name === current && isShared === currentShared;
        // The words the row shows are the ones its tooltip and its delete button say.
        const words = viewWords(v.name);
        return ask === id ? (
          <div key={id} className="views-confirm">
            <span title={words}>Delete {words}?</span>
            <Button size="xs" variant="primary" disabled={busy} onClick={() => remove(v, isShared)}>Delete</Button>
            <Button size="xs" variant="ghost" autoFocus onClick={() => setAsk(undefined)}>Cancel</Button>
          </div>
        ) : (
          <div key={id} className="views-row">
            <button type="button" className={on ? 'menu-row on' : 'menu-row'} aria-current={on || undefined} data-autofocus={on ? '' : undefined}
              aria-label={on && dirty ? `${words}, changed` : undefined} title={words} onClick={() => {
                close();
                onPick(v.name, isShared);
              }}>
              <span className="views-name">{words}</span>
              {on && dirty && <small className="views-chg">changed</small>}
              {on && <Icon name="check" size={14} className="tick" />}
            </button>
            {onDelete && deletable && !v.preset && (
              <IconButton icon="trash" label={`Delete ${words}`} data-back={id} onClick={() => {
                back.current = id;
                setMessage(undefined);
                setAsk(id);
              }} />
            )}
          </div>
        );
      })}
    </fieldset>
  );

  return (
    <div className="views" ref={box}>
      {(message || error !== undefined) && <p className="views-err" role="alert">{message ?? messageOf(error, 'The views did not load.')}</p>}
      <div className="views-list">
        {defaultLabel && onDefault && (
          <div className="views-row">
            <button type="button" className={current === undefined ? 'menu-row on' : 'menu-row'} aria-current={current === undefined || undefined}
              aria-label={current === undefined && dirty ? `${defaultLabel}, changed` : undefined}
              data-autofocus={current === undefined ? '' : undefined} title={defaultLabel} onClick={() => {
                close();
                onDefault();
              }}>
              <span className="views-name">{defaultLabel}</span>
              {current === undefined && dirty && <small className="views-chg">changed</small>}
              {current === undefined && <Icon name="check" size={14} className="tick" />}
            </button>
          </div>
        )}
        {group('Presets and shared', shared, true, canChange, 'No shared views.')}
        {group('Yours', mine, false, true, 'Save the page to keep a view of your own.')}
      </div>
      {onSave && (
        <>
          <div className="pop-sep" role="separator" />
          {overwrite && (
            <button type="button" className="menu-row" onClick={saveChanges}>
              <Icon name="check" size={14} />
              Save changes
            </button>
          )}
          <button type="button" className="menu-row" data-back="save" onClick={() => {
            back.current = 'save';
            setSaving(true);
          }}>
            <Icon name="plus" size={14} />
            {dirty && open ? 'Save as new' : 'Save current as a view'}
          </button>
        </>
      )}
    </div>
  );
}

export function ViewPicker(p: Props): ReactElement {
  // The open view's words, else the default view's name. A screen that passes neither keeps the word Views.
  const text = p.current !== undefined ? viewWords(p.current) : p.defaultLabel;
  const changed = p.dirty ? ', changed' : '';
  // The tooltip holds the name the button may cut.
  return (
    <Popover label="Saved views" role="dialog" className="pk-hide" button={(b) => (
      <button type="button" className="btn out pick" {...b} aria-label={text === undefined ? `Views${changed}` : `View: ${text}${changed}`} title={text}>
        <Icon name="layers" size={14} />
        <span className="pick-v">{text ?? 'Views'}</span>
        {p.dirty && <span className="pick-dirty">changed</span>}
        <Icon name="chev" size={14} className="pick-chev" />
      </button>
    )}>
      {(close) => <Body {...p} close={close} />}
    </Popover>
  );
}
