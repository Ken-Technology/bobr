// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Load from call: fills the variables from the capture of a recent call of the first column's
// operation, picked in a sheet. A sensitive or zero-retention operation's calls have no capture, so
// none of them is offered. With no operation set the sheet says so: the button is never off without a word.
import { useMemo, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { CallList, CallRow, CaptureText } from '../../api/types';
import { ago } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { Section } from '../../ui/form';
import { type Column, DataTable } from '../../ui/DataTable';
import { callsHref } from '../../ui/EntityLink';
import { Button, EmptyState } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { Sheet } from '../../ui/Sheet';
import { variablesFromCapture } from './run';

const CUT = "This call's capture was cut short.";
const NONE = "This call's capture holds no variables.";

const idOf = (c: CallRow) => (c.call_id ?? c.id)!;

// onSetOperation puts the focus in the field that names the operation: the sheet's next step while none is set.
export function LoadFromCall({ operation, onLoad, onSetOperation }: {
  operation: string; onLoad: (values: Record<string, string>) => void; onSetOperation?: () => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button size="sm" onClick={() => setOpen(true)}>Load from call</Button>
      {open && <Calls operation={operation} onLoad={(v) => { onLoad(v); setOpen(false); }} onClose={() => setOpen(false)}
        onSetOperation={onSetOperation && (() => {
          setOpen(false);
          // After the sheet is gone: it gives the focus back to the button that opened it.
          window.setTimeout(onSetOperation, 0);
        })} />}
    </>
  );
}

// capturedCalls are the calls of rows that kept a capture and are not sensitive, each once, newest
// first. The capture sits on a call's last attempt.
function capturedCalls(rows: CallRow[]): CallRow[] {
  const seen = new Set<string>();
  return rows.filter((r) => {
    const id = r.call_id ?? r.id;
    if (!id || !r.has_capture || r.sensitive === true || seen.has(id)) return false;
    seen.add(id);
    return true;
  });
}

// A call is its time, its model and vendor, and its whole id: two calls made a minute apart differ only at its end.
const COLUMNS: Column<CallRow>[] = [
  { key: 'when', header: 'When', cell: (c) => (c.started_at ? ago(c.started_at) : null) },
  { key: 'model', header: 'Model', mono: true, phoneLabel: true, cell: (c) => c.model || null },
  { key: 'vendor', header: 'Vendor', mono: true, phoneLabel: true, cell: (c) => c.vendor || null },
  { key: 'id', header: 'Call', mono: true, phoneLabel: false, cell: idOf },
];

function Calls({ operation, onLoad, onClose, onSetOperation }: {
  operation: string; onLoad: (values: Record<string, string>) => void; onClose: () => void; onSetOperation?: () => void;
}) {
  const list = useApi<CallList>(operation ? '/admin/v1/calls' : null, { operation, limit: 20 });
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  const calls = useMemo(() => capturedCalls(list.data?.calls ?? []), [list.data]);

  async function pick(id: string) {
    if (busy) return;
    setBusy(true);
    setProblem(undefined);
    try {
      const capture = await api.get<CaptureText>(`/admin/v1/calls/${encodeURIComponent(id)}/capture`);
      const values = variablesFromCapture(capture.request);
      if (values) onLoad(values);
      else setProblem(capture.truncated ? CUT : NONE);
    } catch (e) {
      setProblem(e instanceof ApiError ? e.message : 'Something went wrong.');
    } finally {
      setBusy(false);
    }
  }

  return (
    <Sheet title={operation ? `Load from a call of ${operation}` : 'Load from a call'} cancelLabel="Close" onClose={onClose} initialFocus="title" className="pg-load"
      footer={problem && <p className="pg-err" role="alert">{problem}</p>}>
      {operation ? (
        <Section title="Recent calls" hint="Pick a call to fill the variables with the values it was sent with.">
          <ListBody label="Calls" rows={4} loading={!list.data && !list.error} error={list.error} onRetry={list.reload} count={calls.length}
            noun={['call with a capture', 'calls with a capture']}
            empty={{
              icon: 'calls',
              title: `No recent call of ${operation} has a capture`,
              body: 'Calls of a sensitive or zero-retention operation keep no capture.',
              link: { label: 'Open its calls', href: callsHref({ operation }) },
            }}>
            <DataTable label="Calls" rows={calls} columns={COLUMNS} rowKey={idOf} onRowClick={(c) => void pick(idOf(c))} />
          </ListBody>
        </Section>
      ) : (
        <EmptyState icon="ops" title="Set an operation first" action={onSetOperation && <Button onClick={onSetOperation}>Set the operation</Button>}>
          Calls are listed by operation. Set the Operation of column 1, then load the variables of one of its calls.
        </EmptyState>
      )}
    </Sheet>
  );
}
