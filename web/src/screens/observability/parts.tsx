// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The pieces the exporter and channel tabs share: a write that shows its refusal, Send test, the sheet
// a form opens in, the small dialog of a pick, the delete confirm, and where a list keeps its open sheet.
import { type FormEvent, type ReactNode, useId, useState } from 'react';
import { api } from '../../api/client';
import { closeSheet, navigate, parseHash } from '../../shell/route';
import { ConfirmDialog, Dialog, Section } from '../../ui/form';
import { Button, Icon } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { Sheet } from '../../ui/Sheet';
import { toast } from '../../ui/Toast';
import { type ChannelTest, type ExportTest, messageOf, type Obs, type ObservabilitySettings, reasonProblem, testAnswer } from './observability';

type Change = (o: ObservabilitySettings) => ObservabilitySettings;

// Open is the form a list has open: {} for a new record, { name } to edit one, null for none.
export type Open = { name?: string } | null;

// openIn reads the open form from a list's address: ?new is a new record's sheet and ?edit=<name> the sheet of the
// one named, so a reload keeps the sheet and Back closes it. A name that is not among names opens nothing: the
// record is gone, or was never there. Only an admin opens one.
export function openIn(query: URLSearchParams | undefined, names: string[], admin: boolean): Open {
  if (!admin || !query) return null;
  if (query.has('new')) return {};
  const name = query.get('edit');
  return name !== null && names.includes(name) ? { name } : null;
}

// sheetHref is a list's address with a form open on it, or with none: the rest of the address stays.
export function sheetHref(path: string, query: URLSearchParams | undefined, open: Open): string {
  const q = new URLSearchParams(query);
  q.delete('new');
  q.delete('edit');
  const rest = q.toString();
  const own = !open ? '' : open.name === undefined ? 'new' : `edit=${encodeURIComponent(open.name)}`;
  const parts = [rest, own].filter(Boolean);
  return `#/${path}${parts.length ? `?${parts.join('&')}` : ''}`;
}

// onPage says the address is the page path names ("channels", "observability/ingest"), whatever its query. path is
// written as an address writes it, each part encoded.
export function onPage(path: string): boolean {
  const now = parseHash(window.location.hash);
  return [now.path, ...now.rest].map(encodeURIComponent).join('/') === path;
}

// goTo opens a form, in the address, as a step of the history. Closing one is the router's closeSheet: back to the
// list when the list opened the form, in place of the form's entry when the address alone did, so Back never opens
// the form again. It leaves the address alone when it holds no form of this list any more (a save that was answered
// after the person went elsewhere): no form at all, or another page's, whose address says ?new or ?edit too.
export function goTo(path: string, query: URLSearchParams | undefined, open: Open): void {
  if (!open) {
    const now = parseHash(window.location.hash).query;
    if (!onPage(path) || (!now.has('new') && !now.has('edit'))) return;
  }
  (open ? navigate : closeSheet)(sheetHref(path, query, open));
}

// useWrite runs one write through o and keeps what the server said when it refused.
export function useWrite(o: Obs, onDone: () => void) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  async function run(change: Change, reason: string) {
    setBusy(true);
    setError(undefined);
    try {
      await o.writeObservability(change, reason);
      onDone();
    } catch (e) {
      setError(messageOf(e));
    } finally {
      setBusy(false);
    }
  }
  return { busy, error, run };
}

interface TestState { busy?: boolean; ok?: boolean; text?: string }

// sendTest posts a test route. A test that went through is said in a toast: sent, the sentence that names where
// it went, then what answered ("Sent a test to the channel ops-hook. It answered HTTP 200."). One that failed is
// answered as one line for its row, where the person can read it beside what failed. Without sent, both are lines.
async function sendTest(path: string, sent?: string): Promise<TestState> {
  try {
    const answer = await api.send<ExportTest | ChannelTest>('POST', path);
    if (!answer.ok || !sent) return testAnswer(answer);
    toast(`${sent} It answered HTTP ${answer.status}.`);
    return {};
  } catch (e) {
    return { ok: false, text: messageOf(e) };
  }
}

// useSendTest is Send test of one record.
export function useSendTest(path: string, sent?: string) {
  const [state, setState] = useState<TestState>({});
  async function run() {
    setState({ busy: true });
    setState(await sendTest(path, sent));
  }
  return { ...state, run };
}

// useSendTests is Send test of every row of a list, by the row's name: a table's cells are drawn by the table, so
// the list keeps each row's test. pathOf is a row's test route and sentOf the sentence of a test that went through.
export function useSendTests(pathOf: (name: string) => string, sentOf: (name: string) => string) {
  const [state, setState] = useState<Record<string, TestState>>({});
  const set = (name: string, s: TestState) => setState((all) => ({ ...all, [name]: s }));
  async function run(name: string) {
    set(name, { busy: true });
    set(name, await sendTest(pathOf(name), sentOf(name)));
  }
  return { of: (name: string): TestState => (Object.hasOwn(state, name) ? state[name] : {}), run };
}

// TestLine is what a Send test left for its row: a failed test's reason, in the kit's note.
export function TestLine({ ok, text }: { ok?: boolean; text?: string }) {
  if (!text) return null;
  return (
    <p className={ok ? 'note' : 'note warn'} role="status">
      <Icon name={ok ? 'check' : 'warn'} size={14} />
      <span>{text}</span>
    </p>
  );
}

// Held says in words what a sheet's filled button waits for, in the kit's note, under the field it is about.
export function Held({ id, text }: { id: string; text?: string }) {
  if (!text) return null;
  return (
    <p id={id} className="note" role="status">
      <Icon name="info" size={14} />
      <span>{text}</span>
    </p>
  );
}

// Refused is what the server said when it refused a write, in the kit's note.
export function Refused({ text }: { text?: string }) {
  if (!text) return null;
  return (
    <p className="note warn obs-refused" role="alert">
      <Icon name="warn" size={14} />
      <span>{text}</span>
    </p>
  );
}

// useNoted is what the two containers share: the note, the write that shows its refusal, and the toast that says
// it is done. onSubmit returns the change to write, or undefined when the form refused it. done is the toast: one
// sentence, verb first, with a period ("Created the channel ops-hook."). The form closes first, which may change
// the address, and the toast is said after.
function useNoted(o: Obs, onClose: () => void, onSubmit: () => Change | undefined, done: string) {
  const [reason, setReason] = useState('');
  const [reasonError, setReasonError] = useState<string>();
  const w = useWrite(o, () => {
    onClose();
    toast(done);
  });
  function submit(e: FormEvent) {
    e.preventDefault();
    const problem = reasonProblem(reason);
    setReasonError(problem);
    const change = onSubmit();
    if (change && !problem) void w.run(change, reason);
  }
  return { reason, setReason, reasonError, w, submit };
}

interface NotedProps {
  title: string;
  o: Obs;
  onClose(): void;
  onSubmit(): Change | undefined;
  done: string; // the toast when the write is done
  children?: ReactNode;
}

// FormSheet is a create or an edit form in a sheet: the fields under one heading (section, with hint under it),
// the note field last, and the one filled button in the sheet's bar. The button is outside the form, so it names
// the form it submits. ready is false while a new record lacks a required field: the button waits. heldBy is the
// id of the line among the fields that says in words what it waits for (Held), since a button that is off says
// nothing: the button is described by it.
export function FormSheet({ title, o, onClose, onSubmit, done, save, section, hint, ready = true, heldBy, children }: NotedProps & {
  save: string;
  section: string;
  hint?: string;
  ready?: boolean;
  heldBy?: string;
}) {
  const id = useId();
  const f = useNoted(o, onClose, onSubmit, done);
  return (
    <Sheet
      title={title}
      onClose={onClose}
      primary={<Button type="submit" form={id} variant="primary" disabled={f.w.busy || !ready} aria-describedby={ready ? undefined : heldBy}>{save}</Button>}
    >
      <form id={id} className="obs-form" onSubmit={f.submit} noValidate>
        <Section title={section} hint={hint}>
          {children}
          <NoteField value={f.reason} error={f.reasonError} onChange={f.setReason} />
        </Section>
        <Refused text={f.w.error} />
      </form>
    </Sheet>
  );
}

// FormDialog is a pick of one thing in a small dialog, with the note field last. It is drawn in the document's
// body, outside .obs, so it uses the dialog's own classes.
export function FormDialog({ title, o, onClose, onSubmit, done, save = 'Save', children }: NotedProps & { save?: string }) {
  const id = useId();
  const f = useNoted(o, onClose, onSubmit, done);
  return (
    <Dialog
      title={title}
      onClose={onClose}
      size="sm"
      aria-busy={f.w.busy || undefined}
      actions={<><Button onClick={onClose}>Cancel</Button><Button type="submit" form={id} variant="primary" disabled={f.w.busy}>{save}</Button></>}
    >
      <form id={id} className="obs-dlg" onSubmit={f.submit} noValidate>
        {children}
        <NoteField value={f.reason} error={f.reasonError} onChange={f.setReason} />
        {f.w.error && <div className="dlg-err" role="alert">{f.w.error}</div>}
      </form>
    </Dialog>
  );
}

// DeletePanel removes one entry of a map of the observability settings, after the kit's confirm in the failing
// red: it takes something away. The note is optional, and one a header cannot carry is said in the dialog.
export function DeletePanel({ o, what, name, field, onClose }: {
  o: Obs;
  what: string;
  name: string;
  field: 'exporters' | 'channels';
  onClose(): void;
}) {
  const [noteError, setNoteError] = useState<string>();
  const w = useWrite(o, () => {
    onClose();
    toast(`Deleted the ${what} ${name}.`);
  });
  return (
    <ConfirmDialog
      title={`Delete ${what} ${name}`}
      confirmLabel="Delete"
      danger
      note
      busy={w.busy}
      error={noteError ?? w.error}
      onClose={onClose}
      onConfirm={(note) => {
        const problem = reasonProblem(note);
        setNoteError(problem);
        if (problem) return;
        void w.run((x) => {
          const rest: Record<string, unknown> = { ...x[field] };
          delete rest[name];
          return { ...x, [field]: rest };
        }, note);
      }}
    >
      <p>This removes the {what} <span className="mono">{name}</span> from the settings. A revert of the change brings it back.</p>
    </ConfirmDialog>
  );
}
