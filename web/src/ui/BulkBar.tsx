// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The bulk bar: with rows ticked, a list shows how many and its actions above the table. An action opens
// its drawer on the rows ticked at the click. useBulk wires a list's actions to the bar, the drawer and
// the toast that says what was applied (banner, which draws nothing in the list).
//
// dock "foot" is the bar under its list in place of above it: the page draws it after the list (after the
// ListBody, as the last thing of the box that scrolls or of the page's column), and it sticks to the bottom
// there with its border on top, on one line that scrolls sideways when the actions do not fit. A toast that
// waits is lifted over it (styles/toast.css), so the two never overlap.
import { type ReactElement, type ReactNode, useState } from 'react';
import type { BulkResult } from '../lib/changeSets';
import { count } from '../lib/format';
import { Button, type IconName } from './kit';
import { dismissApplied, SetApplied } from './SetApplied';
import '../styles/bulk.css';

// A button of the bar. disabled is the reason it cannot run now: it greys the button and is its tooltip.
export interface BulkAction { key: string; label: string; icon?: IconName; danger?: boolean; disabled?: string; run(): void }

// BulkBar draws nothing with no row ticked. A danger action (Delete) comes after the others, with a red label.
export function BulkBar({ count: n, noun, actions, onClear, dock }: { count: number; noun: string; actions: BulkAction[]; onClear(): void; dock?: 'foot' }): ReactElement | null {
  if (n === 0) return null;
  const plain = actions.filter((a) => !a.danger);
  const danger = actions.filter((a) => a.danger);
  const button = (a: BulkAction) => (
    <Button key={a.key} size="sm" variant="outline" icon={a.icon} className={a.danger ? 'bulk-danger' : undefined}
      disabled={Boolean(a.disabled)} title={a.disabled || undefined} onClick={a.run}>{a.label}</Button>
  );
  return (
    <div className={dock === 'foot' ? 'bulk-bar foot' : 'bulk-bar'} role="group" aria-label={`Selected ${noun}`}>
      <span className="bulk-n">{count(n)} selected</span>
      {plain.map(button)}
      {plain.length > 0 && danger.length > 0 && <span className="bulk-div" aria-hidden="true" />}
      {danger.map(button)}
      <Button size="sm" variant="ghost" className="bulk-clear" onClick={onClear}>Clear</Button>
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

// useBulk keeps the action and the rows as they were at the click, Drawer included: a factory such as
// opsActions(r) makes new action objects on every render, and the drawer must not be remounted (and lose
// what the person typed) when the list renders again. Closing a drawer, applied or not, reads the list
// again (reload, for a list read with useApi; shared lists read themselves after a write), so the next
// drawer starts from the versions the server has. An apply also clears the ticks and says so in a toast (SetApplied),
// and an undo from that toast reads the list again too. A new action takes the last toast away as its drawer
// opens (dismissApplied): the last answer does not lie over the new drawer, and its undo is in History.
export function useBulk<T>(o: { noun: string; actions: ListAction<T>[]; picked: T[]; onClear(): void; reload?(): void; dock?: 'foot' }): { bar: ReactNode; drawer: ReactNode; banner: ReactNode } {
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
  ) : null;
  const banner = done ? <SetApplied message={done.message} result={done.result} onClose={() => setDone(undefined)} onUndone={() => o.reload?.()} /> : null;
  return { bar, drawer, banner };
}
