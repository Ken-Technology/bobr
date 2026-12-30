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
// first thing on the screen; there a trace with a failed step opens on that step. Why the trace failed is the
// body's first line, in both shapes; on a phone the failed step itself says it, so that line leaves it out while
// that step is the one on the screen. Escape closes that menu before it closes anything around the trace.
// The tree is one tab stop. Up and Down move between its rows, Home and End go to the first and the last,
// Left folds the steps under a row or goes to its parent, Right unfolds them or goes to the first of them,
// and Enter picks the row. On a "more" row Enter, Space and Right show the steps it holds back, and the focus
// is on the first of them. Each row says where it is in the tree (TreeRow).
// traceStatus is the trace's one status, for whatever names the trace: the peek's bar, the page's header.
// TraceNotes is what to know before trusting a trace's numbers, as chips that say the rest when hovered, focused
// or pressed: the page draws them in its line of totals, and the peek hands them to this body (notes), which
// draws them after the steps' title, so neither takes a line of the screen from the steps.
import { type KeyboardEvent, type ReactElement, type ReactNode, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { ApiObject, SettingsSpec } from '../../api/types';
import { count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { copyText } from '../../ui/copyByField';
import { Chip } from '../../ui/Chip';
import { Term } from '../../ui/form';
import { Icon, IconButton, Segmented } from '../../ui/kit';
import { StatusIcon, StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { costDigits } from '../calls/CallCost';
import type { StepTab } from '../calls/CallParts';
import '../calls/calls.css';
import { Graph } from './Graph';
import { FeedbackLists } from './Feedback';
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

// NO_STEPS is what a trace with no step stored says, on its page and beside its list.
export const NO_STEPS = { title: 'No steps yet', body: 'Steps are stored as they arrive, so a trace that just started can be empty for a moment.' };

// copyLink puts the address of the page on the clipboard and says so, or says it could not: by the kit's copy, which
// falls back on a field nobody sees where the page has no clipboard (plain http) or the browser refused it.
export function copyLink() {
  const done = () => toast('Copied the link to this trace.');
  const failed = () => toast({ message: 'Could not copy the link. Copy it from the address bar.', tone: 'fail' });
  void copyText(location.href).then((ok) => (ok ? done() : failed()));
}

// TraceFlag is one thing to know about a trace, as a chip of the line it sits in: a word or two, and the
// sentence behind it as the kit's Term shows one, on hover, on keyboard focus and on a press. The chip is a
// tab stop, so the sentence is reached without a pointer, and a screen reader reads it as the chip's description.
// status is for a state the trace is in: the kit's status mark, its icon and the label, in place of the chip. tag is
// one of the trace's own tags: the small outlined chip a tag is.
export function TraceFlag({ label, help, icon, tone, status, tag }: {
  label: string; help: string; icon?: 'warn' | 'lock' | 'shield'; tone?: 'warn'; status?: string; tag?: boolean;
}): ReactElement {
  return (
    <Term help={help} className="tv-flag">
      {status ? <StatusMark value={status} word={label} /> : <Chip icon={icon} tone={tone} size={tag ? 'sm' : undefined} outline={tag}>{label}</Chip>}
    </Term>
  );
}

// TraceNotes says what to know before trusting a trace's numbers: its summary was built on the read, because the
// summary job has not reached it yet, or the trace was cut at the most steps the project keeps. Each is a chip
// (TraceFlag), not a line of the page. A summary that is on its way is a state that asks nothing, the kit's neutral
// ring of what waits its turn; a trace that was cut is an amber chip. Nothing for a trace that is whole and summarised.
export function TraceNotes({ t }: { t: Pick<TraceDetail['trace'], 'stale' | 'truncated' | 'spans'> }): ReactElement | null {
  if (!t.stale && !t.truncated) return null;
  return (
    <>
      {t.stale && <TraceFlag status="queued" label="Summary pending" help="The summary of this trace is not built yet, so its numbers may still change." />}
      {t.truncated && <TraceFlag tone="warn" label={`First ${count(t.spans)} steps`} help={`Only the first ${count(t.spans)} steps of this trace are kept.`} />}
    </>
  );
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

// traceStatus is the trace's status as its root step's row marks it, so the trace and the first row of its tree
// never say two things. bobr counts a trace as failed when any step in it failed. When no top step failed itself
// and steps under them did, the trace went on after them: it recovered, in the mark and the words of its root
// row (stepStatus). In every other case the trace's own status stands.
export function traceStatus(detail: TraceDetail): { value: string; ended: boolean; label?: string } {
  const rows = buildTree(detail, new Set(['', ...detail.spans.map((s) => s.span_id)])).filter((i): i is StepItem => i.kind !== 'more').map((i) => ({ depth: i.depth, row: rowOf(i) }));
  const tops = rows.filter((r) => !r.depth);
  const below = rows.filter((r) => r.depth && r.row.failed).length;
  if (!tops.length || !below || tops.some((r) => r.row.failed)) return { value: detail.trace.status, ended: true };
  return stepStatus(tops[0].row, below);
}

// digitsOf is the digits after the point of every cost in the step tree: the kit's rule for a column of costs
// (costDigits) over all of the trace's steps, folded ones too, so a fold changes no number. A step that shows no cost
// counts as none.
function digitsOf(detail: TraceDetail): number {
  const rows = buildTree(detail, new Set(['', ...detail.spans.map((s) => s.span_id)])).filter((i): i is StepItem => i.kind !== 'more').map(rowOf);
  return costDigits(rows.map((r) => (r.priced ? r.costUsd : undefined)));
}

// placesOf is where each row on screen is in the tree, for a screen reader: its level, from 1, and for a step
// its place among the steps under its parent and how many they are. The steps a "show N more" row holds back
// are counted; that row, and the one of a folded step, has a level only.
function placesOf(rows: TreeItem[], shut: Set<string>): { level: number; pos?: number; size?: number }[] {
  const out: { level: number; pos?: number; size?: number }[] = rows.map((r) => ({ level: r.depth + 1 }));
  // Rows are depth first: the siblings being read at each depth, until a row above them ends the group.
  const groups: { at: number[]; held: number }[] = [];
  const end = (depth: number) => {
    for (const g of groups.splice(depth)) for (const i of g?.at ?? []) out[i].size = g.at.length + g.held;
  };
  rows.forEach((r, i) => {
    end(r.depth + 1);
    const g = (groups[r.depth] ??= { at: [], held: 0 });
    if (r.kind !== 'more') out[i].pos = g.at.push(i);
    else if (!shut.has(r.parent)) g.held += r.hidden;
  });
  end(0);
  return out;
}

// whyOf says in a sentence why the trace failed: its first failing step and what it said. said is for when the
// step on the screen says that itself: only how many more steps failed is left, and nothing when none did.
function whyOf(detail: TraceDetail, said?: boolean): string | undefined {
  const [first, ...more] = detail.failing ?? [];
  if (!first) return undefined;
  if (said) return more.length ? `${count(more.length)} more ${more.length === 1 ? 'step' : 'steps'} failed.` : undefined;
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

export function TraceBody({ traceId, detail, view, onView, totals, focus, tab, onTab, sections, onStep, onOpenStep, notes }: {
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
  notes?: ReactNode; // what to know about the trace (TraceNotes), after the steps' title: the trace beside its list
}): ReactElement {
  // A phone shows one step at a time, so a trace with a failed step opens on it there: the first of the steps
  // that failed (the server lists the deepest first), which is the one the line over the picker names. A wide
  // screen has the whole tree in view, with that step marked, and opens on the first step.
  const phone = usePhone();
  const failedStep = useMemo(() => {
    for (const f of detail.failing ?? []) {
      const at = stepOf(detail, f.id);
      if (at) return at;
    }
    return null;
  }, [detail]);
  const [open, setOpen] = useState<Set<string>>(() => new Set(focus ? stepOf(detail, focus)?.folds : phone ? failedStep?.folds : []));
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
  const digits = useMemo(() => digitsOf(detail), [detail]);
  const first = all[0];
  const sel = picked ?? (phone && failedStep ? failedStep.sel : first ? selectionOf(first) : null);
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
  // Step totals and the graph take the whole body: neither shows one step, so neither has the step picker.
  const whole = view === 'graph' || view === 'steps';
  // On a phone the steps are the menu of the step picker. While it is open Escape closes it and nothing else:
  // the key is used up before the peek around the trace hears it, and the focus goes back to the picker.
  const [menu, setMenu] = useState(false);
  const picker = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!menu || whole) return;
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      e.preventDefault();
      setMenu(false);
      picker.current?.focus();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [menu, whole]);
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
  // A "more" row leaves the tree as it unfolds, and the first step it held back takes its place: the focus
  // goes there, not to the page.
  const tree = useRef<HTMLUListElement>(null);
  const revealed = useRef<number | null>(null);
  const showMore = (i: number) => {
    const at = rows[i];
    if (at.kind !== 'more') return;
    revealed.current = i;
    unfold(at.parent);
  };
  useLayoutEffect(() => {
    const i = revealed.current;
    if (i === null) return;
    revealed.current = null;
    tree.current?.querySelectorAll<HTMLButtonElement>('.tv-main')[i]?.focus();
  }, [rows]);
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
      if (at.kind === 'more') showMore(i);
      else if (id && shut.has(id)) unfold(id);
      else if (kids(i)) to = i + 1;
    } else return;
    e.preventDefault();
    if (to !== undefined && to >= 0 && to < buttons.length) buttons[to].focus();
  };

  // The tree's one tab stop: the picked row, or the first while a fold hides it.
  const at = rows.findIndex(isSel);
  const stop = at >= 0 ? at : 0;
  const stepsId = useId();
  const places = useMemo(() => placesOf(rows, shut), [rows, shut]);
  let steps: ReactNode;
  if (view === 'timeline') steps = <Timeline detail={detail} selected={isSel} onSelect={pick} below={(i) => around.get(idOf(i))?.below ?? 0} />;
  else if (view === 'steps') steps = <Steps steps={detail.steps} onTree={() => onView('tree')} />;
  else if (view === 'graph') steps = <Graph traceId={traceId} detail={detail} onOpenStep={onOpenStep} />;
  else {
    steps = (
      <ul ref={tree} className="tv-tree" aria-label="Steps" onKeyDown={onTreeKey}>
        {rows.map((r, i) => (
          <TreeRow
            key={keyOfRow(r)}
            item={r}
            selected={isSel(r)}
            onSelect={() => pick(r)}
            onMore={() => showMore(i)}
            below={r.kind === 'more' ? undefined : around.get(idOf(r))?.below}
            kids={kids(i)}
            open={r.kind === 'span' && !shut.has(r.span.span_id)}
            stop={i === stop}
            folded={r.kind === 'more' && shut.has(r.parent)}
            place={places[i]}
            costDigits={digits}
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
  // Why the trace failed is the first thing the body says: the sentence in the text's own tone after a red mark,
  // over the steps' title on a wide screen and over the step picker on a phone (top). The phone shows one step under
  // that line. When it is the step the sentence names, a span whose own banner has the server's same words
  // (StepDetail.tsx), the line there does not say them again; a step through bobr has no such banner.
  const cause = detail.failing?.[0];
  const here = sel?.kind === 'span' && !!cause?.error_text && keyOf(stepOf(detail, cause.id)?.sel ?? null) === keyOf(sel);
  const why = (top?: boolean) => {
    const reason = whyOf(detail, top && here);
    return reason && (
      <p className={top ? 'trb-why top' : 'trb-why'}>
        <StatusIcon tone="fail" size={14} aria-hidden="true" title={undefined} />
        <span>{reason}</span>
      </p>
    );
  };
  // The graph needs two steps, counted as the callers count them.
  const graph = detail.spans.length + detail.calls.length >= 2;
  const views = VIEWS.filter((v) => (v.value !== 'steps' || totals) && (v.value !== 'graph' || graph));
  const head = (
    <div className="trb-head">
      Steps
      {notes && <span className="trb-notes">{notes}</span>}
      <span className="sd-sp" />
      <Segmented<TraceLayout> iconOnly label="View" value={view} options={views} onChange={onView} />
    </div>
  );
  return (
    // The trace's scores and comments are read once here, for every step shown while it is open.
    <FeedbackLists traceId={traceId}>
      <div className={`traces-page trb${whole ? ' all' : ''}${menu ? ' picking' : ''}`}>
        {/* On a phone the steps are a menu, so what the wide screen says over them is said here, over the step. */}
        {why(true)}
        {notes && <div className="trb-notes top">{notes}</div>}
        {!whole && row && (
          <div className="trb-pick">
            {/* The step's name is whole, on two lines when it needs them; a longer one is cut there and whole in the tooltip. */}
            <button ref={picker} type="button" className="trb-pick-b" aria-expanded={menu} aria-controls={stepsId} title={row.model ? `${row.name} ${row.model}` : row.name}
              onClick={() => setMenu(!menu)}>
              <StatusMark {...stepStatus(row, more?.below)} />
              <b><StepName row={row} /></b>
              <small>{`Step ${count(n + 1)} of ${count(list.length)}`}</small>
              <Icon name="chev" size={14} />
            </button>
            <IconButton icon="chev" label="Previous step" className="trb-prev" disabled={n <= 0} onClick={() => pick(list[n - 1])} />
            <IconButton icon="chev" label="Next step" disabled={n >= list.length - 1} onClick={() => pick(list[n + 1])} />
          </div>
        )}
        <div className="trb-steps" id={stepsId}>{why()}{head}{steps}</div>
        {!whole && step && (
          <section ref={box} className="trb-detail" aria-label="Step">
            <StepDetail key={stepKey} step={step} tab={tab} onTab={onTab} open={sections} costDigits={digits} />
          </section>
        )}
      </div>
    </FeedbackLists>
  );
}
