// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// KeyStep is how a key is made, wherever one is: the quickstart, Connect an agent and New key. An admin names a
// key and creates it in place; a done card then says its name over the key, which shows once, for as long as
// whatever holds this step stays open. The
// caller keeps the made key in its own state, so closing its surface forgets the key: nothing here writes it to
// storage or to the address. Anyone below admin is told to ask an admin. Alone it is not a form element, so it can
// sit inside a form; with form it is the form a sheet's filled button submits (CreateKeyButton).
// What is said of a made key is what the server answered for it, its name and its role, never what the form
// holds by then. While the create runs the name is read-only, and a sheet turns off what else it sent (its role
// cards), so the form on screen stays the request that is on its way.
import { type ReactElement, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { Role4Key } from '../../api/types';
import { headerProblem, NAME } from '../../lib/objects';
import { formerNameProblem } from '../../lib/renames';
import { can, useSession } from '../../session/session';
import { Button, Field } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { StatusIcon } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { copyKey, ShownOnce } from '../agents/Agents';
import './quickstart.css';

type CreateKeyRequest = components['schemas']['CreateKeyRequest'];
type CreateKeyResponse = components['schemas']['CreateKeyResponse'];

// MadeKey is a key as its maker sees it once: its name and the secret. role is the role the server made it with:
// KeyStep always hands it over, and a sheet that says the key's role says this one.
export interface MadeKey { name: string; secret: string; role?: Role4Key }

// KeyStepState is what a step tells the bar that holds its button: busy while the request runs, named once the
// name field holds something.
export interface KeyStepState { busy: boolean; named: boolean }

// CREATE_A_KEY is the one label of the button that makes a key.
const CREATE_A_KEY = 'Create a key';

// The words of the name's rule are the app's (Add model says the same of a model's name).
const NAME_RULE = 'Use 1 to 128 lowercase letters, digits, dots, dashes or underscores, starting with a letter or digit.';
const BAD_NOTE = 'Keep the note under 1000 bytes, on one line.';

// keyBody is the body of POST /admin/v1/keys. client is in it only when set: the server reads an empty client as
// a client to check, not as none. tenant binds a call key to one tenant, and is left out for any other role.
function keyBody(name: string, role: Role4Key, client?: string, tenant?: string): CreateKeyRequest {
  return { name, role, ...(client ? { client } : {}), ...(role === 'call' && tenant ? { tenant } : {}) };
}

// taken is why the server refused the name (a 409), in words for under the name field; undefined for any other
// refusal, which is the form's to say.
function taken(e: unknown, name: string): string | undefined {
  const former = formerNameProblem(e);
  if (former) return former;
  return e instanceof ApiError && e.status === 409 ? `A key named ${name} already exists. Choose another name.` : undefined;
}

// toastKeyCreated is the one toast of a made key, said when the surface that showed it closes: the sheet says
// "Created" itself while it is open. It answers with the toast's id, for a surface that takes it away (dismissToast).
export function toastKeyCreated(name: string): string {
  return toast(`Created the key ${name}.`);
}

// CreateKeyButton is the filled button of a sheet whose KeyStep is a form: form is that step's form, state what
// the step last told (onState). It waits for a name and holds while the request runs.
export function CreateKeyButton({ form, state }: { form: string; state: KeyStepState }): ReactElement {
  return <Button variant="primary" type="submit" form={form} disabled={!state.named} held={state.busy}>{CREATE_A_KEY}</Button>;
}

// OWN_KEY is the line for someone who has a key already, where the step sits over a snippet.
const OWN_KEY = 'A key you already have works too: the snippet reads it from $BOBR_KEY.';

// made is the key this open surface made, held by the caller; onMade hands a new one over. defaultName prefills
// the name. role is the key's role, call unless given. client is the client the key is made for, such as
// claude-code: sent only when it is a non-empty string. ownKeyLine is the line for someone who has a key already,
// in the caller's words for what reads it; null draws none, where nothing reads one. onCreated hears the name of a
// key the server made, also when the step was closed while the create ran: the key exists then, so a list of keys
// reads again. It gets no secret: only a step that is still open shows one. note adds the optional note under the
// name: what is typed there is the reason the key's history keeps, and an empty one sends none. tenant binds a
// call key to that tenant. form makes the step a form of that id with no button of its own: the sheet that holds
// it draws CreateKeyButton in its bar, and hears through onState what that button needs to know. keyField false
// leaves the field of the made key out, for a sheet that shows the key in a place of its own (Connect an agent, in
// the command to copy): the done card still copies it, and the warning stays. primary fills
// the step's own button, where making the key is the next thing to do on the surface that holds the step and that
// surface has no other filled button meanwhile.
export function KeyStep({ made, onMade, defaultName = 'quickstart', role = 'call', client, ownKeyLine = OWN_KEY, onCreated, note: noted = false, tenant, form, onState, keyField = true, primary = false }: {
  made?: MadeKey;
  onMade(key: MadeKey): void;
  defaultName?: string;
  role?: Role4Key;
  client?: string;
  ownKeyLine?: string | null;
  onCreated?(name: string): void;
  note?: boolean;
  tenant?: string;
  form?: string;
  onState?(state: KeyStepState): void;
  keyField?: boolean;
  primary?: boolean;
}): ReactElement {
  const session = useSession();
  const [name, setName] = useState(defaultName);
  const [error, setError] = useState<string>();
  const [note, setNote] = useState('');
  const [noteError, setNoteError] = useState<string>();
  // A refusal that is not about the name (the server is down, this person may not make keys) is the form's.
  const [refused, setRefused] = useState<string>();
  const [busy, setBusy] = useState(false);
  const named = name.trim() !== '';
  const tell = useRef(onState);
  tell.current = onState;
  useEffect(() => tell.current?.({ busy, named }), [busy, named]);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  // The create takes away what had the focus (the button, or the name field as it was), so the focus goes to
  // "Copy key", the next thing to press. A key the caller already held when the step was drawn moves nothing.
  const madeHere = useRef(false);
  const card = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!made || !madeHere.current) return;
    madeHere.current = false;
    card.current?.querySelector('button')?.focus();
  }, [made]);

  if (made) {
    // The done card says what was made: the passing mark, the name the server answered and the one button that
    // copies the key. Under it the key itself, once, over the warning.
    return (
      <div className="qs-key">
        <div className="qs-made" ref={card}>
          <StatusIcon tone="ok" label="Created" />
          <span className="qs-made-t"><b>{made.name}</b><small>Created just now</small></span>
          <Button size="sm" icon="copy" onClick={() => void copyKey(made.secret)}>Copy key</Button>
        </div>
        <ShownOnce value={made.secret} button={false} field={keyField} />
      </div>
    );
  }

  // The app draws its screens only once someone is signed in; alone, in a test, the session loads first.
  if (session.status !== 'signed-in') return <div className="qs-key" />;
  if (!can(session, 'admin')) {
    return <div className="qs-key"><p className="qs-key-line">Ask an admin for a key, then set it as $BOBR_KEY.</p></div>;
  }

  const create = async () => {
    if (busy) return;
    const n = name.trim();
    // A note is checked only when one is given: the rule of the X-Bobr-Reason header.
    const why = noted ? note.trim() : '';
    const badName = !NAME.test(n);
    const badNote = why !== '' && headerProblem(why) !== undefined;
    setError(badName ? NAME_RULE : undefined);
    setNoteError(badNote ? BAD_NOTE : undefined);
    setRefused(undefined);
    if (badName || badNote) return;
    setBusy(true);
    try {
      const res = await api.send<CreateKeyResponse>('POST', '/admin/v1/keys', keyBody(n, role, client, tenant?.trim()), { reason: why || undefined });
      onCreated?.(res.api_key.name);
      // A key made after its step closed still exists, and nothing is left to say so but a toast.
      if (!live.current) return void toastKeyCreated(res.api_key.name);
      madeHere.current = true;
      onMade({ name: res.api_key.name, secret: res.key, role: res.api_key.role });
    } catch (e) {
      if (!live.current) return;
      const inName = taken(e, n);
      if (inName) setError(inName);
      else setRefused(e instanceof ApiError ? e.message : 'bobr did not answer. Try again.');
    } finally {
      if (live.current) setBusy(false);
    }
  };

  const fields = (
    <>
      <Field className="qs-key-f" label="Key name" error={error}>
        {/* Read-only while the create runs, not disabled: the field keeps the focus for the refusal under it. */}
        <input
          className="input" value={name} spellCheck={false} autoComplete="off" readOnly={busy}
          onChange={(e) => {
            setName(e.target.value);
            setError(undefined);
          }}
          onKeyDown={(e) => {
            if (e.key !== 'Enter') return;
            e.preventDefault();
            void create();
          }}
        />
      </Field>
      {noted && (
        <NoteField value={note} error={noteError} onEnter={() => void create()}
          onChange={(v) => {
            setNote(v);
            setNoteError(undefined);
          }} />
      )}
      {refused && <div className="field-err" role="alert">{refused}</div>}
    </>
  );
  const ownKey = ownKeyLine !== null && <p className="qs-key-line">{ownKeyLine}</p>;
  if (form) {
    return (
      <form id={form} className="qs-key" noValidate onSubmit={(e) => {
        e.preventDefault();
        void create();
      }}>
        {fields}
        {ownKey}
      </form>
    );
  }
  return (
    <div className="qs-key">
      {fields}
      <Button icon="key" variant={primary ? 'primary' : 'outline'} held={busy} onClick={() => void create()}>{CREATE_A_KEY}</Button>
      {ownKey}
    </div>
  );
}
