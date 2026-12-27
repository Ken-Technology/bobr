// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The views menu and the save form, each a sheet under the page header (full width on a phone). The
// menu lists the analytics views of GET /admin/v1/views in two groups, presets and shared views (no
// owner) and the signed-in person's own; picking one opens it, and delete asks in the menu before it
// sends DELETE. The form saves the page's query with PUT /admin/v1/views/{name}; a name a dashboard of the
// same group has is refused, never replaced. The menu hides what
// the role cannot do (deleting or saving a shared view needs change), and what no one can (deleting a
// preset), and still shows the server's refusal.
import { type FormEvent, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { Button, Field, IconButton } from '../../ui/kit';
import { isPreset, type QuerySpec, type SavedView, words } from './analytics';

// NAME and BAD_NAME are the registry screens' name rule (web/src/screens/registry), copied so the two
// screens do not depend on each other.
const NAME = /^[a-z0-9][a-z0-9._-]{0,127}$/;
const BAD_NAME = 'A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.';

// viewPath is a view's address: /admin/v1/views/{name}, with ?shared=true for a shared one.
export function viewPath(name: string, shared: boolean): string {
  return `/admin/v1/views/${encodeURIComponent(name)}${shared ? '?shared=true' : ''}`;
}

const messageOf = (e: unknown, fallback: string) => (e instanceof ApiError ? e.message : fallback);

// useEscape calls onClose when Escape is pressed.
function useEscape(onClose: () => void): void {
  const close = useRef(onClose);
  close.current = onClose;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && close.current();
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, []);
}

export function ViewsMenu({ views, me, canChange, error, current, onPick, onDeleted, onClose }: {
  views: SavedView[]; // the analytics views
  me: string; // the signed-in principal's name
  canChange: boolean;
  error?: unknown; // the list did not load
  current?: string; // the open view's name
  onPick(v: SavedView): void;
  onDeleted(v: SavedView): void;
  onClose(): void;
}) {
  const [ask, setAsk] = useState<SavedView | null>(null);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string>();
  useEscape(onClose);

  const remove = async (v: SavedView) => {
    setBusy(true);
    setMessage(undefined);
    try {
      await api.send('DELETE', viewPath(v.name, v.owner === ''));
      onDeleted(v);
    } catch (e) {
      setMessage(messageOf(e, 'The view was not deleted.'));
    } finally {
      setBusy(false);
      setAsk(null);
    }
  };

  const group = (title: string, items: SavedView[], deletable: boolean, empty: string) => (
    <section className="an-group" aria-label={title}>
      <h3>{title}</h3>
      {!items.length && <p className="an-none">{empty}</p>}
      <ul>
        {items.map((v) => (
          <li key={v.name}>
            {ask === v ? (
              <div className="an-confirm">
                <span>Delete {words(v.name)}?</span>
                <Button size="xs" variant="primary" disabled={busy} onClick={() => remove(v)}>Delete</Button>
                <Button size="xs" variant="ghost" onClick={() => setAsk(null)}>Cancel</Button>
              </div>
            ) : (
              <>
                <button type="button" className="an-view" aria-current={v.name === current || undefined} title={v.name} onClick={() => onPick(v)}>
                  {words(v.name)}
                </button>
                {deletable && !isPreset(v) && <IconButton icon="trash" label={`Delete ${v.name}`} onClick={() => setAsk(v)} />}
              </>
            )}
          </li>
        ))}
      </ul>
    </section>
  );

  return (
    <div className="an-sheet" role="dialog" aria-label="Views">
      <div className="an-sheet-h">
        <b>Views</b>
        <IconButton icon="x" label="Close" onClick={onClose} />
      </div>
      {(message || error !== undefined) && <p className="an-sheet-err" role="alert">{message ?? messageOf(error, 'The views did not load.')}</p>}
      {group('Presets and shared', views.filter((v) => v.owner === ''), canChange, 'No shared views.')}
      {group('Yours', views.filter((v) => v.owner !== '' && v.owner === me), true, 'Save the page to keep a view of your own.')}
    </div>
  );
}

export function SaveView({ views, me, canChange, query, page = 'analytics', onSaved, onClose }: {
  views: SavedView[]; // every page's: a name is one view in its group, whatever its page
  me: string;
  canChange: boolean;
  query: QuerySpec; // the page's query, as the view keeps it
  page?: string; // the page the view opens on: analytics, or traces for the trace list
  onSaved(name: string): void;
  onClose(): void;
}) {
  const [name, setName] = useState('');
  const [shared, setShared] = useState(false);
  const [problem, setProblem] = useState<string>();
  const [replace, setReplace] = useState(false);
  const [message, setMessage] = useState<string>();
  const [busy, setBusy] = useState(false);
  useEscape(onClose);
  // The server runs the caller's own view of a name before the shared one, so a name taken in the other
  // group means the shared one of the two never opens for the caller.
  const mine = (v: SavedView) => v.owner !== '' && v.owner === me;
  const hides = views.some((v) => v.name === name && (shared ? mine(v) : v.owner === ''));
  const hint = !hides ? undefined : shared
    ? `A view of yours is named ${name}: it will open in place of this one for you.`
    : `A shared view is named ${name}: yours will open in its place for you.`;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!NAME.test(name)) return setProblem(BAD_NAME);
    const taken = views.find((v) => v.name === name && v.owner === (shared ? '' : me));
    // A dashboard of that name in the same group is not replaced: its charts would be gone, and the server refuses.
    if (taken?.page === 'dashboard') return setProblem(`${name} is a dashboard. Pick another name.`);
    // A view taken in the same group asks before it replaces that view.
    if (!replace && taken) return setReplace(true);
    setBusy(true);
    setMessage(undefined);
    try {
      await api.send('PUT', viewPath(name, shared), { page, query });
      onSaved(name);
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

  return (
    <form className="an-sheet an-save" role="dialog" aria-label="Save view" onSubmit={submit} noValidate>
      <div className="an-sheet-h">
        <b>Save view</b>
        <IconButton icon="x" label="Close" onClick={onClose} />
      </div>
      <Field label="Name" error={problem} hint={hint}>
        <input className="input mono" value={name} placeholder="my-costs" autoFocus autoCapitalize="off" spellCheck={false}
          onChange={(e) => edit(() => setName(e.target.value))} />
      </Field>
      {canChange && (
        <label className="an-check">
          <input type="checkbox" checked={shared} onChange={(e) => edit(() => setShared(e.target.checked))} />
          Shared
        </label>
      )}
      {message && <p className="an-sheet-err" role="alert">{message}</p>}
      {replace ? (
        <div className="an-confirm">
          <span>Replace {name}?</span>
          <Button size="sm" variant="primary" type="submit" disabled={busy}>Replace</Button>
          <Button size="sm" variant="ghost" onClick={() => setReplace(false)}>Cancel</Button>
        </div>
      ) : (
        <div className="an-sheet-f">
          <Button size="sm" variant="ghost" onClick={onClose}>Cancel</Button>
          <Button size="sm" variant="primary" type="submit" disabled={busy}>Save</Button>
        </div>
      )}
    </form>
  );
}
