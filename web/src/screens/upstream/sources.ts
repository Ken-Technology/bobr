// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Where bobr looks for upstream changes, in words: each source's name, what it gives, how often it runs and how
// its last check went, and what a sync did. docs/catalog.md ("Sources") describes the sources.
import type { components } from '../../api/schema';
import { ago, count, NONE } from '../../lib/format';

type S = components['schemas'];
export type Source = S['CatalogSourceInfo'];
export type VendorList = S['CatalogVendorListState'];
export type SyncResult = S['CatalogSyncResult'];
export type Stats = S['UpstreamStats'];
// Shown is a check in words, with the kit's tone for its mark: run is a check running now.
export interface Shown { text: string; tone: 'ok' | 'fail' | 'warn' | 'run' | 'none' }

export const SOURCES = '/admin/v1/catalog/sources';
export const SYNC = '/admin/v1/catalog/sync';
export const STATS = '/admin/v1/upstream/stats';

// KINDS names each kind of source and what it gives. A built-in source's name is its kind.
const KINDS: Record<string, [label: string, gives: string]> = {
  seed: ['Built-in snapshot', 'Models, prices and limits, loaded once into an empty catalog'],
  modelsdev: ['models.dev', 'Models, prices, limits and release dates'],
  litellm: ['LiteLLM', 'Prices, limits and retirement dates'],
  openrouter: ['OpenRouter', 'Prices of calls sent through OpenRouter, and expiry dates'],
  vercel: ['Vercel AI Gateway', 'A cross-check of prices'],
  vendors: ["Your vendors' lists", 'The ids each vendor serves today'],
  file: ['', 'Models and prices from your own file'],
};

// nameLabel is a source's words by its name: a built-in source's label, else the name itself (a file source).
const nameLabel = (name: string) => (name !== 'file' && KINDS[name]?.[0]) || name;
export const sourceLabel = (s: { name: string; kind: string }) => (s.kind === 'file' ? s.name : nameLabel(s.kind));
export const sourceGives = (s: { kind: string }) => KINDS[s.kind]?.[1] ?? '';

export function every(seconds: number): string {
  if (seconds % 3600 === 0) return seconds === 3600 ? 'Every hour' : `Every ${seconds / 3600} hours`;
  if (seconds % 60 === 0) return seconds === 60 ? 'Every minute' : `Every ${seconds / 60} minutes`;
  return `Every ${seconds} seconds`;
}

// switchName is a source as a sentence names it: the vendors' lists, else its label (a file source's name).
export const switchName = (s: { name: string; kind: string }) => (s.kind === 'vendors' ? "the vendors' lists" : sourceLabel(s));

// THEIR_TERMS are the built-in sources fetched under their own terms: bobr reads their list and never ships it.
const THEIR_TERMS = new Set(['openrouter', 'vercel']);

// switchSentence says what turning s on or off does. A source is one for every project on the server.
export function switchSentence(s: Source, on: boolean): string {
  const often = every(s.every_seconds).toLowerCase();
  if (s.kind === 'vendors') {
    return on
      ? `bobr reads every vendor's model list ${often} again, in every project on this server.`
      : "bobr stops reading every vendor's model list, in every project on this server: no new model, newer version or gone id is found until they are on again. What bobr already found stays.";
  }
  const name = switchName(s);
  const [does, stops] = s.kind === 'file' ? ['reads', 'reading'] : ['fetches', 'fetching'];
  if (!on) return `bobr stops ${stops} ${name} for every project on this server. What it already wrote stays as it is.`;
  const terms = THEIR_TERMS.has(s.kind) ? ` Read ${name}'s terms first: bobr fetches its list and never ships it.` : '';
  return `bobr ${does} ${name} ${often}, for every project on this server.${terms}`;
}

// switchedText is the toast after a switch: "Turned off models.dev.", "Turned on the vendors' lists."
export function switchedText(s: Source, on: boolean): string {
  return `Turned ${on ? 'on' : 'off'} ${switchName(s)}.`;
}

const reason = (e: string | undefined) => (e || 'no reason given').replace(/\.$/, '');

// when is the time of a check with its words held together, so a line never breaks between a number and its unit
// or inside a date: "2 h ago", "Dec 26".
const when = (iso: string, now: Date) => ago(iso, now).replace(/ /g, '\u00a0');

export function sourceState(s: Source, now = new Date()): Shown {
  if (!s.enabled || s.skipped === 'disabled') return { text: 'Off', tone: 'none' };
  if (s.skipped === 'offline') return { text: 'Off: this server fetches nothing (offline)', tone: 'none' };
  if (s.skipped) return { text: `Not run: ${s.skipped}`, tone: 'none' };
  const good = s.state.last_ok_at ? ` Last good check ${when(s.state.last_ok_at, now)}.` : '';
  switch (s.last_status) {
    case '': return { text: 'Never checked', tone: 'none' };
    case 'running': return { text: 'Checking now', tone: 'run' };
    case 'failed': return { text: `Failed: ${reason(errorWords(s.state.last_error, s.kind === 'vendors'))}.${good}`, tone: 'fail' };
    case 'guarded': return { text: `Held back: the data looked wrong, so nothing was written.${good}`, tone: 'warn' };
    default: return { text: s.state.last_ok_at ? `Checked ${when(s.state.last_ok_at, now)}` : 'Checked', tone: 'ok' };
  }
}

export function vendorState(v: VendorList, now = new Date()): Shown {
  if (v.failures > 0) {
    return { text: `Failed: ${reason(errorWords(v.last_error, true))}.${v.last_ok_at ? ` Last listed ${when(v.last_ok_at, now)}.` : ''}`, tone: 'fail' };
  }
  return v.last_ok_at ? { text: `Checked ${when(v.last_ok_at, now)}`, tone: 'ok' } : { text: 'Never listed', tone: 'none' };
}

// errorWords puts each HTTP answer in an error into words, as the inbox titles do (catErrorWords in
// internal/inbox/catalog_kinds.go): "GET <url>: HTTP 401" is "the key was refused (HTTP 401)" for a vendor's list
// (key), else "access was refused (HTTP 401)"; 403 the same; any other code is "could not be read (HTTP 503)".
// Other text stays as written.
export function errorWords(e: string | undefined, key: boolean): string | undefined {
  return e?.replace(/GET \S+: HTTP (\d{3})/g, (_m, code: string) =>
    code === '401' || code === '403' ? `${key ? 'the key was refused' : 'access was refused'} (HTTP ${code})` : `could not be read (HTTP ${code})`);
}

// checkable: a sync runs it. Not one that is off or skipped, not the snapshot (a sync never runs it), not one running.
export function checkable(s: Source): boolean {
  return s.enabled && !s.skipped && s.kind !== 'seed' && s.last_status !== 'running';
}

const RUN_WORDS: Record<S['CatalogRun']['status'], string> = {
  ok: 'checked', not_modified: 'no change since the last check', failed: 'failed', guarded: 'held back, the data looked wrong',
  dry_run: 'checked without writing', running: 'still running',
};

// runWords is how one run ended, for a person: an ok run that held prices one by one says how many.
function runWords(r: SyncResult['runs'][number]): string {
  const held = r.status === 'ok' ? r.counts?.prices_held ?? 0 : 0;
  if (held > 0) return `checked, ${count(held)} ${held === 1 ? 'price' : 'prices'} held back`;
  return RUN_WORDS[r.status];
}

export function syncText(res: SyncResult): string {
  const parts = res.runs.map((r) => `${nameLabel(r.source)}: ${r.status === 'failed' && r.error ? `failed, ${reason(errorWords(r.error, r.source === 'vendors'))}` : runWords(r)}.`);
  parts.push(...res.running.map((n) => `${nameLabel(n)}: already running.`));
  if (res.moves.length) parts.push(`${count(res.moves.length)} family ${res.moves.length === 1 ? 'move' : 'moves'}.`);
  return parts.join(' ') || 'Nothing to check: every source is off.';
}

// KindStats is one kind's counts; kind is a string so a caller can ask about any row of the rules table.
type KindStats = Omit<S['UpstreamKindStats'], 'kind'> & { kind: string };

// StatPart is one count of a rule row's last 30 days, with the inbox tab that lists its items when one does: waiting
// items are under Needs you, what bobr applied under Applied automatically, and dismissals, a person's or bobr's,
// under Dismissed. Applied and undone items have no tab.
export interface StatPart { text: string; state?: 'open' | 'auto_applied' | 'dismissed' }

// statParts is a rule row's last 30 days: "38 seen" and each count. Each item counts once, so the counts add up to
// seen; dismissed is a person's, closed by bobr is an item bobr closed itself. NONE (the faint dash) while the counts
// load or for a kind they leave out, "None" when nothing was seen.
export function statParts(stats: { kinds: KindStats[] } | undefined, kind: string): string | { seen: string; parts: StatPart[] } {
  const s = stats?.kinds.find((k) => k.kind === kind);
  if (!s) return NONE;
  if (!s.seen) return 'None';
  const part = (n: number | undefined, words: string, state?: StatPart['state']): StatPart[] => (n ? [{ text: `${count(n)} ${words}`, state }] : []);
  return {
    seen: `${count(s.seen)} seen`,
    parts: [
      ...part(s.waiting, 'waiting', 'open'), ...part(s.applied, 'applied'), ...part(s.auto_applied, 'applied automatically', 'auto_applied'),
      ...part(s.dismissed, 'dismissed', 'dismissed'), ...part(s.closed_by_bobr, 'closed by bobr', 'dismissed'), ...part(s.undone, 'undone'),
    ],
  };
}

// SEP parts the counts: a middle dot, with a no-break space before it so a wrapped line never starts with one.
export const SEP = '\u00a0· ';

// statText is statParts in one line: "38 seen: 5 waiting · 3 applied · 4 dismissed · 26 closed by bobr".
export function statText(stats: { kinds: KindStats[] } | undefined, kind: string): string {
  const s = statParts(stats, kind);
  return typeof s === 'string' ? s : `${s.seen}: ${s.parts.map((p) => p.text).join(SEP)}`;
}
