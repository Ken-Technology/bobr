// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// CommandPalette is the search dialog: a field over groups of rows (recently viewed, pages, operations,
// models, ...), narrowed as the person types and walked with the arrow keys. It finds and tells: a pick
// calls onPick and the caller closes the palette and opens the page. The caller also owns the groups and
// the key that opens it.
import { Fragment, type KeyboardEvent, type MouseEvent, type ReactElement, useEffect, useId, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { ICONS } from './icons';
import { Icon, type IconName, Kbd } from './kit';
// The scrim and the way in are the dialog's.
import '../styles/form.css';
import '../styles/palette.css';

export interface PaletteItem { key: string; label: string; href: string; hint?: string; icon?: IconName; mono?: boolean }
export interface PaletteGroup { key: string; label: string; loading?: boolean; items: PaletteItem[] }
interface Props { open: boolean; onClose(): void; groups: PaletteGroup[]; onPick(item: PaletteItem): void; placeholder?: string; empty?: string }

// The mark on the lit row. `arrow` is not one of the icons yet; until it is, the chevron stands in.
const ENTER = ('arrow' in ICONS ? 'arrow' : 'chevr') as IconName;
const EMPTY = 'Nothing matches. Try a page, an operation or a model name.';

// paletteMatches is the groups and rows drawn for a text: a row stays when every word typed is in its
// label or its group's label, whatever the case, and a group with no row left goes unless it is loading.
export function paletteMatches(groups: PaletteGroup[], query: string): PaletteGroup[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const holds = (text: string) => words.every((w) => text.includes(w));
  return groups
    .map((g) => ({ ...g, items: g.items.filter((it) => holds(`${it.label} ${g.label}`.toLowerCase())) }))
    .filter((g) => g.items.length > 0 || g.loading);
}

// rowKey names a row by its group's key and its own, so two groups may hold a row with the same key.
const rowKey = (g: PaletteGroup, it: PaletteItem) => `${g.key}\n${it.key}`;

// open draws it; closed, it is not in the page. placeholder is the field's (default "Search"). empty is
// the sentence for a text that matches nothing (default "Nothing matches. Try a page, ...").
export function CommandPalette(p: Props): ReactElement | null {
  return p.open ? <Open {...p} /> : null;
}

// Open is the palette while it shows, so the text and the lit row start over each time it opens.
function Open({ onClose, groups, onPick, placeholder = 'Search', empty = EMPTY }: Props): ReactElement {
  const id = useId();
  const [query, setQuery] = useState('');
  // The lit row by its key, not its place: a group that loads above it moves it and does not change what
  // Enter picks. null is the first row, until the person moves.
  const [lit, setLit] = useState<string | null>(null);
  const shown = useMemo(() => paletteMatches(groups, query), [groups, query]);
  const rows = shown.flatMap((g) => g.items.map((item) => ({ item, key: rowKey(g, item) })));
  const index = new Map(rows.map((r, i) => [r.key, i]));
  const on = rows.length ? (lit !== null && index.get(lit)) || 0 : -1;
  // Said for a screen reader, outside the list: what is still loading, or that the text matches nothing.
  const none = shown.length === 0 && query.trim() !== '';
  const loading = shown.filter((g) => g.loading).map((g) => g.label.toLowerCase());
  const field = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);

  // The focus goes to the field, and back to what had it when the palette closes.
  const [opener] = useState(() => document.activeElement);
  useEffect(() => {
    field.current?.focus();
    return () => {
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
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
            aria-activedescendant={on >= 0 ? `${id}-${on}` : undefined} placeholder={placeholder} autoComplete="off" spellCheck={false}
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
                          <span className={it.mono ? 'mono' : undefined}>{it.label}</span>
                          {it.hint && <small>{it.hint}</small>}
                          {i === on && <Icon name={ENTER} size={14} className="enter" />}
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
