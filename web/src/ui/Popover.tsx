// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Popover is a button and a small panel under it: a menu of rows, or a dialog with fields. It closes on its button,
// on a press outside, when the focus moves outside, and on Escape, which gives the focus back to the button and goes
// no further, so a drawer around it stays open. Opening it puts the focus on the element marked data-autofocus, else
// on its first control. The arrow keys move between its rows (.menu-row, or anything marked .pop-row). Children that
// are a function get close, to call when something was chosen. Styled by styles/menus.css.
import { type FocusEvent, type KeyboardEvent, type ReactElement, type ReactNode, useEffect, useRef, useState } from 'react';
import '../styles/menus.css';

export interface PopoverButton { 'aria-haspopup': 'menu' | 'dialog'; 'aria-expanded': boolean; onClick(): void }

const CONTROL = 'button:not(:disabled),input:not(:disabled),select:not(:disabled),textarea:not(:disabled),a[href]';
const ROW = '.menu-row:not(:disabled),.pop-row:not(:disabled)';
// The kinds of input that have no use for the up and down arrows; every other kind steps its value with them.
const NO_ARROWS = ['text', 'search', 'checkbox'];

export function Popover({ label, button, children, role = 'menu', align = 'start', placement = 'down', className }: {
  label: string;
  button(b: PopoverButton): ReactElement;
  children: ReactNode | ((close: () => void) => ReactNode);
  role?: 'menu' | 'dialog';
  align?: 'start' | 'end';
  placement?: 'down' | 'up';
  className?: string;
}): ReactElement {
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLDivElement>(null);

  // An opened popover takes the focus; a press outside it closes it.
  useEffect(() => {
    if (!open) return;
    (panel.current?.querySelector<HTMLElement>('[data-autofocus]') ?? panel.current?.querySelector<HTMLElement>(CONTROL))?.focus();
    const onDown = (e: MouseEvent) => {
      if (!wrap.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [open]);

  const close = () => {
    setOpen(false);
    wrap.current?.querySelector<HTMLElement>('[aria-haspopup]')?.focus();
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (!open) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      close();
      return;
    }
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    // A select, a text area and a field that steps (a date, a number) use the arrows themselves.
    const t = e.target;
    if (t instanceof HTMLSelectElement || t instanceof HTMLTextAreaElement || (t instanceof HTMLInputElement && !NO_ARROWS.includes(t.type))) return;
    const rows = [...(panel.current?.querySelectorAll<HTMLElement>(ROW) ?? [])];
    if (!rows.length) return;
    e.preventDefault();
    const at = rows.indexOf(document.activeElement as HTMLElement);
    const to = e.key === 'ArrowDown' ? at + 1 : at < 0 ? rows.length - 1 : at - 1;
    rows[(to + rows.length) % rows.length].focus();
  };

  // The focus going to something outside closes it. A press on a part of the panel that takes no focus sends the
  // focus nowhere (no relatedTarget), and that is not leaving.
  const onBlur = (e: FocusEvent) => {
    const to = e.relatedTarget;
    if (open && to instanceof Node && !wrap.current?.contains(to)) setOpen(false);
  };

  const cls = (...names: (string | false | undefined)[]) => names.filter(Boolean).join(' ');
  return (
    <div className={cls('pop-wrap', className)} ref={wrap} onKeyDown={onKeyDown} onBlur={onBlur}>
      {button({ 'aria-haspopup': role, 'aria-expanded': open, onClick: () => setOpen((o) => !o) })}
      {open && (
        <div ref={panel} className={cls('pop', align === 'end' && 'end', placement === 'up' && 'up')} role={role} aria-label={label}>
          {typeof children === 'function' ? children(close) : children}
        </div>
      )}
    </div>
  );
}
