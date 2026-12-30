// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Popover is a button and a small panel under it: a menu of rows, or a dialog with fields. It closes on its button,
// on a press outside, when the focus moves outside, and on Escape, which gives the focus back to the button and goes
// no further, so a drawer around it stays open. Opening it puts the focus on the element marked data-autofocus, else
// on its first control. The arrow keys move between its rows (.menu-row, or anything marked .pop-row). While it is
// open it hears Escape and the arrows wherever the focus is, also on the page; a key that a control inside already
// used (preventDefault) is left alone, as ui/kit.tsx's Panel leaves it. A press on a part of it that takes no focus
// (a label, a separator, its padding) puts the focus on the panel itself. Children that are a function get close,
// to call when something was chosen. It never sticks out at a side of its room, and it opens on the other side of
// its button when it would leave the room's bottom (its top, for placement up); drawn above its button it has the
// class flip, never up, which is a screen's own. Its room is the window, or what the boxes around it that scroll
// or clip leave of it (roomOf): in a peek's body or under a sheet's bar it is not cut. A row's text in a
// span.pop-t ends in an ellipsis when it is too long for the panel. A caller that passes open decides when it is
// open, and hears each wish to open or close through onOpenChange.
import { type MouseEvent as ReactMouseEvent, type ReactElement, type ReactNode, useLayoutEffect, useRef, useState } from 'react';
import '../styles/menus.css';

export interface PopoverButton { 'aria-haspopup': 'menu' | 'dialog'; 'aria-expanded': boolean; onClick(): void }

const CONTROL = 'button:not(:disabled),input:not(:disabled),select:not(:disabled),textarea:not(:disabled),a[href]';
const ROW = '.menu-row:not(:disabled),.pop-row:not(:disabled)';
// The kinds of input that have no use for the up and down arrows; every other kind steps its value with them.
const NO_ARROWS = ['text', 'search', 'checkbox'];
// GAP is the space between the button and the panel, EDGE what the panel keeps to a side of the window.
const GAP = 6;
const EDGE = 8;

// Room is the part of the window a layer can be seen in, in the window's own coordinates.
export interface Room { top: number; right: number; bottom: number; left: number }

const CLIPS = ['auto', 'scroll', 'hidden', 'clip'];

// roomOf is the room a layer hung on el has: the window, cut by every box around el that scrolls or clips (a
// peek's body, a sheet's form, a panel, a card). A layer is drawn inside such a box, so the box's edge is where it
// would be cut, not the window's: a button just under a sheet's bar has the whole window above it and no room
// there. The walk stops at a box fixed to the window (a sheet), which the boxes around it do not cut, and passes
// a plain box that an absolutely placed one is not placed in. A box that is not laid out (no size) is not counted.
export function roomOf(el: Element): Room {
  const room: Room = { top: 0, left: 0, right: document.documentElement.clientWidth || window.innerWidth, bottom: window.innerHeight };
  let placed = getComputedStyle(el).position;
  for (let box = el.parentElement; box && placed !== 'fixed' && box !== document.body && box !== document.documentElement; box = box.parentElement) {
    const style = getComputedStyle(box);
    if (placed === 'absolute' && (style.position === 'static' || style.position === '')) continue;
    placed = style.position;
    const x = CLIPS.includes(style.overflowX);
    const y = CLIPS.includes(style.overflowY);
    if (!x && !y) continue;
    const r = box.getBoundingClientRect();
    if (y && box.clientHeight > 0) {
      room.top = Math.max(room.top, r.top + box.clientTop);
      room.bottom = Math.min(room.bottom, r.top + box.clientTop + box.clientHeight);
    }
    if (x && box.clientWidth > 0) {
      room.left = Math.max(room.left, r.left + box.clientLeft);
      room.right = Math.min(room.right, r.left + box.clientLeft + box.clientWidth);
    }
  }
  return room;
}

// A key press as the document and as React hand it over.
interface Key { key: string; target: EventTarget | null; defaultPrevented: boolean; preventDefault(): void; stopPropagation(): void }

export function Popover({ label, button, children, role = 'menu', align = 'start', placement = 'down', className, open: given, onOpenChange }: {
  label: string;
  button(b: PopoverButton): ReactElement;
  children: ReactNode | ((close: () => void) => ReactNode);
  role?: 'menu' | 'dialog';
  align?: 'start' | 'end';
  placement?: 'down' | 'up';
  className?: string;
  open?: boolean;
  onOpenChange?(open: boolean): void;
}): ReactElement {
  const [own, setOwn] = useState(false);
  const open = given ?? own;
  // up is the side it is drawn on: the placement asked for, unless that side has no room for it.
  const [up, setUp] = useState(placement === 'up');
  const wrap = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLDivElement>(null);

  const setOpen = (to: boolean) => {
    if (given === undefined) setOwn(to);
    onOpenChange?.(to);
  };
  const close = () => {
    setOpen(false);
    wrap.current?.querySelector<HTMLElement>('[aria-haspopup]')?.focus();
  };

  const onKey = (e: Key) => {
    if (e.defaultPrevented) return;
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
  // The listeners below live as long as it is open; they call what the last draw made.
  const now = useRef({ onKey, setOpen });
  now.current = { onKey, setOpen };

  // An opened popover never leaves its room. It goes to the other side of its button when the side asked for has
  // no room for it and the other has more, and it slides back in by what sticks out at the left or the right. It
  // places itself again when the window or its own content changes size.
  useLayoutEffect(() => {
    const p = panel.current;
    const w = wrap.current;
    if (!open || !p || !w) return;
    const place = () => {
      const b = w.getBoundingClientRect();
      const room = roomOf(w);
      const need = p.offsetHeight + GAP + EDGE;
      const above = b.top - room.top;
      const below = room.bottom - b.bottom;
      const fits = need <= (placement === 'up' ? above : below);
      // A panel with no height is not laid out (a test's page): it stays on the side asked for.
      const other = p.offsetHeight > 0 && !fits && (placement === 'up' ? below > above : above > below);
      const toUp = (placement === 'up') !== other;
      // The class is set here too, before the focus moves in: a row focused in a panel that is still off the screen
      // would scroll the page to it.
      p.classList.toggle('flip', toUp);
      setUp(toUp);
      p.style.removeProperty('translate');
      const r = p.getBoundingClientRect();
      // The opening animation draws it a little smaller than it will be.
      const grow = Math.max(0, (p.offsetWidth - r.width) / 2);
      const over = r.right + grow - (room.right - EDGE);
      const dx = over > 0 ? -over : Math.max(0, room.left + EDGE - (r.left - grow));
      if (r.width && dx) p.style.setProperty('translate', `${dx}px`);
    };
    place();
    window.addEventListener('resize', place);
    // jsdom has no ResizeObserver.
    const sized = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(place);
    sized?.observe(p);
    return () => {
      window.removeEventListener('resize', place);
      sized?.disconnect();
    };
  }, [open, placement, align]);

  // Then it takes the focus. While it is open the document closes it on a press outside it and when the focus goes
  // to something outside it, and hands it the keys pressed outside it: the focus is on the page when a browser gives
  // a pressed button none, or when the control that had it went away.
  useLayoutEffect(() => {
    const p = panel.current;
    if (!open || !p) return;
    (p.querySelector<HTMLElement>('[data-autofocus]:not(:disabled)') ?? p.querySelector<HTMLElement>(CONTROL))?.focus();
    const outside = (e: Event) => !(e.target instanceof Node && wrap.current?.contains(e.target));
    const onDown = (e: Event) => {
      if (outside(e)) now.current.setOpen(false);
    };
    // A key pressed inside goes to the wrapper's own handler, after the control it was pressed on. One pressed
    // outside is taken here, on its way down, before a drawer's listener hears it.
    const onDocKey = (e: KeyboardEvent) => {
      if (outside(e)) now.current.onKey(e);
    };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('focusin', onDown);
    document.addEventListener('keydown', onDocKey, true);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('focusin', onDown);
      document.removeEventListener('keydown', onDocKey, true);
    };
  }, [open]);

  // A press on a part of the panel that takes no focus would send the focus to the page: the panel takes it.
  const onPanelDown = (e: ReactMouseEvent<HTMLDivElement>) => {
    const on = e.target instanceof Element ? e.target.closest(`${CONTROL},[tabindex]`) : null;
    if (on === e.currentTarget) e.currentTarget.focus();
  };

  const cls = (...names: (string | false | undefined)[]) => names.filter(Boolean).join(' ');
  return (
    <div className={cls('pop-wrap', className)} ref={wrap} onKeyDown={open ? onKey : undefined}>
      {button({ 'aria-haspopup': role, 'aria-expanded': open, onClick: () => setOpen(!open) })}
      {open && (
        <div ref={panel} className={cls('pop', align === 'end' && 'end', up && 'flip')} role={role} aria-label={label} tabIndex={-1} onMouseDown={onPanelDown}>
          {typeof children === 'function' ? children(close) : children}
        </div>
      )}
    </div>
  );
}
