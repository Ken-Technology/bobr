// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TraceBody is one trace's steps and the step picked among them, for the trace page and for the trace
// beside its list. It holds the open folds and the pick, which every view shares: the tree, the timeline,
// the steps table and the agent graph. focus is the address's ?span=<id>: it picks the step whose span
// id, call node id or call id is <id> and opens the folds that hide it. On the page the picked step opens
// a side panel over the view. Beside the list (mode "peek") the steps are a column and the picked step
// is drawn next to it; there a trace always shows a step, its first row until one is picked.
import { type ReactElement, type ReactNode, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { ApiObject, SettingsSpec } from '../../api/types';
import { useApi } from '../../lib/useApi';
import { Kbd, Panel } from '../../ui/kit';
import { CallPanel } from '../calls/CallPanel';
import type { StepTab } from '../calls/CallParts';
import '../calls/calls.css';
import { Graph } from './Graph';
import { type Step, StepDetail } from './StepDetail';
import { Steps } from './Steps';
import { Timeline } from './Timeline';
import { buildTree, FOLD, type TraceDetail, type TreeItem } from './traces';
import { TreeRow } from './TreeRow';
import './traces.css';

const SETTINGS = '/admin/v1/objects/settings/project';
const ALL: StepTab[] = ['input', 'output', 'attributes', 'feedback'];

export type TraceLayout = 'tree' | 'timeline' | 'steps' | 'graph';
type Selection = { kind: 'span'; spanId: string } | { kind: 'call'; callId: string } | null;

// selectionOf is what pressing a row selects: a call node, and a span merged with one, open the call.
function selectionOf(item: TreeItem): Selection {
  if (item.kind === 'more') return null;
  if (item.kind === 'call') return { kind: 'call', callId: item.node.call_id };
  return item.call ? { kind: 'call', callId: item.call.call_id } : { kind: 'span', spanId: item.span.span_id };
}
const keyOf = (s: Selection) => s && (s.kind === 'call' ? `c:${s.callId}` : `s:${s.spanId}`);

// stepOf is what ?span=<id> selects, as pressing its row would: the span with that id, else the call
// node with that node id or call id; null when none matches. Every fold is open, so a folded step is
// found, and folds names the ones that hide it, for the tree to open: each ancestor ('' for the top
// level) with FOLD or more children before the step's branch.
function stepOf(detail: TraceDetail, id: string): { sel: Selection; folds: string[] } | null {
  const rows = buildTree(detail, new Set(['', ...detail.spans.map((s) => s.span_id)]));
  const node = (n?: { node_id: string; call_id: string }) => !!n && (n.node_id === id || n.call_id === id);
  const item = rows.find((i) => i.kind === 'span' && i.span.span_id === id)
    ?? rows.find((i) => (i.kind === 'call' ? node(i.node) : i.kind === 'span' && node(i.call)));
  if (!item) return null;
  // Rows are depth first: a row's parent is the nearest row above it at a smaller depth, and its
  // siblings before it are the rows on the way there at its own depth.
  const folds: string[] = [];
  for (let c = rows.indexOf(item); c >= 0;) {
    const depth = rows[c].depth;
    let before = 0;
    let p = c - 1;
    for (; p >= 0 && rows[p].depth >= depth; p--) if (rows[p].depth === depth) before++;
    const parent = p >= 0 ? rows[p] : undefined;
    if (before >= FOLD) folds.push(parent?.kind === 'span' ? parent.span.span_id : '');
    c = p;
  }
  return { sel: selectionOf(item), folds };
}

export function TraceBody({ traceId, detail, view, focus, mode, head, tab, onTab, onStep, onOpenStep }: {
  traceId: string;
  detail: TraceDetail;
  view: TraceLayout;
  focus: string;
  mode: 'page' | 'peek';
  head?: ReactNode; // the steps column's title line, beside the list
  tab?: StepTab;
  onTab?(tab: StepTab): void;
  onStep?(id: string): void; // a row was picked: its span id, or its call's id
  onOpenStep(id: string): void; // the graph opened a run
}): ReactElement {
  const [open, setOpen] = useState<Set<string>>(() => new Set(focus ? stepOf(detail, focus)?.folds : []));
  const [picked, setPicked] = useState<Selection>(() => (focus ? stepOf(detail, focus)?.sel ?? null : null));
  useEffect(() => {
    const step = focus ? stepOf(detail, focus) : null;
    if (!step) {
      // Beside the list, an address without a step is the trace's first step again (Back from a picked step).
      if (mode === 'peek' && !focus) setPicked(null);
      return;
    }
    setPicked(step.sel);
    if (step.folds.length) setOpen((o) => new Set([...o, ...step.folds]));
  }, [focus, detail, mode]);
  const rows = useMemo(() => buildTree(detail, open), [detail, open]);
  const first = rows[0];
  const sel = picked ?? (mode === 'peek' && first ? selectionOf(first) : null);
  const span = sel?.kind === 'span' ? detail.spans.find((s) => s.span_id === sel.spanId) : undefined;
  // A trace still running often has no root span stored yet (a root is exported last): the tree's
  // first root stands in for it, so scores and comments on the trace still show on a step and can be added.
  const trace = detail.trace.root_span_id || first?.kind !== 'span' ? detail.trace : { ...detail.trace, root_span_id: first.span.span_id };
  // A call's trace line reads the project's trace_url, as the calls screen does; a failed read only
  // leaves the external link out.
  const settings = useApi<ApiObject>(sel?.kind === 'call' ? SETTINGS : null);
  const traceUrl = (settings.data?.spec as SettingsSpec | undefined)?.observability?.trace_url;
  const step: Step | undefined = span ? { kind: 'span', traceId, trace, span }
    : sel?.kind === 'call' ? { kind: 'call', callId: sel.callId, traceUrl } : undefined;
  const close = () => setPicked(null);
  const isSel = (item: TreeItem) => !!sel && keyOf(selectionOf(item)) === keyOf(sel);
  // A press of a row, a new object each time, so the same row pressed twice shows its step twice.
  const [pressed, setPressed] = useState<object>();
  const pick = (item: TreeItem) => {
    const s = selectionOf(item);
    setPicked(s);
    if (!s) return;
    setPressed({});
    onStep?.(s.kind === 'call' ? s.callId : s.spanId);
  };
  // On a phone the picked step is under the steps, in the same scroll: a pressed row brings it into view.
  // Beside the steps it is at the body's top already, and this moves nothing.
  const body = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const box = body.current;
    const to = box?.querySelector('.trb-detail');
    if (pressed && box && to) box.scrollTop += to.getBoundingClientRect().top - box.getBoundingClientRect().top;
  }, [pressed]);

  let steps: ReactNode;
  if (view === 'timeline') steps = <Timeline detail={detail} selected={isSel} onSelect={pick} />;
  else if (view === 'steps') steps = <Steps steps={detail.steps} />;
  else if (view === 'graph') steps = <Graph traceId={traceId} onOpenStep={onOpenStep} />;
  else {
    steps = (
      <ul className="tv-tree" aria-label="Spans">
        {rows.map((item) => (
          <TreeRow
            key={item.kind === 'more' ? `more:${item.parent}` : item.kind === 'call' ? item.node.node_id : item.span.span_id}
            item={item}
            selected={isSel(item)}
            onSelect={() => pick(item)}
            onMore={(parent) => setOpen((o) => new Set(o).add(parent))}
          />
        ))}
      </ul>
    );
  }

  if (mode === 'page') {
    return (
      <div className="tv-body">
        {steps}
        {/* The graph has a panel of its own; the pick waits for the other views. */}
        {view !== 'graph' && step?.kind === 'span' && (
          <Panel key={step.span.span_id} className="tv-panel" title={step.span.name} onClose={close} actions={<Kbd className="hide-phone">Esc</Kbd>}>
            <StepDetail step={step} header={false} open={ALL} />
          </Panel>
        )}
        {/* The call panel's title is styled under .calls-page; tv-cp is display: contents. */}
        {view !== 'graph' && step?.kind === 'call' && (
          <div className="calls-page tv-cp"><CallPanel key={step.callId} id={step.callId} traceUrl={step.traceUrl} onClose={close} /></div>
        )}
      </div>
    );
  }
  // Beside the list. The body carries the trace page's class, so the tree's, the timeline's and the
  // graph's rules reach it here; the graph takes the whole body.
  return (
    <div ref={body} className={`traces-page trb${view === 'graph' ? ' all' : ''}`}>
      <div className="trb-steps">{head}{steps}</div>
      {view !== 'graph' && step && (
        <section className="trb-detail" aria-label="Step">
          <StepDetail key={step.kind === 'span' ? step.span.span_id : step.callId} step={step} tab={tab} onTab={onTab} />
        </section>
      )}
    </div>
  );
}
