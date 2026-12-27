// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Peek is a detail beside its list: a trace, a call, a chart's calls. It is kit's side Panel (so Escape
// and the close button are Panel's, and panels opened over each other still close one at a time) with
// what a list needs in its header: previous and next, where the row is in the list, a link to the full
// page when the thing has one, and the J and K keys. PeekLayout holds the list and its peek side by side.
import { type HTMLAttributes, type ReactElement, type ReactNode, useEffect, useId, useRef } from 'react';
import { Icon, IconButton, Kbd, Panel } from './kit';
import '../styles/peek.css';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// TYPING is where a pressed letter is text or a choice, not a move through the list.
const TYPING = 'input, textarea, select, [contenteditable=""], [contenteditable="true"], [role="textbox"], [role="combobox"], [role="listbox"], [role="menu"]';

function typing(target: EventTarget | null): boolean {
  return target instanceof Element && target.closest(TYPING) !== null;
}

// Peek draws inside a PeekLayout beside the list: size md is 452px and the list keeps the rest, wide takes
// the rest and the list narrows to its kept columns. Outside one it floats over the page as a side Panel
// does. J calls onNext and K onPrev, unless the key is typed in a field, held with Ctrl, Cmd or Alt,
// already used, or a dialog or drawer (aria-modal) is open over the page. A missing onPrev or onNext turns
// its button off: the first and the last row. className "flush" drops the body's padding and lays it out
// as a row, for a tree beside a detail.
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
  const prev = useRef(onPrev);
  prev.current = onPrev;
  const next = useRef(onNext);
  next.current = onNext;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || typing(e.target)) return;
      if (document.querySelector('[aria-modal="true"]')) return;
      const move = e.key === 'j' || e.key === 'J' ? next.current : e.key === 'k' || e.key === 'K' ? prev.current : undefined;
      if (!move) return;
      e.preventDefault();
      move();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, []);
  const moves = Boolean(onPrev || onNext || position);
  return (
    <Panel
      {...rest}
      aria-labelledby={rest['aria-labelledby'] ?? titleId}
      size={size}
      onClose={onClose}
      className={cx('peek', className)}
      title={<span id={titleId} className="pk-t">{title}</span>}
      actions={
        <>
          {moves && (
            <span className="pk-nav">
              <IconButton icon="chev" label="Previous" className="pk-prev" disabled={!onPrev} onClick={() => onPrev?.()} />
              <IconButton icon="chev" label="Next" disabled={!onNext} onClick={() => onNext?.()} />
              {position && <span className="pk-pos">{position}</span>}
              <span className="pk-keys" aria-hidden="true"><Kbd>J</Kbd><Kbd>K</Kbd></span>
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
