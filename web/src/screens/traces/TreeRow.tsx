// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One row of the step tree: a span, a gateway call node, a span merged with its one call node
// ("through bobr"), or the "show N more" row of a folded node. The row's button picks it. A row is the
// kind's icon in a tile, the name, and its measures as chips; a status icon shows only when the step did
// not end ok.
import type { CSSProperties } from 'react';
import { count, duration, money } from '../../lib/format';
import { href } from '../../shell/route';
import { Chip, CostChip, DurationChip, TokensChip } from '../../ui/Chip';
import { Icon, Status } from '../../ui/kit';
import { StatusIcon } from '../../ui/StatusIcon';
import { type CallAttempt, type CallNode, splitPrompt, type TraceSpan, type TreeItem, TYPE_ICON } from './traces';

// A call's or an attempt's status: ok, error, or another word (refused) in amber.
const callTone = (s: string) => (s === 'ok' ? 'ok' : s === 'error' ? 'fail' : 'warn');

const depthOf = (depth: number) => ({ '--depth': depth }) as CSSProperties;

// The tokens of a span's subtree or of a call, its five counts summed.
const tokensOf = (m: TraceSpan | CallNode) =>
  (m.input_tokens ?? 0) + (m.cache_read_tokens ?? 0) + (m.cache_write_tokens ?? 0) + (m.reasoning_tokens ?? 0) + (m.output_tokens ?? 0);

// CallChips is a call node's model and what bobr did on the way.
function CallChips({ node }: { node: CallNode }) {
  const budget = typeof node.budget_action === 'string' ? node.budget_action : '';
  return (
    <>
      {node.model && <Chip mono>{node.model}</Chip>}
      {node.fell_back && <Chip tone="warn">fell back</Chip>}
      {node.cache_status && node.cache_status !== 'off' && <Chip>{`cache ${node.cache_status}`}</Chip>}
      {budget && <Chip tone="warn" title={typeof node.budget_name === 'string' ? node.budget_name : undefined}>{`budget ${budget}`}</Chip>}
    </>
  );
}

// Attempt is one ledger row of the call; tiers count from 0, as the ledger and the calls screen count them.
function Attempt({ a }: { a: CallAttempt }) {
  return (
    <div className="tv-at">
      <span className="tv-tier">Tier {a.tier}</span>
      <span>{a.vendor}</span>
      <span className="mono muted">{a.vendor_model}</span>
      <Status tone={callTone(a.status)}>{a.status}</Status>
      {a.error_kind && <span className="mono">{a.error_kind}</span>}
      <span className="tv-ms">{duration(a.latency_ms)}</span>
      <span className="tv-cost">{money(a.cost_usd)}</span>
    </div>
  );
}

export function TreeRow({ item, selected, onSelect, onMore }: {
  item: TreeItem;
  selected: boolean;
  onSelect(): void;
  onMore(parent: string): void;
}) {
  if (item.kind === 'more') {
    return (
      <li className="tv-row tv-more" style={depthOf(item.depth)}>
        <button type="button" className="tv-main" onClick={() => onMore(item.parent)}>show {count(item.hidden)} more</button>
      </li>
    );
  }
  const span = item.kind === 'span' ? item.span : undefined;
  const node = item.kind === 'call' ? item.node : item.call;
  // A call's own numbers when the row has one, else the span's sums over its subtree.
  const m = node ?? span!;
  const failed = span?.status === 'error' || node?.status === 'error';
  const status = failed ? 'error' : node ? node.status : span!.status;
  const used = tokensOf(m);
  const type = span ? span.type : 'call';
  const prompt = splitPrompt(node?.prompt);
  return (
    <li className={`tv-row${failed ? ' failed' : ''}${selected ? ' sel' : ''}`} style={depthOf(item.depth)}>
      <button type="button" className="tv-main" aria-pressed={selected} onClick={onSelect}>
        <span className="tv-kind" role="img" aria-label={type} title={type}><Icon name={span ? TYPE_ICON[span.type] ?? 'hist' : 'calls'} size={12} /></span>
        <span className="tv-t">
          <b className="tv-name">{span ? span.name : node!.operation}</b>
          <span className="tv-chips">
            <DurationChip ms={m.latency_ms} />
            {used > 0 && <TokensChip n={used} />}
            {(node || m.cost_usd > 0) && <CostChip usd={m.cost_usd} />}
            {span && node && <Chip>through bobr</Chip>}
            {node ? <CallChips node={node} /> : span!.model && <Chip mono>{span!.model}</Chip>}
          </span>
        </span>
        {/* A span that set no status (unset) ended as far as anyone said; only an error or a refusal is marked. */}
        {status !== 'ok' && status !== 'unset' && <span className="tv-end"><StatusIcon tone={failed ? 'fail' : 'warn'} label={status} /></span>}
      </button>
      {node && (prompt || node.attempts.length > 0) && (
        <div className="tv-sub">
          {prompt && (
            <a className="ent mono tv-prompt" href={`${href('prompts', prompt.name)}?version=${encodeURIComponent(prompt.version)}`}>{node.prompt}</a>
          )}
          {node.attempts.map((a) => <Attempt key={a.row_id || a.span_id} a={a} />)}
        </div>
      )}
    </li>
  );
}
