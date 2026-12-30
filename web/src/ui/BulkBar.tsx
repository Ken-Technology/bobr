// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The bulk bar: with rows ticked, a list shows how many and its actions above the table. An action opens
// its drawer on the rows ticked at the click. useBulk wires a list's actions to the bar, the drawer and
// the toast that says what was applied (banner, which draws nothing in the list).
//
// dock "foot" is the bar under its list in place of above it: the page draws it after the list (after the
// ListBody, as the last thing of the box that scrolls or of the page's column), and it sticks to the bottom
// there with its border on top. Like the bar above a list it wraps: actions that do not fit one line take the
// next, so on a phone every action and Clear are on the screen. A toast that waits is lifted over it
// (styles/toast.css) by the height the bar says it has (--bulk-h on the page's root), so the two never overlap.
//
// An action that cannot run now is greyed, and the bar says why in words on a line of its own: a tooltip is
// not read on a phone, nor by a person who does not think to hover a grey button.
import { type ReactElement, type ReactNode, useId, useLayoutEffect, useRef, useState } from 'react';
import type { BulkResult } from '../lib/changeSets';
import { count } from '../lib/format';
import { BulkOne } from './BulkDrawer';
import { Button, type IconName } from './kit';
import { dismissApplied, SetApplied } from './SetApplied';
import '../styles/bulk.css';

// A button of the bar. disabled is the reason it cannot run now: it greys the button, is its tooltip, and is
// said in the bar as text.
export interface BulkAction { key: string; label: string; icon?: IconName; danger?: boolean; disabled?: string; run(): void }

// whysOf are the reasons the bar says, in the actions' order: one line a reason, however many actions it greys.
// A lone reason is the sentence itself; with several, each names the actions it is about ("Change role, Set
// quota: Pick only keys").
function whysOf(actions: BulkAction[]): { reason: string; text: string }[] {
  const by = new Map<string, string[]>();
  for (const a of actions) {
    if (!a.disabled) continue;
    by.set(a.disabled, [...(by.get(a.disabled) ?? []), a.label]);
  }
  return [...by].map(([reason, labels]) => ({ reason, text: by.size === 1 ? reason : `${labels.join(', ')}: ${reason}` }));
}

// BulkBar draws nothing with no row ticked. A danger action (Delete) comes after the others, past a divider, and is
// drawn as they are: red says something failed, and the confirm it opens is what carries its weight (BulkDrawer).
export function BulkBar({ count: n, noun, actions, onClear, dock }: { count: number; noun: string; actions: BulkAction[]; onClear(): void; dock?: 'foot' }): ReactElement | null {
  const id = useId();
  const bar = useRef<HTMLDivElement>(null);
  const docked = dock === 'foot' && n > 0;
  // A docked bar says how high it is, on the page's root, for the toast that is lifted over it: it is 48px on
  // one line and more when its actions wrap or it says why one is off.
  useLayoutEffect(() => {
    const el = bar.current;
    if (!docked || !el) return;
    const root = document.documentElement.style;
    const say = () => root.setProperty('--bulk-h', `${el.offsetHeight}px`);
    say();
    const watch = typeof ResizeObserver === 'function' ? new ResizeObserver(say) : undefined;
    watch?.observe(el);
    return () => {
      watch?.disconnect();
      root.removeProperty('--bulk-h');
    };
  }, [docked]);
  if (n === 0) return null;
  const plain = actions.filter((a) => !a.danger);
  const danger = actions.filter((a) => a.danger);
  const whys = whysOf([...plain, ...danger]);
  const whyId = (reason: string) => `${id}-why-${whys.findIndex((w) => w.reason === reason)}`;
  const button = (a: BulkAction) => (
    <Button key={a.key} size="sm" variant="outline" icon={a.icon}
      disabled={Boolean(a.disabled)} title={a.disabled || undefined} aria-describedby={a.disabled ? whyId(a.disabled) : undefined}
      onClick={a.run}>{a.label}</Button>
  );
  return (
    <div ref={bar} className={dock === 'foot' ? 'bulk-bar foot' : 'bulk-bar'} role="group" aria-label={`Selected ${noun}`}>
      <span className="bulk-n">{count(n)} selected</span>
      {plain.map(button)}
      {plain.length > 0 && danger.length > 0 && <span className="bulk-div" aria-hidden="true" />}
      {danger.map(button)}
      <Button size="sm" variant="ghost" className="bulk-clear" onClick={onClear}>Clear</Button>
      {whys.length > 0 && (
        <p className="bulk-why">
          {whys.map((w) => <span key={w.reason} id={whyId(w.reason)}>{w.text}</span>)}
        </p>
      )}
    </div>
  );
}

// ActionProps are what a list action's drawer gets: the rows ticked when the action was clicked, and how
// to close. onApplied takes the write's answer and the sentence the banner says ("Moved 4 operations to
// `search`.").
export interface ActionProps<T> { picked: T[]; onClose(): void; onApplied(res: BulkResult, message: string): void }

// A list's action: its button, and the drawer it opens. why greys the button with a reason, such as
// "Only keys have a role" with a person ticked.
export interface ListAction<T> {
  key: string; label: string; icon?: IconName; danger?: boolean;
  why?(picked: T[]): string | undefined;
  Drawer(p: ActionProps<T>): ReactElement | null;
}

// ownName is a row's name where the list says none: the row itself when it is text, else its name when that is.
function ownName(row: unknown): string | undefined {
  if (typeof row === 'string') return row || undefined;
  const name = typeof row === 'object' && row !== null ? (row as { name?: unknown }).name : undefined;
  return typeof name === 'string' && name ? name : undefined;
}

// useBulk keeps the action and the rows as they were at the click, Drawer included: a factory such as
// opsActions(r) makes new action objects on every render, and the drawer must not be remounted (and lose
// what the person typed) when the list renders again. Closing a drawer, applied or not, reads the list
// again (reload, for a list read with useApi; shared lists read themselves after a write), so the next
// drawer starts from the versions the server has. An apply also clears the ticks and says so in a toast (SetApplied),
// and an undo from that toast reads the list again too. A new action takes the last toast away as its drawer
// opens (dismissApplied): the last answer does not lie over the new drawer, and its undo is in History.
//
// A drawer opened on one row is titled by that row's name ("Revoke support-bot"): nameOf reads it off the row,
// and without it a row that is text is its own name and a row with a name in text has that one. A row with
// neither keeps the count the drawer was given ("Revoke · 1 key").
export function useBulk<T>(o: {
  noun: string; actions: ListAction<T>[]; picked: T[]; onClear(): void; reload?(): void; dock?: 'foot'; nameOf?(row: T): string | undefined;
}): { bar: ReactNode; drawer: ReactNode; banner: ReactNode } {
  const [open, setOpen] = useState<{ action: ListAction<T>; picked: T[] }>();
  const [done, setDone] = useState<{ message: string; result: BulkResult }>();
  const bar = (
    <BulkBar count={o.picked.length} noun={o.noun} onClear={o.onClear} dock={o.dock} actions={o.actions.map((a) => ({
      key: a.key, label: a.label, icon: a.icon, danger: a.danger, disabled: a.why?.(o.picked),
      run: () => {
        if (done) dismissApplied(done.result);
        setDone(undefined);
        setOpen({ action: a, picked: o.picked });
      },
    }))} />
  );
  const Drawer = open?.action.Drawer;
  const drawer = open && Drawer ? (
    <BulkOne.Provider value={open.picked.length === 1 ? (o.nameOf ?? ownName)(open.picked[0]) : undefined}>
      <Drawer picked={open.picked}
        onClose={() => {
          setOpen(undefined);
          o.reload?.();
        }}
        onApplied={(result, message) => {
          setOpen(undefined);
          setDone({ result, message });
          o.onClear();
          o.reload?.();
        }} />
    </BulkOne.Provider>
  ) : null;
  const banner = done ? <SetApplied message={done.message} result={done.result} onClose={() => setDone(undefined)} onUndone={() => o.reload?.()} /> : null;
  return { bar, drawer, banner };
}
