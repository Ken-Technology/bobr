// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Toast is the confirmation after a create, a save or a delete: a dark line at the bottom right that says what
// happened, with Undo where bobr has one. toast() shows one from anywhere, in or out of a component; ToastHost,
// mounted once in app.tsx, draws them. A plain toast leaves after 4 seconds. One with an action, or one that
// says something failed, waits for the person: it stays until it is dismissed or the page changes.
import { type HTMLAttributes, type ReactElement, type ReactNode, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { parseHash, type Route, useRoute } from '../shell/route';
import { ICONS } from './icons';
import { Button, Icon, IconButton, type IconName } from './kit';
import '../styles/toast.css';

type Tone = 'done' | 'fail';
interface Action { label: string; run(): void }
export type ToastInput = string | { message: ReactNode; action?: Action; tone?: Tone; ms?: number };
interface Item { id: string; message: ReactNode; action?: Action; tone: Tone; ms?: number; page: string }

// How long a plain toast shows, how many plain ones show at once, and how many toasts in all.
const MS = 4000;
const PLAIN = 3;
const SHOWN = 5;
// The longest time a browser's clock holds: a longer one would ring at once.
const CLOCK = 2 ** 31 - 1;
// The icon of a toast that says something failed. `warn` is not one of the icons yet; until it is, the
// info mark stands in.
const WARN = ('warn' in ICONS ? 'warn' : 'info') as IconName;

let items: Item[] = [];
let ids = 0;
const listeners = new Set<() => void>();

function set(next: Item[]): void {
  items = next;
  for (const fn of listeners) fn();
}
function subscribe(fn: () => void): () => void {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
}

// pageOf is the page of an address: its path without the query, so a filter, a sort or an open peek is the
// same page.
const pageOf = (r: Route) => [r.path, ...r.rest].join('/');
// waits says a toast waits for the person: it has an action or says something failed, and no time of its own.
// It goes with the page it was shown on.
const waits = (t: Item) => t.ms === undefined && (t.action !== undefined || t.tone === 'fail');
// stays says a toast has no clock: it waits for the person, or its caller gave it Infinity and takes it away.
const stays = (t: Item) => t.ms === Infinity || waits(t);

// room makes room after a toast was added. A toast that stays is never pushed out by a plain one: at most
// three plain ones show, beside the ones that stay, and five in all. Past five the oldest plain one goes;
// the oldest that stays goes only when no plain one is left.
function room(list: Item[]): Item[] {
  const out = [...list];
  const drop = (staying: boolean) => {
    const i = out.findIndex((t) => stays(t) === staying);
    if (i >= 0) out.splice(i, 1);
    return i >= 0;
  };
  while (out.filter((t) => !stays(t)).length > PLAIN) drop(false);
  while (out.length > SHOWN) if (!drop(false)) drop(true);
  return out;
}

// toast shows a toast and answers with its id, for dismissToast. It belongs to the page the address names
// now, so code that creates a thing and opens its page changes the address first and calls toast after.
// ms is how long it shows; Infinity keeps it until it is dismissed, on whichever page.
export function toast(t: ToastInput): string {
  const o: Exclude<ToastInput, string> = typeof t === 'string' ? { message: t } : t;
  const item: Item = { id: `toast-${++ids}`, message: o.message, action: o.action, tone: o.tone ?? 'done', ms: o.ms, page: pageOf(parseHash(location.hash)) };
  set(room([...items, item]));
  return item.id;
}

// dismissToast takes away the toast toast() gave this id for. One that is gone already changes nothing.
export function dismissToast(id: string): void {
  if (items.some((t) => t.id === id)) set(items.filter((t) => t.id !== id));
}

// useToast is toast for a component that would rather take it from a hook.
export function useToast(): typeof toast {
  return toast;
}

// Toast is one drawn toast: a status (an alert when something failed) with its message, its action and
// Dismiss. The action runs, then the toast goes. Escape with the focus in it dismisses it, and the key
// stops there, so a panel beside it stays open.
export function Toast({ message, action, tone = 'done', onDismiss, className, onKeyDown, ...rest }: {
  message: ReactNode;
  action?: Action;
  tone?: Tone;
  onDismiss(): void;
} & Omit<HTMLAttributes<HTMLDivElement>, 'role'>): ReactElement {
  const fail = tone === 'fail';
  return (
    <div {...rest} className={['toast', fail && 'err', className].filter(Boolean).join(' ')} role={fail ? 'alert' : 'status'}
      onKeyDown={(e) => {
        onKeyDown?.(e);
        if (e.key !== 'Escape' || e.defaultPrevented) return;
        e.preventDefault();
        e.stopPropagation();
        onDismiss();
      }}>
      <Icon name={fail ? WARN : 'check'} />
      <span className="toast-m">{message}</span>
      {action && (
        <Button size="sm" onClick={() => {
          action.run();
          onDismiss();
        }}>{action.label}</Button>
      )}
      <IconButton icon="x" label="Dismiss" onClick={onDismiss} />
    </div>
  );
}

// Timed is a toast of the host with its clock, which stops while the pointer is on it or the focus is in it
// and starts again from the full time when both have left. onLeave hears its action or its Dismiss.
function Timed({ t, onLeave }: { t: Item; onLeave(): void }) {
  const [over, setOver] = useState(false);
  const [within, setWithin] = useState(false);
  const held = over || within;
  const ms = stays(t) ? undefined : Math.min(t.ms ?? MS, CLOCK);
  useEffect(() => {
    const timer = ms === undefined || held ? undefined : setTimeout(() => dismissToast(t.id), ms);
    return () => clearTimeout(timer);
  }, [t.id, ms, held]);
  return (
    <Toast message={t.message} action={t.action} tone={t.tone} onDismiss={onLeave}
      onMouseEnter={() => setOver(true)} onMouseLeave={() => setOver(false)} onFocus={() => setWithin(true)} onBlur={() => setWithin(false)} />
  );
}

// giveBack returns the focus to what had it before it came into a toast, or lets go of it when that is gone.
function giveBack(before: { current: HTMLElement | null }): void {
  const to = before.current;
  before.current = null;
  if (to?.isConnected) to.focus();
  else if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
}

// ToastHost draws the toasts. It is mounted once, in app.tsx. It holds no role of its own: each toast is
// the status or the alert. data-stays-live tells a modal panel to leave it usable: a toast shown over an
// open drawer can be read and pressed.
// The host is last in the page, far from the Tab key, so F6 (and Shift+F6) takes the focus to the first
// control of the newest toast from anywhere, and back to where it was. The focus also goes back there when
// a toast it is in is dismissed or its action has run.
export function ToastHost(): ReactElement {
  const list = useSyncExternalStore(subscribe, () => items);
  const page = pageOf(useRoute());
  const host = useRef<HTMLDivElement>(null);
  // What had the focus before it came into a toast.
  const before = useRef<HTMLElement | null>(null);
  // A toast that waits for the person goes when the app leaves the page it was shown on.
  useEffect(() => {
    if (items.some((t) => waits(t) && t.page !== page)) set(items.filter((t) => !waits(t) || t.page === page));
  }, [page]);
  // The toasts go with the host.
  useEffect(() => () => {
    if (items.length) set([]);
  }, []);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const el = host.current;
      if (e.key !== 'F6' || e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || !el) return;
      if (el.contains(document.activeElement)) {
        e.preventDefault();
        giveBack(before);
        return;
      }
      // A dialog's scrim lies over the toasts, so the focus stays with the dialog.
      const first = document.querySelector('.dlg-scrim') ? null : el.querySelector<HTMLElement>('.toast:last-child button');
      if (!first) return;
      e.preventDefault();
      first.focus();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, []);
  // leave dismisses a toast for its action or its Dismiss. The focus goes back unless the action moved it.
  const leave = (id: string) => {
    const inside = host.current?.contains(document.activeElement);
    dismissToast(id);
    if (inside) giveBack(before);
  };
  return (
    <div className="toasts" data-stays-live="" ref={host} onFocus={(e) => {
      if (!e.currentTarget.contains(e.relatedTarget)) before.current = e.relatedTarget instanceof HTMLElement ? e.relatedTarget : null;
    }}>
      {list.map((t) => <Timed key={t.id} t={t} onLeave={() => leave(t.id)} />)}
    </div>
  );
}
