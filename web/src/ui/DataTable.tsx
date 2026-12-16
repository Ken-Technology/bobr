// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// DataTable is the shared list table, styled by styles/datatable.css. It sorts, selects and opens rows, draws
// 200 rows at a time so 5,000 stay smooth, and turns each row into a card on a phone. Callers filter and page.
import {
  type ChangeEvent,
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
import { Button, Icon } from './kit';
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
}

export interface Sort { key: string; dir: 'asc' | 'desc' }

// PAGE is how many rows the table draws at first, and how many more each "Show more" adds.
const PAGE = 200;

// A click on these inside a row is theirs, not the row's.
const OWN_CLICK = 'a,button,input,select,textarea,label,.dtbl-ck';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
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
export function DataTable<R>(p: {
  rows: R[]; columns: Column<R>[]; rowKey(row: R): string; label: string;
  sort?: Sort; onSort?(s: Sort): void;
  selected?: Set<string>; onSelect?(keys: Set<string>): void; canSelect?(row: R): boolean;
  // range is for one list drawn as several tables (a card per group): keys is the whole list in the order the
  // tables draw it, and anchor the last row clicked in any of them, so Shift+click spans the tables.
  range?: { keys: readonly string[]; anchor: { current: string | undefined } };
  onRowClick?(row: R): void; activeKey?: string;
  empty?: ReactNode; footer?: ReactNode; stickyHeader?: boolean;
}): ReactElement {
  const { rows, columns, rowKey, onSelect, onRowClick, activeKey } = p;
  const selected = p.selected && onSelect ? p.selected : undefined;
  const [ownSort, setOwnSort] = useState<Sort | undefined>(p.sort);
  const sort = p.sort && p.onSort ? p.sort : ownSort;
  const [limit, setLimit] = useState(PAGE);
  // anchor is the key of the last row whose checkbox was clicked: Shift+click selects from it.
  const anchor = useRef<string | undefined>(undefined);
  const last = p.range?.anchor ?? anchor;
  const id = useId();

  const sortCol = columns.find((c) => c.key === sort?.key && c.sort);
  const by = sortCol?.sort;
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
    if (!onRowClick) return;
    const own = (e.target as Element).closest(OWN_CLICK);
    if (own && e.currentTarget.contains(own)) return;
    // a drag that selected text in the row is not a click
    const text = window.getSelection();
    if (text && !text.isCollapsed && e.currentTarget.contains(text.anchorNode)) return;
    onRowClick(row);
  }

  // Enter and Space open the focused row; the up and down arrows move to the row above or below.
  function rowKeyDown(e: KeyboardEvent<HTMLTableRowElement>, row: R) {
    if (!onRowClick || e.target !== e.currentTarget) return;
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      onRowClick(row);
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      const to = e.key === 'ArrowDown' ? e.currentTarget.nextElementSibling : e.currentTarget.previousElementSibling;
      if (to instanceof HTMLElement && to.classList.contains('dtbl-row')) {
        e.preventDefault();
        to.focus();
      }
    }
  }

  const left = sorted.length - shown.length;
  const selId = `${id}-sel`;

  return (
    <div className={cx('dtbl-wrap', !p.stickyHeader && 'x')}>
      <table className={cx('dtbl', p.stickyHeader && 'sticky', selectable && 'can-sel', onRowClick && 'click', phoneSort && 'has-sort', !(selectable || phoneSort) && 'nohd')} aria-label={p.label}>
        {selectable && (
          <colgroup>
            <col className="dtbl-ckcol" />
          </colgroup>
        )}
        {(groups ?? [{ columns }]).map((g, i) => (
          <colgroup key={i}>
            {g.columns.map((c) => <col key={c.key} style={c.width ? { width: c.width } : undefined} />)}
          </colgroup>
        ))}
        <thead>
          {groups && (
            <tr className="dtbl-grp">
              {selectable && <td />}
              {groups.map((g, i) =>
                g.group ? (
                  <th key={i} scope="colgroup" colSpan={g.columns.length} className={cx(g.columns.every((c) => c.hidePhone) && 'hide-phone')}>
                    {g.group}
                  </th>
                ) : (
                  <td key={i} colSpan={g.columns.length} />
                ),
              )}
            </tr>
          )}
          <tr className="dtbl-hd">
            {selectable && (
              <th className="dtbl-ck">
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
                  className={cx(c.align === 'right' && 'r', c.sort && 'can-sort', c.hidePhone && 'hide-phone')}
                  aria-sort={on ? (desc ? 'descending' : 'ascending') : undefined}
                >
                  {c.sort ? (
                    <button type="button" className={cx('dtbl-sort', on && 'on')} onClick={() => sortBy(c)}>
                      {c.header}
                      <Icon name="chev" size={12} />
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
            return (
              <tr
                key={key}
                className={cx('dtbl-row', isSel && 'sel', key === activeKey && 'on')}
                aria-current={key === activeKey ? 'true' : undefined}
                tabIndex={onRowClick ? 0 : undefined}
                onClick={onRowClick && ((e) => rowClick(e, row))}
                onKeyDown={onRowClick && ((e) => rowKeyDown(e, row))}
              >
                {selectable && (
                  <td className="dtbl-ck" onClick={(e) => e.target === e.currentTarget && toggle(key, e.shiftKey)}>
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
                  const cls = cx(c.align === 'right' && 'r', c.mono && 'mono', c.hidePhone && 'hide-phone', j > 0 && c.phoneAside && 'dtbl-aside');
                  if (j === 0) {
                    return (
                      <th key={c.key} id={titleId} scope="row" className={cx('dtbl-title', cls)}>
                        {cellOrNone(c.cell(row))}
                      </th>
                    );
                  }
                  return (
                    <td key={c.key} className={cls || undefined}>
                      <span className="dtbl-lbl">
                        {c.group && twice.has(c.header) && <span className="dtbl-lg">{c.group} </span>}
                        {c.header}
                      </span>
                      <div className="dtbl-v">{cellOrNone(c.cell(row))}</div>
                    </td>
                  );
                })}
              </tr>
            );
          })}
          {sorted.length === 0 && (
            <tr className="dtbl-empty">
              <td colSpan={span}>{p.empty ?? 'Nothing to show.'}</td>
            </tr>
          )}
          {left > 0 && (
            <tr className="dtbl-more">
              <td colSpan={span}>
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
              <td colSpan={span}>{p.footer}</td>
            </tr>
          </tfoot>
        )}
      </table>
    </div>
  );
}
