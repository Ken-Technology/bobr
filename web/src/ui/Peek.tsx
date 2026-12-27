// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Peek is a detail beside its list: a trace, a call, a chart's calls. It is kit's side Panel (so Escape
// and the close button are Panel's, and panels opened over each other still close one at a time) with
// what a list needs in its header: previous and next, where the row is in the list, a link to the full
// page when the thing has one, and the J and K keys. PeekLayout holds the list and its peek side by side.
import { type HTMLAttributes, type ReactElement, type ReactNode, useId, useLayoutEffect, useState } from 'react';
import { Icon, IconButton, Kbd, Panel } from './kit';
import '../styles/peek.css';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// TYPING is where a pressed letter is text or a choice, not a move through the list.
const TYPING = 'input, textarea, select, [contenteditable=""], [contenteditable="true"], [role="textbox"], [role="combobox"], [role="listbox"], [role="menu"]';

// OVER is what opens over a page and keeps its own keys: a popover, a menu, a list of choices.
const OVER = '[role="dialog"], [role="menu"], [role="listbox"]';

// PICKED is the row a list marks as the one its peek shows.
const PICKED = ':is([aria-current]:not([aria-current="false"]), [data-active]:not([data-active="false"]))';

// byKeyboard says the keyboard put the focus on el: a mouse press on a row or a button leaves it without
// the focus ring.
function byKeyboard(el: Element | null): el is HTMLElement {
  if (!(el instanceof HTMLElement) || el === document.body) return false;
  try {
    return el.matches(':focus-visible');
  } catch {
    return false;
  }
}

// Peek draws inside a PeekLayout beside the list: size md is 452px and the list keeps the rest, wide takes
// the rest and the list narrows to its kept columns. Outside one it floats over the page as a side Panel
// does. J calls onNext and K onPrev on the peek opened last only, the one Escape would close: one under
// another peek or panel stays as it is. A key typed in a field, held with Ctrl, Cmd or Alt, or already
// used does nothing; neither does one pressed while a dialog or drawer (aria-modal) is open over the
// page, or while the focus is in a popover, a menu or a list of choices that is not the peek itself. A
// missing onPrev or onNext turns its button off: the first and the last row. className "flush" drops the
// body's padding and lays it out as a row, for a tree beside a detail.
// Opened with the keyboard (Enter on a row), it takes the focus to its title; opened with a mouse press
// it leaves the focus where it is. J and K leave the focus where it is inside the peek. When it closes
// with the focus inside it, or on nothing, the focus goes back to what had it on open, or, when that has
// left the page, to the row the list marks with aria-current or data-active.
export function Peek({ title, onClose, onPrev, onNext, position, expandHref, actions, size = 'md', children, className, ...rest }: {
  title: ReactNode;
  onClose(): void;
  onPrev?(): void;
  onNext?(): void;
  position?: string;
  expandHref?: string;
  actions?: ReactNode;
  size?: 'md' | 'wide';
  children: ReactNode;
} & Omit<HTMLAttributes<HTMLElement>, 'title'>): ReactElement {
  const titleId = useId();
  const [opener] = useState(() => {
    const el = document.activeElement;
    return { el, keys: byKeyboard(el) };
  });
  // A layout effect, so its undo runs while the peek is still in the page and can tell where the focus is.
  useLayoutEffect(() => {
    const heading = document.getElementById(titleId);
    const peek = heading?.closest<HTMLElement>('.peek');
    if (!heading || !peek) return;
    if (opener.keys && !peek.contains(document.activeElement)) heading.focus({ preventScroll: true });
    return () => {
      const at = document.activeElement;
      if (at && at !== document.body && !peek.contains(at)) return;
      const from = opener.el instanceof HTMLElement && opener.el !== document.body && opener.el.isConnected ? opener.el : null;
      (from ?? peek.parentElement?.querySelector<HTMLElement>(`:scope > .peek-list ${PICKED}`))?.focus();
    };
  }, [titleId, opener]);
  const onKey = (e: KeyboardEvent) => {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
    if (document.querySelector('[aria-modal="true"]')) return;
    if (e.target instanceof Element) {
      if (e.target.closest(TYPING)) return;
      const over = e.target.closest(OVER);
      if (over && !over.contains(document.getElementById(titleId))) return;
    }
    const move = e.key === 'j' || e.key === 'J' ? onNext : e.key === 'k' || e.key === 'K' ? onPrev : undefined;
    if (!move) return;
    e.preventDefault();
    move();
  };
  const moves = Boolean(onPrev || onNext || position);
  return (
    <Panel
      {...rest}
      aria-labelledby={rest['aria-labelledby'] ?? titleId}
      size={size}
      onClose={onClose}
      onKey={onKey}
      className={cx('peek', className)}
      title={
        <>
          <span className="pk-tw"><span id={titleId} className="pk-t" tabIndex={-1}>{title}</span></span>
          {moves && <span className="pk-keys" aria-hidden="true"><Kbd>J</Kbd><Kbd>K</Kbd></span>}
          {position && <span className="pk-pos">{position}</span>}
        </>
      }
      actions={
        <>
          {moves && (
            <span className="pk-nav">
              <IconButton icon="chev" label="Previous" className="pk-prev" disabled={!onPrev} onClick={() => onPrev?.()} />
              <IconButton icon="chev" label="Next" disabled={!onNext} onClick={() => onNext?.()} />
            </span>
          )}
          {actions}
          {expandHref && (
            <a className="ibtn" href={expandHref} aria-label="Open full page" title="Open full page">
              <Icon name="expand" />
            </a>
          )}
        </>
      }
    >
      {children}
    </Panel>
  );
}

// PeekLayout is a list (children) and the detail beside it (peek). While a peek is open its root carries
// data-peek: a table in the list keeps only the cells marked data-keep (datatable.css), and anything with
// the class pk-hide is hidden. On a phone the peek covers the list.
export function PeekLayout({ peek, children }: { peek?: ReactNode; children: ReactNode }): ReactElement {
  const open = peek !== undefined && peek !== null && peek !== false;
  return (
    <div className="peek-layout" data-peek={open ? '' : undefined}>
      <div className="peek-list">{children}</div>
      {open && peek}
    </div>
  );
}
