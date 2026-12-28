// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// MoreMenu is a More button whose menu holds the rare actions of a drawer or a page, such as Copy as JSON
// and Delete, so they stay out of the way of the form. Each row is named by its label, with its hint as its
// description. The arrows move between the rows; Escape closes the menu, gives the focus back to the
// button and goes no further, so a drawer around it stays open; Tab and a press outside close it.
// placement up opens it above the button, for a footer. A row that is disabled is drawn faint and runs nothing,
// and the menu stays open on a press of it; it still takes the focus, so the arrows stop on it and a screen
// reader meets it. Its reason says why: as its tooltip, and as its description on the page. When any row has an
// icon, a row without one is indented by an icon's width, so the labels line up. Styled by styles/menu.css.
//
// Straight in a page header's actions (ui/kit.tsx's PageHeader) the menu is the bar's own: on a phone, when the
// bar folds its plain buttons away, their rows are listed here first, before the menu's own, so the bar has one
// More and not two. HeaderFolds is how the header hands them over; anywhere else the menu holds its items alone.
import { createContext, type KeyboardEvent, type ReactElement, useCallback, useContext, useEffect, useId, useRef, useState } from 'react';
import '../styles/menu.css';
import { Icon, IconButton, type IconName } from './kit';

export interface MoreItem {
  key: string; label: string; hint?: string; icon?: IconName; danger?: boolean; run(): void;
  // disabled turns the row off; reason says why it is off ("Only an admin can revoke a key.").
  disabled?: boolean; reason?: string;
}

// HeaderFolds is what a page header says to the menus drawn in its actions: the rows of the buttons its bar
// folded away (none while the bar draws them), and host, the one menu that lists them, the first the page put
// straight in the actions. A menu under a header marks itself data-hdr, which is how the header tells a menu
// that can take its rows from one the page drew by hand. Only the host lists the rows: the menu of a sheet, a
// popover or a dialog opened from the bar hears the header too, is never its host, and holds its own rows alone.
export const HeaderFolds = createContext<{ items: MoreItem[]; host: Element | null } | undefined>(undefined);

export function MoreMenu({ items: own, label = 'More', placement = 'down' }: { items: MoreItem[]; label?: string; placement?: 'down' | 'up' }): ReactElement {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement | null>(null);
  const uid = useId();
  const header = useContext(HeaderFolds);
  // el is the menu's own box once drawn, as state: the header names its host by its element, and the menu that
  // is it draws again with the folded rows.
  const [el, setEl] = useState<HTMLDivElement | null>(null);
  const setBox = useCallback((node: HTMLDivElement | null) => {
    box.current = node;
    setEl(node);
  }, []);
  const folded = header && el !== null && header.host === el ? header.items : [];
  // A folded row's key is its place among them, which no row of the page's own has.
  const items = folded.length ? [...folded.map((it, i) => ({ ...it, key: `fold-${i}` })), ...own] : own;
  const rows = () => [...(box.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];

  // An opened menu puts the focus on its first row; a press outside it closes it.
  useEffect(() => {
    if (!open) return;
    rows()[0]?.focus();
    const onDown = (e: MouseEvent) => {
      if (!box.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [open]);

  const close = () => {
    setOpen(false);
    box.current?.querySelector<HTMLElement>('[aria-haspopup]')?.focus();
  };
  const onKeyDown = (e: KeyboardEvent) => {
    if (!open) return;
    const all = rows();
    const i = all.indexOf(document.activeElement as HTMLElement);
    const to = (n: number) => {
      e.preventDefault();
      all[(n + all.length) % all.length]?.focus();
    };
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      close();
    } else if (e.key === 'ArrowDown') to(i + 1);
    else if (e.key === 'ArrowUp') to(i - 1);
    else if (e.key === 'Tab') setOpen(false);
  };

  if (!items.length) return <></>;
  // With an icon on any row, a row without one starts with a gap as wide: every label starts on one line.
  const icons = items.some((it) => it.icon);
  return (
    <div className="more" ref={setBox} data-hdr={header ? '' : undefined} onKeyDown={onKeyDown}>
      <IconButton icon="more" label={label} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)} />
      {open && (
        <div className={placement === 'up' ? 'more-list flip' : 'more-list'} role="menu" aria-label={label}>
          {items.map((it) => {
            // What says more about the row: why it is off, or else its hint.
            const more = it.disabled && it.reason ? it.reason : it.hint;
            return (
              <button key={it.key} type="button" role="menuitem" tabIndex={-1}
                className={['menu-row', it.danger && 'danger', it.disabled && 'more-off'].filter(Boolean).join(' ')}
                aria-disabled={it.disabled || undefined} title={it.disabled ? it.reason : undefined}
                aria-labelledby={`${uid}-${it.key}`} aria-describedby={more ? `${uid}-${it.key}-hint` : undefined}
                onClick={() => {
                  if (it.disabled) return;
                  close();
                  it.run();
                }}>
                {it.icon ? <Icon name={it.icon} size={14} /> : icons && <span className="more-noi" aria-hidden="true" />}
                <span className="more-t">
                  <span id={`${uid}-${it.key}`}>{it.label}</span>
                  {more && <small id={`${uid}-${it.key}-hint`}>{more}</small>}
                </span>
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}
