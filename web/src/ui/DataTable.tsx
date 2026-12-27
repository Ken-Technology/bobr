// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// DataTable is the shared list table, styled by styles/datatable.css. It sorts (or shows the server's order), selects and opens rows, draws
// 200 rows at a time so 5,000 stay smooth, and turns each row into a card on a phone. Callers filter and page.
import {
  type ChangeEvent,
  Fragment,
  type KeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type ReactElement,
  type ReactNode,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from 'react';
import { count, NONE } from '../lib/format';
import { navigate } from '../shell/route';
import { Button, EmptyState, Icon } from './kit';
import '../styles/datatable.css';

// cellOrNone is a cell as drawn: an empty cell (nothing, '', or a lone '-') is the faint en dash every list
// shows for no value, so it never reads as a minus sign.
const cellOrNone = (v: ReactNode): ReactNode => (v === null || v === undefined || v === '' || v === '-' ? <span className="none">{NONE}</span> : v);

export interface Column<R> {
  key: string; header: ReactNode; cell(row: R): ReactNode;
  sort?(a: R, b: R): number;     // with it the header is a button that sorts
  align?: 'left' | 'right'; width?: string; mono?: boolean;
  hidePhone?: boolean;           // left out of the phone layout
  phoneAside?: boolean;          // on a phone, drawn at the right of the card's title line as the value and its header: "10 cases"
  group?: string;                // columns with the same group share a header above them
  label?: string;                // the column's name in a columns menu, for a header that is not text
  keep?: boolean;                // stays beside an open peek; a table with no kept column keeps all
  hideable?: boolean;            // false: a columns menu cannot hide it (it never hides the title)
  icon?: boolean;                // a narrow column of one icon (the row's status), before the title; one per table
}

export interface Sort { key: string; dir: 'asc' | 'desc' }

// PAGE is how many rows the table draws at first, and how many more each "Show more" adds.
const PAGE = 200;

// A click on these inside a row is theirs, not the row's.
const OWN_CLICK = 'a,button,input,select,textarea,label,.dtbl-ck';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// nothing is a value React draws as nothing, or the 0 and '' a caller's `cond && <X />` leaves: no sub-row for it.
const nothing = (v: ReactNode): boolean => v === undefined || v === null || typeof v === 'boolean' || v === '' || v === 0;

// emptyLine is what a table with no rows says by default: "No" and its label. The label starts in lower case only
// when its first word is a plain capitalized one ("Operations", "Load now"), so "API keys" and "iOS builds" stay as
// they are; with no label there is nothing to name.
function emptyLine(label: string): string {
  const name = label.trim();
  if (!name) return 'Nothing here yet';
  const [a, b = ''] = name;
  const plain = a !== a.toLowerCase() && b !== b.toUpperCase();
  return `No ${plain ? a.toLowerCase() + name.slice(a.length) : name}`;
}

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
// a Shift+click span skip it. onRowClick makes a row a button (Enter and Space too) and activeKey marks the open one.
// On a phone each row is a card: the first column is its title, the others label and value lines. A column
// with phoneAside sits at the right of the title line instead, as a count or a state beside a name.
//
// The table always orders the rows by the sort's column. sort alone is where it starts; with onSort as well
// the caller keeps the sort (in the URL, say) and passes each change back. "Shown" rows are the ones drawn:
// the header checkbox adds or removes those and leaves every other key in selected as it is.
//
// serverSort is for rows the server ordered: the table shows the sort and calls onSort, and never reorders. A column
// is sortable when it has sort; with serverSort that function is not called. subRows draws what it returns in a row
// of its own under the row, across the table. rowHref makes the row's title a real link, so the browser can open it
// in a new tab, and a plain click on the row goes there; with onRowClick as well, a plain click on the row or on its
// link opens it in place (a peek) and the link's address is for a new tab. A row rowHref gives no address ('' too)
// has no link, and without onRowClick it does not open. The title is the first column that is not an icon column;
// when its cell is text, the cell's tooltip holds it for where the styles cut it short. Beside an open peek (styles:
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
}): ReactElement {
  const { rows, columns, rowKey, onSelect, onRowClick, activeKey, rowHref } = p;
  const selected = p.selected && onSelect ? p.selected : undefined;
  const [ownSort, setOwnSort] = useState<Sort | undefined>(p.sort);
  const sort = p.sort && p.onSort ? p.sort : ownSort;
  const [limit, setLimit] = useState(PAGE);
  // anchor is the key of the last row whose checkbox was clicked: Shift+click selects from it.
  const anchor = useRef<string | undefined>(undefined);
  const last = p.range?.anchor ?? anchor;
  const id = useId();

  const sortCol = columns.find((c) => c.key === sort?.key && c.sort);
  // Rows the server ordered are drawn as they came.
  const by = p.serverSort ? undefined : sortCol?.sort;
  const desc = sort?.dir === 'desc';
  const sorted = useMemo(() => {
    if (!by) return rows;
    const sign = desc ? -1 : 1;
    return [...rows].sort((a, b) => sign * by(a, b));
  }, [rows, by, desc]);
  const shown = useMemo(() => (sorted.length > limit ? sorted.slice(0, limit) : sorted), [sorted, limit]);
  const keys = useMemo(() => shown.map(rowKey), [shown, rowKey]);
  // refused are the shown keys canSelect leaves out; pickable the others, the ones the header box ticks.
  const { canSelect } = p;
  const refused = useMemo(() => new Set(canSelect ? shown.filter((r) => !canSelect(r)).map(rowKey) : []), [shown, rowKey, canSelect]);
  const pickable = useMemo(() => (refused.size ? keys.filter((k) => !refused.has(k)) : keys), [keys, refused]);

  const selectable = !!selected;
  const picked = selected ? pickable.filter((k) => selected.has(k)).length : 0;
  const allBox = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (allBox.current) allBox.current.indeterminate = picked > 0 && picked < pickable.length;
  });

  const groups = columns.some((c) => c.group) ? runs(columns) : undefined;
  const span = columns.length + (selectable ? 1 : 0);
  // the phone shows the header row only for what it holds there: the select-all box and the sort buttons
  const phoneSort = columns.some((c) => c.sort && !c.hidePhone);
  // a phone card names a value by its group as well only where two columns share a header ("On" and "On")
  const twice = new Set(columns.map((c) => c.header).filter((h, i, all) => typeof h === 'string' && all.indexOf(h) !== i));
  // The title is the first column that is not an icon: the row's header, a phone card's title, the checkbox's name.
  const titleAt = Math.max(0, columns.findIndex((c) => !c.icon));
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
  // hrefOf is the row's address; an empty one is none.
  const hrefOf = (row: R) => rowHref?.(row) || undefined;

  function sortBy(c: Column<R>) {
    const next: Sort = sort?.key === c.key ? { key: c.key, dir: sort.dir === 'asc' ? 'desc' : 'asc' } : { key: c.key, dir: 'asc' };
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
    for (const k of span) {
      if (refused.has(k)) continue;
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

  // Enter and Space open the focused row; the up and down arrows move to the row above or below, over a sub-row.
  function rowKeyDown(e: KeyboardEvent<HTMLTableRowElement>, row: R) {
    if (!onRowClick || e.target !== e.currentTarget) return;
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      onRowClick(row);
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      const step = e.key === 'ArrowDown' ? 'nextElementSibling' : 'previousElementSibling';
      let to = e.currentTarget[step];
      while (to && !to.classList.contains('dtbl-row')) to = to[step];
      if (to instanceof HTMLElement) {
        e.preventDefault();
        to.focus();
      }
    }
  }

  const left = sorted.length - shown.length;
  const selId = `${id}-sel`;

  return (
    <div className={cx('dtbl-wrap', !p.stickyHeader && 'x')}>
      <table className={cx('dtbl', p.stickyHeader && 'sticky', selectable && 'can-sel', (onRowClick || rowHref) && 'click', phoneSort && 'has-sort', !(selectable || phoneSort) && 'nohd')} aria-label={p.label}>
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
                  <th key={i} scope="colgroup" colSpan={g.columns.length} data-keep={keptGroup(g)} className={cx(g.columns.every((c) => c.hidePhone) && 'hide-phone')}>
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
            {columns.map((c) => {
              const on = sortCol?.key === c.key;
              return (
                <th
                  key={c.key}
                  scope="col"
                  data-keep={kept(c)}
                  className={cx(c.align === 'right' && 'r', c.sort && 'can-sort', c.hidePhone && 'hide-phone', c.icon && 'dtbl-ic')}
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
                </th>
              );
            })}
          </tr>
        </thead>
        <tbody>
          {shown.map((row, i) => {
            const key = keys[i];
            const isSel = !!selected?.has(key);
            const titleId = `${id}-t${i}`;
            const sub = p.subRows?.(row);
            const to = hrefOf(row);
            return (
              <Fragment key={key}>
                <tr
                  className={cx('dtbl-row', (onRowClick || to !== undefined) && 'click', isSel && 'sel', key === activeKey && 'on')}
                  aria-current={key === activeKey ? 'true' : undefined}
                  tabIndex={onRowClick ? 0 : undefined}
                  onClick={(onRowClick || rowHref) && ((e) => rowClick(e, row))}
                  onKeyDown={onRowClick && ((e) => rowKeyDown(e, row))}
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
                    const cls = cx(c.align === 'right' && 'r', c.mono && 'mono', c.hidePhone && 'hide-phone', j !== titleAt && c.phoneAside && 'dtbl-aside');
                    if (j === titleAt) {
                      const cell = c.cell(row);
                      const name = cellOrNone(cell);
                      return (
                        <th key={c.key} id={titleId} scope="row" data-keep={kept(c)} className={cx('dtbl-title', cls)} title={typeof cell === 'string' && name === cell ? cell : undefined}>
                          {to === undefined ? name : (
                            <a className="dtbl-link" href={to} tabIndex={onRowClick ? -1 : undefined} onClick={(e) => linkClick(e, row)}>{name}</a>
                          )}
                        </th>
                      );
                    }
                    if (c.icon) return <td key={c.key} data-keep={kept(c)} className={cx('dtbl-ic', cls)}>{c.cell(row)}</td>;
                    return (
                      <td key={c.key} data-keep={kept(c)} className={cls || undefined}>
                        <span className="dtbl-lbl">
                          {c.group && twice.has(c.header) && <span className="dtbl-lg">{c.group} </span>}
                          {c.header}
                        </span>
                        <div className="dtbl-v">{cellOrNone(c.cell(row))}</div>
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
          })}
          {sorted.length === 0 && (
            <tr className="dtbl-empty">
              <td colSpan={span} data-keep={whole}>{p.empty ?? <EmptyState title={emptyLine(p.label)} />}</td>
            </tr>
          )}
          {left > 0 && (
            <tr className="dtbl-more">
              <td colSpan={span} data-keep={whole}>
                <div>
                  <span>{count(shown.length)} of {count(sorted.length)} shown</span>
                  <Button size="xs" onClick={() => setLimit((n) => n + PAGE)}>Show {count(Math.min(PAGE, left))} more</Button>
                </div>
              </td>
            </tr>
          )}
        </tbody>
        {p.footer !== undefined && (
          <tfoot>
            <tr>
              <td colSpan={span} data-keep={whole}>{p.footer}</td>
            </tr>
          </tfoot>
        )}
      </table>
    </div>
  );
}
