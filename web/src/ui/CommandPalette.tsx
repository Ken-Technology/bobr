// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// CommandPalette is the search dialog: a field over groups of rows (recently viewed, pages, operations,
// models, ...), narrowed as the person types and walked with the arrow keys. It finds and tells: a pick
// calls onPick and the caller closes the palette and opens the page. The caller also owns the groups and
// the key that opens it. A row is its icon, its name with the typed text marked in it, and a hint that says
// what the row is ("Operation", or the section a page is in): never a label that wants a number beside it.
import { Fragment, type KeyboardEvent, type MouseEvent, type ReactElement, type ReactNode, useEffect, useId, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { usePhone } from '../lib/usePhone';
import { Icon, type IconName, Kbd } from './kit';
// The scrim and the way in are the dialog's.
import '../styles/form.css';
import '../styles/palette.css';

export interface PaletteItem { key: string; label: string; href: string; hint?: string; icon?: IconName; mono?: boolean }
export interface PaletteGroup { key: string; label: string; loading?: boolean; items: PaletteItem[] }
interface Props {
  open: boolean;
  onClose(): void;
  groups: PaletteGroup[];
  onPick(item: PaletteItem): void;
  placeholder?: string;
  empty?: string;
  // Where the focus goes when the palette closes and what opened it has left the page (a row of a sheet that
  // closed as the palette opened). Without it, or when it gives nothing, the focus is left where it falls.
  returnTo?(): HTMLElement | null;
}

const EMPTY = 'Nothing matches. Try a page, an operation or a model name.';

// paletteMatches is the groups and rows drawn for a text: a row stays when every word typed is in its
// label or its group's label, whatever the case, and a group with no row left goes unless it is loading.
// With nothing typed the groups and their rows keep the caller's order (the pages first). With a text, a row
// whose name starts with a typed word comes before the rows that only hold it: first in its group, and its
// group before the groups that have no such row. So "de" lights the operation demo.hello, not the page Models.
// Otherwise the caller's order holds.
export function paletteMatches(groups: PaletteGroup[], query: string): PaletteGroup[] {
  const words = wordsOf(query);
  const holds = (text: string) => words.every((w) => text.includes(w));
  const kept = groups
    .map((g) => ({ ...g, items: g.items.filter((it) => holds(`${it.label} ${g.label}`.toLowerCase())) }))
    .filter((g) => g.items.length > 0 || g.loading);
  if (!words.length) return kept;
  const starts = (it: PaletteItem) => words.some((w) => it.label.toLowerCase().startsWith(w));
  const ranked = kept.map((g) => {
    const first = g.items.filter(starts);
    return { lead: first.length > 0, group: first.length ? { ...g, items: [...first, ...g.items.filter((it) => !starts(it))] } : g };
  });
  return [...ranked.filter((r) => r.lead), ...ranked.filter((r) => !r.lead)].map((r) => r.group);
}

// wordsOf is the words of a typed text, in lower case.
const wordsOf = (query: string) => query.toLowerCase().split(/\s+/).filter(Boolean);

// marked is a row's name with the typed words it holds each in a <mark>, at the first place the name has the
// word; two that touch or overlap are one mark. A row found by its group's name has none.
function marked(label: string, words: string[]): ReactNode {
  const low = label.toLowerCase();
  // A letter whose lower case is longer would move every place after it.
  if (!words.length || low.length !== label.length) return label;
  const found = words.map((w) => ({ from: low.indexOf(w), n: w.length })).filter((x) => x.from >= 0).sort((a, b) => a.from - b.from);
  const spans: [number, number][] = [];
  for (const { from, n } of found) {
    const to = from + n;
    const last = spans.at(-1);
    if (last && from <= last[1]) last[1] = Math.max(last[1], to);
    else spans.push([from, to]);
  }
  if (!spans.length) return label;
  const out: ReactNode[] = [];
  let at = 0;
  for (const [from, to] of spans) {
    if (from > at) out.push(label.slice(at, from));
    out.push(<mark key={from}>{label.slice(from, to)}</mark>);
    at = to;
  }
  if (at < label.length) out.push(label.slice(at));
  return out;
}

// rowKey names a row by its group's key and its own, so two groups may hold a row with the same key.
const rowKey = (g: PaletteGroup, it: PaletteItem) => `${g.key}\n${it.key}`;

// open draws it; closed, it is not in the page. placeholder is the field's (default "Search"); on a phone the
// field always says "Search", since a sentence is cut at that width. empty is the sentence for a text that
// matches nothing (default "Nothing matches. Try a page, ...").
export function CommandPalette(p: Props): ReactElement | null {
  return p.open ? <Open {...p} /> : null;
}

// Open is the palette while it shows, so the text and the lit row start over each time it opens.
function Open({ onClose, groups, onPick, placeholder = 'Search', empty = EMPTY, returnTo }: Props): ReactElement {
  const id = useId();
  const phone = usePhone();
  const [query, setQuery] = useState('');
  // The lit row by its key, not its place: a group that loads above it moves it and does not change what
  // Enter picks. null is the first row, until the person moves.
  const [lit, setLit] = useState<string | null>(null);
  const shown = useMemo(() => paletteMatches(groups, query), [groups, query]);
  const words = useMemo(() => wordsOf(query), [query]);
  const rows = shown.flatMap((g) => g.items.map((item) => ({ item, key: rowKey(g, item) })));
  const index = new Map(rows.map((r, i) => [r.key, i]));
  const on = rows.length ? (lit !== null && index.get(lit)) || 0 : -1;
  // Said for a screen reader, outside the list: what is still loading, or that the text matches nothing.
  const none = shown.length === 0 && query.trim() !== '';
  const loading = shown.filter((g) => g.loading).map((g) => g.label.toLowerCase());
  const field = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);

  // The focus goes to the field, and back to what had it when the palette closes: or, when that has left the
  // page, to the element the caller names.
  const [opener] = useState(() => document.activeElement);
  const back = useRef(returnTo);
  back.current = returnTo;
  useEffect(() => {
    field.current?.focus();
    return () => {
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
      else back.current?.()?.focus();
    };
  }, [opener]);
  // The lit row stays in sight: after a move, and after a change of the text under a list scrolled by hand.
  useEffect(() => {
    list.current?.querySelector('.cmdk-row.on')?.scrollIntoView?.({ block: 'nearest' });
  }, [on, query]);

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.nativeEvent.isComposing) return;
    if (e.key === 'Escape') {
      // Taken here, so a panel or a sheet under the palette stays open.
      e.preventDefault();
      e.stopPropagation();
      onClose();
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (rows.length) setLit(rows[(on + (e.key === 'ArrowDown' ? 1 : rows.length - 1)) % rows.length].key);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (rows[on]) onPick(rows[on].item);
    } else if (e.key === 'Tab') {
      // The focus stays in the field: the rows are walked with the arrow keys.
      e.preventDefault();
    }
  };
  const onRowClick = (e: MouseEvent, item: PaletteItem) => {
    // A click with a modifier is the browser's, as on any link: a new tab, and the palette stays.
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    onPick(item);
  };

  return createPortal(
    <div className="dlg-scrim cmdk-scrim" onMouseDown={(e) => {
      if (e.target !== e.currentTarget) return;
      // The press does not take the focus: it goes back to what opened the palette, as after Escape.
      e.preventDefault();
      onClose();
    }}>
      <div className="cmdk" role="dialog" aria-modal="true" aria-label="Search" onKeyDown={onKeyDown}
        onMouseDown={(e) => {
          // A press beside the field leaves the focus in it.
          if (!(e.target instanceof HTMLInputElement)) e.preventDefault();
        }}>
        <div className="cmdk-in">
          <Icon name="search" />
          <input ref={field} type="text" role="combobox" aria-label="Search" aria-expanded={rows.length > 0} aria-controls={`${id}-list`} aria-autocomplete="list"
            aria-activedescendant={on >= 0 ? `${id}-${on}` : undefined} placeholder={phone ? 'Search' : placeholder} autoComplete="off" spellCheck={false}
            value={query} onChange={(e) => {
              setQuery(e.target.value);
              setLit(null);
            }} />
          <Kbd>Esc</Kbd>
        </div>
        <div className="cmdk-list" ref={list}>
          <div id={`${id}-list`} role="listbox" aria-label="Results">
            {shown.map((g) => (
              <Fragment key={g.key}>
                {/* A group is its rows. One still loading with no row yet is a label for the eye. */}
                {g.items.length > 0 ? (
                  <div role="group" aria-labelledby={`${id}-g-${g.key}`}>
                    <div className="cmdk-g" id={`${id}-g-${g.key}`}>{g.label}</div>
                    {g.items.map((it) => {
                      const i = index.get(rowKey(g, it))!;
                      return (
                        <a key={it.key} id={`${id}-${i}`} role="option" aria-selected={i === on} tabIndex={-1} href={it.href}
                          className={i === on ? 'cmdk-row on' : 'cmdk-row'} onMouseMove={() => setLit(rowKey(g, it))} onClick={(e) => onRowClick(e, it)}>
                          {it.icon && <Icon name={it.icon} />}
                          <span className={it.mono ? 'mono' : undefined}>{marked(it.label, words)}</span>
                          {it.hint && <small>{it.hint}</small>}
                          {i === on && <Icon name="arrow" size={14} className="enter" />}
                        </a>
                      );
                    })}
                  </div>
                ) : <div className="cmdk-g" aria-hidden="true">{g.label}</div>}
                {/* The loading line is the eye's and no part of the group: the status under the list says it. */}
                {g.loading && <div className="cmdk-wait" aria-hidden="true">Loading {g.label.toLowerCase()}</div>}
              </Fragment>
            ))}
          </div>
          {/* Always there, so a screen reader hears its words when they come. */}
          <div role="status" className={none ? 'cmdk-none' : 'cmdk-say'}>{none ? empty : loading.length > 0 ? `Loading ${loading.join(', ')}` : ''}</div>
        </div>
        <div className="cmdk-f" aria-hidden="true">
          <span><Kbd>↑</Kbd><Kbd>↓</Kbd> to move</span>
          <span><Kbd>↵</Kbd> to open</span>
          <span><Kbd>Esc</Kbd> to close</span>
        </div>
      </div>
    </div>,
    document.body,
  );
}
