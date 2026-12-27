// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The pieces the exporter and channel tabs share: a write that shows its refusal, Send test, the sheet
// a form opens in, the small dialog of a confirm, and the delete confirm.
import { type FormEvent, type ReactNode, useId, useState } from 'react';
import { api } from '../../api/client';
import { Dialog, Section } from '../../ui/form';
import { Button } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { Sheet } from '../../ui/Sheet';
import { toast } from '../../ui/Toast';
import { type ChannelTest, type ExportTest, messageOf, type Obs, type ObservabilitySettings, reasonProblem, testAnswer } from './observability';

type Change = (o: ObservabilitySettings) => ObservabilitySettings;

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

// useSendTest posts a test route. A test that went through is said in a toast: sent, the sentence that names where
// it went, then what answered ("Sent a test to the channel ops-hook. It answered HTTP 200."). One that failed stays
// as one line in its row, where the person can read it beside what failed. Without sent, both are the row's line.
export function useSendTest(path: string, sent?: string) {
  const [state, setState] = useState<{ busy?: boolean; ok?: boolean; text?: string }>({});
  async function run() {
    setState({ busy: true });
    try {
      const answer = await api.send<ExportTest | ChannelTest>('POST', path);
      if (answer.ok && sent) {
        toast(`${sent} It answered HTTP ${answer.status}.`);
        setState({});
      } else {
        setState(testAnswer(answer));
      }
    } catch (e) {
      setState({ ok: false, text: messageOf(e) });
    }
  }
  return { ...state, run };
}

export function TestLine({ ok, text }: { ok?: boolean; text?: string }) {
  return text ? <div className={ok ? 'obs-test ok' : 'obs-test fail'} role="status">{text}</div> : null;
}

// useNoted is what the two containers share: the note, the write that shows its refusal, and the toast that says
// it is done. onSubmit returns the change to write, or undefined when the form refused it. done is the toast: one
// sentence, verb first, with a period ("Created the channel ops-hook.").
function useNoted(o: Obs, onClose: () => void, onSubmit: () => Change | undefined, done: string) {
  const [reason, setReason] = useState('');
  const [reasonError, setReasonError] = useState<string>();
  const w = useWrite(o, () => {
    toast(done);
    onClose();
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
// the form it submits. ready is false while a new record lacks a required field: the button waits.
export function FormSheet({ title, o, onClose, onSubmit, done, save, section, hint, ready = true, children }: NotedProps & {
  save: string;
  section: string;
  hint?: string;
  ready?: boolean;
}) {
  const id = useId();
  const f = useNoted(o, onClose, onSubmit, done);
  return (
    <Sheet
      title={title}
      onClose={onClose}
      primary={<Button type="submit" form={id} variant="primary" disabled={f.w.busy || !ready}>{save}</Button>}
    >
      <form id={id} onSubmit={f.submit} noValidate>
        <Section title={section} hint={hint}>
          {children}
          <NoteField value={f.reason} error={f.reasonError} onChange={f.setReason} />
        </Section>
        {f.w.error && <p className="obs-err" role="alert">{f.w.error}</p>}
      </form>
    </Sheet>
  );
}

// FormDialog is a confirm, or a pick of one thing, in a small dialog, with the note field last. It is drawn in the
// document's body, outside .obs, so it uses the dialog's own classes.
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

// DeletePanel removes one entry of a map of the observability settings.
export function DeletePanel({ o, what, name, field, onClose }: {
  o: Obs;
  what: string;
  name: string;
  field: 'exporters' | 'channels';
  onClose(): void;
}) {
  return (
    <FormDialog
      title={`Delete ${what} ${name}`}
      o={o}
      onClose={onClose}
      save="Delete"
      done={`Deleted the ${what} ${name}.`}
      onSubmit={() => (x) => {
        const rest: Record<string, unknown> = { ...x[field] };
        delete rest[name];
        return { ...x, [field]: rest };
      }}
    >
      <div className="dlg-text">
        <p>This removes the {what} <span className="mono">{name}</span> from the settings. A revert of the change brings it back.</p>
      </div>
    </FormDialog>
  );
}
