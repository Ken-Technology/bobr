// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Toast is the confirmation after a create, a save or a delete: a dark line at the bottom right that says what
// happened, with Undo where bobr has one. toast() shows one from anywhere, in or out of a component; ToastHost,
// mounted once in app.tsx, draws them. A plain toast leaves after 4 seconds. One with an action or a link, one that
// says something failed, or one its caller marks wait (a line the person must read, such as a new name)
// waits for the person: it stays until it is dismissed or the person leaves the screen. None outlives the
// session it was shown in: when the person signs out or the session ends, the toasts go.
//
// How a toast is worded. It is one full sentence that starts with the verb, in the past, and ends in a
// period. It names its object when there is one, by kind and name:
//   "Saved the view failed-traces."  "Deleted the view failed-traces."  "Copied the project name."
//   "Moved 5 operations to small-1."  "Undid 2 changes."
// Never the noun first ("View saved"), never without the period. A toast that says something failed is a
// full sentence too, and says what did not happen: "The key was not revoked: the server answered 409."
// Toast.wording.test.ts reads every toast('...') in the app and fails on one with no period.
import { type CSSProperties, type HTMLAttributes, type ReactElement, type ReactNode, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react';
import { useOptionalSession } from '../session/session';
import { parseHash, type Route, useRoute } from '../shell/route';
import { ICONS } from './icons';
import { Button, Icon, IconButton, type IconName } from './kit';
import '../styles/toast.css';

type Tone = 'done' | 'fail';
// The button of a toast. run is what a press does. opens is what a press opens, a dialog as a rule: the
// host draws it, so it opens in place whether the component that showed the toast is still there or not,
// until it calls close or the person leaves the screen.
interface Action { label: string; run(): void; opens?(close: () => void): ReactNode }
// The link of a toast: where its sentence leads on ("Review switch"), drawn after the sentence and before the
// button, so a screen writes no link of its own into the message.
interface Link { label: string; href: string }
export type ToastInput = string | { message: ReactNode; action?: Action; link?: Link; tone?: Tone; ms?: number; wait?: boolean; leaves?(to: Route): boolean };
interface Item { id: string; message: ReactNode; action?: Action; link?: Link; tone: Tone; ms?: number; wait?: boolean; leaves?(to: Route): boolean; page: string }

// How long a plain toast shows, how many plain ones show at once, and how many toasts in all.
const MS = 4000;
const PLAIN = 3;
const SHOWN = 5;
// The longest time a browser's clock holds: a longer one would ring at once.
const CLOCK = 2 ** 31 - 1;
// The icon of a toast that says something failed. `warn` is not one of the icons yet; until it is, the
// info mark stands in.
const WARN = ('warn' in ICONS ? 'warn' : 'info') as IconName;

const NO_TOASTS: Item[] = [];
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

// pageOf is the screen of an address: its first part. A filter, a sort, an open peek and a row opened on
// the screen (#/alerts/old-check from #/alerts) are the same screen, so Undo is still there when the row
// closes; another screen is not.
const pageOf = (r: Route) => r.path;
// waits says a toast waits for the person: it has an action or a link, says something failed or was marked
// wait, and has no time of its own. It goes with the screen it was shown on.
const waits = (t: Item) => t.ms === undefined && (t.action !== undefined || t.link !== undefined || t.tone === 'fail' || t.wait === true);
// stays says a toast has no clock: it waits for the person, or its caller gave it Infinity and takes it away.
const stays = (t: Item) => t.ms === Infinity || waits(t);

// room makes room after a toast was added, the last of list. A toast that stays is never pushed out by a
// plain one: at most three plain ones show, beside the ones that stay, and five in all. Past five the oldest
// plain one goes; the oldest that stays goes only for a newer one that stays. The toast just added always
// shows: with five that stay on screen a plain one is a sixth for its four seconds.
function room(list: Item[]): Item[] {
  const out = [...list];
  const newest = out[out.length - 1];
  const drop = (staying: boolean) => {
    const i = out.findIndex((t) => t !== newest && stays(t) === staying);
    if (i >= 0) out.splice(i, 1);
    return i >= 0;
  };
  while (out.filter((t) => !stays(t)).length > PLAIN) drop(false);
  while (out.length > SHOWN) if (!drop(false) && !(stays(newest) && drop(true))) break;
  return out;
}

// toast shows a toast and answers with its id, for dismissToast. It belongs to the page the address names
// now, so code that creates a thing and opens its page changes the address first and calls toast after.
// ms is how long it shows; Infinity keeps it until it is dismissed, on whichever page. A time that is no
// time (NaN, zero, less) counts as none given. wait keeps a toast with no action until it is dismissed or
// the screen is left: for a line the person must read. leaves is asked at each new address and takes the
// toast away when it answers true: a line about one object goes when its page is left, though the list it
// came from is the same screen.
export function toast(t: ToastInput): string {
  const o: Exclude<ToastInput, string> = typeof t === 'string' ? { message: t } : t;
  const ms = o.ms !== undefined && o.ms > 0 ? o.ms : undefined;
  const item: Item = { id: `toast-${++ids}`, message: o.message, action: o.action, link: o.link, tone: o.tone ?? 'done', ms, wait: o.wait, leaves: o.leaves, page: pageOf(parseHash(location.hash)) };
  set(room([...items, item]));
  return item.id;
}

// dismissToast takes away the toast toast() gave this id for. One that is gone already changes nothing.
export function dismissToast(id: string): void {
  if (items.some((t) => t.id === id)) set(items.filter((t) => t.id !== id));
}

// toastShown says whether the toast toast() gave this id for is still on screen.
export function toastShown(id: string): boolean {
  return items.some((t) => t.id === id);
}

// useToast is toast for a component that would rather take it from a hook.
export function useToast(): typeof toast {
  return toast;
}

// Toast is one drawn toast: a status (an alert when something failed) with its message, its action and
// Dismiss. The action runs, then the toast goes. Escape with the focus in it dismisses it, and the key
// stops there, so a panel beside it stays open. A letter typed with the focus in it stops there too: it is
// not a shortcut of the page under it (J on Undo moves no peek). A key with Ctrl, Cmd or Alt goes on.
export function Toast({ message, action, link, tone = 'done', onDismiss, className, onKeyDown, ...rest }: {
  message: ReactNode;
  action?: Action;
  link?: Link;
  tone?: Tone;
  onDismiss(): void;
} & Omit<HTMLAttributes<HTMLDivElement>, 'role'>): ReactElement {
  const fail = tone === 'fail';
  return (
    <div {...rest} className={['toast', fail && 'err', className].filter(Boolean).join(' ')} role={fail ? 'alert' : 'status'}
      onKeyDown={(e) => {
        onKeyDown?.(e);
        if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) e.stopPropagation();
        if (e.key !== 'Escape' || e.defaultPrevented) return;
        e.preventDefault();
        e.stopPropagation();
        onDismiss();
      }}>
      <Icon name={fail ? WARN : 'check'} />
      <span className="toast-m">{message}</span>
      {link && <a className="toast-l" href={link.href}>{link.label}</a>}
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
// and starts again from the full time when both have left. onLeave hears its action or its Dismiss, and
// onOpen a press of an action that opens something.
function Timed({ t, onLeave, onOpen }: { t: Item; onLeave(): void; onOpen(): void }) {
  const [over, setOver] = useState(false);
  const [within, setWithin] = useState(false);
  const held = over || within;
  const ms = stays(t) ? undefined : Math.min(t.ms ?? MS, CLOCK);
  useEffect(() => {
    const timer = ms === undefined || held ? undefined : setTimeout(() => dismissToast(t.id), ms);
    return () => clearTimeout(timer);
  }, [t.id, ms, held]);
  const action = t.action && {
    label: t.action.label,
    run: () => {
      t.action?.run();
      if (t.action?.opens) onOpen();
    },
  };
  return (
    <Toast message={t.message} action={action} link={t.link} tone={t.tone} onDismiss={onLeave}
      onMouseEnter={() => setOver(true)} onMouseLeave={() => setOver(false)} onFocus={() => setWithin(true)} onBlur={() => setWithin(false)} />
  );
}

// Opened is what a toast's action opened. It is a component of its own so that what it draws keeps its
// state while the host draws again.
function Opened({ draw, close }: { draw(close: () => void): ReactNode; close(): void }): ReactNode {
  return draw(close);
}

// landFocus puts a focus that fell to the body back where a person can go on from. With a sheet or a drawer
// open (a modal panel: the page behind it is inert and takes no focus) that is the title of the one on top.
// Else it is the first row of the page's table that takes the focus, else the page's main heading. It moves
// nothing when something has the focus. The toasts call it, and BulkDrawer after it closes: what a person
// pressed is often gone by then (a toast, a bulk bar's button).
export function landFocus(): void {
  if (document.activeElement && document.activeElement !== document.body) return;
  const live = (el: Element) => !el.closest('[inert], [hidden]');
  const panels = [...document.querySelectorAll<HTMLElement>('.panel.modal[role="dialog"]')].filter(live);
  const page: ParentNode = document.querySelector('main') ?? document;
  const to = panels.length
    ? panels[panels.length - 1].querySelector<HTMLElement>('.ph-t')
    : [...page.querySelectorAll<HTMLElement>('tbody tr[tabindex="0"]')].find(live) ?? page.querySelector<HTMLElement>('h1');
  if (!to) return;
  if (!to.hasAttribute('tabindex')) to.tabIndex = -1;
  to.focus({ preventScroll: true });
}

// giveBack returns the focus to what had it before it came into a toast. When that is gone, takes no focus
// now (the page under a sheet opened since) or was nothing (the key took the focus from the body), the
// focus goes to the page or the open sheet (landFocus), never to the body.
function giveBack(before: { current: HTMLElement | null }): void {
  const to = before.current;
  before.current = null;
  if (to?.isConnected) to.focus();
  if (to && document.activeElement === to) return;
  if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
  landFocus();
}

// The gap between the toasts and what they sit over in a sheet.
const OVER_SHEET = 12;

// sheetBody is the scrolling body of the topmost open sheet.
function sheetBody(): HTMLElement | null {
  const sheets = document.querySelectorAll<HTMLElement>('.panel.sht[role="dialog"]');
  return sheets[sheets.length - 1]?.querySelector<HTMLElement>('.sht-body') ?? null;
}

// sheetLift is how far over the bottom of the window the toasts sit while a sheet is open: over everything
// the sheet holds under its scrolling body (its footer, with the line that says what is wrong and its
// buttons), so a toast that waits never covers them. With no footer that is the sheet's own bottom.
// undefined with no sheet open: the stylesheet places the toasts.
function sheetLift(body: HTMLElement | null): number | undefined {
  if (!body) return undefined;
  return Math.max(0, Math.round(window.innerHeight - body.getBoundingClientRect().bottom)) + OVER_SHEET;
}

// useSheetLift is sheetLift while toasts show. It is measured again when the page changes under them (a
// sheet opens or closes, its footer gains a line), when the sheet's body changes size with no change of the
// page (a font arrives, the footer's line wraps) and when the window changes size.
function useSheetLift(showing: boolean): number | undefined {
  const [lift, setLift] = useState<number>();
  useLayoutEffect(() => {
    if (!showing) return;
    let watched: HTMLElement | null = null;
    const sized = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(() => setLift(sheetLift(watched)));
    const measure = () => {
      const body = sheetBody();
      if (body !== watched) {
        if (watched) sized?.unobserve(watched);
        if (body) sized?.observe(body);
        watched = body;
      }
      setLift(sheetLift(body));
    };
    measure();
    const seen = new MutationObserver(measure);
    seen.observe(document.body, { childList: true, subtree: true, characterData: true });
    window.addEventListener('resize', measure);
    return () => {
      seen.disconnect();
      sized?.disconnect();
      window.removeEventListener('resize', measure);
    };
  }, [showing]);
  return showing ? lift : undefined;
}

// ToastHost draws the toasts. It is mounted once, in app.tsx. It holds no role of its own: each toast is
// the status or the alert. data-stays-live tells a modal panel to leave it usable: a toast shown over an
// open drawer can be read and pressed.
// The host is last in the page, far from the Tab key, so F6 (and Shift+F6) takes the focus to the first
// control of the newest toast from anywhere, and back to where it was. The focus also goes back there when
// a toast it is in is dismissed (its button, or Escape) or its action has run.
// The host also draws what a toast's action opens (Action.opens), beside the toasts. When that closes and
// the focus has nowhere to go back to (the toast that opened it is gone), it goes into the sheet that is
// open, else to the page's first row or its main heading, never to the body (landFocus). The same holds
// when a toast is left with nowhere to give the focus back to. While a sheet is open the toasts sit over
// its footer.
// A toast belongs to the session it was shown in. The host reads the session and, when it ends (Sign out, or
// a 401), empties the list and closes what a toast opened: an Undo holds what one person did and would run
// with the next person's credential, and a line that names an object must not stay over the sign-in screen.
// Until someone signs in again, a toast shown after that (a request that was on its way reports its failure)
// goes at once. With no session to end (the host alone, or under a provider nobody signed in to, as the kit's
// tests draw it) the toasts are left alone.
export function ToastHost(): ReactElement {
  const all = useSyncExternalStore(subscribe, () => items);
  const signedIn = useOptionalSession()?.status === 'signed-in';
  const hadSession = useRef(false);
  if (signedIn) hadSession.current = true;
  const ended = hadSession.current && !signedIn;
  // Nothing is drawn from the first draw after the end, before the list is emptied.
  const list = ended ? NO_TOASTS : all;
  const route = useRoute();
  const page = pageOf(route);
  const host = useRef<HTMLDivElement>(null);
  // What had the focus before it came into a toast.
  const before = useRef<HTMLElement | null>(null);
  // What a toast's action opened, with the screen it was opened on.
  const [opened, setOpened] = useState<{ id: string; page: string; draw(close: () => void): ReactNode }>();
  const closed = useRef(false);
  const lift = useSheetLift(list.length > 0);
  // A toast that waits for the person goes when the app leaves the screen it was shown on, and so does
  // what one opened. One that names where it leaves goes there.
  useEffect(() => {
    const gone = (t: Item) => (waits(t) && t.page !== page) || t.leaves?.(route) === true;
    if (items.some(gone)) set(items.filter((t) => !gone(t)));
    setOpened((o) => (o && o.page !== page ? undefined : o));
  }, [page, route]);
  useLayoutEffect(() => {
    if (!ended) return;
    if (items.length) set([]);
    setOpened(undefined);
  }, [ended, all]);
  // After what a toast opened has closed and given the focus back, a focus left on the body goes to the page.
  useEffect(() => {
    if (opened || !closed.current) return;
    closed.current = false;
    landFocus();
  }, [opened]);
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
  const close = () => {
    closed.current = true;
    setOpened(undefined);
  };
  const style: CSSProperties | undefined = lift === undefined ? undefined : { bottom: lift };
  return (
    <>
      <div className="toasts" data-stays-live="" ref={host} style={style} onFocus={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget)) before.current = e.relatedTarget instanceof HTMLElement ? e.relatedTarget : null;
      }}>
        {list.map((t) => (
          <Timed key={t.id} t={t} onLeave={() => leave(t.id)}
            onOpen={() => setOpened({ id: t.id, page: t.page, draw: t.action!.opens! })} />
        ))}
      </div>
      {opened && !ended && <Opened key={opened.id} draw={opened.draw} close={close} />}
    </>
  );
}
