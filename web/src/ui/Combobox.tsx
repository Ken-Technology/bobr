// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Combobox and MultiSelect pick from a long list by typing: a text input with a filtered list under
// it, styled by styles/combobox.css, which it imports. Extra props go to the root element; inside Field, the id,
// aria-describedby and aria-invalid Field sets go to the input.
import {
  Fragment,
  type HTMLAttributes,
  type KeyboardEvent,
  type ReactElement,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { count } from '../lib/format';
import { Icon, IconButton } from './kit';
import { roomOf } from './Popover';
import '../styles/combobox.css';

export interface Option { value: string; label?: string; hint?: string; group?: string; disabled?: boolean }

function cx(...names: (string | false | null | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

type Named = Pick<HTMLAttributes<HTMLElement>, 'id' | 'aria-describedby' | 'aria-invalid' | 'aria-label' | 'aria-labelledby'>;

function named<P extends Named>(p: P) {
  const { id, 'aria-describedby': describedBy, 'aria-invalid': invalid, 'aria-label': label, 'aria-labelledby': labelledBy, ...rest } = p;
  return [{ id, describedBy, invalid: invalid === true || invalid === 'true', label, labelledBy }, rest] as const;
}

// The list draws LIMIT matches at first, and LIMIT more each time it is scrolled to its end or the arrow keys
// pass the last one drawn: a list of thousands opens fast, and every option can be reached.
const LIMIT = 50;
// How near its end, in px, a scrolled list draws its next rows: a row and a half.
const NEAR_END = 48;
// AUTO makes the default row active (firstRow): until the arrow keys move, it is the row Enter and Tab take.
const AUTO = -1;

// A row of the open list: an option, or the typed text itself (custom).
interface Row { value: string; label: string; hint?: string; group: string; on: boolean; off: boolean; custom?: boolean }

interface Index { list: { o: Option; names: string[]; hint: string }[]; byValue: Map<string, Option> }

// useIndex puts the options of a group together, groups in the order they first appear, with the
// lowercase names (value and label) and hint each is filtered by.
function useIndex(options: Option[]): Index {
  return useMemo(() => {
    const groups = new Map<string, Index['list']>();
    for (const o of options) {
      const g = o.group ?? '';
      if (!groups.has(g)) groups.set(g, []);
      groups.get(g)!.push({ o, names: [o.value.toLowerCase(), (o.label ?? '').toLowerCase()], hint: (o.hint ?? '').toLowerCase() });
    }
    return { list: [...groups.values()].flat(), byValue: new Map(options.map((o) => [o.value, o])) };
  }, [options]);
}

// rankOf is how well an option matches the typed text q: 0 a name (value or label) starts with it, 1 a name
// holds it, 2 only the hint holds it, -1 none.
function rankOf(x: Index['list'][number], q: string): number {
  if (x.names.some((n) => n.startsWith(q))) return 0;
  if (x.names.some((n) => n.includes(q))) return 1;
  return x.hint.includes(q) ? 2 : -1;
}

// useMatches is the options that match the typed text: the names that start with it, then the names that
// hold it, then the rows only a hint matches, each in the list's own order. A group stays together, where
// its best row puts it.
function useMatches(index: Index, query: string): Option[] {
  return useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return index.list.map((x) => x.o);
    const hits = index.list.map((x) => ({ x, rank: rankOf(x, q) })).filter((h) => h.rank >= 0);
    hits.sort((a, b) => a.rank - b.rank); // stable: a rank keeps the list's order
    const groups = new Map<string, Option[]>();
    for (const { x } of hits) {
      const g = x.o.group ?? '';
      if (!groups.has(g)) groups.set(g, []);
      groups.get(g)!.push(x.o);
    }
    return [...groups.values()].flat();
  }, [index, query]);
}

// findNamed finds the option whose value or label is the typed text, ignoring case.
function findNamed(options: Option[], text: string): Option | undefined {
  const t = text.toLowerCase();
  return options.find((o) => !o.disabled && (o.value.toLowerCase() === t || o.label?.toLowerCase() === t));
}

// firstRow is the row the list opens on and Enter and Tab take: prefer (the picked option, or the
// option typed text names), else with any set the first row that can be picked, which is the typed text
// itself where typed names are allowed (it is drawn first) and else the first match, else none. A list a
// click opened has no row on, so Tab or Enter right after picks nothing. In a multi-select a row picked
// already is passed over, as Enter on it would take it out.
function firstRow(rows: Row[], prefer: string | null, any: boolean, multi?: boolean): number {
  const on = prefer === null ? -1 : rows.findIndex((r) => !r.custom && r.value === prefer);
  if (on >= 0 || !any) return on;
  return rows.findIndex((r) => !r.off && !(multi && r.on));
}

// useList is the open list's state both pickers share: whether it is open and which row the arrow
// keys are on. typed says the person has typed text to filter by. Only the arrow keys move the row:
// a row the pointer passes over is lit by the style sheet, so Enter and Tab never take a row the
// person did not choose.
function useList(rows: Row[], prefer: string | null, typed: boolean, multi?: boolean) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(AUTO);
  const at = !open ? -1 : active !== AUTO && active < rows.length ? active : firstRow(rows, prefer, typed, multi);
  useEffect(() => {
    if (at >= 0) document.getElementById(`${id}-${at}`)?.scrollIntoView?.({ block: 'nearest' });
  }, [at, id]);
  const move = (d: 1 | -1) => {
    // An arrow key opens the list on the picked option or the first that can be picked.
    if (!open) {
      setOpen(true);
      setActive(firstRow(rows, prefer, true, multi));
      return;
    }
    // With no row on yet, Down starts at the top and Up at the bottom.
    for (let j = at >= 0 ? at + d : d > 0 ? 0 : rows.length - 1; j >= 0 && j < rows.length; j += d) {
      if (!rows[j].off) return setActive(j);
    }
  };
  const input = {
    role: 'combobox',
    'aria-expanded': open,
    'aria-controls': open ? id : undefined,
    'aria-autocomplete': 'list',
    'aria-activedescendant': at >= 0 ? `${id}-${at}` : undefined,
    autoComplete: 'off',
    spellCheck: false,
  } as const;
  return { id, open, setOpen, at, setActive, move, input };
}

// typedOver is what a person searches for when they type into a field that shows a value: only what
// they added to it ("UTC" and a typed "B" searches for "B", not "UTCB"). Text they cut or replaced is
// the search as it reads.
function typedOver(shown: string, next: string): string {
  if (next.length <= shown.length) return next;
  let start = 0;
  while (start < shown.length && shown[start] === next[start]) start++;
  let end = 0;
  while (end < shown.length - start && shown[shown.length - 1 - end] === next[next.length - 1 - end]) end++;
  return next.slice(start, next.length - end);
}

// ordered is the matches in the order the list draws them, and lead, how many of them it moved to the front:
// the picked option and the one the typed text names, when they are past the first LIMIT, so the list opens
// with them in it. Every other match keeps its place.
function ordered(matches: Option[], keep: (string | null | undefined)[]): { all: Option[]; lead: number } {
  const first = matches.slice(0, LIMIT);
  const extra: Option[] = [];
  for (const v of keep) {
    if (v == null || first.some((o) => o.value === v) || extra.some((o) => o.value === v)) continue;
    const o = matches.find((x) => x.value === v);
    if (o) extra.push(o);
  }
  if (!extra.length) return { all: matches, lead: 0 };
  return { all: [...extra, ...matches.filter((o) => !extra.includes(o))], lead: extra.length };
}

// disabledBox says the box cannot be used: its own disabled prop, or a disabled fieldset around it.
const disabledBox = (disabled: boolean | undefined, input: HTMLInputElement | null) => !!disabled || !!input?.matches(':disabled');

function toRow(o: Option, on: boolean, off: boolean): Row {
  return { value: o.value, label: o.label ?? o.value, hint: o.hint, group: o.group ?? '', on, off };
}

// GAP is the space between the field and its open list (.combo-pop's top in combobox.css), EDGE what a list
// wider than its field keeps to a side of its room.
const GAP = 4;
const EDGE = 8;

// viewOf is the part of the window el can be seen in: the window, cut by every box around el that clips
// what overflows it (a drawer's scroll area ends above its footer).
function viewOf(el: Element): { top: number; bottom: number } {
  let top = 0;
  let bottom = window.innerHeight;
  for (let a = el.parentElement; a; a = a.parentElement) {
    if (getComputedStyle(a).overflowY === 'visible') continue;
    const r = a.getBoundingClientRect();
    if (r.bottom <= r.top) continue;
    top = Math.max(top, r.top);
    bottom = Math.min(bottom, r.bottom);
  }
  return { top, bottom };
}

// scrollerOf is the nearest box around el that scrolls (overflow auto or scroll), such as a drawer's
// scroll area. A box that only clips (overflow hidden, as a panel is) is never scrolled.
function scrollerOf(el: Element): HTMLElement | null {
  for (let a = el.parentElement; a; a = a.parentElement) {
    if (/(auto|scroll)/.test(getComputedStyle(a).overflowY)) return a;
  }
  return null;
}

// OptionList is the open list: rows under their group's name, then a line for what is not drawn yet. It
// opens in view: the box it scrolls in scrolls down as far as it needs and can, and a list still cut
// off below, with more room above the field than below it, opens upward. It draws the first rows of all
// (first of them), and the next LIMIT when it is scrolled to its end, or all up to the row the arrow keys
// are on; other text typed (query) starts it over.
function OptionList({ id, rows: all, at, first, query, loading, emptyText, note, multi, onPick }: {
  id: string;
  rows: Row[];
  at: number;
  first: number;
  query: string;
  loading?: boolean;
  emptyText: string;
  note?: string;
  multi?: boolean;
  onPick(i: number): void;
}) {
  const pop = useRef<HTMLDivElement>(null);
  const [up, setUp] = useState(false);
  // grown is how many rows past the first ones a scroll has added, for the text it was added under.
  const [grown, setGrown] = useState({ query, by: 0 });
  const by = grown.query === query ? grown.by : 0;
  // The row the arrow keys are on is always drawn, with the rest of its LIMIT.
  const limit = at < first + by ? first + by : first + Math.ceil((at + 1 - first) / LIMIT) * LIMIT;
  const rows = all.length > limit ? all.slice(0, limit) : all;
  const more = all.length - rows.length;
  useLayoutEffect(() => {
    const el = pop.current;
    const box = el?.parentElement;
    if (!el || !box) return;
    // Where the list ends below the field, from its layout height: its opening animation moves it a little.
    const end = () => box.getBoundingClientRect().bottom + GAP + el.offsetHeight;
    const below = end() + GAP - viewOf(el).bottom;
    const scroller = scrollerOf(el);
    if (below > 0 && scroller) scroller.scrollTop += below;
    const view = viewOf(el);
    const field = box.getBoundingClientRect();
    if (end() > view.bottom && field.top - view.top > view.bottom - field.bottom) setUp(true);
  }, []);
  // On a phone the list is as wide as its longest option asks (combobox.css), so it may be wider than its field.
  // It is never wider than its room, the window or the box that clips around it, and slides back by what would
  // leave the room at the right, as a popover does. Measured after every draw: other rows ask another width.
  useLayoutEffect(() => {
    const el = pop.current;
    const box = el?.parentElement;
    if (!el || !box) return;
    const room = roomOf(el);
    el.style.maxWidth = `${Math.max(box.getBoundingClientRect().width, room.right - room.left - 2 * EDGE)}px`;
    el.style.removeProperty('translate');
    const r = el.getBoundingClientRect();
    const over = Math.min(r.right - (room.right - EDGE), r.left - (room.left + EDGE));
    if (r.width > 0 && over > 0) el.style.setProperty('translate', `${-Math.round(over)}px`);
  });
  const parts: { group: string; rows: [Row, number][] }[] = [];
  rows.forEach((r, i) => {
    const last = parts[parts.length - 1];
    if (last && last.group === r.group) last.rows.push([r, i]);
    else parts.push({ group: r.group, rows: [[r, i]] });
  });
  const draw = ([r, i]: [Row, number]) => (
    <div key={r.custom ? '' : `v:${r.value}`} id={`${id}-${i}`} role="option" data-value={r.value} aria-selected={r.on}
      aria-disabled={r.off || undefined} className={cx('combo-opt', i === at && 'act', r.custom && 'new')}
      onClick={() => !r.off && onPick(i)}>
      {multi && !r.custom && <span className="combo-ck"><Icon name="check" size={12} /></span>}
      {r.custom && <Icon name="plus" size={14} />}
      <span className="t">
        <b>{r.label}</b>
        {r.hint && <small>{r.hint}</small>}
      </span>
      {!multi && r.on && <Icon name="check" size={14} className="combo-on" />}
    </div>
  );
  return (
    // Pressing in the list keeps the focus in the input.
    <div ref={pop} className={cx('combo-pop', up && 'up')} onMouseDown={(e) => e.preventDefault()}>
      <div role="listbox" id={id} aria-label="Options" aria-multiselectable={multi || undefined} aria-busy={loading || undefined}
        className="combo-list" onScroll={(e) => {
          const el = e.currentTarget;
          if (more > 0 && el.scrollTop + el.clientHeight >= el.scrollHeight - NEAR_END) setGrown({ query, by: limit - first + LIMIT });
        }}>
        {parts.map((p, n) => p.group ? (
          <div key={n} role="group" aria-labelledby={`${id}-g${n}`}>
            <div id={`${id}-g${n}`} className="combo-group">{p.group}</div>
            {p.rows.map(draw)}
          </div>
        ) : <Fragment key={n}>{p.rows.map(draw)}</Fragment>)}
      </div>
      {loading ? <div className="combo-none">Loading...</div> : rows.length === 0 && <div className="combo-none">{emptyText}</div>}
      {more > 0 && <div className="combo-foot">{count(more)} more. Type to narrow the list.</div>}
      {note && <div className="combo-foot">{note}</div>}
    </div>
  );
}

// Combobox picks one value from a long list by typing, such as a model or an operation. Typing
// filters the list by value, label and hint, the names that start with the text first, then the names
// that hold it, then the rows only a hint matches; the arrow keys move in it, Enter and Tab pick, Escape
// closes it and keeps the value. With text typed and the arrow keys not used, Enter and Tab take the
// option the text names (its value or label), else with allowCustom the text, else the first match.
// It draws 50 matches at first and says how many more there are; scrolling the list to its end, or moving
// past its last row with the arrow keys, draws the next ones, so every option can be reached.
// allowCustom lets the typed text be the value when no option is it; clearable shows a clear button.
// Typing into a field that shows a value starts a new search with what is typed. The open list always
// draws the picked option. Leaving the input takes the option the text names (or, with allowCustom,
// the text), else keeps the value. A value that is not an option shows as it is.
export function Combobox({ value, options, onChange, placeholder, allowCustom, clearable, loading, emptyText = 'No matches.', disabled, className, ...props }: {
  value: string | null;
  options: Option[];
  onChange(v: string | null): void;
  placeholder?: string;
  allowCustom?: boolean;
  clearable?: boolean;
  loading?: boolean;
  emptyText?: string;
  disabled?: boolean;
} & Omit<HTMLAttributes<HTMLDivElement>, 'onChange'>): ReactElement {
  const [a, rest] = named(props);
  const field = useRef<HTMLInputElement>(null);
  const index = useIndex(options);
  // query is what the person typed; null shows the value. typed mirrors it for the blur that follows Tab.
  const [query, setQueryState] = useState<string | null>(null);
  const typed = useRef<string | null>(null);
  const setQuery = (q: string | null) => {
    typed.current = q;
    setQueryState(q);
  };
  const matches = useMatches(index, query ?? '');
  const text = query?.trim() ?? '';
  const exact = text ? findNamed(matches, text) : undefined;
  const { all, lead } = ordered(matches, [value, exact?.value]);
  const rows: Row[] = all.map((o) => toRow(o, o.value === value, !!o.disabled));
  const custom = !!allowCustom && text !== '' && !index.byValue.has(text);
  if (custom) rows.unshift({ value: text, label: `Use "${text}"`, group: '', on: false, off: false, custom: true });
  const list = useList(rows, query === null ? value : (exact?.value ?? null), text !== '');
  const shown = value === null ? '' : (index.byValue.get(value)?.label ?? value);

  const close = () => {
    list.setOpen(false);
    list.setActive(AUTO);
    setQuery(null);
  };
  const pick = (i: number) => {
    const r = rows[i];
    if (!r || r.off) return;
    if (r.value !== value) onChange(r.value);
    close();
  };
  const leave = () => {
    const q = typed.current?.trim();
    close();
    if (q === undefined) return;
    if (q === '') {
      if (clearable && value !== null) onChange(null);
      return;
    }
    const next = findNamed(options, q)?.value ?? (allowCustom ? q : value);
    if (next !== value) onChange(next);
  };
  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      list.move(e.key === 'ArrowDown' ? 1 : -1);
    } else if (e.key === 'Enter' && list.open) {
      e.preventDefault();
      pick(list.at);
    } else if (e.key === 'Escape' && list.open) {
      // Stopped here, so a panel or dialog around the input stays open.
      e.preventDefault();
      e.stopPropagation();
      close();
    } else if (e.key === 'Tab' && list.open && list.at >= 0) {
      pick(list.at);
    }
  };

  return (
    <div {...rest} className={cx('combo', className)}>
      <div className={cx('combo-box', a.invalid && 'bad', disabled && 'off')} onMouseDown={(e) => {
        // A press beside the input (on the chevron) goes to the input.
        if (e.target !== e.currentTarget || disabledBox(disabled, field.current)) return;
        e.preventDefault();
        field.current?.focus();
        list.setOpen(true);
      }}>
        <input
          {...list.input}
          ref={field}
          id={a.id}
          type="text"
          className="combo-in"
          aria-label={a.label}
          aria-labelledby={a.labelledBy}
          aria-describedby={a.describedBy}
          aria-invalid={a.invalid || undefined}
          value={query ?? shown}
          placeholder={placeholder}
          disabled={disabled}
          onChange={(e) => {
            setQuery(query === null ? typedOver(shown, e.target.value) : e.target.value);
            list.setOpen(true);
            list.setActive(AUTO);
          }}
          onClick={() => list.setOpen(true)}
          onKeyDown={onKeyDown}
          onBlur={leave}
        />
        {clearable && value !== null && !disabled && (
          <IconButton icon="x" label="Clear" className="combo-x" onClick={() => {
            onChange(null);
            close();
            field.current?.focus();
          }} />
        )}
        <Icon name="chev" size={14} className="combo-chev" />
      </div>
      {list.open && (
        <OptionList id={list.id} rows={rows} at={list.at} first={LIMIT + lead + (custom ? 1 : 0)} query={text} loading={loading}
          emptyText={emptyText} onPick={pick} />
      )}
    </div>
  );
}

// MultiSelect picks many values from the same kind of list: each picked value is a chip with a
// remove button, and Backspace in the empty input removes the last chip. Picking a picked option
// again removes it, but Enter on the typed name of a picked value keeps it and clears the text, and the
// row typing lights is never a picked one. Enter takes the same row a Combobox does. With max, no more can be picked once that many are. allowCustom adds the typed
// text on Enter. Leaving the input adds the option its text names; any other text is dropped, except
// with allowCustom: there it stays, a line under the field says to press Enter to add it or clear it (at
// max, to remove a value first), and the input carries the line in data-pending, which ObjectEditor reads
// to hold its review back.
// Once the field is marked invalid, its error says it instead of the line.
export function MultiSelect({ value, options, onChange, placeholder, allowCustom, max, loading, emptyText = 'No matches.', disabled, className, ...props }: {
  value: string[];
  options: Option[];
  onChange(v: string[]): void;
  placeholder?: string;
  allowCustom?: boolean;
  max?: number;
  loading?: boolean;
  emptyText?: string;
  disabled?: boolean;
} & Omit<HTMLAttributes<HTMLDivElement>, 'onChange'>): ReactElement {
  const [a, rest] = named(props);
  const field = useRef<HTMLInputElement>(null);
  const index = useIndex(options);
  const [query, setQuery] = useState('');
  const picked = new Set(value);
  const full = max !== undefined && value.length >= max;
  const matches = useMatches(index, query);
  const text = query.trim();
  const exact = text ? findNamed(matches, text) : undefined;
  const { all, lead } = ordered(matches, [exact?.value]);
  const rows: Row[] = all.map((o) => toRow(o, picked.has(o.value), !!o.disabled || (full && !picked.has(o.value))));
  const custom = !!allowCustom && text !== '' && !index.byValue.has(text) && !picked.has(text);
  if (custom) rows.unshift({ value: text, label: `Add "${text}"`, group: '', on: false, off: full, custom: true });
  const list = useList(rows, exact?.value ?? null, text !== '', true);
  const labelOf = (v: string) => index.byValue.get(v)?.label ?? v;
  const lineId = useId();
  // pending is the line for text typed but not added, which allowCustom keeps when the field loses the focus.
  // At max Enter cannot add it, so the line says to remove a value first.
  const pending = !allowCustom || !text || picked.has(text) ? undefined
    : full ? `You can pick at most ${max}. Remove one to add "${text}", or clear it.` : `Press Enter to add "${text}", or clear it.`;
  // The line shows under a closed list. A field marked invalid says it in its error instead (ObjectEditor's
  // problem for this text), so it is not said twice.
  const showLine = !!pending && !list.open && !a.invalid;

  const toggle = (i: number) => {
    const r = rows[i];
    if (!r || r.off) return;
    onChange(r.on ? value.filter((v) => v !== r.value) : [...value, r.value]);
    if (query) {
      setQuery('');
      list.setActive(AUTO);
    }
  };
  // add takes the typed text: the option it names, else with allowCustom the text itself. A picked value
  // is not added twice; at max the text stays.
  const add = () => {
    const v = findNamed(options, text)?.value ?? (allowCustom ? text : undefined);
    if (v === undefined) return;
    if (!picked.has(v)) {
      if (full) return;
      onChange([...value, v]);
    }
    setQuery('');
  };
  const leave = () => {
    list.setOpen(false);
    list.setActive(AUTO);
    const v = text ? findNamed(options, text)?.value : undefined;
    if (v !== undefined && (picked.has(v) || !full)) {
      add();
      return;
    }
    if (!pending) setQuery('');
  };
  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      list.move(e.key === 'ArrowDown' ? 1 : -1);
    } else if (e.key === 'Enter' && list.open && exact && rows[list.at]?.value === exact.value && rows[list.at].on) {
      // The typed text names a value picked already: typing a name means to have it, so it stays.
      e.preventDefault();
      setQuery('');
      list.setActive(AUTO);
    } else if (e.key === 'Enter' && list.open) {
      e.preventDefault();
      toggle(list.at);
    } else if (e.key === 'Enter' && text) {
      // The text kept when the field lost the focus: the list is closed, and Enter adds it as it reads.
      e.preventDefault();
      add();
    } else if (e.key === 'Escape' && (list.open || query)) {
      e.preventDefault();
      e.stopPropagation();
      list.setOpen(false);
      setQuery('');
    } else if (e.key === 'Backspace' && query === '' && value.length && !e.repeat) {
      // Held down, it stops at the empty input rather than run on through the chips.
      onChange(value.slice(0, -1));
    }
  };

  return (
    <div {...rest} className={cx('combo', className)}>
      <div className={cx('combo-multi', a.invalid && 'bad', disabled && 'off')} onMouseDown={(e) => {
        // A press on the box, not on a chip, goes to the input.
        if (e.target !== e.currentTarget || disabledBox(disabled, field.current)) return;
        e.preventDefault();
        field.current?.focus();
        list.setOpen(true);
      }}>
        {value.map((v) => (
          <span key={v} className="combo-chip">
            <span>{labelOf(v)}</span>
            {!disabled && (
              <button type="button" className="combo-chip-x" aria-label={`Remove ${labelOf(v)}`} onClick={() => {
                onChange(value.filter((x) => x !== v));
                field.current?.focus();
              }}>
                <Icon name="x" size={12} />
              </button>
            )}
          </span>
        ))}
        <input
          {...list.input}
          ref={field}
          id={a.id}
          type="text"
          className="combo-multi-in"
          aria-label={a.label}
          aria-labelledby={a.labelledBy}
          aria-describedby={[a.describedBy, showLine && lineId].filter(Boolean).join(' ') || undefined}
          aria-invalid={a.invalid || undefined}
          data-pending={pending}
          value={query}
          placeholder={value.length ? undefined : placeholder}
          disabled={disabled}
          onChange={(e) => {
            setQuery(e.target.value);
            list.setOpen(true);
            list.setActive(AUTO);
          }}
          onClick={() => list.setOpen(true)}
          onKeyDown={onKeyDown}
          onBlur={leave}
        />
        {/* the chevron says the field is a picker, as on a single Combobox */}
        <Icon name="chev" size={14} className="combo-chev" />
      </div>
      {list.open && (
        <OptionList id={list.id} rows={rows} at={list.at} first={LIMIT + lead + (custom ? 1 : 0)} query={text} loading={loading}
          emptyText={emptyText} note={full ? `You can pick at most ${max}. Remove one to pick another.` : undefined} multi
          onPick={toggle} />
      )}
      {showLine && <div id={lineId} className="field-hint combo-pending">{pending}</div>}
    </div>
  );
}
