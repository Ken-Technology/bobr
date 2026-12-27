// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One column's answer: its text as the kit's message card, its model and vendor as tags that open their pages,
// the measures of the call (tokens in and out, cost, duration, the prompt version) as chips, or its refusal. The
// request the call was sent with opens under it, a message card per message.
import { useState } from 'react';
import { href } from '../../shell/route';
import { Chip, CostChip, DurationChip, TokensChip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import { Button } from '../../ui/kit';
import { MessageCard } from '../../ui/MessageCard';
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
      <MessageCard role="assistant" text={textOf(result.response?.content)} aria-label="Answer" />
      <div className="pg-meta">
        {result.model && <EntityLink kind="model" name={result.model} variant="tag" />}
        {result.vendor && <EntityLink kind="vendor" name={result.vendor} variant="tag" />}
        {/* Every call has a variant, default when the operation splits none: only another one is news. */}
        {result.variant && result.variant !== 'default' && <Chip>{`variant ${result.variant}`}</Chip>}
        <TokensChip n={u.input_tokens ?? 0} dir="in" />
        <TokensChip n={u.output_tokens ?? 0} dir="out" />
        <CostChip usd={result.cost_usd} />
        <DurationChip ms={result.latency_ms} />
        {v !== undefined && <Chip>{v === 0 ? 'draft' : `v${v}`}</Chip>}
      </div>
      <div className="pg-acts">
        <Button size="xs" aria-expanded={open} onClick={() => setOpen(!open)}>Request</Button>
        {call}
      </div>
      {open && result.request && (
        <div className="pg-req" role="group" aria-label="Request">
          {result.request.system?.length ? <MessageCard role="system" text={textOf(result.request.system)} format="code" /> : null}
          {result.request.messages.map((m, i) => (
            <MessageCard key={i} role={m.role} text={textOf(m.content)} format="code" />
          ))}
        </div>
      )}
    </div>
  );
}
