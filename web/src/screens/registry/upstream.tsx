// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Each model's upstream state (up to date, newer version, price changed, retiring) from
// GET /admin/v1/upstream/models, read once per page for the list and the model page.
import { type ReactElement, useMemo } from 'react';
import type { components } from '../../api/schema';
import { dateShort } from '../../lib/format';
import { useSharedGet } from '../../lib/objects';
import { can, useSession } from '../../session/session';
import { ChangeLine } from '../../ui/ChangeLine';
import { Icon } from '../../ui/kit';
import { StatusMark } from '../../ui/StatusIcon';
import { inboxHref } from '../inbox/links';
import { replaceHref } from '../replace/replace';

export type ModelState = components['schemas']['ModelUpstreamState'];
export const UPSTREAM_MODELS = '/admin/v1/upstream/models';

// useUpstreamStates is each model's state by name; undefined while it loads or when the route fails.
export function useUpstreamStates(): Map<string, ModelState> | undefined {
  const { data } = useSharedGet<components['schemas']['ModelUpstreamStateList']>(UPSTREAM_MODELS);
  return useMemo(() => data && new Map(data.models.map((m) => [m.model, m])), [data]);
}

// A date-only "2027-01-04" read as UTC midnight shows the day before west of UTC: read it at noon.
const day = (d: string) => `${d}T12:00:00Z`;

// retired: the retire date, a UTC day, has passed. The server lists those as retiring too.
const retired = (s: ModelState, now: Date) => s.retires_at < now.toISOString().slice(0, 10);

export function stateText(s: ModelState, now = new Date()): string {
  switch (s.state) {
    case 'newer_version': return 'Newer version';
    case 'price_changed': return 'Price changed';
    case 'retiring':
      if (!s.retires_at) return 'Retiring';
      return `${retired(s, now) ? 'Retired' : 'Retiring'} ${dateShort(day(s.retires_at))}`;
    default: return 'Up to date';
  }
}

export function stateTitle(s: ModelState, now = new Date()): string {
  switch (s.state) {
    case 'newer_version':
      if (!s.newer) return 'A newer version is out';
      return s.new_model ? `A newer version is out: ${s.newer}, added as ${s.new_model}. Operations still use this model.`
        : `A newer version is out: ${s.newer}`;
    case 'price_changed': return 'A vendor changed the price calls to this model bill';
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

// noticeText is the model page's sentence for a state that needs a look, with names in backticks.
function noticeText(name: string, s: ModelState, now = new Date()): string {
  const m = `\`${name}\``;
  switch (s.state) {
    case 'newer_version':
      if (s.new_model) return `A newer version of ${m} is out, added as model \`${s.new_model}\`.`;
      return s.newer ? `A newer version of ${m} is out: \`${s.newer}\` at \`${s.vendor}\`.` : `A newer version of ${m} is out.`;
    case 'price_changed': return `A vendor changed the price calls to ${m} bill.`;
    default:
      if (!s.retires_at) return `${m} is retiring.`;
      return `${m} ${retired(s, now) ? 'retired' : 'retires'} on ${dateShort(day(s.retires_at))}.`;
  }
}

// UpstreamNotice is the model page's upstream state when it needs a look: one amber line above the Price card, in the
// box an unmet privacy check uses, with Review switch on a newer version for a person who may change the registry
// (Replace needs it), and Open in inbox while an item waits, or for a retirement. Up to date draws nothing.
export function UpstreamNotice({ name }: { name: string }): ReactElement | null {
  const canChange = can(useSession(), 'change');
  const s = useUpstreamStates()?.get(name);
  if (!needsLook(s)) return null;
  const review = s.state === 'newer_version' && canChange;
  const inbox = s.item_id !== '' || s.state === 'retiring';
  return (
    <div className="rg-unmet rg-upn">
      <Icon name="info" size={16} />
      <p className="rg-unmet-h">
        <ChangeLine text={noticeText(name, s)} />
        {review && <a className="qlink rg-upn-a" href={switchHref(name, s)}>Review switch</a>}
        {inbox && <a className="qlink rg-upn-a" href={inboxHref({ group: 'models', kind: INBOX_KIND[s.state] })}>Open in inbox</a>}
      </p>
    </div>
  );
}
