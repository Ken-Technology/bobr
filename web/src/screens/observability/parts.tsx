// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The pieces the exporter and channel tabs share: the Reason field, a write that shows its
// refusal, Send test, and the delete form.
import { type FormEvent, type ReactNode, useState } from 'react';
import { api } from '../../api/client';
import { Button, Field, Panel } from '../../ui/kit';
import { type ChannelTest, type ExportTest, messageOf, type Obs, type ObservabilitySettings, reasonProblem, testAnswer } from './observability';

type Change = (o: ObservabilitySettings) => ObservabilitySettings;

export function ReasonField({ value, error, onChange }: { value: string; error?: string; onChange(v: string): void }) {
  return (
    <Field label="Reason" error={error}>
      <input className="input" value={value} autoComplete="off" onChange={(e) => onChange(e.target.value)} />
    </Field>
  );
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

// useSendTest posts a test route and keeps its answer as one line.
export function useSendTest(path: string) {
  const [state, setState] = useState<{ busy?: boolean; ok?: boolean; text?: string }>({});
  async function run() {
    setState({ busy: true });
    try {
      setState(testAnswer(await api.send<ExportTest | ChannelTest>('POST', path)));
    } catch (e) {
      setState({ ok: false, text: messageOf(e) });
    }
  }
  return { ...state, run };
}

export function TestLine({ ok, text }: { ok?: boolean; text?: string }) {
  return text ? <div className={ok ? 'obs-test ok' : 'obs-test fail'} role="status">{text}</div> : null;
}

// FormPanel is a form in a panel with Save and Cancel, the Reason field last and the server's
// refusal under the buttons. onSubmit returns the change to write, or undefined when the form
// refused it.
export function FormPanel({ title, o, onClose, onSubmit, children, save = 'Save' }: {
  title: string;
  o: Obs;
  onClose(): void;
  onSubmit(): Change | undefined;
  children?: ReactNode;
  save?: string;
}) {
  const [reason, setReason] = useState('');
  const [reasonError, setReasonError] = useState<string>();
  const w = useWrite(o, onClose);
  function submit(e: FormEvent) {
    e.preventDefault();
    const problem = reasonProblem(reason);
    setReasonError(problem);
    const change = onSubmit();
    if (change && !problem) void w.run(change, reason);
  }
  return (
    <Panel title={title} onClose={onClose}>
      <form className="obs-fields" onSubmit={submit} noValidate>
        {children}
        <ReasonField value={reason} error={reasonError} onChange={setReason} />
        <div className="obs-acts">
          <Button type="submit" variant="primary" disabled={w.busy}>{save}</Button>
          <Button onClick={onClose}>Cancel</Button>
        </div>
        {w.error && <p className="obs-err" role="alert">{w.error}</p>}
      </form>
    </Panel>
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
    <FormPanel
      title={`Delete ${what} ${name}`}
      o={o}
      onClose={onClose}
      save="Delete"
      onSubmit={() => (x) => {
        const rest: Record<string, unknown> = { ...x[field] };
        delete rest[name];
        return { ...x, [field]: rest };
      }}
    >
      <p className="obs-plain">
        This removes the {what} <span className="mono">{name}</span> from the settings. A revert of the change brings it back.
      </p>
    </FormPanel>
  );
}
