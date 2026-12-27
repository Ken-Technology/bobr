// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Toast is the confirmation after a create, a save or a delete: a dark line at the bottom right that says
// what happened, with Undo where bobr has one. toast() shows one from anywhere, in or out of a component;
// ToastHost, mounted once in app.tsx, draws them. A plain toast leaves after 4 seconds. One with an action,
// or one that says something failed, waits for the person: it stays until it is dismissed or the page
// changes.
import { type HTMLAttributes, type ReactElement, type ReactNode, useEffect, useState, useSyncExternalStore } from 'react';
import { parseHash, type Route, useRoute } from '../shell/route';
import { ICONS } from './icons';
import { Button, Icon, IconButton, type IconName } from './kit';
import '../styles/toast.css';

type Tone = 'done' | 'fail';
interface Action { label: string; run(): void }
export type ToastInput = string | { message: ReactNode; action?: Action; tone?: Tone; ms?: number };
interface Item { id: number; message: ReactNode; action?: Action; tone: Tone; ms?: number; page: string }

// How long a plain toast shows, and how many show at once.
const MS = 4000;
const SHOWN = 3;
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
const dismiss = (id: number) => set(items.filter((t) => t.id !== id));

// pageOf is the page of an address: its path without the query, so a filter, a sort or an open peek is the
// same page.
const pageOf = (r: Route) => [r.path, ...r.rest].join('/');
// waits says a toast waits for the person: it has an action or says something failed, and no time of its own.
const waits = (t: Item) => t.ms === undefined && (t.action !== undefined || t.tone === 'fail');

// toast shows a toast. It belongs to the page the address names now, so code that creates a thing and
// opens its page changes the address first and calls toast after.
export function toast(t: ToastInput): void {
  const o: Exclude<ToastInput, string> = typeof t === 'string' ? { message: t } : t;
  const item: Item = { id: ++ids, message: o.message, action: o.action, tone: o.tone ?? 'done', ms: o.ms, page: pageOf(parseHash(location.hash)) };
  set([...items, item].slice(-SHOWN));
}

// useToast is toast for a component that would rather take it from a hook.
export function useToast(): typeof toast {
  return toast;
}

// Toast is one drawn toast: a status (an alert when something failed) with its message, its action and
// Dismiss. The action runs, then the toast goes.
export function Toast({ message, action, tone = 'done', onDismiss, className, ...rest }: {
  message: ReactNode;
  action?: Action;
  tone?: Tone;
  onDismiss(): void;
} & Omit<HTMLAttributes<HTMLDivElement>, 'role'>): ReactElement {
  const fail = tone === 'fail';
  return (
    <div {...rest} className={['toast', fail && 'err', className].filter(Boolean).join(' ')} role={fail ? 'alert' : 'status'}>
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
// and starts again from the full time when both have left.
function Timed({ t }: { t: Item }) {
  const [over, setOver] = useState(false);
  const [within, setWithin] = useState(false);
  const held = over || within;
  const ms = waits(t) ? undefined : t.ms ?? MS;
  useEffect(() => {
    const timer = ms === undefined || held ? undefined : setTimeout(() => dismiss(t.id), ms);
    return () => clearTimeout(timer);
  }, [t.id, ms, held]);
  return (
    <Toast message={t.message} action={t.action} tone={t.tone} onDismiss={() => dismiss(t.id)}
      onMouseEnter={() => setOver(true)} onMouseLeave={() => setOver(false)} onFocus={() => setWithin(true)} onBlur={() => setWithin(false)} />
  );
}

// ToastHost draws the toasts. It is mounted once, in app.tsx. It holds no role of its own: each toast is
// the status or the alert.
export function ToastHost(): ReactElement {
  const list = useSyncExternalStore(subscribe, () => items);
  const page = pageOf(useRoute());
  // A toast that waits for the person goes when the app leaves the page it was shown on.
  useEffect(() => {
    if (items.some((t) => waits(t) && t.page !== page)) set(items.filter((t) => !waits(t) || t.page === page));
  }, [page]);
  // The toasts go with the host.
  useEffect(() => () => {
    if (items.length) set([]);
  }, []);
  return (
    <div className="toasts">
      {list.map((t) => <Timed key={t.id} t={t} />)}
    </div>
  );
}
