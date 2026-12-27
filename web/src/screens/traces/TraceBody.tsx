// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TraceBody is one trace's steps and the step picked among them, in one layout for the trace's own page and
// for the trace beside its list: the steps are a column at the left and the picked step is drawn next to it.
// A trace always shows a step, its first row until one is picked. The column's title line holds the view
// switch: the tree, the timeline, on the trace's own page the step totals, and with two steps or more the
// agent graph. The step totals and the graph take the whole body: neither shows one step. It holds the open
// folds and the pick, which every view shares. focus is the address's ?span=<id>: it picks the step whose
// span id, call node id or call id is <id> and opens the folds that hide it. On a phone the column gives way
// to a step picker ("Step 3 of 6", previous and next, and the steps as its menu), so the picked step is the
// first thing on the screen.
// The tree is one tab stop. Up and Down move between its rows, Home and End go to the first and the last,
// Left folds the steps under a row or goes to its parent, Right unfolds them or goes to the first of them,
// and Enter picks the row.
import { type KeyboardEvent, type ReactElement, type ReactNode, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { ApiObject, SettingsSpec } from '../../api/types';
import { count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { Icon, IconButton, Segmented } from '../../ui/kit';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import type { StepTab } from '../calls/CallParts';
import '../calls/calls.css';
import { Graph } from './Graph';
import { type Step, StepDetail } from './StepDetail';
import { Steps } from './Steps';
import { Timeline } from './Timeline';
import { buildTree, FOLD, type TraceDetail, type TreeItem } from './traces';
import { rowOf, type StepItem, StepName, stepStatus, TreeRow } from './TreeRow';
import './traces.css';

const SETTINGS = '/admin/v1/objects/settings/project';

export type TraceLayout = 'tree' | 'timeline' | 'steps' | 'graph';

// VIEWS are the ways to see a trace's steps, as the switch over them offers them.
const VIEWS: { value: TraceLayout; label: ReactNode; title: string }[] = [
  { value: 'tree', label: <Icon name="tree" size={14} />, title: 'Tree' },
  { value: 'timeline', label: <Icon name="timeline" size={14} />, title: 'Timeline' },
  { value: 'steps', label: <Icon name="table" size={14} />, title: 'Step totals' },
  { value: 'graph', label: <Icon name="graph" size={14} />, title: 'Graph' },
];

// copyLink puts the address of the page on the clipboard and says so, or says it could not.
export function copyLink() {
  const done = () => toast('Copied the link to this trace.');
  const failed = () => toast({ message: 'Could not copy the link. Copy it from the address bar.', tone: 'fail' });
  const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard;
  if (!clipboard?.writeText) failed();
  else clipboard.writeText(location.href).then(done, failed);
}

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

const idOf = (item: StepItem) => (item.kind === 'call' ? item.node.node_id : item.span.span_id);
const keyOfRow = (item: TreeItem) => (item.kind === 'more' ? `more:${item.parent}` : idOf(item));

// What the trace knows about a step beside its own record: how many steps under it failed, and the agent
// it ran for, which is the nearest agent step above it or itself.
interface Around { below: number; agent?: string }

// aroundOf reads that for every step from the whole tree, each fold open. Rows are depth first, so a
// row's ancestors are the rows last seen at each smaller depth.
function aroundOf(detail: TraceDetail): Map<string, Around> {
  const rows = buildTree(detail, new Set(['', ...detail.spans.map((s) => s.span_id)])).filter((i): i is StepItem => i.kind !== 'more');
  const out = new Map<string, Around>();
  const path: StepItem[] = [];
  for (const item of rows) {
    path.length = item.depth;
    const own = item.kind === 'span' ? item.span.agent : undefined;
    const above = path.findLast((p) => p && p.kind === 'span' && p.span.agent);
    out.set(idOf(item), { below: 0, agent: own || (above?.kind === 'span' ? above.span.agent : undefined) });
    if (rowOf(item).failed) for (const p of path) if (p) out.get(idOf(p))!.below++;
    path[item.depth] = item;
  }
  return out;
}

// whyOf says in a sentence why the trace failed: its first failing step and what it said.
function whyOf(detail: TraceDetail): string | undefined {
  const [first, ...more] = detail.failing ?? [];
  if (!first) return undefined;
  const what = first.error_text || first.error_type;
  const one = `${first.name} failed${what ? `: ${what}` : ''}`;
  return more.length ? `${one}. ${count(more.length)} more ${more.length === 1 ? 'step' : 'steps'} failed.` : `${one}.`;
}

// shown is the rows with the steps under each folded row left out, a "more" row in their place.
function shown(rows: TreeItem[], shut: Set<string>): TreeItem[] {
  if (!shut.size) return rows;
  const out: TreeItem[] = [];
  for (let i = 0; i < rows.length; i++) {
    const item = rows[i];
    out.push(item);
    if (item.kind !== 'span' || !shut.has(item.span.span_id)) continue;
    let end = i + 1;
    while (end < rows.length && rows[end].depth > item.depth) end++;
    const hidden = rows.slice(i + 1, end).filter((r) => r.kind !== 'more').length;
    if (hidden) out.push({ kind: 'more', parent: item.span.span_id, hidden, depth: item.depth + 1 });
    i = end - 1;
  }
  return out;
}

export function TraceBody({ traceId, detail, view, onView, totals, focus, tab, onTab, sections, onStep, onOpenStep }: {
  traceId: string;
  detail: TraceDetail;
  view: TraceLayout;
  onView(view: TraceLayout): void; // the switch in the steps column's title line was pressed
  totals?: boolean; // the switch offers the step totals too: the trace's own page
  focus: string;
  tab?: StepTab;
  onTab?(tab: StepTab): void;
  sections?: StepTab[]; // the picked step's sections that start open; StepDetail's own choice without it
  onStep?(id: string): void; // a row was picked: its span id, or its call's id
  onOpenStep(id: string): void; // the graph opened a run
}): ReactElement {
  const [open, setOpen] = useState<Set<string>>(() => new Set(focus ? stepOf(detail, focus)?.folds : []));
  // The rows the person folded away with the Left key: each hides the steps under it.
  const [shut, setShut] = useState<Set<string>>(() => new Set());
  const [picked, setPicked] = useState<Selection>(() => (focus ? stepOf(detail, focus)?.sel ?? null : null));
  useEffect(() => {
    const step = focus ? stepOf(detail, focus) : null;
    if (!step) {
      // An address without a step is the trace's first step again (Back from a picked step).
      if (!focus) setPicked(null);
      return;
    }
    setPicked(step.sel);
    if (step.folds.length) setOpen((o) => new Set([...o, ...step.folds]));
  }, [focus, detail]);
  const all = useMemo(() => buildTree(detail, open), [detail, open]);
  const rows = useMemo(() => shown(all, shut), [all, shut]);
  const around = useMemo(() => aroundOf(detail), [detail]);
  const first = all[0];
  const sel = picked ?? (first ? selectionOf(first) : null);
  const span = sel?.kind === 'span' ? detail.spans.find((s) => s.span_id === sel.spanId) : undefined;
  // A trace still running often has no root span stored yet (a root is exported last): the tree's
  // first root stands in for it, so scores and comments on the trace still show on a step and can be added.
  const trace = detail.trace.root_span_id || first?.kind !== 'span' ? detail.trace : { ...detail.trace, root_span_id: first.span.span_id };
  // A call's trace line reads the project's trace_url, as the calls screen does; a failed read only
  // leaves the external link out.
  const settings = useApi<ApiObject>(sel?.kind === 'call' ? SETTINGS : null);
  const traceUrl = (settings.data?.spec as SettingsSpec | undefined)?.observability?.trace_url;
  const isSel = (item: TreeItem) => !!sel && keyOf(selectionOf(item)) === keyOf(sel);
  // The picked step's row, in the whole tree: a fold may hide it from the rows on screen.
  const item = sel ? all.find((i): i is StepItem => i.kind !== 'more' && isSel(i)) : undefined;
  const more = item ? around.get(idOf(item)) : undefined;
  const step: Step | undefined = span ? { kind: 'span', traceId, trace, span, item, agent: more?.agent, below: more?.below }
    : sel?.kind === 'call' ? { kind: 'call', callId: sel.callId, traceUrl, item, agent: more?.agent } : undefined;
  // On a phone the steps are the menu of the step picker.
  const [menu, setMenu] = useState(false);
  const pick = (to: TreeItem) => {
    const s = selectionOf(to);
    setPicked(s);
    if (!s) return;
    setMenu(false);
    onStep?.(s.kind === 'call' ? s.callId : s.spanId);
  };
  // A new step starts at its top: the box that scrolls the detail goes back up.
  const stepKey = keyOf(sel);
  const box = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    if (box.current) box.current.scrollTop = 0;
  }, [stepKey]);

  const unfold = (parent: string) => (shut.has(parent) ? setShut((o) => new Set([...o].filter((id) => id !== parent))) : setOpen((o) => new Set(o).add(parent)));
  // kids says a row has steps under it, shown or folded away.
  const kids = (i: number) => {
    const at = rows[i];
    return at.kind === 'span' && (shut.has(at.span.span_id) || (i + 1 < rows.length && rows[i + 1].depth > at.depth));
  };
  const onTreeKey = (e: KeyboardEvent<HTMLUListElement>) => {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    const buttons = [...e.currentTarget.querySelectorAll<HTMLButtonElement>('.tv-main')];
    const i = buttons.indexOf(document.activeElement as HTMLButtonElement);
    if (i < 0) return;
    const at = rows[i];
    const id = at.kind === 'span' ? at.span.span_id : undefined;
    let to: number | undefined;
    if (e.key === 'ArrowDown') to = i + 1;
    else if (e.key === 'ArrowUp') to = i - 1;
    else if (e.key === 'Home') to = 0;
    else if (e.key === 'End') to = rows.length - 1;
    else if (e.key === 'ArrowLeft') {
      if (id && kids(i) && !shut.has(id)) setShut((o) => new Set(o).add(id));
      else for (to = i - 1; to >= 0 && rows[to].depth >= at.depth; to--);
    } else if (e.key === 'ArrowRight') {
      if (id && shut.has(id)) unfold(id);
      else if (kids(i)) to = i + 1;
    } else return;
    e.preventDefault();
    if (to !== undefined && to >= 0 && to < buttons.length) buttons[to].focus();
  };

  // The tree's one tab stop: the picked row, or the first while a fold hides it.
  const at = rows.findIndex(isSel);
  const stop = at >= 0 ? at : 0;
  const stepsId = useId();
  let steps: ReactNode;
  if (view === 'timeline') steps = <Timeline detail={detail} selected={isSel} onSelect={pick} below={(i) => around.get(idOf(i))?.below ?? 0} />;
  else if (view === 'steps') steps = <Steps steps={detail.steps} onTree={() => onView('tree')} />;
  else if (view === 'graph') steps = <Graph traceId={traceId} onOpenStep={onOpenStep} />;
  else {
    steps = (
      <ul className="tv-tree" aria-label="Steps" onKeyDown={onTreeKey}>
        {rows.map((r, i) => (
          <TreeRow
            key={keyOfRow(r)}
            item={r}
            selected={isSel(r)}
            onSelect={() => pick(r)}
            onMore={unfold}
            below={r.kind === 'more' ? undefined : around.get(idOf(r))?.below}
            kids={kids(i)}
            open={r.kind === 'span' && !shut.has(r.span.span_id)}
            stop={i === stop}
            folded={r.kind === 'more' && shut.has(r.parent)}
          />
        ))}
      </ul>
    );
  }

  // The body carries the trace page's class, so the tree's, the timeline's and the graph's rules reach it
  // beside the list too. The picker steps through the rows of the tree, whichever view the column shows.
  const list = all.filter((i): i is StepItem => i.kind !== 'more');
  const n = item ? list.indexOf(item) : -1;
  const row = item && rowOf(item);
  const why = whyOf(detail);
  // Step totals and the graph take the whole body: neither shows one step.
  const whole = view === 'graph' || view === 'steps';
  // The graph needs two steps, counted as the callers count them.
  const graph = detail.spans.length + detail.calls.length >= 2;
  const views = VIEWS.filter((v) => (v.value !== 'steps' || totals) && (v.value !== 'graph' || graph));
  const head = (
    <div className="trb-head">
      Steps
      <span className="sd-sp" />
      <Segmented<TraceLayout> iconOnly label="View" value={view} options={views} onChange={onView} />
    </div>
  );
  return (
    <div className={`traces-page trb${whole ? ' all' : ''}${menu ? ' picking' : ''}`}>
      {why && <p className="trb-why top">{why}</p>}
      {!whole && row && (
        <div className="trb-pick">
          <button type="button" className="trb-pick-b" aria-expanded={menu} aria-controls={stepsId} onClick={() => setMenu(!menu)}>
            <StatusMark {...stepStatus(row, more?.below)} />
            <b><StepName row={row} /></b>
            <small>{`Step ${count(n + 1)} of ${count(list.length)}`}</small>
            <Icon name="chev" size={14} />
          </button>
          <IconButton icon="chev" label="Previous step" className="trb-prev" disabled={n <= 0} onClick={() => pick(list[n - 1])} />
          <IconButton icon="chev" label="Next step" disabled={n >= list.length - 1} onClick={() => pick(list[n + 1])} />
        </div>
      )}
      <div className="trb-steps" id={stepsId}>{head}{why && <p className="trb-why">{why}</p>}{steps}</div>
      {!whole && step && (
        <section ref={box} className="trb-detail" aria-label="Step">
          <StepDetail key={stepKey} step={step} tab={tab} onTab={onTab} open={sections} />
        </section>
      )}
    </div>
  );
}
