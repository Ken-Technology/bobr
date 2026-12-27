// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What made an inbox item ask, on a row's last line between its group and its time. A change found upstream asks
// because of a rule of Settings > Upstream changes: the row names that rule and links the page that sets it. An
// item of a record's own (a firing alert, a budget, a judge short of labels, an undecided eval gate) names the
// record, as a link to it. The rest name the check or the source that found them, with its page when it has one.
// An item says only its kind, so the rule is named by its kind: the page it links says what the rule is now.
import type { ReactElement } from 'react';
import { href } from '../../shell/route';
import { type EntityKind, EntityLink } from '../../ui/EntityLink';
import { RULE_KINDS } from '../upstream/rules';
import { isHeld, reviewQueueHref } from './links';
import type { InboxItem } from './types';

// ItemSource is the source in parts: a label ("Rule"), then a name, which links to to, or to the page of the
// record of kind entity that it names.
export interface ItemSource { label: string; name: string; to?: string; entity?: EntityKind }

const RULE_LABEL = Object.fromEntries(RULE_KINDS.map((k) => [k.kind, k.label])) as Record<string, string>;

// OWN are the kinds that are a record's own item, with the word for it and the kind of its page.
const OWN: Record<string, { label: string; entity: EntityKind }> = {
  alert: { label: 'Alert', entity: 'alert' },
  budget: { label: 'Budget', entity: 'budget' },
  judge_labels: { label: 'Judge', entity: 'judge' },
  eval_gate: { label: 'Eval gate', entity: 'run' },
};

// CHECKS are the kinds a check of bobr's own finds: no rule sets them, and they have no record of their own.
const CHECKS: Record<string, string> = { vendor_key: 'Vendor keys', price_drift: 'Price drift', thinking_level: 'Thinking levels' };

// sourceOf is undefined for a kind the app does not know: the row then ends with its group and its time alone.
export function sourceOf(it: InboxItem): ItemSource | undefined {
  const kind: string = it.kind;
  if (Object.hasOwn(RULE_LABEL, kind)) return { label: 'Rule', name: RULE_LABEL[kind], to: href('upstream') };
  if (kind === 'retiring' || kind === 'gone') return { label: 'Rule', name: 'Retirements always show', to: href('upstream') };
  if (Object.hasOwn(OWN, kind)) return { ...OWN[kind], name: it.subject.name };
  if (Object.hasOwn(CHECKS, kind)) return { label: 'Check', name: CHECKS[kind] };
  if (kind === 'source_failing') return { label: 'Check', name: 'Upstream sources', to: href('upstream') };
  if (kind === 'family_move') return { label: 'Source', name: 'Catalog families', to: href('families') };
  if (kind === 'catalog_review') return { label: 'Source', name: 'Catalog review queue', to: reviewQueueHref(isHeld(it) ? it.subject.name : undefined) };
  return undefined;
}

// Source draws it: "Rule: Price changes", the name a link in the color of its line (the kit's linked name).
export function Source({ item }: { item: InboxItem }): ReactElement | null {
  const s = sourceOf(item);
  if (!s) return null;
  return (
    <span className="ib-src">
      {s.label}:{' '}
      {s.entity ? <EntityLink kind={s.entity} name={s.name} preview={false} /> : s.to ? <a className="ent" href={s.to}>{s.name}</a> : s.name}
    </span>
  );
}
