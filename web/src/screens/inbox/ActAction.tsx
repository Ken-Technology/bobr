// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The inbox's server actions: apply a price, follow it, add a model, apply limits, undo. Each asks first in
// one sentence, with an optional note, then sends POST /admin/v1/inbox/act and offers an undo. This file
// takes only types from ./actions, which imports it: a value import would make the two a load cycle. It takes
// replaceHref from ./links, which imports neither.
import { useState } from 'react';
import { api, ApiError } from '../../api/client';
import { count } from '../../lib/format';
import { headerProblem } from '../../lib/objects';
import { ConfirmDialog } from '../../ui/form';
import { Button } from '../../ui/kit';
import { useBehalf } from '../../ui/ObjectEditor';
import { type Price, priceText } from '../registry/price';
import type { ActionButton, ActionProps } from './actions';
import { replaceHref } from './links';
import { andList, type InboxItem } from './types';

export type ActName = 'apply_price' | 'follow_price' | 'add_model' | 'apply_limits' | 'undo';

// actOn is POST /admin/v1/inbox/act; a note goes as X-Bobr-Reason, and none is sent when it is empty. onBehalfOf is
// the person or issue a change key acts for.
export function actOn(id: string, action: ActName, note?: string, onBehalfOf?: string): Promise<{ item: InboxItem }> {
  return api.send<{ item: InboxItem }>('POST', '/admin/v1/inbox/act', { id, action }, { reason: note || undefined, onBehalfOf });
}

const UNDO = 'bobr puts back what this change replaced, as one change in history. This item will not open again. If something changed the same object since, bobr changes nothing and says what changed.';
const UNDONE = 'Undid the change. bobr put back what it replaced.';

const price = (p?: Price) => (p ? priceText([p]) : 'no price');
const modelOf = (it: InboxItem) => it.model ?? it.subject.name;
const addedOf = (it: InboxItem) => it.vendor_model ?? it.subject.name;

// A limit or feature change: "max output 32,000 -> 64,000 tokens", "tools off -> on".
const tokens = (v: string) => (v === '' ? 'none' : Number.isFinite(Number(v)) ? count(Number(v)) : v);
const onOff = (v: string) => (v === 'true' ? 'on' : v === 'false' ? 'off' : v);
const FIELDS: Record<string, { words: string; value(v: string): string; unit?: string }> = {
  max_output_tokens: { words: 'max output', value: tokens, unit: ' tokens' },
  context_window: { words: 'context window', value: tokens, unit: ' tokens' },
  tools: { words: 'tools', value: onOff },
  json_schema: { words: 'JSON schema', value: onOff },
};
function limitText(c: NonNullable<InboxItem['changes']>[number]): string {
  const f = FIELDS[c.field] ?? { words: c.field, value: (v: string) => v };
  return `${f.words} ${f.value(c.before)} -> ${f.value(c.after)}${f.unit ?? ''}`;
}

// A sentence is words, names among them, and a vendor's own id for a model: the id alone is in the code font, as in
// the item's sentence (Sentence.tsx).
type Part = string | { id: string };

function parts(it: InboxItem, action: ActName): Part[] {
  const model = modelOf(it);
  const vendor = it.vendor ?? 'its vendor';
  const bills: Part[] = ['Calls to ', model, ' at ', vendor, ` bill ${price(it.price_after)} from now on, in place of ${price(it.price_before)}`];
  switch (action) {
    case 'apply_price':
      return [...bills, it.set_by_hand ? '. The price stays yours: the catalog does not change it later.' : '. Later changes follow your rule for price changes.'];
    case 'follow_price':
      return [...bills, ', and the catalog keeps the price current from then on, as your rule for price changes says.'];
    case 'add_model': {
      const added: Part = it.vendor_model ? { id: it.vendor_model } : addedOf(it);
      return [
        'bobr adds ', added,
        ...(it.kind === 'new_version'
          ? [' as a model, a copy of ', model, ' that sends ', added, ' to ', vendor, '. Nothing switches to it.']
          : [' as a model, routed to ', vendor, '. Nothing uses it yet.']),
        it.price_confirmed !== false ? '' : it.kind === 'new_version'
          ? ' Its price is copied until a catalog lists one: price not confirmed.'
          : ' No catalog lists a price for it yet, so its calls are recorded at no cost until one does.',
      ];
    }
    case 'apply_limits': {
      const changes = it.changes ?? [];
      return [model, changes.length ? ` gets ${andList(changes.map(limitText))}.` : ' gets its new limits.'];
    }
    case 'undo':
      return [UNDO];
  }
}

// actSentence is the dialog's sentence as plain text.
export function actSentence(it: InboxItem, action: ActName): string {
  return parts(it, action).map((p) => (typeof p === 'string' ? p : p.id)).join('');
}

// ActText is the dialog's sentence, a vendor's id in the code font.
export function ActText({ item, action }: { item: InboxItem; action: ActName }) {
  return <>{parts(item, action).map((p, i) => (typeof p === 'string' ? p : <span key={i} className="mono">{p.id}</span>))}</>;
}

// label is the button's words, and its dialog's confirm: Add model only beside Review switch.
function label(it: InboxItem, action: ActName): string {
  switch (action) {
    case 'apply_price': return 'Use this price';
    case 'follow_price': return 'Always follow';
    case 'add_model': return it.actions.includes('review_switch') ? 'Add model only' : 'Add model';
    case 'apply_limits': return 'Apply limits';
    case 'undo': return 'Undo';
  }
}

function title(it: InboxItem, action: ActName): string {
  switch (action) {
    case 'apply_price': return `Use this price for ${modelOf(it)}`;
    case 'follow_price': return `Always follow the price of ${modelOf(it)}`;
    case 'add_model': return `Add ${addedOf(it)}`;
    case 'apply_limits': return `Apply limits to ${modelOf(it)}`;
    case 'undo': return `Undo: ${it.title.replace(/\.$/, '')}`;
  }
}

// doneText is the toast once the action applied, a sentence that starts with its verb as every toast does; after is
// the item as the server answered it.
function doneText(it: InboxItem, after: InboxItem, action: ActName): string {
  switch (action) {
    case 'apply_price': return `Applied the new price to ${modelOf(it)}.`;
    case 'follow_price': return `Set ${modelOf(it)} to follow the price at ${it.vendor ?? 'its vendor'}.`;
    case 'add_model': return `Added ${after.new_model ?? addedOf(it)}. Nothing uses it yet.`;
    case 'apply_limits': return `Applied the new limits to ${modelOf(it)}.`;
    case 'undo': return UNDONE;
  }
}

// Act is one action's button and, once clicked, its dialog. A refusal shows in the dialog, which stays open.
function Act({ action, item, canChange, notify, done, outline }: ActionProps & { action: ActName }) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const behalf = useBehalf();
  if (!canChange) return null;
  const words = label(item, action);
  const close = () => {
    setOpen(false);
    setError(undefined);
  };
  const confirm = async (note: string) => {
    const bad = note ? headerProblem(note) : undefined;
    if (bad) {
      setError(bad);
      return;
    }
    if (!behalf.check()) return;
    setBusy(true);
    setError(undefined);
    let after: InboxItem;
    // The undo on the status line acts for the same person or issue.
    const onBehalfOf = behalf.value;
    try {
      ({ item: after } = await actOn(item.id, action, note, onBehalfOf));
    } catch (e) {
      if (!behalf.failed(e)) setError(e instanceof ApiError ? e.message : 'Something went wrong. Nothing changed.');
      return;
    } finally {
      setBusy(false);
    }
    close();
    // The server lists undo on an applied item that has changes to put back; an undone item lists nothing. After
    // Add model only, the line leads on to Replace with the old model and the one just added.
    const next = action === 'add_model' && after.actions.includes('review_switch')
      ? { href: replaceHref(after), label: 'Review switch' } : undefined;
    notify(doneText(item, after, action), after.actions.includes('undo') ? async () => {
      await actOn(item.id, 'undo', undefined, onBehalfOf);
      notify(UNDONE);
    } : undefined, next);
    done();
  };
  // Opening clears the error of a request the dialog was closed during: it answered a question no longer asked.
  const show = () => {
    setError(undefined);
    setOpen(true);
  };
  const variant = action === 'undo' ? 'ghost' : item.actions[0] === action && !outline ? 'primary' : 'outline';
  return (
    <>
      <Button size="sm" variant={variant} onClick={show}>{words}</Button>
      {open && (
        <ConfirmDialog title={title(item, action)} confirmLabel={words} note busy={busy} error={error} below={behalf.field}
          onConfirm={(note) => void confirm(note)} onClose={close}>
          <ActText item={item} action={action} />
        </ConfirmDialog>
      )}
    </>
  );
}

// ActButton is the button for one action. ACTIONS calls it once per action at load, so each keeps one
// component and React keeps its state between renders.
export function ActButton(action: ActName): ActionButton {
  return function ActRow(p: ActionProps) {
    return <Act action={action} {...p} />;
  };
}
