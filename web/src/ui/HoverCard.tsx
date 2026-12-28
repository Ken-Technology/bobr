// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// HoverCard is the small card a record's name opens when a pointer rests on it or the keyboard reaches it:
// what the record is (its kind's icon and its name), the few facts the reader wants next, and the ways on
// (its page, the calls behind it). It wraps its trigger:
//   <HoverCard title="support-bot" icon="bot" rows={[['Role', 'Call']]} links={[{ label: 'Open agent', href }]}>
//     <a href={href}>support-bot</a>
//   </HoverCard>
// With no children it draws the card in place, which is how EntityLink takes one (its card prop) and how the
// kit shows them. The card is a non-modal popover: it opens 350 ms after the pointer arrives or the keyboard
// focus does, and closes on Escape, on leaving and on a scroll. Escape closes the card only: a peek, a sheet
// or a panel around the name stays open. One card is open at a time: a card that opens closes the one
// before it. The down arrow moves the focus into it, and
// Escape or tabbing out of it brings the focus back to the trigger. So does every other way it closes while
// the focus is inside it (the pointer leaving, a scroll, another card opening): the focus never falls to the
// page. It never opens on a touch screen, where there is no hover and a tap follows the link. A name inside
// an open card opens no card of its own. Styled by styles/hovercard.css.
import {
  createContext, type FocusEvent, type KeyboardEvent, type MouseEvent, type ReactElement, type ReactNode, type RefObject, type TouchEvent,
  useContext, useEffect, useId, useLayoutEffect, useRef, useState,
} from 'react';
import { createPortal } from 'react-dom';
import { Icon, type IconName } from './Icon';
import '../styles/hovercard.css';

const OPEN_MS = 350;
const CLOSE_MS = 150;
// How long after a touch the mouse events a browser makes up for it are ignored.
const TOUCH_MS = 1000;

// noHover says this is a touch screen: no pointer that can rest on a name.
function noHover(): boolean {
  return typeof window.matchMedia === 'function' && window.matchMedia('(hover: none)').matches;
}

// place puts the card under its trigger, or over it when there is no room below, inside the window.
function place(anchor: DOMRect, card: { w: number; h: number }): { left: number; top: number } {
  const gap = 6;
  const left = Math.max(8, Math.min(anchor.left, window.innerWidth - card.w - 8));
  const below = anchor.bottom + gap;
  const top = below + card.h > window.innerHeight - 8 && anchor.top - gap - card.h > 8 ? anchor.top - gap - card.h : below;
  return { left, top };
}

// InCard says what is drawn is inside an open card: a HoverCard there draws its inside only, and no trigger
// there (a HoverCard's, an EntityLink's, a caller's own through useHoverCard) opens a card of its own. A
// second card would close the first, and with it the name the second hangs from.
const InCard = createContext(false);

// shown closes the one card that is open, or is null. A card that opens closes it first, so two never
// overlap: one the keyboard opened and one the pointer then rests on.
let shown: (() => void) | null = null;

interface Handlers<T> {
  onMouseEnter?(e: MouseEvent<T>): void;
  onMouseLeave?(e: MouseEvent<T>): void;
  onFocus?(e: FocusEvent<T>): void;
  onBlur?(e: FocusEvent<T>): void;
  onKeyDown?(e: KeyboardEvent<T>): void;
  onTouchStart?(e: TouchEvent<T>): void;
}

// useHoverCard is the card's behavior for a trigger of the caller's own, as EntityLink's link is. on turns
// it off without changing the hooks, and inside an open card it is off whatever on says; label names the
// card for a screen reader; card is what it holds; own are the trigger's own handlers, which are still
// called. The caller spreads events on the element ref is
// on, sets aria-describedby to id while open, and draws portal beside it. anchor, when the element with
// the handlers is not the one the card hangs from, answers that one.
export function useHoverCard<T extends HTMLElement>({ on: wanted, label, card, own = {}, anchor }: {
  on: boolean;
  label: string;
  card: ReactNode;
  own?: Handlers<T>;
  anchor?(el: T): Element | null;
}): { ref: RefObject<T | null>; open: boolean; id: string; events: Handlers<T>; portal: ReactNode } {
  const [open, setOpen] = useState(false);
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null);
  const ref = useRef<T>(null);
  const box = useRef<HTMLDivElement>(null);
  const timer = useRef<number | undefined>(undefined);
  const touched = useRef(0);
  const id = useId();
  const on = useContext(InCard) ? false : wanted;
  const at = anchor ?? ((el: T) => el);

  const later = (fn: () => void, ms: number) => {
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(fn, ms);
  };
  // inside is whether el is the trigger or in the card, where focus keeps the card open.
  const inside = (el: EventTarget | null) => el instanceof Node && (!!ref.current?.contains(el) || !!box.current?.contains(el));
  // focusable is what takes the focus back: the trigger, or the first thing in it that can.
  const focusable = () => {
    const el = ref.current;
    return el?.matches('a[href], button, [tabindex]') ? el : el?.querySelector<HTMLElement>('a[href], button, [tabindex]') ?? el;
  };
  // back brings focus from the card to the trigger and closes the card. Clearing the timer after the focus
  // keeps that focus from opening the card again.
  const back = () => {
    focusable()?.focus();
    window.clearTimeout(timer.current);
    setOpen(false);
  };
  // shut is every close that is not a key pressed in the card: with the focus in the card it goes back to
  // the trigger first, so it never falls to the page when the card and the focused link in it are gone.
  const shut = () => (box.current?.contains(document.activeElement) ? back() : setOpen(false));
  // may says a card may open now: not on a touch screen, and not from the mouse events a touch leaves behind.
  const may = () => !noHover() && Date.now() - touched.current > TOUCH_MS;
  useEffect(() => () => window.clearTimeout(timer.current), []);
  useEffect(() => {
    if (!open) return;
    shown?.();
    // With the focus in this card it goes back to the name first, so it never falls to the page.
    const mine = () => {
      window.clearTimeout(timer.current);
      shut();
    };
    shown = mine;
    // Escape closes the card and nothing else: the key is marked used (preventDefault), and a peek, a sheet
    // or a panel around the name hears it after the document does (kit's Panel) and stays open.
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key === 'Escape' && !e.defaultPrevented) {
        e.preventDefault();
        shut();
      }
    };
    const onScroll = () => shut();
    document.addEventListener('keydown', onKey);
    window.addEventListener('scroll', onScroll, true);
    return () => {
      if (shown === mine) shown = null;
      document.removeEventListener('keydown', onKey);
      window.removeEventListener('scroll', onScroll, true);
    };
  }, [open]);
  // The card is placed when it opens and again whenever its size changes (its rows load after it opens),
  // so a card flipped over the trigger stays over it and inside the window.
  useLayoutEffect(() => {
    const from = ref.current && at(ref.current);
    const c = box.current;
    if (!open || !from || !c) return setPos(null);
    const measure = () => setPos(place(from.getBoundingClientRect(), { w: c.offsetWidth, h: c.offsetHeight }));
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(measure);
    ro.observe(c);
    return () => ro.disconnect();
  }, [open]);

  // The card's handlers call the trigger's own too.
  const events: Handlers<T> = on ? {
    onMouseEnter: (e) => {
      own.onMouseEnter?.(e);
      if (may()) later(() => setOpen(true), OPEN_MS);
    },
    onMouseLeave: (e) => {
      own.onMouseLeave?.(e);
      later(shut, CLOSE_MS);
    },
    onFocus: (e) => {
      own.onFocus?.(e);
      if (may() && e.target.matches(':focus-visible')) later(() => setOpen(true), OPEN_MS);
    },
    onBlur: (e) => {
      own.onBlur?.(e);
      if (!inside(e.relatedTarget)) later(shut, CLOSE_MS);
    },
    onKeyDown: (e) => {
      own.onKeyDown?.(e);
      const first = open && e.key === 'ArrowDown' ? box.current?.querySelector<HTMLElement>('a[href], button') : null;
      if (first) {
        e.preventDefault();
        window.clearTimeout(timer.current);
        first.focus();
      }
    },
    onTouchStart: (e) => {
      own.onTouchStart?.(e);
      touched.current = Date.now();
      window.clearTimeout(timer.current);
      shut();
    },
  } : {};

  // Tab past the card's last link, or Shift+Tab before its first, goes back to the trigger: the card sits
  // at the end of the page, where Tab would go on from.
  const cardKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key !== 'Tab') return;
    const stops = e.currentTarget.querySelectorAll<HTMLElement>('a[href], button');
    if (e.target === stops[e.shiftKey ? 0 : stops.length - 1]) {
      e.preventDefault();
      back();
    }
  };

  const portal = open && createPortal(
    <div ref={box} id={id} role="dialog" aria-label={label} className="hc"
      style={pos ? { left: pos.left, top: pos.top } : { visibility: 'hidden' }}
      onMouseEnter={() => window.clearTimeout(timer.current)} onMouseLeave={() => later(shut, CLOSE_MS)}
      onBlur={(e) => {
        if (!inside(e.relatedTarget)) later(shut, CLOSE_MS);
      }}
      onKeyDown={cardKeyDown}>
      <InCard.Provider value={true}>{card}</InCard.Provider>
    </div>,
    document.body,
  );
  return { ref, open, id, events, portal };
}

export type HoverCardRow = [label: string, value: ReactNode];
export interface HoverCardLink { label: string; href: string }

export interface HoverCardProps {
  // The record's name. mono sets it in the code font, as an id is. A long one wraps to a second line and is cut
  // after that; a title that is text is whole in its tooltip.
  title: ReactNode;
  mono?: boolean;
  // The icon of the record's kind, in a neutral tile before the name.
  icon?: IconName;
  // At the right of the name: an id chip, or a status with its word.
  aside?: ReactNode;
  // A line of measure chips under the name (calls, spend, errors): pass Chip elements.
  chips?: ReactNode;
  // One sentence: what the record is or what state it is in.
  note?: ReactNode;
  // Facts as a label and its value, one to a row.
  rows?: HoverCardRow[];
  // The ways on, at the foot: the record's page first, then the calls behind it.
  links?: HoverCardLink[];
  // The card's name for a screen reader; a title that is text names it by default.
  label?: string;
  // The trigger. Without one the card is drawn in place.
  children?: ReactNode;
}

function Inside({ title, mono, icon, aside, chips, note, rows, links }: HoverCardProps) {
  return (
    <>
      <div className="hc-h">
        {icon && <span className="hc-kind"><Icon name={icon} size={14} /></span>}
        <b className={mono ? 'mono' : undefined} title={typeof title === 'string' ? title : undefined}>{title}</b>
        {aside ? <span className="hc-as">{aside}</span> : null}
      </div>
      {chips ? <div className="hc-chips">{chips}</div> : null}
      {note ? <p className="hc-l">{note}</p> : null}
      {rows && rows.length > 0 && (
        <div className="hc-rows">
          {rows.map(([l, v]) => <div key={l} className="hc-row"><span>{l}</span><span>{v}</span></div>)}
        </div>
      )}
      {links && links.length > 0 && (
        <div className="hc-f">
          {links.map((l) => <a key={l.label} href={l.href}>{l.label}<Icon name="arrow" size={12} /></a>)}
        </div>
      )}
    </>
  );
}

// HoverCard with a trigger (children) opens the card from it; the trigger is one element, a link or a chip,
// and keeps its own look and handlers. With no children it is the card itself, drawn in place: inside an
// open card (EntityLink's card prop) that is the card's inside, anywhere else a card standing in the page.
// A HoverCard inside an open card opens nothing: a card has no card.
export function HoverCard(props: HoverCardProps): ReactElement {
  const { children, label, title } = props;
  const inCard = useContext(InCard);
  const has = children !== undefined && children !== null && children !== false;
  const name = label ?? (typeof title === 'string' ? title : 'Details');
  const hover = useHoverCard<HTMLSpanElement>({
    on: has && !inCard, label: name, card: <Inside {...props} />, anchor: (el) => el.firstElementChild ?? el,
  });
  // The trigger is the caller's element, so the mark a screen reader follows to the card is set on it here.
  useEffect(() => {
    const el = hover.ref.current?.firstElementChild;
    if (!el || !hover.open) return;
    const before = el.getAttribute('aria-describedby');
    el.setAttribute('aria-describedby', hover.id);
    return () => (before === null ? el.removeAttribute('aria-describedby') : el.setAttribute('aria-describedby', before));
  }, [hover.open, hover.id, hover.ref]);
  if (!has) return inCard ? <Inside {...props} /> : <div className="hc static" role="group" aria-label={name}><Inside {...props} /></div>;
  if (inCard) return <>{children}</>;
  return (
    <>
      <span ref={hover.ref} className="hc-at" {...hover.events}>{children}</span>
      {hover.portal}
    </>
  );
}
