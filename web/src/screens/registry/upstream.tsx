// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Each model's upstream state (up to date, newer version, price changed, retiring) from
// GET /admin/v1/upstream/models, read once per page for the list and the model page.
import { type ReactElement, useMemo } from 'react';
import type { components } from '../../api/schema';
import { dateShort } from '../../lib/format';
import { useSharedGet } from '../../lib/objects';
import { Pill } from '../../ui/kit';
import { inboxHref } from '../inbox/links';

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
    case 'newer_version': return s.newer ? `A newer version is out: ${s.newer}` : 'A newer version is out';
    case 'price_changed': return 'A vendor changed the price calls to this model bill';
    case 'retiring':
      if (!s.retires_at) return 'Retiring';
      return retired(s, now) ? `Retired on ${s.retires_at}` : `Retires on ${s.retires_at}`;
    default: return 'Nothing new upstream';
  }
}

const TONE: Record<string, 'violet' | 'amber'> = { newer_version: 'violet', price_changed: 'amber', retiring: 'amber' };

// needsLook: a state other than up to date, which the list draws as a pill and the page links to the inbox.
export const needsLook = (s: ModelState | undefined): s is ModelState => !!s && s.state !== 'up_to_date';

export function UpstreamState({ s }: { s?: ModelState }): ReactElement | null {
  if (!s) return null;
  if (!needsLook(s)) return <span className="faint">{stateText(s)}</span>;
  return <Pill tone={TONE[s.state] ?? 'neutral'} title={stateTitle(s)}>{stateText(s)}</Pill>;
}

// INBOX_KIND is the inbox kind behind each state that needs a look.
const INBOX_KIND: Record<string, string> = { newer_version: 'new_version', price_changed: 'price_change', retiring: 'retiring' };

// UpstreamRow is the model page's Upstream property: the state, and Open in inbox when it needs a look.
export function UpstreamRow({ name }: { name: string }): ReactElement | null {
  const s = useUpstreamStates()?.get(name);
  if (!s) return null;
  return (
    <div>
      <dt>Upstream</dt>
      <dd className="rg-up">
        <UpstreamState s={s} />
        {needsLook(s) && <a className="link" href={inboxHref({ group: 'models', kind: INBOX_KIND[s.state] })}>Open in inbox</a>}
      </dd>
    </div>
  );
}
