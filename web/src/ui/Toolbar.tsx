// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { Children, createContext, Fragment, type HTMLAttributes, isValidElement, type ReactNode, useLayoutEffect, useRef, useState } from 'react';
import { count as n } from '../lib/format';
import { usePhone } from '../lib/usePhone';
import { Button, Icon, SegmentedAsSelect } from './kit';
import { useListSorts } from './listSort';
import { Sheet } from './Sheet';
import '../styles/toolbar.css';

// Toolbar is the one row of controls over a list. It is a toolbar named by label; Tab moves between its
// controls. The row wraps, so a search error and the filter chips sit on a line of their own under the controls.
// An end that holds nothing draws no box. Extra props go to the element.
//
// Its parts stand in one order on every page, whatever order the page wrote them: the saved view, the time
// range, the scope switch, the page's quick filters, the search, Add filter, a button of the page's own, and at
// the right edge the group menu, then end: the columns menu and the row height. The toolbar puts each child in a box of its own (tb-p,
// which takes no room: its content is laid out as the row's own), reads what the child drew and moves the boxes,
// so the order of the page, of Tab and of a screen reader is the order seen. A part is known by what it draws:
// the search by SearchField's field, Add filter by FilterBuilder's button or chips, the scope by a Segmented
// (the switch, or the select it is beside a peek), the view and the range by their pickers' names ("View", "Time range"), the group menu by a picker whose words
// start with "Group" (or the class tb-group), and a plain button or link is an action of the page's, which
// stays after the search and Add filter. Anything else is a quick filter, and keeps its place among them.
// Each box says what it holds in data-slot. A page that wrote its parts in this order is drawn once: the toolbar
// draws again only when what it read moves a part, so a page's first effects run when they always did.
//
// A phone's toolbar is one row when it has a search: the search field and one button, Filters, with the count
// of the filter's chips after the word (plus filters, for what a page counts itself: a scope off its default).
// The button opens the kit's Sheet with every other part, each under its name and each applied as it changes:
// the view, the range, the scope, the quick filters, Add filter with its chips, then Sort (the columns the
// list's table sorts by, ui/listSort.ts: the table with the toolbar's label, or the one table beside it) and
// end, where the row height draws itself for a sheet (ui/ColumnsMenu.tsx reads InFilters). The sheet's bar has
// Clear filters, which calls onClear or, without it, presses the filter's own Clear all, and Done. It is disabled
// while nothing is set, or while the page says it has nothing to take away (canClear). The table the
// sheet sorts is marked data-sort-in, and draws no bar of sort buttons over its rows. A phone's toolbar with no
// search has nothing to fold around: it wraps as a wide one does.
//
// phoneFold folds a phone's row that has no search, for a bar whose parts do not fit one line (a dashboard's
// range, Group by and filter): the row keeps its first part, in the toolbar's order and never the filter, then
// Filters, and the sheet holds the rest. It folds only when the sheet would hold two parts or more: one part
// beside the kept one wraps under it as before. The sheet of such a bar sorts a table only when the table has
// the toolbar's label: the one table beside a dashboard's bar is a chart's. phoneFold "all" keeps no part: the
// row is Filters alone and the
// sheet holds every part, also when it is one, for a bar whose first part is itself too wide for a phone (the
// inbox's switch of six groups, which wraps in the sheet).
//
// Beside an open peek on a wide screen, which is under any ancestor marked data-peek, the row keeps the controls
// it has without one, fewer of them and in one row: the scope switch as a compact select (a Segmented draws
// itself so under SegmentedAsSelect), the search, and Add filter with its chips on their line, so a filter is
// added, changed or cleared with the peek open, by the button it always is. The end box and every part with the
// class pk-hide are gone (the view picker, the range chip, the search field's picker and help mark themselves; a
// screen marks what else has no room), and summary, a muted line under the row, says what the hidden parts are
// set to: "All traces · Last 24 hours". With onSummary the line is a button that closes the peek, which brings
// the whole toolbar back. Without a peek the line is not drawn, and is not in the page at all. All of this is for
// the list side: a toolbar, a range chip or a filter inside the peek's own panel stays whole. The line never
// says how many rows the list holds: the list's footer says that, once. The row does not fold there: the Filters
// button and its sheet are a phone's. The toolbar reads the mark after each draw, as it reads its parts.
//
// The line hides itself as the peek closes, and would take the focus with it to the page's body. So a press on
// it gives the focus to the row that was open, the one the list marks with aria-current or data-active (its
// link when the row itself takes no focus), or with no such row to the toolbar's search.

// PICKED is the row a list marks as the one its peek shows, as ui/Peek.tsx reads it.
const PICKED = ':is([aria-current]:not([aria-current="false"]), [data-active]:not([data-active="false"]))';
const TAKES_FOCUS = 'a[href],button:not([disabled]),input:not([disabled]),[tabindex]:not([tabindex="-1"])';

// afterClose is where the focus goes when the summary line closes the peek: read before the peek is gone, while
// the list still marks its open row. A mark inside the peek (a picked step) or the toolbar is not the list's.
function afterClose(line: HTMLElement): HTMLElement | null {
  const marked = [...(line.closest('[data-peek]')?.querySelectorAll<HTMLElement>(PICKED) ?? [])];
  const row = marked.find((el) => !el.closest('.panel.peek,[role="toolbar"]'));
  const to = row && (row.matches(TAKES_FOCUS) ? row : row.querySelector<HTMLElement>(TAKES_FOCUS));
  return to ?? line.closest('[role="toolbar"]')?.querySelector<HTMLElement>('.srch input') ?? null;
}

// blank is an end or a summary with nothing to draw: what `show && <Menu />` and `count && <Menu />` leave, an
// empty text, an empty list or fragment. A 0 counts: the end holds controls, never a number.
function blank(node: ReactNode): boolean {
  if (node == null || typeof node === 'boolean' || node === '' || node === 0) return true;
  if (Array.isArray(node)) return node.every(blank);
  return isValidElement<{ children?: ReactNode }>(node) && node.type === Fragment && blank(node.props.children);
}

// InFilters is true for what a phone's toolbar draws inside its Filters sheet: a control that is a small menu in
// the row (the row height) draws itself whole there.
export const InFilters = createContext(false);

type Slot = 'scope' | 'view' | 'range' | 'quick' | 'search' | 'filter' | 'act' | 'group';
// RANK is the one order: what the list shows (a saved view, then its time range), then how it is narrowed.
const RANK: Record<Slot, number> = { view: 1, range: 2, scope: 3, quick: 4, search: 5, filter: 6, act: 7, group: 8 };
// NAMES is what the sheet writes over a part; a quick filter and a group menu say what they are themselves.
const NAMES: Partial<Record<Slot, string>> = { scope: 'Show', view: 'View', range: 'Time range', filter: 'Filters' };

// slotOf reads which part a box holds from what its child drew.
function slotOf(box: Element): Slot {
  const has = (what: string) => box.querySelector(`:scope > ${what}`) !== null;
  if (has('.srch')) return 'search';
  if (has('.fbld-wrap') || has('.tb-chips')) return 'filter';
  if (has('.pop-wrap > .pick[aria-label^="View"]')) return 'view';
  if (has('.pop-wrap > .pick[aria-label^="Time range"]')) return 'range';
  if (has('.seg') || has('.seg-sel')) return 'scope';
  if (has('.tb-group') || /^group/i.test(box.querySelector(':scope > .pop-wrap > .btn')?.textContent ?? '')) return 'group';
  if (has(':is(button,a).btn')) return 'act';
  return 'quick';
}

interface Part { key: string; node: ReactNode }
type Placed = Part & { slot: Slot };

// placed is the parts in the toolbar's order: by what each holds, then as the page wrote them.
function placed(parts: Part[], slots: Record<string, Slot>): Placed[] {
  return parts.map((p, at) => ({ ...p, at, slot: slots[p.key] ?? 'quick' })).sort((a, b) => RANK[a.slot] - RANK[b.slot] || a.at - b.at);
}

// Fold is where a row folds: narrow is a phone, and lead is a phone's row that was asked to fold without a search
// (phoneFold): around its first part, or whole ("all").
interface Fold { narrow: boolean; lead: boolean | 'all' }

// keptOf is what a folded row keeps on the page, or nothing for a row that does not fold: the search, and with
// no search a phone's first part that is not the filter, when the sheet would hold two parts or more. A row
// folded whole keeps no part, and folds when it has one.
function keptOf(order: Placed[], { narrow, lead }: Fold): Placed[] | undefined {
  if (!narrow) return undefined;
  const search = order.filter((p) => p.slot === 'search');
  if (search.length > 0) return search;
  if (lead === 'all') return order.length > 0 ? [] : undefined;
  const first = lead ? order.find((p) => p.slot !== 'filter' && p.slot !== 'group') : undefined;
  return first && order.length > 2 ? [first] : undefined;
}

// drawn is what a draw takes from the slots: the order, which parts stand at the right, and in a row that
// folds, which part is which, for the sheet's names. Two readings with one answer draw the same toolbar.
function drawn(parts: Part[], slots: Record<string, Slot>, fold: Fold): string {
  const order = placed(parts, slots);
  return JSON.stringify([order.map((p) => [p.key, p.slot === 'group']), keptOf(order, fold) !== undefined && order.map((p) => p.slot)]);
}

// partsOf is the children one by one, each with a key that stays its own from draw to draw. A fragment is its
// children: a page that writes two controls under one condition has two parts.
function partsOf(children: ReactNode, under = ''): Part[] {
  const out: Part[] = [];
  Children.toArray(children).forEach((child, i) => {
    const key = `${under}${isValidElement(child) && child.key !== null ? child.key : `.t${i}`}`;
    if (isValidElement<{ children?: ReactNode }>(child) && child.type === Fragment) out.push(...partsOf(child.props.children, `${key}/`));
    else out.push({ key, node: child });
  });
  return out;
}

export function Toolbar({ label, children, end, summary, onSummary, filters, onClear, canClear, phoneFold = false, className, ...rest }: {
  label: string; children: ReactNode; end?: ReactNode; summary?: ReactNode; onSummary?(): void;
  phoneFold?: boolean | 'all'; // a phone's row with no search folds too: its first part, then Filters with the rest; "all": Filters alone
  filters?: number; // what narrows the list besides the filter's chips, for the phone's count: a scope off its default
  onClear?(): void; // what the sheet's Clear filters does; without it, what the filter's own Clear all does
  canClear?: boolean; // whether Clear filters has something to take away; without it, whether anything is set
} & HTMLAttributes<HTMLDivElement>) {
  const phone = usePhone();
  const bar = useRef<HTMLDivElement>(null);
  const sheet = useRef<HTMLDivElement>(null);
  const boxes = useRef(new Map<string, HTMLElement>());
  const [slots, setSlots] = useState<Record<string, Slot>>({});
  const [chips, setChips] = useState(0);
  const [open, setOpen] = useState(false);
  const [sorted, setSorted] = useState<HTMLTableElement>();
  // beside: the toolbar is on the list side of an open peek, under the mark and in no panel.
  const [beside, setBeside] = useState(false);
  const sorts = useListSorts(phone);
  const narrow = phone;

  const written = partsOf(children);
  const parts = placed(written, slots);
  const keeps = keptOf(parts, { narrow, lead: phone && phoneFold });
  const folded = keeps !== undefined;
  const shown = folded && open;

  // After each draw: which part each box holds, and on a phone how many chips the filter has and which table the
  // sheet sorts. Every one is read from what is drawn, and a reading that draws the same toolbar sets nothing.
  useLayoutEffect(() => {
    const next: Record<string, Slot> = {};
    for (const [key, box] of boxes.current) {
      next[key] = slotOf(box);
      box.setAttribute('data-slot', next[key]);
    }
    const el = bar.current;
    const marked = !!el && el.closest('[data-peek]') !== null && el.closest('.panel') === null;
    if (marked !== beside) setBeside(marked);
    const folds = phone;
    const fold = { narrow: folds, lead: phone && phoneFold };
    if (drawn(written, slots, fold) !== drawn(written, next, fold)) setSlots(next);
    const found = !folds ? 0 : (bar.current?.querySelectorAll('.fchip').length ?? 0) + (sheet.current?.querySelectorAll('.fchip').length ?? 0);
    if (found !== chips) setChips(found);
    // A row that no longer folds has no sheet: one left open would open again with the next peek.
    if (open && !keptOf(placed(written, next), fold)) setOpen(false);
    // The list's table is the one with the toolbar's label, else the only one beside the toolbar: in its page,
    // and in the same panel or in none.
    const near = !el || !folded ? [] : sorts.filter((s) => s.columns.length > 0 && s.table.isConnected
      && (el.closest('.view') ?? document).contains(s.table) && s.table.closest('.panel') === el.closest('.panel'));
    // A row folded without a search is a bar over more than a list: only a table with its label is its own.
    const only = near.length === 1 && keeps?.[0]?.slot === 'search' ? near[0] : undefined;
    const table = (near.find((s) => s.label === label) ?? only)?.table;
    if (table !== sorted) setSorted(table);
  });
  // The table the sheet sorts draws no sort buttons of its own (datatable.css).
  useLayoutEffect(() => {
    if (!sorted) return undefined;
    sorted.setAttribute('data-sort-in', 'filters');
    return () => sorted.removeAttribute('data-sort-in');
  }, [sorted]);
  const sort = sorts.find((s) => s.table === sorted);

  // data-slot is the layout effect's to write: it is what the box holds now, also when the draw did not change.
  const box = (p: Placed) => (
    <div key={p.key} className={keeps?.includes(p) ? 'tb-p tb-k' : 'tb-p'} ref={(el) => {
      if (el) boxes.current.set(p.key, el);
      else boxes.current.delete(p.key);
    }}>{p.node}</div>
  );
  const groups = parts.filter((p) => p.slot === 'group');
  const row = parts.filter((p) => p.slot !== 'group');
  // What a folded row keeps on the page: the search, or the first part of a row folded without one.
  const kept = keeps ?? [];
  const others = [...row.filter((p) => !kept.includes(p)), ...groups];
  // The row is one list in both shapes, so a part that changes place as the row folds stays the part it was.
  // Until the sheet opens a folded row keeps the other parts, drawn by nothing (toolbar.css): the filter's chips
  // are counted from them.
  const FILTERS = 'filters';
  const inRow: (Placed | typeof FILTERS)[] = !folded ? row : open ? [...kept, FILTERS] : [...kept, FILTERS, ...others];
  const set = chips + (filters ?? 0);
  // clear is Clear filters: the page's own, else the filter's own Clear all, or its one chip's remove.
  const clear = () => {
    if (onClear) return onClear();
    for (const line of sheet.current?.querySelectorAll('.tb-chips') ?? []) {
      (line.querySelector<HTMLElement>(':scope > .btn') ?? line.querySelector<HTMLElement>('.fchip-x'))?.click();
    }
  };

  return (
    <>
      {/* Beside an open peek a wide row's scope switch is a compact select; a phone's is whole, in its sheet. */}
      <SegmentedAsSelect.Provider value={beside && !phone}>
        <div {...rest} ref={bar} className={['tb', folded && 'fold', className].filter(Boolean).join(' ')} role="toolbar" aria-label={label}>
          {inRow.map((p) => (p !== FILTERS ? box(p) : (
            <button key="tb-f" type="button" className="btn out tb-f" aria-haspopup="dialog" aria-expanded={open}
              aria-label={set ? `Filters, ${n(set)} set` : 'Filters'} onClick={() => setOpen(true)}>
              <Icon name="filter" size={14} />
              Filters
              {set > 0 && <span className="tb-fn">{n(set)}</span>}
            </button>
          )))}
          {!folded && (groups.length > 0 || !blank(end)) && <div className="tb-r pk-hide">{groups.map(box)}{end}</div>}
          {beside && !blank(summary) && (onSummary
            ? (
              <button type="button" className="tb-sum" title="Close the peek and show the full toolbar" onClick={(e) => {
                const to = afterClose(e.currentTarget);
                onSummary();
                to?.focus();
              }}>{summary}</button>
            )
            : <div className="tb-sum">{summary}</div>)}
        </div>
      </SegmentedAsSelect.Provider>
      {shown && (
        <Sheet title="Filters" className="tbs" done="Done" initialFocus="title" onClose={() => setOpen(false)}
          more={<Button disabled={!(canClear ?? set > 0)} onClick={clear}>Clear filters</Button>}>
          <InFilters.Provider value>
            <div className="tbs-in" ref={sheet} role="group" aria-label={label}>
              {others.map((p) => (
                <div key={p.key} className="tbs-row">
                  {NAMES[p.slot] && <div className="tbs-l">{NAMES[p.slot]}</div>}
                  {box(p)}
                </div>
              ))}
              {sort && (
                <div className="tbs-row">
                  <div className="tbs-l">Sort</div>
                  <div className="tbs-sort" role="group" aria-label="Sort">
                    {sort.columns.map((c) => (
                      <button key={c.key} type="button" className={c.on ? 'tbs-by on' : 'tbs-by'} aria-pressed={c.on}
                        title={c.on ? (c.desc ? 'Highest first' : 'Lowest first') : undefined} onClick={() => sort.sortBy(c.key)}>
                        {c.header}
                        {c.on && <Icon name="down" size={12} className={c.desc ? undefined : 'tbs-up'} />}
                      </button>
                    ))}
                  </div>
                </div>
              )}
              {!blank(end) && <div className="tbs-row tbs-end">{end}</div>}
            </div>
          </InFilters.Provider>
        </Sheet>
      )}
    </>
  );
}
