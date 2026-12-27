// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ViewPicker is the saved views of a list, the first control of its toolbar: a button that names the open view, and
// a popover that lists the views in two groups (presets and shared views, which have no owner, and the person's
// own), opens one, deletes one after asking, and saves the page as a new one. It calls no API: the page gives it
// the list, and onSave and onDelete do the request and reject with what the server said. It hides what the role
// cannot do (deleting or sharing needs canChange) and what no one can (deleting a preset). Only Calls, Traces and
// the dashboards have saved views.
import { type FormEvent, type ReactElement, useEffect, useRef, useState } from 'react';
import { ApiError } from '../api/client';
import { Button, Field, Icon, IconButton } from './kit';
import { Popover } from './Popover';
import '../styles/views.css';

interface View { name: string; owner: string; preset?: boolean }

interface Props {
  views: View[];
  me: string; // the signed-in principal's name
  canChange: boolean;
  current?: string; // the open view's name
  dirty?: boolean; // the page was changed since that view was opened
  error?: unknown; // the list did not load
  onPick(name: string, shared: boolean): void;
  onSave?(name: string, shared: boolean): Promise<void>;
  onDelete?(name: string, shared: boolean): Promise<void>;
}

// The name rule of a stored object, as the registry's forms have it.
const NAME = /^[a-z0-9][a-z0-9._-]{0,127}$/;
const BAD_NAME = 'A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.';

const messageOf = (e: unknown, fallback: string) => (e instanceof ApiError ? e.message : fallback);

// viewWords is a view's name as words: - and _ as spaces, ttft in capitals, the first letter upper case.
// "cost-by-operation" is "Cost by operation".
export function viewWords(name: string): string {
  const w = name.replace(/[-_]/g, ' ').replace(/\bttft\b/g, 'TTFT');
  return w.charAt(0).toUpperCase() + w.slice(1);
}

// Save is the form that keeps the page as a view.
function Save({ views, me, canChange, onSave, close, back }: Pick<Props, 'views' | 'me' | 'canChange'> & {
  onSave(name: string, shared: boolean): Promise<void>; close(): void; back(): void;
}) {
  const form = useRef<HTMLFormElement>(null);
  const [name, setName] = useState('');
  const [shared, setShared] = useState(false);
  const [problem, setProblem] = useState<string>();
  const [replace, setReplace] = useState(false);
  const [message, setMessage] = useState<string>();
  const [busy, setBusy] = useState(false);
  // The server runs the caller's own view of a name before the shared one, so a name taken in the other group
  // means the shared one of the two never opens for the caller.
  const mine = (v: View) => v.owner !== '' && v.owner === me;
  const hides = views.some((v) => v.name === name && (shared ? mine(v) : v.owner === ''));
  const hint = !hides ? undefined : shared
    ? `A view of yours is named ${name}: it will open in place of this one for you.`
    : `A shared view is named ${name}: yours will open in its place for you.`;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    if (!NAME.test(name)) return setProblem(BAD_NAME);
    // A name taken in the same group asks before it replaces that view.
    if (!replace && views.some((v) => v.name === name && (shared ? v.owner === '' : mine(v)))) return setReplace(true);
    setBusy(true);
    setMessage(undefined);
    try {
      await onSave(name, shared);
      // The popover may have been closed while the request ran: then the focus stays where the person put it.
      if (form.current) close();
    } catch (err) {
      setMessage(messageOf(err, 'The view was not saved.'));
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

  // The question takes the place of nothing: Save stays the same button and reads Replace, so the focus stays on it.
  return (
    <form ref={form} className="views-save" aria-label="Save view" onSubmit={submit} noValidate>
      <div className="pop-lbl">Save current as a view</div>
      <Field label="Name" error={problem} hint={hint}>
        <input className="input mono" value={name} placeholder="my-costs" autoFocus autoCapitalize="off" autoComplete="off" spellCheck={false}
          onChange={(e) => edit(() => setName(e.target.value))} />
      </Field>
      {canChange && (
        <label className="views-check">
          <input type="checkbox" checked={shared} onChange={(e) => edit(() => setShared(e.target.checked))} />
          Shared
        </label>
      )}
      {message && <p className="views-err" role="alert">{message}</p>}
      <div className="views-foot">
        {replace && <span title={name}>Replace {name}?</span>}
        <Button size="sm" variant="ghost" onClick={replace ? () => setReplace(false) : back}>Cancel</Button>
        <Button size="sm" variant="primary" type="submit" disabled={busy}>{replace ? 'Replace' : 'Save'}</Button>
      </div>
    </form>
  );
}

// Body is the popover's content: the two groups, or the save form.
function Body({ views, me, canChange, current, error, onPick, onSave, onDelete, close }: Props & { close(): void }) {
  const box = useRef<HTMLDivElement>(null);
  // What the focus goes back to when a question or the form closes: a row's id, or "save".
  const back = useRef<string>(undefined);
  const [saving, setSaving] = useState(false);
  const [ask, setAsk] = useState<string>(); // the row that asks before it deletes, as "<group>:<name>"
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string>();
  const shared = views.filter((v) => v.owner === '');
  const mine = views.filter((v) => v.owner !== '' && v.owner === me);
  // A name in both groups opens as the person's own.
  const currentShared = current !== undefined && !mine.some((v) => v.name === current);

  // A button that had the focus and is gone (a closed question, the form's Cancel, a deleted row) leaves the focus
  // on the page, out of the popover: it goes back to where it came from, else to the open view's row.
  useEffect(() => {
    const p = box.current;
    if (!p || (document.activeElement && document.activeElement !== document.body)) return;
    const from = [...p.querySelectorAll<HTMLElement>('[data-back]')].find((b) => b.dataset.back === back.current);
    (from ?? p.querySelector<HTMLElement>('[data-autofocus]') ?? p.querySelector<HTMLElement>('button'))?.focus();
  }, [ask, saving, views]);

  if (saving && onSave) return <div className="views"><Save views={views} me={me} canChange={canChange} onSave={onSave} close={close} back={() => setSaving(false)} /></div>;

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
        return ask === id ? (
          <div key={id} className="views-confirm">
            <span title={v.name}>Delete {viewWords(v.name)}?</span>
            <Button size="xs" variant="primary" disabled={busy} onClick={() => remove(v, isShared)}>Delete</Button>
            <Button size="xs" variant="ghost" autoFocus onClick={() => setAsk(undefined)}>Cancel</Button>
          </div>
        ) : (
          <div key={id} className="views-row">
            <button type="button" className={on ? 'menu-row on' : 'menu-row'} aria-current={on || undefined} data-autofocus={on ? '' : undefined}
              title={v.name} onClick={() => {
                close();
                onPick(v.name, isShared);
              }}>
              <span className="views-name">{viewWords(v.name)}</span>
              {on && <Icon name="check" size={14} className="tick" />}
            </button>
            {onDelete && deletable && !v.preset && (
              <IconButton icon="trash" label={`Delete ${v.name}`} data-back={id} onClick={() => {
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
        {group('Presets and shared', shared, true, canChange, 'No shared views.')}
        {group('Yours', mine, false, true, 'Save the page to keep a view of your own.')}
      </div>
      {onSave && (
        <>
          <div className="pop-sep" role="separator" />
          <button type="button" className="menu-row" data-back="save" onClick={() => {
            back.current = 'save';
            setSaving(true);
          }}>
            <Icon name="plus" size={14} />
            Save current as a view
          </button>
        </>
      )}
    </div>
  );
}

export function ViewPicker(p: Props): ReactElement {
  const text = p.current === undefined ? 'Views' : viewWords(p.current);
  return (
    <Popover label="Saved views" role="dialog" button={(b) => (
      <button type="button" className="btn out pick" {...b}
        aria-label={p.current === undefined ? 'Views' : `View: ${text}${p.dirty ? ', edited' : ''}`}>
        <Icon name="layers" size={14} />
        <span className="pick-v">{text}</span>
        {p.dirty && <span className="pick-dirty" />}
        <Icon name="chev" size={14} className="pick-chev" />
      </button>
    )}>
      {(close) => <Body {...p} close={close} />}
    </Popover>
  );
}
