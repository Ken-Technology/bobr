// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// MoreMenu is a More button whose menu holds the rare actions of a drawer or a page, such as Copy as JSON
// and Delete, so they stay out of the way of the form. Each row is named by its label, with its hint as its
// description. The arrows move between the rows; Escape closes the menu, gives the focus back to the
// button and goes no further, so a drawer around it stays open; Tab and a press outside close it.
// placement up opens it above the button, for a footer. Styled by styles/menu.css.
import { type KeyboardEvent, type ReactElement, useEffect, useId, useRef, useState } from 'react';
import '../styles/menu.css';
import { Icon, IconButton, type IconName } from './kit';

export interface MoreItem { key: string; label: string; hint?: string; icon?: IconName; danger?: boolean; run(): void }

export function MoreMenu({ items, label = 'More', placement = 'down' }: { items: MoreItem[]; label?: string; placement?: 'down' | 'up' }): ReactElement {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const uid = useId();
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
  return (
    <div className="more" ref={box} onKeyDown={onKeyDown}>
      <IconButton icon="more" label={label} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)} />
      {open && (
        <div className={placement === 'up' ? 'more-list flip' : 'more-list'} role="menu" aria-label={label}>
          {items.map((it) => (
            <button key={it.key} type="button" role="menuitem" tabIndex={-1} className={it.danger ? 'menu-row danger' : 'menu-row'}
              aria-labelledby={`${uid}-${it.key}`} aria-describedby={it.hint ? `${uid}-${it.key}-hint` : undefined}
              onClick={() => {
                close();
                it.run();
              }}>
              {it.icon && <Icon name={it.icon} size={14} />}
              <span className="more-t">
                <span id={`${uid}-${it.key}`}>{it.label}</span>
                {it.hint && <small id={`${uid}-${it.key}-hint`}>{it.hint}</small>}
              </span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
