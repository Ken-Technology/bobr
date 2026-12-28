// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// DataTable is the shared list table, styled by styles/datatable.css. It sorts (or shows the server's order), selects and opens rows, draws
// 200 rows at a time so 5,000 stay smooth, and turns each row into two lines on a phone. Callers filter and page; ui/ListBody.tsx draws a
// list's loading, empty and error states and its footer around it, and a list it loads more of is drawn whole (PagedRows).
import * as React from 'react';
import {
  type ChangeEvent,
  createContext,
  type CSSProperties,
  Fragment,
  type KeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type ReactElement,
  type ReactNode,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { count, NONE } from '../lib/format';
import { useUnder } from '../lib/useMedia';
import { usePhone } from '../lib/usePhone';
import { useOptionalSession } from '../session/session';
import { navigate } from '../shell/route';
import { allColumns, useFolds } from './columns';
import { Flag } from './Flag';
import { Button, EmptyState, Icon } from './kit';
import { saySort } from './listSort';
import '../styles/datatable.css';

// cellOrNone is a cell as drawn: an empty cell (nothing, '', or a lone '-') is the faint en dash every list
// shows for no value, so it never reads as a minus sign. A wide table draws the dash under the column's header;
// a phone row leaves such a cell out with its label (dtbl-nil), where "Chunk –" would say nothing.
const cellOrNone = (v: ReactNode): ReactNode => (v === null || v === undefined || v === '' || v === '-' ? <span className="none">{NONE}</span> : v);

export interface Column<R> {
  key: string; header: ReactNode; cell(row: R): ReactNode;
  sort?(a: R, b: R): number;     // with it the header is a button that sorts
  sortFirst?: 'desc';            // the first press on its header sorts highest first: a number, a cost, a time
  align?: 'left' | 'right'; width?: string; mono?: boolean;
  hidePhone?: boolean;           // left off a phone: the older way to say phone: 'hide'
  phoneAside?: boolean;          // at the right of a phone row's first line: the older way to say phone: 'end'
  // Where the cell goes in a phone row. 'title' is the first line's name: always the first column that is not an icon
  // column, so on another column it reads as 'line'. 'end' is the one cell at the right of that line (the first
  // column that asks). 'line' is the second line, drawn as on a wide screen, in column order. 'hide' leaves it off.
  // Unset, a column is 'line'; in a table that places a column with phone, one past the sixth is 'hide' unless its
  // header is empty (a row's actions): the icon column is not one of the six. A table with no phone on any column
  // predates it and keeps every column. 'first' rides on the first line too, after the name and before the end
  // cell, for a short value that belongs beside the name (who called): it takes what the name leaves, so it is
  // the part of the line that is cut, with an ellipsis, before the name is. It shows no label, and more than one
  // column may ask.
  phone?: 'title' | 'end' | 'line' | 'hide' | 'first';
  // On a phone its header shows before the value ("Steps 6"). Unset, a second-line cell of a column with a header
  // shows it and the end cell does not. false is for a cell that says what it is by itself (a duration, tokens or
  // cost chip, a status mark, an entity's tag): then only a screen reader gets the header.
  phoneLabel?: boolean;
  // On a phone its cell rides in the line of chips under the name, its header before the value ("Vendor fake-a"),
  // where it would else take a labelled line of its own: for a short value (a name, a count, a time), so a list
  // can keep its card to two or three lines. It is for a second-line cell that shows its header; on any other
  // (the end cell, a cell with phoneLabel false, one a phone leaves off) it says nothing. In a table with such a
  // column the cells that keep a line of their own, a labelled one or a bar, are drawn after that line. Unset,
  // the card is as it always was.
  phoneInline?: boolean;
  // A text cell cut to one line with an ellipsis, all of it in its tooltip. Unset, only the title is cut; another
  // column's text wraps unless the column sets maxWidth. false lets the title wrap too.
  cut?: boolean;
  // The most a cell takes: 320px for a cut title and 260px for another cut text unless said; it cuts a text cell.
  // A cell that is not text (it draws its own link, a tag) is held to it and never cut by the table, and so is the
  // line a title shares with what follows it (after).
  maxWidth?: string;
  group?: string;                // columns with the same group share a header above them
  label?: string;                // the column's name in a columns menu, for a header that is not text
  keep?: boolean;                // stays beside an open peek; a table with no kept column keeps all
  hideable?: boolean;            // false: a columns menu cannot hide it (it never hides the title)
  icon?: boolean;                // a narrow column of one icon (the row's status), before the title; one per table
  // The title column's: what follows the name on its line, outside the row's link (a pill, a chip, a small
  // button). The name is cut with an ellipsis to make room; this part never is. Nothing for a row draws nothing.
  after?(row: R): ReactNode;
  // The title column's, in a table that asks for twoLine: the row's second line beside an open peek, where the
  // columns that are not kept are gone (the object a change is of, who made it). Plain words: it is under the
  // name, outside the row's link, in grey, on one line. Nothing for a row draws no line.
  under?(row: R): ReactNode;
  // Its cells stay on one line on a wide screen (a time, a row of chips), so the column is as wide as its longest
  // cell and the table scrolls sideways when the columns need more than the page. A phone row wraps as always.
  nowrap?: boolean;
  // Off until a person turns it on in the list's columns menu: read by ui/columns.ts's useColumns, which leaves
  // the column out. A DataTable given the column draws it.
  hidden?: boolean;
  // What the header means, in a sentence: a small help mark after the header's name (the kit's Flag, which shows
  // the sentence on hover, on focus and on a press). It is beside the sort button, not in it: a press on the name
  // sorts and a press on the mark explains. The header stays plain text, so a phone's sort button and a phone
  // row's label are the name alone.
  help?: string;
  // The window width, in px, from which the column is drawn: in a narrower window the table leaves it out, header
  // and cells, so a list fits its box and does not scroll sideways. It is for what the row's page or panel says
  // anyway (an id, a second count). A phone's card is not affected: it has its own layout (phone). The title is
  // never left out. The rows keep the order of a sort by a column that is left out, and the list's columns menu
  // says "Hidden at this width" on its row. Unset, the column is drawn at every width.
  from?: number;
}

// RowGroup is a group row with more than a word: its label, how many rows the group holds (a muted number after
// the label) and what sits at its right end (a small action, a menu). Rows with the same key share one group row;
// a key of '' draws none. noun is what the count counts, one and many: with it the number reads "3 operations",
// not a bare 3. A list that folds its groups (groupFold) draws a chevron before the label, and one that passes
// every group it has (groups) gets the row of a group with no rows too.
export interface RowGroup { key: string; label: ReactNode; count?: number; noun?: readonly [one: string, many: string]; end?: ReactNode }

export interface Sort { key: string; dir: 'asc' | 'desc' }

// PAGE is how many rows the table draws at first, and how many more each "Show more" adds.
const PAGE = 200;

// PagedRows is true for a table whose caller pages its rows (ui/ListBody.tsx sets it for a list with "Load more"):
// the rows given are the ones a person asked for, a page at a time, so the table draws every one of them. Its own
// 200 at a time would leave the rows of a later page undrawn under a footer that counts them.
export const PagedRows = createContext(false);

// DRAWN is, for the tables that share a range (found by the range's anchor, the one thing they all hold), the keys
// each draws and lets a person tick. A span from one table to another ticks only those: a table knows what its
// own canSelect refuses and which of its rows are drawn, and nothing of the kind about its neighbours.
const DRAWN = new WeakMap<object, Map<string, ReadonlySet<string>>>();

// PHONE_COLUMNS is how many columns a phone row holds before the rest are left off.
const PHONE_COLUMNS = 6;

type Place = 'title' | 'icon' | 'end' | 'line' | 'hide' | 'first';

// places is where each column's cell goes in a phone row. The six-column limit is for a table that places its
// columns with phone: the older lists (hidePhone and phoneAside only) say which columns a phone drops themselves.
// It counts the columns as the table lists them, the title first, and never an icon column.
function places<R>(columns: Column<R>[], titleAt: number): Place[] {
  const limit = columns.some((c) => c.phone !== undefined) ? PHONE_COLUMNS : columns.length;
  let end = false;
  let nth = 0; // this column's number among the ones that are no icon
  return columns.map((c, j) => {
    if (!c.icon) nth += 1;
    if (j === titleAt) return 'title';
    const asked = c.phone ?? (c.hidePhone ? 'hide' : c.phoneAside ? 'end' : undefined);
    if (asked === 'hide') return 'hide';
    if (c.icon) return 'icon';
    if (asked === 'first') return 'first';
    if (asked === 'end' && !end) {
      end = true;
      return 'end';
    }
    return asked === undefined && nth > limit && c.header !== '' ? 'hide' : 'line';
  });
}

// headed is a column whose header a person reads on a wide screen: text, a number, something drawn. An empty
// header (a row's actions) is none.
const headed = (h: ReactNode): boolean => !(h === undefined || h === null || typeof h === 'boolean' || h === '');

// reveal scrolls the box the table scrolls in, and only that box, by the least that shows the row whole: under a
// sticky header, and above what the box keeps clear at its foot (scroll-padding-bottom: a footer that sticks there).
// A page that scrolls as a whole is left where it is.
function reveal(row: HTMLElement, table: HTMLTableElement) {
  let box = table.parentElement;
  while (box && !(box.scrollHeight > box.clientHeight && /auto|scroll/.test(getComputedStyle(box).overflowY))) box = box.parentElement;
  if (!box || box === document.body || box === document.documentElement) return;
  const head = table.classList.contains('sticky') ? (table.tHead?.getBoundingClientRect().height ?? 0) : 0;
  const foot = parseFloat(getComputedStyle(box).getPropertyValue('scroll-padding-bottom')) || 0;
  const at = row.getBoundingClientRect();
  const edge = box.getBoundingClientRect().top + box.clientTop;
  const top = edge + head;
  const bottom = edge + box.clientHeight - foot;
  if (at.top < top) box.scrollTop -= top - at.top;
  else if (at.bottom > bottom) box.scrollTop += at.bottom - bottom;
}

// byKeys says the last thing a person did was press a key, not the pointer. A row that takes the focus then was
// sent it by the keyboard (Tab, an arrow, J or K, Escape in the row's panel) and shows the focus ring. Any other
// focus on a row is a script's: the row's panel opened from its address or closed under the pointer, and the row
// is marked data-quiet, which the styles draw with no ring, so an open row shows its tint and its left bar alone.
// A key pressed while such a row has the focus takes the mark off: the person is on the keyboard now.
let byKeys = false;
if (typeof window !== 'undefined') {
  window.addEventListener('keydown', () => {
    byKeys = true;
    document.activeElement?.removeAttribute('data-quiet');
  }, true);
  const pointer = () => {
    byKeys = false;
  };
  window.addEventListener('pointerdown', pointer, true);
  window.addEventListener('mousedown', pointer, true);
}

// A click on these inside a row is theirs, not the row's.
const OWN_CLICK = 'a,button,input,select,textarea,label,.dtbl-ck';

// CONTROL is what takes the focus inside a row: its link, a cell's link or button, its checkbox.
const CONTROL = 'a[href],button,input,select,textarea,[tabindex]';
// OVER is what a control opens over the row: it keeps its own keys and its own tab stops.
const OVER = '[role="dialog"],[role="menu"],[role="listbox"]';
// TYPING keeps the arrow keys: they move its caret or its choice.
const TYPING = 'input:not([type="checkbox"]):not([type="radio"]),select,textarea,[contenteditable=""],[contenteditable="true"],[role="textbox"],[role="combobox"]';

// stopOf is a row's one tab stop: the row itself when it opens in place, else the link in its name. A row that
// does not open has none.
function stopOf(tr: Element | null): HTMLElement | null {
  if (!(tr instanceof HTMLElement)) return null;
  return tr.getAttribute('tabindex') === '0' ? tr : tr.querySelector<HTMLElement>(':scope > .dtbl-title .dtbl-link');
}

// controlsOf are the controls inside a row in the order drawn, without what one of them opened over it.
function controlsOf(tr: Element): HTMLElement[] {
  return [...tr.querySelectorAll<HTMLElement>(CONTROL)].filter((el) => !el.closest(OVER));
}

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// nothing is a value React draws as nothing, or the 0 and '' a caller's `cond && <X />` leaves: no sub-row for it.
const nothing = (v: ReactNode): boolean => v === undefined || v === null || typeof v === 'boolean' || v === '' || v === 0;

// emptyLine is what a table with no rows says by default: "No" and its label. The label starts in lower case only
// when its first word is a plain capitalized one ("Operations", "Load now"), so "API keys" and "iOS builds" stay as
// they are; with no label there is nothing to name.
function emptyLine(label: string): string {
  const name = lowerLabel(label);
  return name ? `No ${name}` : 'Nothing here yet';
}

// warned are the tables already named to the developer, so a table that draws often is named once.
const warned = new Set<string>();

// warnNoEmpty tells the developer, in development only, that a table drew the kit's fallback: every list has an
// empty state of its own (an icon, what the list is for, the one button that fills it), given as empty here or
// to the ListBody around the table. It names the table by its label and by the component that drew it, which
// React knows while the table is being drawn (for the first 10,000 elements of a busy moment: past that the
// warning names the table alone).
function warnNoEmpty(label: string): void {
  if (!import.meta.env.DEV || warned.has(label)) return;
  warned.add(label);
  const stack = (React as { captureOwnerStack?: () => string | null }).captureOwnerStack?.() ?? '';
  const by = /(?:at|in) ([\w$.]+)/.exec(stack)?.[1];
  console.warn(`DataTable "${label}" has no rows and no empty state of its own, so it drew the kit's fallback. `
    + `Pass empty, or draw it in a ListBody with empty.${by ? ` Drawn by ${by}.` : ''}`);
}

// FallbackEmpty is what a table with no rows and no empty of its own shows: the small empty state whole, with an
// icon, "No" and the label, and one sentence that names the list. It is a stand-in, not a design: see warnNoEmpty.
function FallbackEmpty({ label }: { label: string }): ReactElement {
  const named = label.trim();
  return (
    <EmptyState className="sm" icon="rows" title={emptyLine(label)}>
      {named ? `Nothing is listed under ${named} yet.` : 'This list is empty.'}
    </EmptyState>
  );
}

// lowerLabel is a list's label as it reads inside a sentence: "Operations" is "operations", "API keys" stays.
export function lowerLabel(label: string): string {
  const name = label.trim();
  const [a = '', b = ''] = name;
  const plain = a !== a.toLowerCase() && b !== b.toUpperCase();
  return plain ? a.toLowerCase() + name.slice(a.length) : name;
}

// keyOf is the key of what groupBy answered: rows with the same one share a group row.
const keyOf = (g: string | RowGroup): string => (typeof g === 'object' ? g.key : g);

// runs splits the columns into runs of neighbours with the same group; a column with no group is its own run.
function runs<R>(columns: Column<R>[]): { group?: string; columns: Column<R>[] }[] {
  const out: { group?: string; columns: Column<R>[] }[] = [];
  for (const c of columns) {
    const last = out[out.length - 1];
    if (c.group && last?.group === c.group) last.columns.push(c);
    else out.push({ group: c.group, columns: [c] });
  }
  return out;
}

// A real <table>. Sorting is kept by the table unless sort and onSort are given. With selected and
// onSelect each row has a checkbox and the header has one for all shown rows (Shift+click selects a
// span, across the tables that share a range). canSelect leaves a row out: its box is off, and the header box and
// a Shift+click span skip it, also a span that began in another table of the range: that one ticks drawn rows only.
// onRowClick makes a row a button (Enter and Space too) and activeKey marks the open one.
//
// A row that opens is one tab stop, as a grid's row is: the row itself with onRowClick, else the link in its name
// (rowHref). Tab goes from row to row, so 46 calls are 46 stops, not one for every link, chip and box in them.
// From the stop the right and left arrows go through what the row holds, in the order drawn (its checkbox, its
// link, a cell's link, its menu), and the up and down arrows go to the row above or below from anywhere in it.
// Enter on a control is the control's. A text field in a row keeps its arrows, and so does a menu a control
// opened. A table whose rows do not open is left as it is: every control in it is a stop.
// When another row opens while the focus is in the list (J, K or the peek's arrows moved the open row), the focus
// goes to the open row, so one row is marked and not two. A focus outside the list (in the peek) stays there.
// On a phone each row is a card: the status icon, the title and one end cell, then the other cells as they draw
// on a wide screen, each on a line of two columns, its column's header at the left in the secondary tone and the
// value in the rest (Column.phone says where a cell goes, phoneLabel false leaves the header to a screen reader
// and the cell in a line with such cells). A cell that draws a bar (the kit's Meter) has a line as wide as the
// card, the bar under its label and over its caption. A column that says phoneInline keeps its cell in the line of
// chips under the name instead, its header before its value, and the lines of their own follow that line, so a
// list can hold its card to two or three lines. A title that is text is one line, cut with an ellipsis,
// with all of it in its tooltip; text in another column wraps unless the column sets cut or maxWidth. Over the
// rows a phone has a bar with the select-all box and a button for each column that sorts, unless the list's
// toolbar offers the sort in its Filters sheet (ui/Toolbar.tsx): then the bar is the box alone, or is not drawn.
//
// density "compact" draws 36px rows in place of 44px ones. groupBy draws a muted row with the value it gives above
// each run of rows that share it (a day, a prefix), in the order drawn; '' draws none. It may answer a RowGroup
// in place of the text: the row then shows the label, a count and something at its right end. groupFold is the
// name the list's folded groups are kept under (ui/columns.ts's useFolds, as its hidden columns are): with it a
// group row starts with a chevron, a button named by the group, that folds the group's rows away, and the fold is
// still there after a reload. A folded group's rows are not drawn, so the header box does not tick them, and the
// ones ticked before the fold leave the selection (onSelect hears it without them). groups
// is every group the list has, in the order it draws them: a group with no rows then still has its row, where
// that order puts it, without a chevron; a list with groups and no rows draws them and no empty line. rowClass adds a
// class to a row: dtbl-dim is the kit's, for a row that is off (a paused alert, a revoked key). brief is a short
// table in a card (Home's summaries): on a phone it has no header and each row is one line (the icon, the name,
// the other cells without their labels, the end cell), and it never has a sticky header or a footer. briefFooter is
// a brief table's own last line, under its rows and across the table: where the whole list is ("All 8 agents", a
// link to it). A table with no rows draws none, and a table that is not brief has footer for that. twoLine is
// for a brief table whose rows have no page of their own (a tenant's keys): its phone row keeps the second line
// every other table's has, each cell with its label, so nothing a row says is lost on a phone. In any table twoLine
// also draws the title column's under as the row's second line beside an open peek on a wide screen, where the
// columns that are not kept are gone. phoneOneLine keeps a phone card's second line on one row, for a list whose
// card is two lines whatever a row holds (a call: what answered and what it took): no cell there shows its label,
// each takes the room it needs and no more, a right-aligned column's cell (a number: a duration, a cost) is
// always whole, and the others are cut inside their own cells where the line is short. When activeKey changes, its
// row is brought into view inside the box the table scrolls in. stickyHeader keeps the header in view while that
// box scrolls: the table is then not its own sideways scroll box, so its box (a PeekLayout's list, a ListBody) is.
//
// The table always orders the rows by the sort's column, also while the list's columns menu hides that column.
// sort alone is where it starts; with onSort as well the caller keeps the sort (in the URL, say) and passes each
// change back. "Shown" rows are the ones drawn: the header checkbox adds or removes those and leaves every other
// key in selected as it is.
//
// serverSort is for rows the server ordered: the table shows the sort and calls onSort, and never reorders. A column
// is sortable when it has sort; with serverSort that function is not called. subRows draws what it returns in a row
// of its own under the row, across the table. rowHref makes the row's title a real link, so the browser can open it
// in a new tab, and a plain click on the row goes there; with onRowClick as well, a plain click on the row or on its
// link opens it in place (a peek) and the link's address is for a new tab. A row rowHref gives no address ('' too)
// has no link, and without onRowClick it does not open. The title is the first column that is not an icon column;
// when its cell is text, the cell's tooltip holds it for where the styles cut it short. rowTitle gives the row's
// link a tooltip of the page's own (the whole name where the cell draws a short one); on a row with no link it is
// the name's. Beside an open peek (styles:
// [data-peek]) a table with a kept column keeps only what it marks with data-keep: the kept columns, the title, the
// icon, the checkbox, the header of a group with a kept column and the lines that span the table.
export function DataTable<R>(p: {
  rows: R[]; columns: Column<R>[]; rowKey(row: R): string; label: string;
  sort?: Sort; onSort?(s: Sort): void;
  selected?: Set<string>; onSelect?(keys: Set<string>): void; canSelect?(row: R): boolean;
  // range is for one list drawn as several tables (a card per group): keys is the whole list in the order the
  // tables draw it, and anchor the last row clicked in any of them, so Shift+click spans the tables.
  range?: { keys: readonly string[]; anchor: { current: string | undefined } };
  onRowClick?(row: R): void; activeKey?: string;
  empty?: ReactNode; footer?: ReactNode; stickyHeader?: boolean;
  serverSort?: boolean; subRows?(row: R): ReactNode | undefined; rowHref?(row: R): string | undefined;
  rowTitle?(row: R): string | undefined;
  density?: 'comfortable' | 'compact'; groupBy?(row: R): string | RowGroup;
  groupFold?: string; groups?: RowGroup[];
  rowClass?(row: R): string | undefined; brief?: boolean; twoLine?: boolean; phoneOneLine?: boolean; briefFooter?: ReactNode;
}): ReactElement {
  const { rows, rowKey, onSelect, onRowClick, activeKey, rowHref } = p;
  // given is every column the caller passed; columns the ones drawn: without those the window is too narrow for
  // (Column.from). A phone draws them all in its card, and so does a table that names no width.
  const given = p.columns;
  const phone = usePhone();
  const under = useUnder(useMemo(() => given.flatMap((c) => (c.from === undefined ? [] : [c.from])), [given]));
  const columns = useMemo(() => {
    if (phone || !under.size) return given;
    const title = Math.max(0, given.findIndex((c) => !c.icon));
    return given.filter((c, j) => j === title || c.from === undefined || !under.has(c.from));
  }, [given, phone, under]);
  const selected = p.selected && onSelect ? p.selected : undefined;
  const [ownSort, setOwnSort] = useState<Sort | undefined>(p.sort);
  const sort = p.sort && p.onSort ? p.sort : ownSort;
  const [limit, setLimit] = useState(PAGE);
  const paged = useContext(PagedRows);
  // anchor is the key of the last row whose checkbox was clicked: Shift+click selects from it.
  const anchor = useRef<string | undefined>(undefined);
  const last = p.range?.anchor ?? anchor;
  const id = useId();

  // The sort's column may be one a person hid in the list's columns menu (ui/columns.ts), or one the window has no
  // room for: the rows keep its order.
  const sortCol = allColumns(given).find((c) => c.key === sort?.key && c.sort);
  // Rows the server ordered are drawn as they came.
  const by = p.serverSort ? undefined : sortCol?.sort;
  const desc = sort?.dir === 'desc';
  const sorted = useMemo(() => {
    if (!by) return rows;
    const sign = desc ? -1 : 1;
    return [...rows].sort((a, b) => sign * by(a, b));
  }, [rows, by, desc]);
  const paging = useMemo(() => (!paged && sorted.length > limit ? sorted.slice(0, limit) : sorted), [sorted, limit, paged]);
  // A folded group's rows are not drawn: shown are the rows that are.
  const { groupBy } = p;
  // The folds are the signed-in person's own (ui/folds.ts): a table drawn with nobody signed in keeps none.
  const me = useOptionalSession()?.principal;
  const [folded, setFold] = useFolds(p.groupFold, me && { project: me.project, who: me.name });
  const folds = p.groupFold !== undefined && groupBy !== undefined;
  const hides = folds && folded.size > 0;
  // With nothing folded the rows are the same list, whatever groupBy is this time.
  const shown = useMemo(() => (hides && groupBy ? paging.filter((r) => !folded.has(keyOf(groupBy(r)))) : paging), [hides, paging, folded, groupBy]);
  const keys = useMemo(() => shown.map(rowKey), [shown, rowKey]);
  // refused are the shown keys canSelect leaves out; pickable the others, the ones the header box ticks.
  const { canSelect } = p;
  const refused = useMemo(() => new Set(canSelect ? shown.filter((r) => !canSelect(r)).map(rowKey) : []), [shown, rowKey, canSelect]);
  const pickable = useMemo(() => (refused.size ? keys.filter((k) => !refused.has(k)) : keys), [keys, refused]);
  // What is ticked is what is drawn. A row ticked before its group folded would stay in the selection with its box
  // out of sight, and the bulk bar would count it and act on it: so the rows a fold hides leave the selection,
  // whichever table of the list folded the group, before the bar is painted with them. Opened again they come
  // back unticked.
  useLayoutEffect(() => {
    if (!hides || !groupBy || !selected?.size || !onSelect) return;
    const hidden = sorted.filter((r) => folded.has(keyOf(groupBy(r)))).map(rowKey).filter((k) => selected.has(k));
    if (!hidden.length) return;
    const next = new Set(selected);
    for (const k of hidden) next.delete(k);
    onSelect(next);
  }, [hides, groupBy, selected, onSelect, sorted, folded, rowKey]);

  const shared = p.range?.anchor;
  useEffect(() => {
    if (!shared) return undefined;
    const tables = DRAWN.get(shared) ?? new Map<string, ReadonlySet<string>>();
    DRAWN.set(shared, tables);
    tables.set(id, new Set(pickable));
    return () => {
      tables.delete(id);
    };
  }, [shared, id, pickable]);

  const selectable = !!selected;
  const picked = selected ? pickable.filter((k) => selected.has(k)).length : 0;
  const allBox = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (allBox.current) allBox.current.indeterminate = picked > 0 && picked < pickable.length;
  });

  const groups = columns.some((c) => c.group) ? runs(columns) : undefined;
  const span = columns.length + (selectable ? 1 : 0);
  // The title is the first column that is not an icon: the row's header, a phone row's name, the checkbox's name.
  const titleAt = Math.max(0, columns.findIndex((c) => !c.icon));
  const place = places(columns, titleAt);
  // the phone shows the header row only for what it holds there: the select-all box and the sort buttons
  const phoneSort = columns.some((c, j) => c.sort && place[j] !== 'hide');
  // a value's label names its group as well only where two columns share a header ("On" and "On")
  const twice = new Set(columns.map((c) => c.header).filter((h, i, all) => typeof h === 'string' && all.indexOf(h) !== i));
  // Beside an open peek a table with a kept column keeps what it marks; with none it marks nothing and keeps all.
  const keeps = columns.some((c) => c.keep);
  const whole = keeps ? '' : undefined; // the checkbox, and a cell that spans the table
  const kept = (c: Column<R>) => (keeps && (c.keep || c.icon || c === columns[titleAt]) ? '' : undefined);
  // The row of group names stays beside a peek only when a group has a kept column: then every cell over a kept
  // column stays, so the row's top line is whole. Otherwise none is marked and the styles give the line to the
  // header row under it.
  const keptRun = (g: { columns: Column<R>[] }) => g.columns.some((c) => kept(c) === '');
  const groupRow = !!groups?.some((g) => g.group && keptRun(g));
  const keptGroup = (g: { columns: Column<R>[] }) => (groupRow && keptRun(g) ? '' : undefined);
  // inline is a column whose cell rides in a phone card's line of chips with its header before it (phoneInline):
  // a second-line cell that shows its header. Any other cell has no labelled line to give up.
  const inline = (c: Column<R>, j: number) => !p.phoneOneLine && !!c.phoneInline && place[j] === 'line' && (c.phoneLabel ?? headed(c.header));
  const hasInline = columns.some(inline);
  // hrefOf is the row's address; an empty one is none.
  const hrefOf = (row: R) => rowHref?.(row) || undefined;

  function sortBy(c: Column<R>) {
    const next: Sort = sort?.key === c.key ? { key: c.key, dir: sort.dir === 'asc' ? 'desc' : 'asc' } : { key: c.key, dir: c.sortFirst ?? 'asc' };
    if (!(p.sort && p.onSort)) setOwnSort(next);
    p.onSort?.(next);
  }

  function toggle(key: string, shift: boolean) {
    if (!selected || !onSelect || refused.has(key)) return;
    const on = !selected.has(key);
    const next = new Set(selected);
    const from = last.current;
    // Within this table a span follows the rows as it draws them; from a row of another table of the range, the range.
    const order: readonly string[] = from !== undefined && !keys.includes(from) && p.range ? p.range.keys : keys;
    const a = shift && from !== undefined ? order.indexOf(from) : -1;
    const b = order.indexOf(key);
    const span = a >= 0 && b >= 0 ? order.slice(Math.min(a, b), Math.max(a, b) + 1) : [key];
    // Over the range a span ticks only what one of its tables draws with a box that is on: not a row another
    // table refuses, nor one past the rows a table draws, which nobody sees.
    const tables = order === keys || !shared ? undefined : [...(DRAWN.get(shared)?.values() ?? [])];
    for (const k of span) {
      if (refused.has(k) || (tables && !tables.some((t) => t.has(k)))) continue;
      if (on) next.add(k);
      else next.delete(k);
    }
    last.current = key;
    onSelect(next);
  }

  function toggleAll() {
    if (!selected || !onSelect) return;
    const next = new Set(selected);
    const on = picked < pickable.length;
    for (const k of pickable) {
      if (on) next.add(k);
      else next.delete(k);
    }
    onSelect(next);
  }

  function rowClick(e: ReactMouseEvent<HTMLTableRowElement>, row: R) {
    const to = onRowClick ? undefined : hrefOf(row);
    if (!onRowClick && to === undefined) return;
    const own = (e.target as Element).closest(OWN_CLICK);
    if (own && e.currentTarget.contains(own)) return;
    // a drag that selected text in the row is not a click
    const text = window.getSelection();
    if (text && !text.isCollapsed && e.currentTarget.contains(text.anchorNode)) return;
    if (onRowClick) onRowClick(row);
    // with a modifier key the row stands down: the link in its title is what opens a new tab
    else if (to !== undefined && !(e.metaKey || e.ctrlKey || e.shiftKey || e.altKey)) navigate(to);
  }

  // A plain click on the row's link opens the row in place when the table has onRowClick; with a modifier key the
  // browser opens the link's address.
  function linkClick(e: ReactMouseEvent<HTMLAnchorElement>, row: R) {
    if (!onRowClick || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    onRowClick(row);
  }

  // Enter and Space open the focused row. The arrows move the focus: up and down to the stop of the row above or
  // below, over a sub-row and a group row, and right and left through the row's own controls, the row first when
  // it is the stop. A control that is not drawn (a phone leaves a cell out) is stepped over.
  function rowKeyDown(e: KeyboardEvent<HTMLTableRowElement>, row: R) {
    const tr = e.currentTarget;
    const at = e.target as HTMLElement;
    if (at === tr && onRowClick && (e.key === 'Enter' || e.key === ' ')) {
      e.preventDefault();
      onRowClick(row);
      return;
    }
    const stop = stopOf(tr);
    if (!stop || e.defaultPrevented || e.altKey || e.ctrlKey || e.metaKey) return;
    if (at !== tr && (at.matches(TYPING) || at.closest(OVER))) return;
    let line: (HTMLElement | null)[] = [];
    // On the link of a list whose rows open a page, J and K move as the down and up arrows do: such a list has no
    // panel beside it whose keys they would be (ui/Peek.tsx).
    const jk = stop !== tr && at === stop ? e.key.toLowerCase() : '';
    const down = e.key === 'ArrowDown' || jk === 'j';
    if (down || e.key === 'ArrowUp' || jk === 'k') {
      const step = down ? 'nextElementSibling' : 'previousElementSibling';
      for (let to = tr[step]; to; to = to[step]) if (to.classList.contains('dtbl-row')) line.push(stopOf(to));
    } else if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
      const all = [...(stop === tr ? [tr] : []), ...controlsOf(tr)];
      const i = all.indexOf(at);
      line = i < 0 ? [] : e.key === 'ArrowRight' ? all.slice(i + 1) : all.slice(0, i).reverse();
    } else return;
    for (const to of line) {
      if (!to || (to as HTMLButtonElement).disabled) continue;
      to.focus();
      if (document.activeElement !== to) continue;
      e.preventDefault();
      return;
    }
  }

  const left = sorted.length - paging.length;
  const selId = `${id}-sel`;

  // The open row is brought into view when another row opens, and when it arrives with a later page.
  const table = useRef<HTMLTableElement>(null);
  const activeShown = activeKey !== undefined && keys.includes(activeKey);
  useEffect(() => {
    if (!activeShown || !table.current) return;
    const row = table.current.querySelector<HTMLElement>(':scope > tbody > tr[aria-current="true"]');
    if (!row) return;
    reveal(row, table.current);
    // The focus goes with the open row when it was in the list, on another row or on a control inside one.
    const from = document.activeElement?.closest('tr.dtbl-row');
    if (from && from !== row && from.parentElement === row.parentElement) stopOf(row)?.focus();
  }, [activeKey, activeShown]);
  // One tab stop a row: in a row that opens, everything but its stop leaves the tab order. The cells are the
  // caller's to draw, so this is done to what they drew, after each draw.
  useLayoutEffect(() => {
    for (const tr of table.current?.querySelectorAll<HTMLElement>(':scope > tbody > tr.dtbl-row') ?? []) {
      const stop = stopOf(tr);
      if (!stop) continue;
      for (const el of controlsOf(tr)) if (el !== stop && el.tabIndex >= 0) el.tabIndex = -1;
    }
  });
  // What the table sorts by is said to the toolbar's Filters sheet (ui/listSort.ts): on a phone the list's toolbar
  // offers the sort there, and marks this table data-sort-in, so the bar of sort buttons over the rows is not
  // drawn twice. The columns are the ones the phone's bar holds: those that sort and that a phone row shows. A
  // brief table has no bar, and says nothing. A column the window has no room for is still said, and a press on
  // it still sorts: only its header is gone. A toolbar is told only when the columns or the sort change, so the
  // sortBy it holds may be one said draws ago: it calls through sortNow, which every draw sets, and so runs the
  // onSort the page gave this draw and never one that closed over an earlier draw's filters.
  const givenPlace = columns === given ? place : places(given, Math.max(0, given.findIndex((c) => !c.icon)));
  const sorts = p.brief ? [] : given.filter((c, j) => c.sort && givenPlace[j] !== 'hide');
  const sortNow = useRef<(key: string) => void>(() => undefined);
  const sortsSame = `${p.label}\n${sorts.map((c) => `${c.key} ${typeof c.header === 'string' ? c.header : c.label ?? ''}`).join('\n')}\n${sortCol?.key ?? ''} ${desc}`;
  useLayoutEffect(() => {
    sortNow.current = (key) => {
      const c = given.find((x) => x.key === key && x.sort);
      if (c) sortBy(c);
    };
    if (!table.current || !sorts.length) return saySort(id, undefined);
    saySort(id, {
      label: p.label,
      table: table.current,
      columns: sorts.map((c) => ({ key: c.key, header: headed(c.header) && typeof c.header !== 'object' ? c.header : c.label ?? c.header, on: sortCol?.key === c.key, desc })),
      sortBy: (key) => sortNow.current(key),
    }, sortsSame);
  });
  useEffect(() => () => saySort(id, undefined), [id]);
  // A brief table is short and sits in a card: nothing scrolls under a header there.
  const sticky = p.stickyHeader && !p.brief;

  // drawRow is one row and, under it, what subRows gives.
  const drawRow = (row: R, i: number): ReactNode => {
    const key = keys[i];
    const isSel = !!selected?.has(key);
    const titleId = `${id}-t${i}`;
    const sub = p.subRows?.(row);
    const to = hrefOf(row);
    return (
      <Fragment key={key}>
        <tr
          className={cx('dtbl-row', (onRowClick || to !== undefined) && 'click', isSel && 'sel', key === activeKey && 'on', p.rowClass?.(row))}
          aria-current={key === activeKey ? 'true' : undefined}
          tabIndex={onRowClick ? 0 : undefined}
          onClick={(onRowClick || rowHref) && ((e) => rowClick(e, row))}
          onKeyDown={onRowClick || to !== undefined ? (e) => rowKeyDown(e, row) : undefined}
          onFocus={(e) => {
            if (e.target === e.currentTarget && !byKeys) e.currentTarget.setAttribute('data-quiet', '');
          }}
          onBlur={(e) => {
            if (e.target === e.currentTarget) e.currentTarget.removeAttribute('data-quiet');
          }}
        >
          {selectable && (
            <td className="dtbl-ck" data-keep={whole} onClick={(e) => e.target === e.currentTarget && toggle(key, e.shiftKey)}>
              <input
                type="checkbox"
                aria-labelledby={`${selId} ${titleId}`}
                checked={isSel}
                disabled={refused.has(key)}
                onChange={(e: ChangeEvent<HTMLInputElement>) => toggle(key, (e.nativeEvent as MouseEvent).shiftKey === true)}
              />
            </td>
          )}
          {columns.map((c, j) => {
            const cls = cx(c.align === 'right' && 'r', c.mono && 'mono', c.nowrap && 'dtbl-nw', place[j] === 'hide' && 'hide-phone', place[j] === 'end' && 'dtbl-aside', place[j] === 'first' && 'dtbl-first');
            const cell = c.icon && j !== titleAt ? undefined : c.cell(row);
            const shownCell = cellOrNone(cell);
            const nil = shownCell !== cell;
            const text = typeof cell === 'string' && !nil ? cell : undefined;
            // The title's text is one line, and another column's when it says so; its tooltip holds all of it.
            const isCut = text !== undefined && (c.cut ?? (j === titleAt || c.maxWidth !== undefined));
            // What is not text is held to the column's maxWidth and drawn as the caller made it.
            const held = text === undefined && !nil && c.maxWidth !== undefined;
            const cut = (isCut || held) && c.maxWidth ? ({ '--cut': c.maxWidth } as CSSProperties) : undefined;
            if (j === titleAt) {
              const name = shownCell;
              const after = c.after?.(row);
              // twoLine: what the dropped columns said, under the name. Shown beside an open peek only (datatable.css).
              const under = p.twoLine ? c.under?.(row) : undefined;
              const line2 = nothing(under) ? null : <div className="dtbl-under">{under}</div>;
              // The page's own tooltip for the row takes the place of the name's.
              const tip = p.rowTitle?.(row) || undefined;
              if (!nothing(after)) {
                // The name and what follows it share a line: the name is the box that is cut, and the
                // row's link, and the checkbox is named by it alone.
                return (
                  <th key={c.key} scope="row" data-keep={kept(c)} className={cx('dtbl-title', cls, 'dtbl-has-after')} style={cut}>
                    <div className="dtbl-name">
                      {to === undefined ? <span id={titleId} className="dtbl-n" title={tip ?? text}>{name}</span> : (
                        <a id={titleId} className="dtbl-link dtbl-n" href={to} title={tip ?? text} tabIndex={onRowClick ? -1 : undefined} onClick={(e) => linkClick(e, row)}>{name}</a>
                      )}
                      <span className="dtbl-after">{after}</span>
                    </div>
                    {line2}
                  </th>
                );
              }
              return (
                <th key={c.key} id={line2 ? undefined : titleId} scope="row" data-keep={kept(c)} className={cx('dtbl-title', cls, isCut && 'dtbl-cut', held && 'dtbl-held')} style={cut} title={to === undefined ? tip ?? text : tip ? undefined : text}>
                  {to === undefined ? (line2 ? <span id={titleId}>{name}</span> : name) : (
                    <a id={line2 ? titleId : undefined} className="dtbl-link" href={to} title={tip} tabIndex={onRowClick ? -1 : undefined} onClick={(e) => linkClick(e, row)}>{name}</a>
                  )}
                  {line2}
                </th>
              );
            }
            if (c.icon) return <td key={c.key} data-keep={kept(c)} className={cx('dtbl-ic', cls)}>{c.cell(row)}</td>;
            // A phone shows the header before a second-line value unless the column says no. A cell on the first
            // line after the name shows none, and neither does any cell of a second line held to one row.
            const named = place[j] !== 'first' && !p.phoneOneLine && (c.phoneLabel ?? (place[j] === 'line' && headed(c.header)));
            return (
              <td key={c.key} data-keep={kept(c)} className={cx(cls, named && 'dtbl-named', named && inline(c, j) && 'dtbl-inl', nil && 'dtbl-nil') || undefined} style={cut}>
                <span className="dtbl-lbl">
                  {c.group && twice.has(c.header) && <span className="dtbl-lg">{c.group} </span>}
                  {c.header}
                </span>
                <div className={cx('dtbl-v', isCut && 'dtbl-cut', held && 'dtbl-held')} title={isCut ? text : undefined}>{shownCell}</div>
              </td>
            );
          })}
        </tr>
        {!nothing(sub) && (
          <tr className="dtbl-sub">
            <td colSpan={span} data-keep={whole}>{sub}</td>
          </tr>
        )}
      </Fragment>
    );
  };

  // bandRow is a group's row: the text groupBy gave, or a RowGroup's label, count and end. A list that folds its
  // groups starts the row with the chevron, a button named by the group's label; a group with no rows has none
  // to fold and keeps the chevron's room, so the labels line up.
  const bandRow = (group: string | RowGroup, n: number, has: boolean): ReactNode => {
    const g = typeof group === 'object' ? group : undefined;
    const text = typeof group === 'object' ? group.label : group;
    const shut = folds && has && folded.has(keyOf(group));
    const labelId = `${id}-g${n}`;
    return (
      <tr key={`band ${n}`} className={cx('dtbl-band', shut && 'folded', !has && 'dtbl-band-none')}>
        <td colSpan={span} data-keep={whole}>
          {g || folds ? (
            <div className="dtbl-band-in">
              {folds && (has ? (
                <button type="button" className="dtbl-fold" aria-expanded={!shut} aria-labelledby={labelId} onClick={() => setFold(keyOf(group), !shut, wholeList())}>
                  <Icon name={shut ? 'chevr' : 'chev'} size={14} />
                </button>
              ) : <span className="dtbl-fold" aria-hidden="true" />)}
              <span id={labelId} className="dtbl-band-l">{text}</span>
              {g?.count !== undefined && <span className="dtbl-band-n">{count(g.count)}{g.noun && ` ${g.noun[g.count === 1 ? 0 : 1]}`}</span>}
              {g && !nothing(g.end) && <span className="dtbl-band-end">{g.end}</span>}
            </div>
          ) : text}
        </td>
      </tr>
    );
  };

  // The body in the order drawn: a group row over each run of rows that share a group, the rows of a group that
  // is not folded, and the groups with no rows where the list's own order (groups) puts them: before the first
  // group that follows them there, and the rest after the last row, once every row is drawn.
  const body: ReactNode[] = [];
  const order = p.groups?.map((g) => g.key) ?? [];
  const filled = new Set(p.groups && groupBy ? sorted.map((r) => keyOf(groupBy(r))) : []);
  // wholeList is every group the list has, when it names them (groups): a fold then drops the stored groups
  // that are gone. Rows alone may be a part of the list, a filtered one, so they say nothing of what is gone.
  const wholeList = (): string[] | undefined => (p.groups ? [...order, ...filled] : undefined);
  const bare = (p.groups ?? []).map((g, at) => ({ g, at })).filter(({ g }) => g.key && !filled.has(g.key));
  let band: string | undefined;
  let bands = 0;
  let drawn = 0;
  for (const row of paging) {
    const group = groupBy?.(row);
    const gk = group === undefined ? undefined : keyOf(group);
    if (group !== undefined && gk && gk !== band) {
      const at = order.indexOf(gk);
      while (bare.length && at >= 0 && bare[0].at < at) body.push(bandRow(bare.shift()!.g, bands++, false));
      body.push(bandRow(group, bands++, true));
    }
    band = gk;
    if (hides && gk !== undefined && folded.has(gk)) continue;
    body.push(drawRow(row, drawn++));
  }
  if (left === 0) while (bare.length) body.push(bandRow(bare.shift()!.g, bands++, false));

  return (
    <div className={cx('dtbl-wrap', !sticky && 'x')}>
      <table ref={table} className={cx('dtbl', p.brief && 'brief', p.brief && p.twoLine && 'two', sticky && 'sticky', p.density === 'compact' && 'compact', selectable && 'can-sel', (onRowClick || rowHref) && 'click', phoneSort && 'has-sort', !(selectable || phoneSort) && 'nohd', hasInline && 'has-inl', p.phoneOneLine && 'one-line')} aria-label={p.label}>
        {selectable && (
          <colgroup>
            <col className="dtbl-ckcol" data-keep={whole} />
          </colgroup>
        )}
        {(groups ?? [{ columns }]).map((g, i) => (
          <colgroup key={i}>
            {g.columns.map((c) => <col key={c.key} data-keep={kept(c)} className={c.icon ? 'dtbl-iccol' : undefined} style={c.width ? { width: c.width } : undefined} />)}
          </colgroup>
        ))}
        <thead>
          {groups && (
            <tr className="dtbl-grp">
              {selectable && <td data-keep={groupRow ? '' : undefined} />}
              {groups.map((g, i) =>
                g.group ? (
                  <th key={i} scope="colgroup" colSpan={g.columns.length} data-keep={keptGroup(g)} className={cx(g.columns.every((c) => place[columns.indexOf(c)] === 'hide') && 'hide-phone')}>
                    {g.group}
                  </th>
                ) : (
                  <td key={i} colSpan={g.columns.length} data-keep={keptGroup(g)} />
                ),
              )}
            </tr>
          )}
          <tr className="dtbl-hd">
            {selectable && (
              <th className="dtbl-ck" data-keep={whole}>
                <span id={selId} hidden>Select</span>
                <input
                  ref={allBox}
                  type="checkbox"
                  aria-label="Select all shown rows"
                  checked={pickable.length > 0 && picked === pickable.length}
                  disabled={pickable.length === 0}
                  onChange={toggleAll}
                />
              </th>
            )}
            {columns.map((c, j) => {
              const on = sortCol?.key === c.key;
              return (
                <th
                  key={c.key}
                  scope="col"
                  data-keep={kept(c)}
                  className={cx(c.align === 'right' && 'r', c.sort && 'can-sort', place[j] === 'hide' && 'hide-phone', c.icon && 'dtbl-ic')}
                  aria-sort={on ? (desc ? 'descending' : 'ascending') : undefined}
                >
                  {c.sort ? (
                    <button type="button" className={cx('dtbl-sort', on && 'on')} onClick={() => sortBy(c)}>
                      {c.header}
                      <Icon name="down" size={12} />
                    </button>
                  ) : (
                    c.header
                  )}
                  {c.help && <Flag icon="info" label="Help" help={c.help} compact className="dtbl-help" />}
                </th>
              );
            })}
          </tr>
        </thead>
        <tbody>
          {body}
          {sorted.length === 0 && bands === 0 && (
            <tr className="dtbl-empty">
              <td colSpan={span} data-keep={whole}>{p.empty ?? (warnNoEmpty(p.label), <FallbackEmpty label={p.label} />)}</td>
            </tr>
          )}
          {left > 0 && (
            <tr className="dtbl-more">
              <td colSpan={span} data-keep={whole}>
                <div>
                  <span>{count(paging.length)} of {count(sorted.length)} shown</span>
                  <Button size="xs" onClick={() => setLimit((n) => n + PAGE)}>Show {count(Math.min(PAGE, left))} more</Button>
                </div>
              </td>
            </tr>
          )}
        </tbody>
        {p.footer !== undefined && !p.brief && (
          <tfoot>
            <tr>
              <td colSpan={span} data-keep={whole}>{p.footer}</td>
            </tr>
          </tfoot>
        )}
        {p.brief && sorted.length > 0 && !nothing(p.briefFooter) && (
          <tfoot className="dtbl-bfoot">
            <tr>
              <td colSpan={span} data-keep={whole}>{p.briefFooter}</td>
            </tr>
          </tfoot>
        )}
      </table>
    </div>
  );
}
