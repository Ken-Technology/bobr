// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// CommandPalette is the search dialog: a field over groups of rows (recently viewed, pages, operations,
// models, ...), narrowed as the person types and walked with the arrow keys. It finds and tells: a pick
// calls onPick and the caller closes the palette and opens the page. The caller also owns the groups and
// the key that opens it.
import { type KeyboardEvent, type MouseEvent, type ReactElement, useEffect, useId, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { ICONS } from './icons';
import { Icon, type IconName, Kbd } from './kit';
// The scrim and the way in are the dialog's.
import '../styles/form.css';
import '../styles/palette.css';

export interface PaletteItem { key: string; label: string; href: string; hint?: string; icon?: IconName; mono?: boolean }
export interface PaletteGroup { key: string; label: string; loading?: boolean; items: PaletteItem[] }
interface Props { open: boolean; onClose(): void; groups: PaletteGroup[]; onPick(item: PaletteItem): void; placeholder?: string }

// The mark on the lit row. `arrow` is not one of the icons yet; until it is, the chevron stands in.
const ENTER = ('arrow' in ICONS ? 'arrow' : 'chevr') as IconName;

// paletteMatches is the groups and rows drawn for a text: a row stays when every word typed is in its
// label or its group's label, whatever the case, and a group with no row left goes unless it is loading.
export function paletteMatches(groups: PaletteGroup[], query: string): PaletteGroup[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const holds = (text: string) => words.every((w) => text.includes(w));
  return groups
    .map((g) => ({ ...g, items: g.items.filter((it) => holds(`${it.label} ${g.label}`.toLowerCase())) }))
    .filter((g) => g.items.length > 0 || g.loading);
}

// open draws it; closed, it is not in the page. placeholder is the field's (default "Search").
export function CommandPalette(p: Props): ReactElement | null {
  return p.open ? <Open {...p} /> : null;
}

// Open is the palette while it shows, so the text and the lit row start over each time it opens.
function Open({ onClose, groups, onPick, placeholder = 'Search' }: Props): ReactElement {
  const id = useId();
  const [query, setQuery] = useState('');
  const [at, setAt] = useState(0);
  const shown = useMemo(() => paletteMatches(groups, query), [groups, query]);
  const rows = shown.flatMap((g) => g.items);
  const index = new Map(rows.map((r, i) => [r, i]));
  const on = Math.min(at, rows.length - 1);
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
      if (rows.length) setAt((on + (e.key === 'ArrowDown' ? 1 : rows.length - 1)) % rows.length);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (rows[on]) onPick(rows[on]);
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
      if (e.target === e.currentTarget) onClose();
    }}>
      <div className="cmdk" role="dialog" aria-modal="true" aria-label="Search" onKeyDown={onKeyDown}
        onMouseDown={(e) => {
          // A press beside the field leaves the focus in it.
          if (!(e.target instanceof HTMLInputElement)) e.preventDefault();
        }}>
        <div className="cmdk-in">
          <Icon name="search" />
          <input ref={field} type="text" role="combobox" aria-label="Search" aria-expanded="true" aria-controls={`${id}-list`} aria-autocomplete="list"
            aria-activedescendant={on >= 0 ? `${id}-${on}` : undefined} placeholder={placeholder} autoComplete="off" spellCheck={false}
            value={query} onChange={(e) => {
              setQuery(e.target.value);
              setAt(0);
            }} />
          <Kbd>Esc</Kbd>
        </div>
        <div className="cmdk-list" id={`${id}-list`} role="listbox" aria-label="Results" ref={list}>
          {shown.map((g) => (
            <div key={g.key} role="group" aria-labelledby={`${id}-g-${g.key}`}>
              <div className="cmdk-g" id={`${id}-g-${g.key}`}>{g.label}</div>
              {g.items.map((it) => {
                const i = index.get(it)!;
                return (
                  <a key={it.key} id={`${id}-${i}`} role="option" aria-selected={i === on} tabIndex={-1} href={it.href}
                    className={i === on ? 'cmdk-row on' : 'cmdk-row'} onMouseMove={() => setAt(i)} onClick={(e) => onRowClick(e, it)}>
                    {it.icon && <Icon name={it.icon} />}
                    <span className={it.mono ? 'mono' : undefined}>{it.label}</span>
                    {it.hint && <small>{it.hint}</small>}
                    {i === on && <Icon name={ENTER} size={14} className="enter" />}
                  </a>
                );
              })}
              {g.loading && <div className="cmdk-wait" role="status">Loading {g.label.toLowerCase()}</div>}
            </div>
          ))}
          {shown.length === 0 && <div className="cmdk-none">Nothing matches. Try a page, an operation or a model name.</div>}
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
