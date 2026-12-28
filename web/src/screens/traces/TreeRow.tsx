// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One row of the step tree: a span, a gateway call node, a span merged with its one call node ("through
// bobr"), or the "show N more" row of a folded node. The row's button picks it. A row reads, from the
// left: the step's status mark (every step has one), its kind in a tile, its name with the model it
// called, and under the name one line of small chips that never wraps: how long it took, why it failed
// or that it was retried, its tokens and its cost. This file also says what a step is in words (rowOf,
// TYPE_WORD, StepName, StepChips), so the step's detail, the timeline and the phone's step picker read as its
// row does. The tree is a list, and a row says where it is in it as a list item can: how deep (aria-level), and
// which of how many steps under its parent (aria-posinset, aria-setsize). The tree's own roles (tree, treeitem)
// are not used: a treeitem cannot be the button a row is.
import type { CSSProperties, ReactElement } from 'react';
import { count } from '../../lib/format';
import { Chip, DurationChip, TokensChip } from '../../ui/Chip';
import { Icon, type IconName } from '../../ui/kit';
import { countText } from '../../ui/listTools';
import { StatusMark } from '../../ui/StatusIcon';
import { CallCost, hasCost } from '../calls/CallCost';
import { errorWords } from '../calls/calls';
import { type CallNode, type TraceSpan, type TreeItem, TYPE_ICON } from './traces';

export type StepItem = Exclude<TreeItem, { kind: 'more' }>;

// TYPE_WORD is a step's type as a person reads it; "call" is a gateway call that no span of the app wraps.
export const TYPE_WORD: Record<TraceSpan['type'] | 'call', string> = {
  agent: 'Agent', generation: 'Model call', embedding: 'Embedding', tool: 'Tool', retriever: 'Retrieval', chain: 'Chain',
  evaluator: 'Evaluator', guardrail: 'Guardrail', event: 'Event', span: 'Step', call: 'Call',
};

// The tile's icon: the type's own, with the kit's model and tool icons where a step calls one.
const KIND_ICON: Record<string, IconName> = { ...TYPE_ICON, generation: 'model', tool: 'tool', call: 'calls' };
export const kindIcon = (type: string): IconName => KIND_ICON[type] ?? 'hist';

// The tokens of a span's subtree or of a call, its five counts summed.
const tokensOf = (m: TraceSpan | CallNode) =>
  (m.input_tokens ?? 0) + (m.cache_read_tokens ?? 0) + (m.cache_write_tokens ?? 0) + (m.reasoning_tokens ?? 0) + (m.output_tokens ?? 0);

// StepRow is one step as its row says it, read once from the span and the call node the row holds.
export interface StepRow {
  span?: TraceSpan;
  node?: CallNode;
  id: string; // what the address calls the step: a span's id, or the call's for a step through bobr
  type: TraceSpan['type'] | 'call';
  name: string;
  model?: string; // the model the step called, when its name does not say it already
  ms: number; // the step's own time: the app's span around a call, else the call's
  tokens: number;
  costUsd: number;
  priced: boolean; // it has a cost to show: a call's as the calls list decides (hasCost), a span's above zero
  status: string;
  ended: boolean;
  failed: boolean;
  reason?: string; // why it failed, in a word or two
  again?: string; // "fell back" or "retried": it ended well on a later attempt
  fellFrom?: string; // a call that fell back: the vendor that was tried first
  fellTo?: string; // and the vendor that answered, when it is another one
}

// rowOf reads a row. A call's own numbers when the row has one, else the span's sums over its subtree; the
// time is the step's, so the row, the timeline's bar and the detail's first chip are one measure.
export function rowOf(item: StepItem): StepRow {
  const span = item.kind === 'span' ? item.span : undefined;
  const node = item.kind === 'call' ? item.node : item.call;
  const m = node ?? span!;
  const failed = span?.status === 'error' || node?.status === 'error';
  const name = span ? span.name : node!.operation;
  const model = node?.model || span?.model;
  const lastKind = node?.attempts.filter((a) => a.error_kind).at(-1)?.error_kind;
  // A call's error kind in the calls screen's words, lower case as a chip is; a span's error type as it is.
  const reason = !failed ? undefined : node?.status === 'error' && lastKind ? errorWords(lastKind).replace(/^[A-Z]/, (c) => c.toLowerCase()) : span?.error_type || undefined;
  // A call that fell back names the vendor tried first and the one that answered, when they differ: a later
  // tier of the same vendor is a fallback with one vendor, and names none.
  const [tried, answered] = [node?.attempts[0]?.vendor, node?.attempts.at(-1)?.vendor];
  const fell = !failed && !!node?.fell_back && !!tried && !!answered && tried !== answered;
  return {
    ...(fell && { fellFrom: tried, fellTo: answered }),
    span, node, id: node ? node.call_id : span!.span_id, type: span ? span.type : 'call', name, model: model && !name.includes(model) ? model : undefined,
    ms: span ? span.latency_ms : node!.latency_ms, tokens: tokensOf(m), costUsd: m.cost_usd, priced: node ? hasCost(node.cost_usd, node.status) : m.cost_usd > 0,
    status: failed ? 'error' : node ? node.status : span!.status, ended: node ? true : !!span!.ended_at, failed, reason,
    again: failed || !node ? undefined : node.fell_back ? 'fell back' : node.attempts.length > 1 ? 'retried' : undefined,
  };
}

// StepName is a step's name as every place writes it: the name, then the model it called in the code font.
export function StepName({ row }: { row: StepRow }): ReactElement {
  return <>{row.name}{row.model && <> <span className="mono">{row.model}</span></>}</>;
}

// stepStatus is what a step's StatusMark takes. A step that ended with no status of its own passed
// (ui/status.ts). One that did not fail itself while below steps under it did went on after them: it
// recovered, and its mark says how many failed.
export function stepStatus(row: StepRow, below = 0): { value: string; ended: boolean; label?: string } {
  if (row.failed || !below) return { value: row.status, ended: row.ended };
  return { value: 'recovered', ended: row.ended, label: `Recovered: ${countText(below, below, 'steps')} under it failed` };
}

// fellWords says a fallback in a sentence, "Fell back from fake-a to fake-b": the chip's tooltip, and the name of
// the two vendor tags in the step's header. Nothing for a step that did not fall back to another vendor.
export const fellWords = (row: Pick<StepRow, 'fellFrom' | 'fellTo'>): string | undefined =>
  (row.fellFrom && row.fellTo ? `Fell back from ${row.fellFrom} to ${row.fellTo}` : undefined);

// StepChips is a step's measures, in the order a narrow row keeps them: the time, why it failed or that a later
// attempt answered, the tokens and the cost. A call with no cost recorded shows a dash for it, a span with none
// nothing. Why a step failed is a red chip, as the trace list's chip of the failed step is; its time stays
// plain: the step's state is not about how long it took. "fell back" says from which vendor to which when it is
// hovered, and the step's header draws the two as tags (StepDetail.tsx). What bobr did on the way follows:
// the budget, through bobr, the cache; a narrow row drops those. With all, a step's own header, the budget and
// the cache always show and "through bobr" is left out: the header says it after its tags (StepKind), so the
// measures keep their line. size sm is the tree row's 20px chip. costDigits is the digits after the point of every
// cost in the tree, for a row of it and for the step it opens, so a step's cost reads the same in both.
export function StepChips({ row, size, all, costDigits }: { row: StepRow; size?: 'md' | 'sm'; all?: boolean; costDigits?: number }): ReactElement {
  const node = row.node;
  const budget = typeof node?.budget_action === 'string' ? node.budget_action : '';
  const extra = all ? undefined : 'tv-x';
  return (
    <>
      <DurationChip ms={row.ms} size={size} />
      {row.reason && <Chip size={size} tone="fail" className="tv-why" title={row.reason}>{row.reason}</Chip>}
      {row.again && <Chip tone="warn" size={size} title={fellWords(row)}>{row.again}</Chip>}
      {row.tokens > 0 && <TokensChip n={row.tokens} size={size} />}
      {(row.priced || node) && <CallCost usd={row.costUsd} status={node?.status} size={size} digits={costDigits} />}
      {budget && <Chip tone="warn" size={size} className={extra} title={typeof node!.budget_name === 'string' ? node!.budget_name : undefined}>{`budget ${budget}`}</Chip>}
      {row.span && node && !all && <Chip size={size} className={extra}>through bobr</Chip>}
      {node?.cache_status && node.cache_status !== 'off' && <Chip size={size} className={extra}>{`cache ${node.cache_status}`}</Chip>}
    </>
  );
}

// kindWords is what kind of step a row is, in words: its type, and that it went through bobr when a call of
// bobr's is behind the app's span ("Model call, through bobr"). The tree row's tile and the detail's are named by it.
export function kindWords(row: StepRow): string {
  const word = TYPE_WORD[row.type] ?? row.type;
  return row.span && row.node ? `${word}, through bobr` : word;
}

// StepKind is what a step's header says of its kind in words: that it went through bobr, as a plain chip of the line
// it is put in (the header's tags, or its measures when it has no tags). Its type is not a chip among them: the tile
// before the step's name is the type, by icon, name and tooltip (kindWords), as in the tree's row, and Attributes
// names it in its first row. Nothing for a step that did not go through bobr. bare is not read: a caller that still
// passes it changes nothing.
export function StepKind({ row }: { row: StepRow; bare?: boolean }): ReactElement | null {
  return row.span && row.node ? <Chip>through bobr</Chip> : null;
}

const depthOf = (depth: number) => ({ '--depth': depth }) as CSSProperties;

// selected marks the picked row. below is how many steps under it failed; kids says the row has steps
// under it and open that they show (Left and Right fold and unfold them, TraceBody); stop makes it the
// tree's one tab stop. On a "more" row, folded says the person folded the steps away, so it offers all of
// them back. place is where the row is in the tree, for a screen reader: its level, from 1, and its place among
// the steps under its parent with how many they are; a "more" row has a level only. costDigits is the tree's
// (StepChips).
export function TreeRow({ item, selected, onSelect, onMore, below, kids, open, stop, folded, place, costDigits }: {
  item: TreeItem;
  selected: boolean;
  onSelect(): void;
  onMore(parent: string): void;
  below?: number;
  kids?: boolean;
  open?: boolean;
  stop?: boolean;
  folded?: boolean;
  place?: { level: number; pos?: number; size?: number };
  costDigits?: number;
}) {
  if (item.kind === 'more') {
    return (
      <li className="tv-row tv-more" style={depthOf(item.depth)} aria-level={place?.level}>
        <button type="button" className="tv-main" tabIndex={stop ? 0 : -1} onClick={() => onMore(item.parent)}>
          {folded ? `Show ${countText(item.hidden, item.hidden, 'steps')}` : `show ${count(item.hidden)} more`}
        </button>
      </li>
    );
  }
  const row = rowOf(item);
  const kind = kindWords(row);
  return (
    <li className={`tv-row${row.failed ? ' failed' : ''}${selected ? ' sel' : ''}`} style={depthOf(item.depth)}
      aria-level={place?.level} aria-posinset={place?.pos} aria-setsize={place?.size}>
      <button type="button" className="tv-main" aria-pressed={selected} aria-expanded={kids ? !!open : undefined} tabIndex={stop ? 0 : -1} onClick={onSelect}>
        <StatusMark {...stepStatus(row, below)} className="tv-si" />
        <span className="tv-kind" role="img" aria-label={kind} title={kind}><Icon name={kindIcon(row.type)} size={12} /></span>
        <span className="tv-t">
          <b className="tv-name"><StepName row={row} /></b>
          <span className="chips one tv-chips"><StepChips row={row} size="sm" costDigits={costDigits} /></span>
        </span>
      </button>
    </li>
  );
}
