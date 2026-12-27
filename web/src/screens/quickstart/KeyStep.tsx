// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// KeyStep is the key step of a first call: an admin names a key and creates it in place, and the key shows once,
// for as long as whatever holds this step stays open. The caller keeps the made key in its own state, so closing
// its surface forgets the key: nothing here writes it to storage or to the address. Anyone below admin is told to
// ask an admin. It is not a form element, so it can sit inside a form.
import { type ReactElement, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { Role4Key } from '../../api/types';
import { headerProblem, NAME } from '../../lib/objects';
import { formerNameProblem } from '../../lib/renames';
import { can, useSession } from '../../session/session';
import { copyByField } from '../../ui/copyByField';
import { Button, Field, Icon, IconButton } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { StatusIcon } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import './quickstart.css';

type CreateKeyRequest = components['schemas']['CreateKeyRequest'];
type CreateKeyResponse = components['schemas']['CreateKeyResponse'];

// MadeKey is a key as its maker sees it once: its name and the secret.
export interface MadeKey { name: string; secret: string }

const NAME_RULE = "Use 1 to 128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit.";
const BAD_NOTE = 'Keep the note under 1000 bytes, on one line.';

// keyBody is the body of POST /admin/v1/keys. client is in it only when set: the server reads an empty client as
// a client to check, not as none.
function keyBody(name: string, role: Role4Key, client?: string): CreateKeyRequest {
  return client ? { name, role, client } : { name, role };
}

// refusal is why the server did not create the key, in words for under the name.
function refusal(e: unknown, name: string): string {
  const former = formerNameProblem(e);
  if (former) return former;
  if (e instanceof ApiError && e.status === 409) return `A key named ${name} already exists. Choose another name.`;
  return e instanceof ApiError ? e.message : 'bobr did not answer. Try again.';
}

// OWN_KEY is the line for someone who has a key already, where the step sits over a snippet.
const OWN_KEY = 'A key you already have works too: the snippet reads it from $BOBR_KEY.';

// made is the key this open surface made, held by the caller; onMade hands a new one over. defaultName prefills
// the name. role is the key's role, call unless given. client is the client the key is made for, such as
// claude-code: sent only when it is a non-empty string. ownKeyLine is the line for someone who has a key already,
// in the caller's words for what reads it; null draws none, where nothing reads one. onCreated hears the name of a
// key the server made, also when the step was closed while the create ran: the key exists then, so a list of keys
// reads again. It gets no secret: only a step that is still open shows one. note adds the optional note under the
// name: what is typed there is the reason the key's history keeps, and an empty one sends none.
export function KeyStep({ made, onMade, defaultName = 'quickstart', role = 'call', client, ownKeyLine = OWN_KEY, onCreated, note: noted = false }: {
  made?: MadeKey;
  onMade(key: MadeKey): void;
  defaultName?: string;
  role?: Role4Key;
  client?: string;
  ownKeyLine?: string | null;
  onCreated?(name: string): void;
  note?: boolean;
}): ReactElement {
  const session = useSession();
  const [name, setName] = useState(defaultName);
  const [error, setError] = useState<string>();
  const [note, setNote] = useState('');
  const [noteError, setNoteError] = useState<string>();
  const [busy, setBusy] = useState(false);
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
  const keyRow = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!made || !madeHere.current) return;
    madeHere.current = false;
    keyRow.current?.querySelector('button')?.focus();
  }, [made]);

  if (made) {
    // Where the page has no clipboard (plain http) or the browser refused it, the kit's hidden field copies.
    const copy = async () => {
      let ok = false;
      try {
        await navigator.clipboard.writeText(made.secret);
        ok = true;
      } catch {
        ok = copyByField(made.secret);
      }
      // One toast call per sentence, each a literal: Toast.wording.test.ts reads them.
      if (ok) toast('Copied the key.');
      else toast({ message: 'Could not copy the key. Select it in the field and copy it.', tone: 'fail' });
    };
    return (
      <div className="qs-key">
        <div className="qs-key-row">
          <Field className="qs-key-f" label="Key name">
            <input className="input" readOnly value={made.name} />
          </Field>
          <span className="qs-key-ok"><StatusIcon tone="ok" label="Created" /><span aria-hidden="true">Created</span></span>
        </div>
        <div className="qs-key-row" ref={keyRow}>
          <Field className="qs-key-f" label="Key">
            <input className="input mono" readOnly value={made.secret} spellCheck={false} onFocus={(e) => e.currentTarget.select()} />
          </Field>
          <IconButton icon="copy" label="Copy key" onClick={() => void copy()} />
        </div>
        <p className="note warn"><Icon name="warn" size={14} />This key is shown once. Copy it now.</p>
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
    // A note is checked only when one is given: the rule of the X-Bobr-Reason header.
    const why = noted ? note.trim() : '';
    const badName = !NAME.test(name);
    const badNote = why !== '' && headerProblem(why) !== undefined;
    setError(badName ? NAME_RULE : undefined);
    setNoteError(badNote ? BAD_NOTE : undefined);
    if (badName || badNote) return;
    setBusy(true);
    try {
      const res = await api.send<CreateKeyResponse>('POST', '/admin/v1/keys', keyBody(name, role, client), { reason: why || undefined });
      onCreated?.(res.api_key.name);
      if (!live.current) return;
      madeHere.current = true;
      onMade({ name: res.api_key.name, secret: res.key });
    } catch (e) {
      if (live.current) setError(refusal(e, name));
    } finally {
      if (live.current) setBusy(false);
    }
  };

  return (
    <div className="qs-key">
      <Field className="qs-key-f" label="Key name" error={error}>
        <input
          className="input" value={name} spellCheck={false} autoComplete="off"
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
      <Button icon="key" held={busy} onClick={() => void create()}>Create a key</Button>
      {ownKeyLine !== null && <p className="qs-key-line">{ownKeyLine}</p>}
    </div>
  );
}
