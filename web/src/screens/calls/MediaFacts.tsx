// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What a media call was billed on: its units, whether bobr counted them, and the facts its adapter
// recorded. Fact values come from vendors and callers: they are only ever React text.
import type { CallRow } from '../../api/types';
import { units as unitCount } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { Section } from '../../ui/form';
import './verdicts.css';

const WORDS: Record<string, [string, string]> = {
  second: ['second', 'seconds'],
  character: ['character', 'characters'],
  image: ['image', 'images'],
  page: ['page', 'pages'],
  request: ['request', 'requests'],
  item: ['item', 'items'],
  vendor_unit: ['vendor unit', 'vendor units'],
};

// unitWords is "28 characters", "1 page", "12.5 seconds"; a kind it does not know is shown as it is, and no
// kind is "units". Units can be fractional (seconds of audio), so they keep up to two decimals.
export function unitWords(n: number, kind?: string): string {
  const text = unitCount(n);
  const w = lookup(WORDS, kind);
  const word = w ? w[text === '1' ? 0 : 1] : kind || 'units';
  return `${text} ${word}`;
}

// Chat, embedding and rerank calls keep the panel they had: a rerank records its search units
// (one by default), and its Tokens section already shows what it used.
const TOKEN_TYPES = new Set(['chat', 'embedding', 'rerank']);

// MediaFacts is null when the attempt has no units and no facts, and for chat, embedding and rerank.
export function MediaFacts({ a }: { a: CallRow }) {
  if (a.type && TOKEN_TYPES.has(a.type)) return null;
  const u = a.usage ?? {};
  const units = u.units ?? 0;
  const facts = Object.entries(u.facts ?? {}).sort(([x], [y]) => x.localeCompare(y));
  if (units <= 0 && facts.length === 0) return null;
  return (
    <Section title="Units">
      <div className="mf">
        {units > 0 && <b className="mf-n">{unitWords(units, u.unit_kind)}</b>}
        {u.units_counted && <p className="mf-est muted">Counted by bobr: the vendor reported no count, so the cost is an estimate.</p>}
        {facts.length > 0 && (
          <dl className="mf-facts">
            {facts.map(([k, v]) => <div key={k}><dt>{k}</dt><dd className="mono">{v}</dd></div>)}
          </dl>
        )}
      </div>
    </Section>
  );
}
