// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One column's answer: its text, model, tokens, cost and latency, or its refusal.
import { useState } from 'react';
import { duration, money, tokens } from '../../lib/format';
import { href } from '../../shell/route';
import { Button } from '../../ui/kit';
import type { ColumnResult } from './run';

type Part = { type: string; text?: string };
const textOf = (parts: Part[] | undefined) => (parts ?? []).filter((p) => p.type === 'text' && p.text).map((p) => p.text).join('\n');

const CAP_HINT = 'Raise tests.playground_daily_cap_usd (or tests.daily_cap_usd, which counts every test call) in the project settings, or wait for tomorrow.';

export function Result({ result }: { result: ColumnResult }) {
  const [open, setOpen] = useState(false);
  const call = result.call_id && <a className="ent mono pg-call" href={href('calls', result.call_id)}>{result.call_id}</a>;

  const e = result.error;
  if (e) {
    return (
      <div className="pg-res err">
        <p className="pg-res-t">{e.code === 'budget_exceeded' ? 'Test spend cap reached' : `${e.status} ${e.code}`}</p>
        <p className="pg-res-m">{e.message}</p>
        {e.code === 'budget_exceeded' && <p className="pg-note">{CAP_HINT}</p>}
        {call}
      </div>
    );
  }

  const u = result.usage ?? {};
  const v = result.prompt?.version;
  return (
    <div className="pg-res">
      <pre className="pg-answer">{textOf(result.response?.content)}</pre>
      <div className="pg-meta">
        {/* Every call has a variant, default when the operation splits none: only another one is news. */}
        {result.model && <span>{result.model + (result.vendor ? ` via ${result.vendor}` : '') + (result.variant && result.variant !== 'default' ? `, variant ${result.variant}` : '')}</span>}
        <span>{`${tokens(u.input_tokens ?? 0)} in`}</span>
        <span>{`${tokens(u.output_tokens ?? 0)} out`}</span>
        <span>{money(result.cost_usd)}</span>
        <span>{duration(result.latency_ms)}</span>
        {v !== undefined && <span>{v === 0 ? 'draft' : `v${v}`}</span>}
      </div>
      <div className="pg-acts">
        <Button size="xs" aria-expanded={open} onClick={() => setOpen(!open)}>Request</Button>
        {call}
      </div>
      {open && result.request && (
        <div className="pg-req">
          {result.request.system?.length ? <pre><b>system</b>{'\n' + textOf(result.request.system)}</pre> : null}
          {result.request.messages.map((m, i) => (
            <pre key={i}><b>{m.role}</b>{'\n' + textOf(m.content)}</pre>
          ))}
        </div>
      )}
    </div>
  );
}
