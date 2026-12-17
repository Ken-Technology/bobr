// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Each model's upstream state (up to date, newer version, price changed, retiring) from
// GET /admin/v1/upstream/models, read once per page for the list and the model page.
import { type ReactElement, useMemo } from 'react';
import type { components } from '../../api/schema';
import { dateShort } from '../../lib/format';
import { useSharedGet } from '../../lib/objects';
import { can, useSession } from '../../session/session';
import { Pill } from '../../ui/kit';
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

// Amber for what bills or breaks (a price moved, a model retiring), neutral for a newer version, which needs a look and
// changes nothing by itself. Violet is only for selection, focus and the active tab.
const TONE: Record<string, 'neutral' | 'amber'> = { newer_version: 'neutral', price_changed: 'amber', retiring: 'amber' };

// needsLook: a state other than up to date, which the list draws as a pill and the page links to the inbox.
export const needsLook = (s: ModelState | undefined): s is ModelState => !!s && s.state !== 'up_to_date';

export function UpstreamState({ s }: { s?: ModelState }): ReactElement | null {
  if (!s) return null;
  if (!needsLook(s)) return <span className="faint">{stateText(s)}</span>;
  return <Pill tone={TONE[s.state] ?? 'neutral'} title={stateTitle(s)}>{stateText(s)}</Pill>;
}

// INBOX_KIND is the inbox kind behind each state that needs a look.
const INBOX_KIND: Record<string, string> = { newer_version: 'new_version', price_changed: 'price_change', retiring: 'retiring' };

// switchHref is Replace from this model to its newer version: the model that sends it already, else the vendor's id,
// which Replace adds as a model when you apply.
const switchHref = (name: string, s: ModelState) =>
  (s.new_model ? replaceHref({ from: [name], to: s.new_model }) : replaceHref({ from: [name], vendor: s.vendor, vendorModel: s.newer }));

// UpstreamRow is the model page's Upstream property: the state; Review switch on a newer version, for a person who may
// change the registry (Replace needs it); and Open in inbox while an item waits, or for a retirement.
export function UpstreamRow({ name }: { name: string }): ReactElement | null {
  const canChange = can(useSession(), 'change');
  const s = useUpstreamStates()?.get(name);
  if (!s) return null;
  return (
    <div className="rg-upr">
      <dt>Upstream</dt>
      <dd className="rg-up">
        <UpstreamState s={s} />
        {s.state === 'newer_version' && canChange && <a className="link" href={switchHref(name, s)}>Review switch</a>}
        {needsLook(s) && (s.item_id !== '' || s.state === 'retiring') && (
          <a className="link" href={inboxHref({ group: 'models', kind: INBOX_KIND[s.state] })}>Open in inbox</a>
        )}
      </dd>
    </div>
  );
}
