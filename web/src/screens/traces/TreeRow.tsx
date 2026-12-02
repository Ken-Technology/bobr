// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One row of the trace tree: a span, a gateway call node, a span merged with its one call node
// ("through bobr"), or the "show N more" row of a folded node. The row's button selects it.
import type { CSSProperties } from 'react';
import { count, duration, money } from '../../lib/format';
import { href } from '../../shell/route';
import { Icon, type IconName, Pill, Status } from '../../ui/kit';
import { type CallAttempt, type CallNode, splitPrompt, type TreeItem, TYPE_ICON } from './traces';

const TONE = { ok: 'ok', error: 'fail', unset: 'none' } as const;
// A call's or an attempt's status: ok, error, or another word (refused) in amber.
const callTone = (s: string) => (s === 'ok' ? 'ok' : s === 'error' ? 'fail' : 'warn');

const depthOf = (depth: number) => ({ '--depth': depth }) as CSSProperties;

function Type({ icon, label }: { icon: IconName; label: string }) {
  return <span className="tv-type"><Icon name={icon} size={14} />{label}</span>;
}

// CallFacts is a call node's status, latency, cost and model, and what bobr did on the way.
function CallFacts({ node }: { node: CallNode }) {
  const budget = typeof node.budget_action === 'string' ? node.budget_action : '';
  return (
    <>
      <Status tone={callTone(node.status)}>{node.status}</Status>
      <span className="tv-ms">{duration(node.latency_ms)}</span>
      <span className="tv-cost">{money(node.cost_usd)}</span>
      {node.model && <span className="tv-model mono">{node.model}</span>}
      {node.fell_back && <Pill tone="amber">fell back</Pill>}
      {node.cache_status && node.cache_status !== 'off' && <span className="tv-cache">cache {node.cache_status}</span>}
      {budget && <Pill tone="amber" title={typeof node.budget_name === 'string' ? node.budget_name : undefined}>budget {budget}</Pill>}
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
  const failed = span?.status === 'error' || node?.status === 'error';
  const prompt = splitPrompt(node?.prompt);
  return (
    <li className={`tv-row${failed ? ' failed' : ''}${selected ? ' sel' : ''}`} style={depthOf(item.depth)}>
      <button type="button" className="tv-main" aria-pressed={selected} onClick={onSelect}>
        {span ? <Type icon={TYPE_ICON[span.type] ?? 'hist'} label={span.type} /> : <Type icon="calls" label="call" />}
        <span className="tv-name">{span ? span.name : node!.operation}</span>
        {span && node && <Pill tone="violet">through bobr</Pill>}
        {node ? <CallFacts node={node} /> : span && (
          <>
            <Status tone={TONE[span.status]}>{span.status}</Status>
            <span className="tv-ms">{duration(span.latency_ms)}</span>
            {span.cost_usd > 0 && <span className="tv-cost">{money(span.cost_usd)}</span>}
            {span.model && <span className="tv-model mono">{span.model}</span>}
          </>
        )}
      </button>
      {node && (prompt || node.attempts.length > 0) && (
        <div className="tv-sub">
          {prompt && (
            <a className="tv-prompt mono" href={`${href('prompts', prompt.name)}?version=${encodeURIComponent(prompt.version)}`}>{node.prompt}</a>
          )}
          {node.attempts.map((a) => <Attempt key={a.row_id || a.span_id} a={a} />)}
        </div>
      )}
    </li>
  );
}
