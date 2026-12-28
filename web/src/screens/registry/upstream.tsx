// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Each model's upstream state (up to date, newer version, price changed, retiring) from
// GET /admin/v1/upstream/models, read once per page for the list and the model page.
import { type ReactElement, useMemo } from 'react';
import type { components } from '../../api/schema';
import { dateShort } from '../../lib/format';
import { useSharedGet } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { ChangeLine } from '../../ui/ChangeLine';
import type { EntityKind } from '../../ui/EntityLink';
import { Icon } from '../../ui/kit';
import { StatusMark } from '../../ui/StatusIcon';
import { localNoon } from '../catalog/catalog';
import { INBOX } from '../inbox/count';
import { inboxHref } from '../inbox/links';
import type { InboxList } from '../inbox/types';
import { replaceHref } from '../replace/replace';

export type ModelState = components['schemas']['ModelUpstreamState'];
export const UPSTREAM_MODELS = '/admin/v1/upstream/models';

// useUpstreamStates is each model's state by name; undefined while it loads or when the route fails.
export function useUpstreamStates(): Map<string, ModelState> | undefined {
  const { data } = useSharedGet<components['schemas']['ModelUpstreamStateList']>(UPSTREAM_MODELS);
  return useMemo(() => data && new Map(data.models.map((m) => [m.model, m])), [data]);
}

// retired: the retire date, a UTC day, has passed. The server lists those as retiring too.
const retired = (s: ModelState, now: Date) => s.retires_at < now.toISOString().slice(0, 10);

export function stateText(s: ModelState, now = new Date()): string {
  switch (s.state) {
    case 'newer_version': return 'Newer version';
    case 'price_changed': return 'Price changed';
    case 'retiring':
      if (!s.retires_at) return 'Retiring';
      return `${retired(s, now) ? 'Retired' : 'Retiring'} ${dateShort(localNoon(s.retires_at))}`;
    default: return 'Up to date';
  }
}

export function stateTitle(s: ModelState, now = new Date()): string {
  switch (s.state) {
    case 'newer_version':
      if (!s.newer) return 'A newer version is out';
      return s.new_model ? `A newer version is out: ${s.newer}, added as ${s.new_model}. Operations still use this model.`
        : `A newer version is out: ${s.newer}`;
    case 'price_changed': return 'A vendor changed the price of this model';
    case 'retiring':
      if (!s.retires_at) return 'Retiring';
      return retired(s, now) ? `Retired on ${s.retires_at}` : `Retires on ${s.retires_at}`;
    default: return 'Nothing new upstream';
  }
}

// needsLook: a state other than up to date, which the list says in plain words and the page links to the inbox.
export const needsLook = (s: ModelState | undefined): s is ModelState => !!s && s.state !== 'up_to_date';

// UpstreamStatus is a model's upstream state as the app's one status mark (ui/StatusIcon.tsx), for its row on the
// Models list and, with word, beside its page's title. The tone is statusOf's reading of the state as the API sends
// it (ui/status.ts): this file keeps no tone of its own. Its name is the state in words; its tooltip says more. A
// model the upstream pass has no state for is the empty ring.
export function UpstreamStatus({ s, word }: { s?: ModelState; word?: boolean }): ReactElement {
  if (!s) return <StatusMark value={undefined} label="Not checked upstream" word={word} />;
  return <StatusMark value={s.state} label={stateText(s)} title={stateTitle(s)} word={word} />;
}

// UpstreamState is a model's upstream state in words, in the Upstream column of the Models list: plain for a state
// that needs a look, faint for up to date. The row's mark carries the tone; the tooltip says more.
export function UpstreamState({ s }: { s: ModelState }): ReactElement {
  return <span className={needsLook(s) ? undefined : 'faint'} title={stateTitle(s)}>{stateText(s)}</span>;
}

// UpstreamHeader is the model page's state beside its title: the mark with its word, once the states are read. A
// model the pass has no state for, and a read that failed, draw nothing.
export function UpstreamHeader({ name }: { name: string }): ReactElement | null {
  const s = useUpstreamStates()?.get(name);
  return s ? <UpstreamStatus s={s} word /> : null;
}

// INBOX_KIND is the inbox kind behind each state that needs a look.
const INBOX_KIND: Record<string, string> = { newer_version: 'new_version', price_changed: 'price_change', retiring: 'retiring' };

// switchHref is Replace from this model to its newer version: the model that sends it already, else the vendor's id,
// which Replace adds as a model when you apply.
const switchHref = (name: string, s: ModelState) =>
  (s.new_model ? replaceHref({ from: [name], to: s.new_model }) : replaceHref({ from: [name], vendor: s.vendor, vendorModel: s.newer }));

// noticeText is the model page's sentence for a state that needs a look, with names in backticks. priceVendor is
// the vendor behind a price change, when the page knows it: the sentence then starts with its name.
function noticeText(name: string, s: ModelState, now = new Date(), priceVendor?: string): string {
  const m = `\`${name}\``;
  switch (s.state) {
    case 'newer_version':
      if (s.new_model) return `A newer version of ${m} is out, added as model \`${s.new_model}\`.`;
      return s.newer ? `A newer version of ${m} is out: \`${s.newer}\` at \`${s.vendor}\`.` : `A newer version of ${m} is out.`;
    case 'price_changed': return `${priceVendor ? `\`${priceVendor}\`` : 'A vendor'} changed the price of ${m}.`;
    default:
      if (!s.retires_at) return `${m} is retiring.`;
      return `${m} ${retired(s, now) ? 'retired' : 'retires'} on ${dateShort(localNoon(s.retires_at))}.`;
  }
}

// WAITING is the inbox's open price changes, as the vendor page's Prices card reads them (VendorPriceRule.tsx).
const WAITING = { kind: 'price_change', limit: 200 };

// usePriceVendor is the vendor that changed a model's price: the state names only the open inbox item behind it
// (item_id), and that item names its vendor. Nothing is asked for a model in another state, and a list that is
// still read, that failed, or that no longer holds the item gives no name: the line then says "A vendor".
function usePriceVendor(s: ModelState | undefined): string | undefined {
  const ask = s?.state === 'price_changed' && s.item_id !== '';
  const inbox = useApi<InboxList>(ask ? INBOX : null, WAITING);
  return (ask && inbox.data?.items.find((it) => it.id === s.item_id)?.vendor) || undefined;
}

// MARK is a mark that ends a name's piece: the sentence's period, a comma, a colon.
const MARK = /^[.,:;]/;

// Whole draws a notice's sentence (noticeText) with each name and id one piece that goes to the next line whole
// (rg-whole, registry.css): a hyphen is a place a line may break, and a phone read "large-" over "1". The mark
// that ends a piece is in it, so no period starts a line alone. Each piece is ChangeLine's own: a name in the
// text face, linked as links says, an id in the code font.
function Whole({ text, names, links }: { text: string; names: ReadonlyMap<string, EntityKind>; links(name: string): boolean }): ReactElement {
  const parts = text.split('`');
  return (
    <>
      {parts.map((part, i) => {
        if (i % 2 === 0) return i > 0 ? part.replace(MARK, '') : part;
        return <span key={i} className="rg-whole"><ChangeLine text={`\`${part}\``} names={names} links={links} />{MARK.exec(parts[i + 1] ?? '')?.[0]}</span>;
      })}
    </>
  );
}

// UpstreamNotice is the model page's upstream state when it needs a look: one amber line above the Price card, the
// kit's warning note, a sentence that names who did what ("fake-a changed the price of large-1."), with Review
// switch on a newer version for a person who may change the registry (Replace needs it), and Open in inbox while an
// item waits, or for a retirement. Up to date draws nothing.
export function UpstreamNotice({ name }: { name: string }): ReactElement | null {
  const canChange = can(useSession(), 'change');
  const s = useUpstreamStates()?.get(name);
  const priceVendor = usePriceVendor(s);
  if (!needsLook(s)) return null;
  const review = s.state === 'newer_version' && canChange;
  const inbox = s.item_id !== '' || s.state === 'retiring';
  // The records the sentence names beside this model, each the kit's link in the face its kind has everywhere: its
  // own name is the name alone, with no page to go to from here, whatever else shares it.
  const names = new Map<string, EntityKind>([[name, 'model']]);
  for (const [n, kind] of [[s.new_model, 'model'], [s.vendor, 'vendor'], [priceVendor, 'vendor']] as const) {
    if (n && !names.has(n)) names.set(n, kind);
  }
  return (
    <p className="note warn rg-upn">
      <Icon name="warn" size={14} />
      <span>
        <Whole text={noticeText(name, s, new Date(), priceVendor)} names={names} links={(n) => n !== name} />
        {review && <a className="link rg-upn-a" href={switchHref(name, s)}>Review switch</a>}
        {inbox && <a className="link rg-upn-a" href={inboxHref({ group: 'models', kind: INBOX_KIND[s.state] })}>Open in inbox</a>}
      </span>
    </p>
  );
}
