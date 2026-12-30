// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The trace view's pure parts: reading a trace, placing its spans and gateway calls in the tree,
// and fetching a span's media.
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { storedKey } from '../../session/key';
import type { IconName } from '../../ui/kit';

export type TraceDetail = components['schemas']['TraceDetail'];
export type TraceSpan = components['schemas']['TraceSpan'];
export type CallNode = components['schemas']['CallNode'];
export type CallAttempt = components['schemas']['CallNodeAttempt'];
export type SpanDetail = components['schemas']['SpanDetail'];

export const TRACE_ID = /^(?!0{32}$)[0-9a-f]{32}$/;

// FOLD is the most children a node shows before a "show N more" row.
export const FOLD = 200;

export const TYPE_ICON: Record<TraceSpan['type'], IconName> = {
  agent: 'bot', generation: 'prompt', embedding: 'layers', tool: 'settings', retriever: 'search', chain: 'stack',
  evaluator: 'scale', guardrail: 'lock', event: 'pulse', span: 'hist',
};

export function getTrace(id: string): Promise<TraceDetail> {
  return api.get<TraceDetail>(`/admin/v1/traces/${encodeURIComponent(id)}`);
}

export interface TreeRow { span: TraceSpan; depth: number }

// treeRows is each span with its depth, from the parent_span_id links, in the order the API sends
// them (parents before children, the root first at depth 0). A span whose parent is not in the
// list hangs under the root, at depth 1.
export function treeRows(spans: TraceSpan[]): TreeRow[] {
  const depth = new Map<string, number>();
  return spans.map((span, i) => {
    const parent = span.parent_span_id ? depth.get(span.parent_span_id) : undefined;
    const d = i === 0 ? 0 : parent === undefined ? 1 : parent + 1;
    depth.set(span.span_id, d);
    return { span, depth: d };
  });
}

// A tree row: a span (with the call node it is merged with, see buildTree), a call node, or the
// "show N more" row of a folded node, parent being that node's span id ("" for the top level).
export type TreeItem =
  | { kind: 'span'; span: TraceSpan; depth: number; call?: CallNode }
  | { kind: 'call'; node: CallNode; depth: number }
  | { kind: 'more'; parent: string; hidden: number; depth: number };

type SpanNode = { kind: 'span'; span: TraceSpan };
type Node = SpanNode | { kind: 'call'; node: CallNode };

const idOf = (n: Node) => (n.kind === 'span' ? n.span.span_id : n.node.node_id);
const startOf = (n: Node) => Date.parse((n.kind === 'span' ? n.span.started_at : n.node.started_at) as string) || 0;
const byStart = (a: Node, b: Node) => startOf(a) - startOf(b) || (idOf(a) < idOf(b) ? -1 : idOf(a) > idOf(b) ? 1 : 0);

// buildTree is the tree's rows, depth first. A node's children are the spans and call nodes whose
// parent_span_id is its span_id, by start time, ties by id. A span or call node whose parent is
// not a span of the trace hangs under the first root, at depth 1; with no span, call nodes are the
// roots. Spans a parent cycle hides from every root follow the tree, each cycle under the first
// root, as the server orders them. A via_gateway span whose only child is one call node is one row
// carrying the node. A node with more than FOLD children shows the first FOLD and a "more" row,
// unless open holds its id. The walk keeps its own stack, so a deep trace cannot overflow the call stack.
export function buildTree(detail: Pick<TraceDetail, 'spans' | 'calls'>, open: Set<string>): TreeItem[] {
  const ids = new Set(detail.spans.map((s) => s.span_id));
  const spans: SpanNode[] = detail.spans.map((span) => ({ kind: 'span', span }));
  // With no root span, the earliest span whose parent is not stored stands in for one; in a parent
  // cycle, the earliest span.
  let roots = spans.filter((n) => !n.span.parent_span_id).sort(byStart);
  if (!roots.length) {
    const orphans = spans.filter((n) => !ids.has(n.span.parent_span_id));
    roots = (orphans.length ? orphans : [...spans]).sort(byStart).slice(0, 1);
  }
  const first = roots.length ? roots[0].span.span_id : '';
  const isRoot = new Set<Node>(roots);
  const kids = new Map<string, Node[]>();
  for (const n of [...spans, ...detail.calls.map((node): Node => ({ kind: 'call', node }))]) {
    if (isRoot.has(n)) continue;
    const parent = n.kind === 'span' ? n.span.parent_span_id : n.node.parent_span_id;
    const key = ids.has(parent) && parent !== idOf(n) ? parent : first;
    const list = kids.get(key);
    if (list) list.push(n);
    else kids.set(key, [n]);
  }
  for (const list of kids.values()) list.sort(byStart);

  const out: TreeItem[] = [];
  const placed = new Set<Node>();
  const stack: (Extract<TreeItem, { kind: 'more' }> | { kind: 'node'; n: Node; depth: number })[] = [];
  // place puts a list of siblings on the stack, last first so the first comes off first, under
  // its "more" row when folded. A node is placed once, so a parent cycle cannot loop.
  const place = (all: Node[], parent: string, depth: number) => {
    const list = all.filter((n) => !placed.has(n));
    list.forEach((n) => placed.add(n));
    const shown = list.length > FOLD && !open.has(parent) ? FOLD : list.length;
    if (shown < list.length) stack.push({ kind: 'more', parent, hidden: list.length - shown, depth });
    for (let i = shown - 1; i >= 0; i--) stack.push({ kind: 'node', n: list[i], depth });
  };
  const walk = () => {
    for (let w = stack.pop(); w; w = stack.pop()) {
      if (w.kind === 'more') {
        out.push(w);
        continue;
      }
      const { n, depth } = w;
      if (n.kind === 'call') {
        out.push({ kind: 'call', node: n.node, depth });
        continue;
      }
      const children = kids.get(n.span.span_id) ?? [];
      if (n.span.via_gateway && children.length === 1 && children[0].kind === 'call') {
        out.push({ kind: 'span', span: n.span, depth, call: children[0].node });
        continue;
      }
      out.push({ kind: 'span', span: n.span, depth });
      place(children, n.span.span_id, depth + 1);
    }
  };
  place(roots.length ? roots : kids.get('') ?? [], '', 0);
  walk();
  for (const n of spans.filter((s) => !placed.has(s)).sort(byStart)) {
    if (placed.has(n)) continue;
    place([n], first, 1);
    walk();
  }
  return out;
}

// PROVIDER_KEYS are the attributes a span names its vendor in, bobr's own first, then the ones the app's
// instrumentation writes, in the order the server reads them (internal/otlp).
const PROVIDER_KEYS = ['bobr.vendor', 'gen_ai.provider.name', 'gen_ai.system', 'llm.provider', 'llm.system', 'llm.vendor', 'ai.model.provider'];

// providerOf is the vendor a span names, as its instrumentation wrote it ("fakesdk", "cloud.fake"), or undefined
// when it names none. Any span may carry one: only a model step's is its vendor (StepDetail.tsx reads it for a
// generation span alone).
export function providerOf(span: Pick<TraceSpan, 'attributes'>): string | undefined {
  for (const k of PROVIDER_KEYS) {
    const v = span.attributes?.[k]?.trim();
    if (v) return v;
  }
  return undefined;
}

type Registered = { name: string; spec?: unknown };

// vendorsNamed are the registry's vendors a provider name means, as the server lists them before it writes a
// span's ledger row (vendorsFor, internal/otlp/resolve.go): the vendor with that name, or the one whose spans carry
// it (its otel_provider, else its adapter), by the whole name or by its part before the first dot, in any case.
// With several, the server chooses by the model's route, which the browser does not read: only one match is an
// answer here (vendorOf).
function vendorsNamed(provider: string, vendors: readonly Registered[] | undefined): { names: string[]; found: Registered[] } {
  const names = [provider, provider.split('.')[0]].filter(Boolean).map((n) => n.toLowerCase());
  const is = (v?: unknown) => typeof v === 'string' && names.includes(v.toLowerCase());
  const found = (vendors ?? []).filter((v) => {
    const spec = (v.spec ?? {}) as { otel_provider?: string; adapter?: string };
    return is(v.name) || is(spec.otel_provider || spec.adapter);
  });
  return { names, found };
}

// vendorOf is the registry's one vendor for a provider a span names, or undefined when the registry has none or
// more than one for it: a step with no ledger row shows a vendor only when the name leaves no choice.
export function vendorOf(provider: string, vendors: readonly Registered[] | undefined): string | undefined {
  const { found } = vendorsNamed(provider, vendors);
  return found.length === 1 ? found[0].name : undefined;
}

// vendorNamed is a name for a provider a span names, never empty: the one vendor the registry has for it; with
// several, the one named as the provider; with none, or with several and none so named, the provider as written.
// That last name may be no vendor of the registry, and with several the server may have stored another, so a
// step's vendor tag does not read this: it reads the step's ledger row, else vendorOf.
export function vendorNamed(provider: string, vendors: readonly Registered[] | undefined): string {
  const { names, found } = vendorsNamed(provider, vendors);
  if (found.length === 1) return found[0].name;
  return found.find((v) => v.name.toLowerCase() === names[0])?.name ?? provider;
}

// splitPrompt reads a call node's prompt, name@version, splitting at the last @.
export function splitPrompt(prompt?: string): { name: string; version: string } | undefined {
  const at = prompt ? prompt.lastIndexOf('@') : -1;
  if (!prompt || at <= 0 || at === prompt.length - 1) return undefined;
  return { name: prompt.slice(0, at), version: prompt.slice(at + 1) };
}

// fetchMedia reads one media item's bytes from bobr's own API with the credential the API client
// sends: the stored key in key sign-in, the same-origin cookie otherwise. The client reads JSON only.
// signal stops the download when the panel closes.
export async function fetchMedia(id: string, signal?: AbortSignal): Promise<Blob> {
  const key = storedKey();
  const res = await fetch(`/admin/v1/media/${encodeURIComponent(id)}`, {
    headers: key ? { Authorization: `Bearer ${key}` } : {}, credentials: 'same-origin', signal,
  });
  if (!res.ok) throw new ApiError(res.status, res.status === 404 ? 'not_found' : 'internal', `HTTP ${res.status}`);
  return res.blob();
}
