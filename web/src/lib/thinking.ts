// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A model's thinking levels as the server words them (GET /admin/v1/thinking/levels), and the call-time rounding a
// form shows before it saves.
import type { ModelThinking, ThinkingLevels } from '../api/types';
import { useApi } from './useApi';

// LADDER is bobr's six levels, lowest first.
export const LADDER: string[] = ['none', 'minimal', 'low', 'medium', 'high', 'max'];

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// nearestLevel is the level a call sends in place of asked on a model with these levels: the server's MapThinking
// (internal/core/registry.go). A level it has is kept; another rounds up to the nearest it has, else down to its
// highest; none only when asked and had, so rounding never turns thinking off. undefined when it has no level to
// send, or asked is not a level.
export function nearestLevel(levels: readonly string[], asked: string): string | undefined {
  const want = LADDER.indexOf(asked);
  if (want < 0) return undefined;
  let up = -1;
  let top = -1;
  for (const l of levels) {
    const r = LADDER.indexOf(l);
    if (r < 0 || (l === 'none' && asked !== 'none')) continue;
    if (r >= want && (up < 0 || r < up)) up = r;
    top = Math.max(top, r);
  }
  if (up >= 0) return LADDER[up];
  return top >= 0 ? LADDER[top] : undefined;
}

// levelLabels is each of the model's levels as the vendor of its route's first entry words it ("Xhigh" for max on
// an OpenAI-compatible one), else as bobr does. Two levels with one word both add bobr's word: "Low (minimal)".
export function levelLabels(m: ModelThinking): Record<string, string> {
  const sends = m.vendors[0]?.sends ?? [];
  const word = (l: string) => sends.find((s) => s.level === l)?.word || cap(l);
  const count = new Map<string, number>();
  for (const l of m.levels) count.set(word(l), (count.get(word(l)) ?? 0) + 1);
  return Object.fromEntries(m.levels.map((l) => [l, (count.get(word(l)) ?? 0) > 1 ? `${word(l)} (${l})` : word(l)]));
}

// sentLine says what each vendor gets for level: "Sent as High" when one word for all, else "fake-a gets Xhigh,
// fake-b gets Max", each vendor once, at its first entry, in route order, "nothing" where nothing is sent. '' for
// no level.
export function sentLine(m: ModelThinking, level: string): string {
  if (!level) return '';
  const seen = new Set<string>();
  const parts: [string, string][] = [];
  for (const v of m.vendors) {
    if (seen.has(v.vendor)) continue;
    seen.add(v.vendor);
    parts.push([v.vendor, v.sends.find((s) => s.level === level)?.word || 'nothing']);
  }
  if (parts.length === 0) return '';
  if (parts.every(([, w]) => w === parts[0][1])) return parts[0][1] === 'nothing' ? 'Nothing is sent' : `Sent as ${parts[0][1]}`;
  return parts.map(([v, w]) => `${v} gets ${w}`).join(', ');
}

// useModelThinking reads one model's or family's levels; an undefined model reads nothing. data is undefined while
// it loads and when the server does not know the name (a model not saved yet).
export function useModelThinking(model: string | undefined): { data?: ModelThinking; loading: boolean } {
  const a = useApi<ThinkingLevels>(model ? '/admin/v1/thinking/levels' : null, model ? { model } : undefined);
  return { data: a.data?.models.find((m) => m.name === model), loading: a.loading };
}
