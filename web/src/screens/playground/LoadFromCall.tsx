// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Load from call: fills the variables from the capture of a recent call of the first column's
// operation. A sensitive or zero-retention operation's calls have no capture, so none of them is
// offered.
import { useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { CallList, CallRow, CaptureText } from '../../api/types';
import { ago } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { Button, ErrorState, Panel } from '../../ui/kit';
import { variablesFromCapture } from './run';

const CUT = "This call's capture was cut short.";
const NONE = "This call's capture holds no variables.";

// shortId is an id's last 8 characters: a call id is a UUIDv7, whose first ones are its start time
// and repeat across calls made a minute apart.
const shortId = (id: string) => id.replace(/-/g, '').slice(-8);

export function LoadFromCall({ operation, onLoad }: { operation: string; onLoad: (values: Record<string, string>) => void }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button size="sm" disabled={!operation} title={operation ? undefined : "Set the first column's operation first"} onClick={() => setOpen(true)}>
        Load from call
      </Button>
      {open && <Calls operation={operation} onLoad={(v) => { onLoad(v); setOpen(false); }} onClose={() => setOpen(false)} />}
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

function Calls({ operation, onLoad, onClose }: { operation: string; onLoad: (values: Record<string, string>) => void; onClose: () => void }) {
  const list = useApi<CallList>('/admin/v1/calls', { operation, limit: 20 });
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();
  const calls = capturedCalls(list.data?.calls ?? []);

  async function pick(id: string) {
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

  let body;
  if (list.error) body = <ErrorState error={list.error} onRetry={list.reload} />;
  else if (!list.data) body = <p className="pg-note">Loading calls</p>;
  else if (!calls.length) body = <p className="pg-note">{`No recent call of ${operation} has a capture. Calls of a sensitive or zero-retention operation keep no capture.`}</p>;
  else {
    body = (
      <ul className="pg-calls" aria-label="Calls">
        {calls.map((c) => {
          const id = (c.call_id ?? c.id)!;
          return (
            <li key={id}>
              <button type="button" className="pg-callpick" title={id} disabled={busy} onClick={() => void pick(id)}>
                <span className="pg-when">{c.started_at ? ago(c.started_at) : ''}</span>
                <span>{c.model ? c.model + (c.vendor ? ` via ${c.vendor}` : '') : ''}</span>
                <span className="mono">{shortId(id)}</span>
              </button>
            </li>
          );
        })}
      </ul>
    );
  }

  return (
    <Panel title={`Load from a call of ${operation}`} onClose={onClose} className="pg-panel">
      <p className="pg-note">Pick a call to fill the variables with the values it was sent with.</p>
      {body}
      {problem && <p className="pg-err" role="alert">{problem}</p>}
    </Panel>
  );
}
