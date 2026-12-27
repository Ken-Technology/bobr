// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented analytics for `pnpm demo`: POST /admin/v1/query over the whole catalog of measures and
// dimensions, and the saved views of GET, PUT and DELETE /admin/v1/views. Each operation's hour is a
// few slices of calls (first tries that hit or miss the cache, cut at the length limit, errors, and
// fallbacks to another vendor), each with every dimension and the sums the measures are made from.
// The numbers come from the hour and the operation alone, so every range and dimension add up to the
// same totals. Under ?fixture=empty the query is answered over no calls: the transport empties GET
// lists, and this read is a POST. Fixtures are for the demo only: the parser here is a small copy of
// the grammar, and the server's (internal/analytics/where.go) is the one the app trusts.
import type { components } from '../../api/schema';
import { emptyDemo } from '../../fixtures/empty';
import type { FixtureRoute } from '../../fixtures/transport';
import { TRACE_BYS, TRACE_MEASURES } from '../traces/list';
import { BYS, MEASURES } from './analytics';

type QuerySpec = components['schemas']['QuerySpec'];
type QueryResult = components['schemas']['QueryResult'];
type QueryRow = components['schemas']['QueryRow'];
type Filter = components['schemas']['Filter'];
type SavedView = components['schemas']['View'];
type DashboardChart = components['schemas']['DashboardChart'];

interface Op {
  operation: string;
  group: string;
  model: string;
  vendor: string;
  base: number; // dollars a day on a weekday
  latency: number; // mean ms of an ok attempt
  input: number; // tokens an attempt sends
  output: number;
  reasoning?: number;
  stream?: boolean;
  cacheable?: boolean;
  unpriced?: boolean;
  prompt?: string;
}

const SMALL = ['lookup', 'translate', 'summarize', 'extract', 'tag', 'detect-lang', 'spellcheck', 'title', 'redact', 'score',
  'route', 'format'];
const MODELS = ['small-1', 'small-2', 'embed-1'];
const VENDORS = ['fake-a', 'fake-b', 'fake-c'];
const OPS: Op[] = [
  { operation: 'support.reply', group: 'support', model: 'large-1', vendor: 'fake-a', base: 310, latency: 1900, input: 1800, output: 320,
    stream: true, cacheable: true, prompt: 'support.reply@3' },
  { operation: 'support.classify', group: 'support', model: 'small-1', vendor: 'fake-b', base: 64, latency: 420, input: 600, output: 8,
    cacheable: true, prompt: 'support.classify@5' },
  { operation: 'search.embed', group: 'search', model: 'embed-1', vendor: 'fake-c', base: 41, latency: 130, input: 400, output: 0 },
  { operation: 'search.rerank', group: 'search', model: 'small-2', vendor: 'fake-b', base: 92, latency: 310, input: 900, output: 20 },
  { operation: 'agents.plan', group: 'agents', model: 'large-1', vendor: 'fake-c', base: 175, latency: 4600, input: 3200, output: 600,
    reasoning: 900, stream: true, cacheable: true },
  ...SMALL.map((name, i): Op => ({
    operation: `tools.${name}`,
    group: 'tools',
    model: MODELS[i % 3],
    vendor: VENDORS[(i + 1) % 3],
    base: 1.5 + ((i * 7) % 12) * 0.5,
    latency: 220 + 30 * (i % 4),
    input: 500,
    output: 80,
    unpriced: name === 'extract' || name === 'tag',
  })),
];
const ERROR_RATE: Record<string, number> = { 'fake-a': 0.004, 'fake-b': 0.018, 'fake-c': 0.008 };
const FALLBACK: Record<string, string> = { 'fake-a': 'fake-b', 'fake-b': 'fake-c', 'fake-c': 'fake-a' };
const DRIFT: Record<string, number> = { 'fake-a': 0.002, 'fake-b': 0.031, 'fake-c': -0.012 };
const TENANTS = ['blue fox', 'red-owl', 'green-elk'];
const NUMERIC = ['cost', 'latency', 'ttft', 'tokens', 'attempt', 'tier'];
const KEYS = [...BYS.map((b) => b.name), 'trace_id', 'call_id', 'model_version', 'tagged', ...NUMERIC.filter((k) => k !== 'attempt' && k !== 'tier')];
const ALIASES: Record<string, string> = { op: 'operation', error: 'error_kind', cache: 'cache_status' };
const HOUR = 3_600_000;
const DAY = 24 * HOUR;

// Sums are what a slice adds to its rows; every measure is made from them.
const SUMS = ['attempts', 'calls', 'errors', 'failed', 'fallback', 'cost', 'wasted', 'input', 'cache_read', 'cache_write',
  'cache_write_long', 'reasoning', 'output', 'units', 'savings', 'premium', 'ok', 'lat', 'callLat', 'streamOk', 'ttft', 'truncated',
  'unpriced', 'driftNum', 'driftDen'] as const;
type Sums = Record<(typeof SUMS)[number], number>;

const zero = (): Sums => Object.fromEntries(SUMS.map((k) => [k, 0])) as Sums;
const div = (a: number, b: number) => (b ? a / b : 0);

const VALUE: Record<string, (s: Sums) => number> = {
  calls: (s) => s.calls,
  attempts: (s) => s.attempts,
  errors: (s) => s.errors,
  failed_calls: (s) => s.failed,
  error_rate: (s) => div(s.failed, s.calls),
  fallback_rate: (s) => div(s.fallback, s.calls),
  cost_usd: (s) => s.cost,
  wasted_cost_usd: (s) => s.wasted,
  cost_per_call_usd: (s) => div(s.cost, s.calls),
  input_tokens: (s) => s.input,
  cache_read_tokens: (s) => s.cache_read,
  cache_write_tokens: (s) => s.cache_write,
  cache_write_long_tokens: (s) => s.cache_write_long,
  reasoning_tokens: (s) => s.reasoning,
  output_tokens: (s) => s.output,
  units: (s) => s.units,
  cache_share: (s) => div(s.cache_read, s.input + s.cache_read + s.cache_write + s.cache_write_long),
  cache_savings_usd: (s) => s.savings,
  cache_write_premium_usd: (s) => s.premium,
  latency_p50_ms: (s) => div(s.lat, s.ok) * 0.85,
  latency_p95_ms: (s) => div(s.lat, s.ok) * 1.9,
  latency_p99_ms: (s) => div(s.lat, s.ok) * 2.8,
  call_latency_p95_ms: (s) => div(s.callLat, s.calls) * 1.9,
  ttft_p50_ms: (s) => div(s.ttft, s.streamOk) * 0.8,
  ttft_p95_ms: (s) => div(s.ttft, s.streamOk) * 1.7,
  truncated_share: (s) => div(s.truncated, s.ok),
  unpriced_calls: (s) => s.unpriced,
  price_drift: (s) => div(s.driftNum, s.driftDen),
};

// Slice is a group of attempts of one operation in one hour that share every dimension.
interface Slice { dims: Record<string, string>; num: Record<string, number>; sums: Sums }

type Kind = 'miss' | 'hit' | 'length' | 'error' | 'fallback';

// slicesOf is one operation's hour that starts at t, as slices.
function slicesOf(op: Op, index: number, t: number): Slice[] {
  const n = Math.floor(t / HOUR);
  const d = new Date(t);
  const weekend = d.getUTCDay() === 0 || d.getUTCDay() === 6;
  const shape = 1 + 0.6 * Math.sin((2 * Math.PI * (d.getUTCHours() - 9)) / 24);
  const cost = (op.base / 24) * shape * (weekend ? 0.62 : 1) * (1 + 0.1 * Math.sin(n * 1.3 + index));
  const calls = Math.round(cost * 12);
  if (!calls) return [];
  const spike = op.vendor === 'fake-b' && n % 17 === 0 ? 6 : 1;
  const errors = Math.round(calls * ERROR_RATE[op.vendor] * spike * (1 + 0.5 * Math.sin(n * 0.7 + index)));
  const retried = Math.round(errors * 0.7);
  const failed = errors - retried;
  const first = Math.max(0, calls - failed - retried);
  const truncated = op.output ? Math.round(first * 0.02) : 0;
  const hits = op.cacheable ? Math.round((first - truncated) * 0.35) : 0;
  const per = cost / calls;
  const latency = op.latency * (1 + 0.15 * Math.sin(n * 0.9 + index));
  const drift = DRIFT[op.vendor] + 0.004 * Math.sin(n * 0.4 + index);
  const counts: Record<Kind, number> = { miss: first - truncated - hits, hit: hits, length: truncated, error: errors, fallback: retried };

  const out: Slice[] = [];
  for (const kind of Object.keys(counts) as Kind[]) {
    const a = counts[kind];
    if (a <= 0) continue;
    const vendor = kind === 'fallback' ? FALLBACK[op.vendor] : op.vendor;
    const ok = kind !== 'error';
    const priced = !(op.unpriced && ok);
    const c = priced ? per * a * { miss: 1, hit: 0.55, length: 1.1, error: 0.15, fallback: 1.05 }[kind] : 0;
    const input = kind === 'hit' ? op.input * 0.25 : op.input;
    const cacheRead = kind === 'hit' ? op.input * 0.75 : 0;
    const cacheWrite = op.cacheable && kind === 'miss' ? op.input * 0.05 : 0;
    const cacheLong = op.reasoning && kind === 'miss' ? op.input * 0.02 : 0;
    const output = ok ? (kind === 'length' ? op.output * 2.5 : op.output) : 0;
    const lat = latency * { miss: 1, hit: 0.7, length: 1.4, error: 0, fallback: 1.2 }[kind];
    const ttft = op.stream ? lat * (kind === 'hit' ? 0.13 : 0.22) : 0;
    const calls = kind === 'error' ? failed : a;
    const run = op.operation === 'tools.score' ? 'eval-7' : '';
    const source = op.group === 'search' ? 'ingest' : 'gateway';
    const dims: Record<string, string> = {
      operation: op.operation,
      group: op.group,
      variant: op.group === 'support' ? (n % 3 === 0 ? 'b' : 'a') : '',
      model: op.model,
      vendor,
      vendor_model: `${vendor}/${op.model}`,
      tier: kind === 'fallback' ? '1' : '0',
      attempt: kind === 'fallback' ? '2' : '1',
      status: ok ? 'ok' : 'error',
      error_kind: ok ? '' : vendor === 'fake-b' ? 'rate_limit' : 'timeout',
      cache_status: kind === 'hit' ? 'hit' : op.cacheable ? 'miss' : 'none',
      thinking_sent: op.reasoning ? 'true' : 'false',
      prompt: op.prompt ?? '',
      finish_reason: ok ? (kind === 'length' ? 'length' : 'stop') : '',
      stream: op.stream ? 'true' : 'false',
      tenant: TENANTS[(n + index) % 3],
      entity: op.group === 'support' ? `account-${((n + index) % 5) + 1}` : '',
      // The key or person that made the call: the demo's checkout app key, its support agent, and a person.
      caller: op.group === 'support' ? 'checkout-web' : op.group === 'agents' || op.group === 'tools' ? 'support-bot' : 'ana@example.com',
      source,
      trusted: source === 'gateway' ? 'true' : 'false',
      session_id: op.group === 'support' ? `s-${n % 6}` : '',
      run,
      experiment: op.operation === 'support.reply' ? 'reply-tone' : '',
      lane: op.group === 'agents' || op.group === 'tools' ? 'batch' : 'fast',
      payer: op.group === 'support' ? 'customer' : 'platform',
      family: op.model.split('-')[0],
      trace_id: '',
      call_id: '',
      model_version: `${op.model}-2026-10`,
      tagged: run ? 'true' : 'false',
    };
    const sums: Sums = {
      ...zero(),
      attempts: a,
      calls,
      errors: ok ? 0 : a,
      failed: ok ? 0 : failed,
      fallback: kind === 'fallback' ? a : 0,
      cost: c,
      wasted: ok ? 0 : c,
      input: input * a,
      cache_read: cacheRead * a,
      cache_write: cacheWrite * a,
      cache_write_long: cacheLong * a,
      reasoning: ok ? (op.reasoning ?? 0) * a : 0,
      output: output * a,
      units: op.operation === 'search.embed' ? 4 * a : 0,
      savings: cacheRead * a * 0.000002,
      premium: cacheWrite * a * 0.0000008 + cacheLong * a * 0.0000015,
      ok: ok ? a : 0,
      lat: lat * (ok ? a : 0),
      callLat: (kind === 'fallback' ? lat + 600 : lat || latency) * calls,
      streamOk: op.stream && ok ? a : 0,
      ttft: ok ? ttft * a : 0,
      truncated: kind === 'length' ? a : 0,
      unpriced: priced ? 0 : calls,
      driftNum: priced ? c : 0,
      driftDen: priced ? c / (1 + drift) : 0,
    };
    const num = { cost: c / a, latency: lat, ttft, tokens: input + cacheRead + cacheWrite + cacheLong + output, attempt: Number(dims.attempt),
      tier: Number(dims.tier) };
    out.push({ dims, num, sums });
  }
  return out;
}

function add(into: Sums, from: Sums): void {
  for (const k of SUMS) into[k] += from[k];
}

function invalid(message: string) {
  return { status: 400, body: { error: { code: 'invalid', message } } };
}

function iso(ms: number): string {
  return new Date(ms).toISOString().replace(/\.\d{3}Z$/, 'Z');
}

function round(v: number): number {
  return Math.round(v * 1e6) / 1e6;
}

// splitItems splits a value on the commas outside quotes, taking the quotes and \" and \\ off.
function splitItems(v: string): { text: string; prefix: boolean; empty: boolean }[] {
  const out: { text: string; prefix: boolean; empty: boolean }[] = [];
  let cur = '';
  let quoted = false;
  let escaped = false;
  let written = false;
  let star = false;
  const flush = () => {
    out.push({ text: star ? cur.slice(0, -1) : cur, prefix: star, empty: !written });
    cur = '';
    written = star = false;
  };
  for (const ch of v) {
    if (escaped) {
      escaped = false;
      cur += ch === '"' || ch === '\\' ? ch : '\\' + ch;
      star = false;
    } else if (quoted && ch === '\\') escaped = true;
    else if (ch === '"') {
      quoted = !quoted;
      written = true;
      star = false;
    } else if (!quoted && ch === ',') flush();
    else {
      cur += ch;
      written = true;
      star = !quoted && ch === '*';
    }
  }
  flush();
  return out;
}

// parseWhere reads the filter grammar into filters, or answers the error message.
export function parseWhere(s: string): Filter[] | string {
  const terms: string[] = [];
  let cur = '';
  let quoted = false;
  let escaped = false;
  for (const ch of s) {
    if (escaped) escaped = false;
    else if (quoted && ch === '\\') escaped = true;
    else if (ch === '"') quoted = !quoted;
    else if (!quoted && (ch === ' ' || ch === '\t')) {
      if (cur) terms.push(cur);
      cur = '';
      continue;
    }
    cur += ch;
  }
  if (quoted) return 'unclosed quote';
  if (cur) terms.push(cur);

  const out: Filter[] = [];
  for (const t of terms) {
    const negate = t.startsWith('-');
    const body = negate ? t.slice(1) : t;
    const c = body.indexOf(':');
    if (c < 0 || body.slice(0, c).includes('"')) return `${t} is not key:value`;
    const raw = body.slice(0, c);
    const value = body.slice(c + 1);
    const key = ALIASES[raw] ?? raw;
    if (!KEYS.includes(key)) return `unknown key ${raw}; the keys are ${[...KEYS, ...Object.keys(ALIASES)].sort().join(', ')}`;
    if (!value) return `${raw} needs a value`;
    const numeric = NUMERIC.includes(key);
    const isNumber = (x: string) => /^[+-]?(\d+(\.\d*)?|\.\d+)$/.test(x);
    const f: Filter = { key, op: 'eq', values: [] };
    if (negate) f.negate = true;
    const cmp = /^(>=|<=|>|<)(.*)$/.exec(value);
    if (cmp) {
      if (!numeric) return 'only cost, latency, ttft, tokens, attempt and tier take >, >=, < and <=';
      if (!isNumber(cmp[2])) return `${raw} takes a number`;
      f.op = ({ '>': 'gt', '>=': 'gte', '<': 'lt', '<=': 'lte' } as const)[cmp[1] as '>' | '>=' | '<' | '<='];
      f.values = [cmp[2]];
    } else {
      const items = splitItems(value);
      if (items.some((i) => i.empty)) return `${raw} needs a value`;
      const prefixes = items.filter((i) => i.prefix).length;
      if (prefixes && prefixes < items.length) return `${raw} mixes exact and prefix values`;
      if (numeric && (prefixes || items.some((i) => !isNumber(i.text)))) return `${raw} takes a number`;
      if (prefixes) f.op = 'prefix';
      f.values = items.map((i) => i.text);
    }
    out.push(f);
  }
  return out;
}

function matches(filters: Filter[], s: Slice): boolean {
  return filters.every((f) => {
    const text = s.dims[f.key] ?? '';
    const n = s.num[f.key] ?? Number(text);
    const at = Number(f.values[0]);
    let ok: boolean;
    switch (f.op) {
      case 'prefix': ok = f.values.some((p) => text.startsWith(p)); break;
      case 'gt': ok = n > at; break;
      case 'gte': ok = n >= at; break;
      case 'lt': ok = n < at; break;
      case 'lte': ok = n <= at; break;
      default: ok = NUMERIC.includes(f.key) ? f.values.some((v) => Number(v) === n) : f.values.includes(text);
    }
    return f.negate ? !ok : ok;
  });
}

// bucketOf is the start of t's bucket: its hour, its day, or its week from Monday.
function bucketOf(t: number, interval: string): number {
  if (interval === 'hour') return Math.floor(t / HOUR) * HOUR;
  const day = Math.floor(t / DAY) * DAY;
  return interval === 'day' ? day : day - ((new Date(day).getUTCDay() + 6) % 7) * DAY;
}

interface Group { keys: string[]; total: Sums; buckets: Map<number, Sums> }

// sumUp adds every slice of every hour of [since, until) that has started by now and passes the
// filters into one group per key.
function sumUp(since: number, until: number, now: number, by: string[], filters: Filter[], interval?: string) {
  const groups = new Map<string, Group>();
  const total = zero();
  for (let t = Math.ceil(since / HOUR) * HOUR; t < Math.min(until, now); t += HOUR) {
    OPS.forEach((op, i) => {
      for (const s of slicesOf(op, i, t)) {
        if (!matches(filters, s)) continue;
        const keys = by.map((b) => s.dims[b]);
        const id = keys.join('\u0000');
        let g = groups.get(id);
        if (!g) groups.set(id, (g = { keys, total: zero(), buckets: new Map() }));
        add(g.total, s.sums);
        add(total, s.sums);
        if (interval) {
          const b = bucketOf(t, interval);
          let cell = g.buckets.get(b);
          if (!cell) g.buckets.set(b, (cell = zero()));
          add(cell, s.sums);
        }
      }
    });
  }
  return { groups, total };
}

// merge folds groups into one, keyed keys.
function merge(keys: string[], parts: (Group | undefined)[]): Group {
  const g: Group = { keys, total: zero(), buckets: new Map() };
  for (const p of parts) {
    if (!p) continue;
    add(g.total, p.total);
    for (const [b, s] of p.buckets) {
      let cell = g.buckets.get(b);
      if (!cell) g.buckets.set(b, (cell = zero()));
      add(cell, s);
    }
  }
  return g;
}

const isMeasure = (m: string) => m in VALUE;
const WINDOW = /^(\d+)([mhd])$/;
const MAX_WINDOW_MS = 9_223_372_036_854; // the longest time the server's clock type holds: 2^63 ns

// windowMs is a view's window in ms, as the server's windowDuration reads it (internal/api/views.go): a whole
// number followed by m, h or d, a day being 24 hours. NaN for anything else, and for one too long to hold.
function windowMs(w: string): number {
  const m = WINDOW.exec(w);
  const ms = m ? Number(m[1]) * { m: 60_000, h: HOUR, d: DAY }[m[2] as 'm' | 'h' | 'd'] : NaN;
  return ms <= MAX_WINDOW_MS ? ms : NaN;
}

// answer is the fixture's POST /admin/v1/query, the server's rules in small: the catalog, at most two
// by, the grammar, limit and the window limits, compare, order and saved. With empty the project has
// no calls: the same checks, columns and filters, no row, and every total 0.
export function answer(body: QuerySpec, now: number, views: SavedView[] = [], empty = false): { status?: number; body: unknown } {
  if (body.window !== undefined) return invalid('window is only for saved views: send since and until');
  let spec = body;
  if (body.saved) {
    const v = views.find((x) => x.name === body.saved && x.owner === ME) ?? views.find((x) => x.name === body.saved && x.owner === '');
    if (!v) return { status: 404, body: { error: { code: 'not_found', message: `no view ${body.saved}` } } };
    if (v.page === 'dashboard') return invalid(`view ${v.name} is a dashboard: it holds charts, not one query`);
    const sent = Object.fromEntries(Object.entries(body).filter(([k, x]) => k !== 'saved' && x !== undefined)) as QuerySpec;
    spec = { ...v.query, ...sent };
    if (spec.window && !sent.since) {
      const ms = windowMs(spec.window);
      if (Number.isNaN(ms)) return invalid(`view ${v.name}: query.window takes a duration like 1h or 7d`);
      spec.since = iso(now - ms);
      spec.until ??= iso(now);
    }
    delete spec.window;
  }

  const measures = spec.measures?.length ? spec.measures : ['calls'];
  for (const m of measures) if (!isMeasure(m)) return invalid(`unknown measure "${m}"`);
  const grains = measures.map((m) => MEASURES.find((x) => x.name === m)!.grain);
  if (spec.grain && spec.grain !== 'attempts' && spec.grain !== 'calls') return invalid(`grain must be attempts, calls, traces or spans, got "${spec.grain}"`);
  const grain = spec.grain || (grains.includes('calls') ? 'calls' : 'attempts');
  const wrong = measures.find((_, i) => grains[i] !== 'both' && grains[i] !== grain);
  if (wrong) return invalid(`${wrong} reads ${grain === 'calls' ? 'attempts' : 'calls'}: use grain ${grain === 'calls' ? 'attempts' : 'calls'}`);
  const by = spec.by ?? [];
  if (by.length > 2) return invalid('by takes at most two dimensions');
  for (const b of by) if (!BYS.some((x) => x.name === b)) return invalid(`unknown dimension "${b}"`);
  const filters = parseWhere(spec.where ?? '');
  if (typeof filters === 'string') return invalid(filters);
  const interval = spec.interval;
  if (interval && !['hour', 'day', 'week'].includes(interval)) return invalid('interval is hour, day or week');
  const limit = spec.limit || 10;
  if (limit < 0 || limit > 50) return invalid('limit is at most 50');
  const until = spec.until ? Date.parse(spec.until) : Math.floor(now / HOUR) * HOUR + HOUR;
  const since = spec.since ? Date.parse(spec.since) : until - DAY;
  if (Number.isNaN(since) || Number.isNaN(until)) return invalid('since and until are RFC 3339 times');
  if (until <= since) return invalid('until is after since');
  if (until - since > 400 * DAY) return invalid('a query reads at most 400 days');
  if (interval === 'hour' && until - since > 31 * DAY) return invalid('interval hour reads at most 31 days');
  const compare = spec.compare || '';
  const order = spec.order ?? '';
  const om = /^(-|delta:)?(.+)$/.exec(order || `-${measures[0]}`)!;
  const by1 = measures.indexOf(om[2]);
  if (by1 < 0) return invalid(`order ${order} names no measure of the query`);
  if (om[1] === 'delta:' && !compare) return invalid('order delta: needs compare');

  const shift = compare === 'week' ? 7 * DAY : until - since;
  const sum = (from: number, to: number) =>
    (empty ? { groups: new Map<string, Group>(), total: zero() } : sumUp(from, to, now, by, filters, interval));
  const cur = sum(since, until);
  const prev = compare ? sum(since - shift, until - shift) : undefined;
  const valuesOf = (s: Sums) => measures.map((m) => round(VALUE[m](s)));

  // Rank the keys by the order over the window, keep limit and fold the rest into _other.
  const id = (keys: string[]) => keys.join('\u0000');
  const score = (g: Group) => {
    const v = VALUE[om[2]](g.total);
    if (om[1] === 'delta:') return v - VALUE[om[2]](prev!.groups.get(id(g.keys))?.total ?? zero());
    return om[1] === '-' ? v : -v;
  };
  const ranked = [...cur.groups.values()].sort((a, b) => score(b) - score(a) || (id(a.keys) < id(b.keys) ? -1 : 1));
  const keep = by.length ? ranked.slice(0, limit) : ranked;
  const kept = new Set(keep.map((g) => id(g.keys)));
  const parts: { cur: Group; prev?: Group }[] = keep.map((g) => ({ cur: g, prev: prev?.groups.get(id(g.keys)) }));
  if (by.length && ranked.length > limit) {
    const other = by.map(() => '_other');
    parts.push({
      cur: merge(other, ranked.slice(limit)),
      prev: prev && merge(other, [...prev.groups.values()].filter((g) => !kept.has(id(g.keys)))),
    });
  }

  const rows: QueryRow[] = [];
  const row = (keys: string[], s: Sums, p?: Sums): QueryRow => {
    const r: QueryRow = { keys, values: valuesOf(s) };
    if (prev) {
      r.previous = valuesOf(p ?? zero());
      r.delta = r.values.map((v, i) => round((v ?? 0) - (r.previous![i] ?? 0)));
    }
    return r;
  };
  for (const { cur: g, prev: p } of parts) {
    if (!interval) {
      rows.push(row(g.keys, g.total, p?.total));
      continue;
    }
    for (const [b, s] of [...g.buckets.entries()].sort((x, y) => x[0] - y[0])) {
      rows.push(row([...g.keys, iso(b)], s, p?.buckets.get(bucketOf(b - shift, interval))));
    }
  }

  const result: QueryResult = {
    columns: [
      ...by.map((b) => ({ name: b, kind: 'key' as const })),
      ...(interval ? [{ name: interval, kind: 'time' as const }] : []),
      ...measures.map((m) => {
        const def = MEASURES.find((x) => x.name === m)!;
        return { name: m, kind: 'measure' as const, unit: def.unit, additive: def.additive };
      }),
    ],
    rows,
    totals: row([], cur.total, prev?.total),
    filters,
    source: 'raw',
    approximate: false,
  };
  return { body: result };
}

const ME = 'ana@example.com'; // the base fixtures' person
const NAME = /^[a-z0-9][a-z0-9._-]{0,127}$/;
const PRESETS: [string, string, string][] = [
  ['cost-by-operation', 'cost_usd', 'operation'],
  ['errors-by-vendor', 'errors', 'vendor'],
  ['p95-latency-by-model', 'latency_p95_ms', 'model'],
  ['cache-share-by-operation', 'cache_share', 'operation'],
  ['wasted-cost-by-vendor', 'wasted_cost_usd', 'vendor'],
  ['ttft-by-operation', 'ttft_p95_ms', 'operation'],
  ['unpriced-calls-by-model', 'unpriced_calls', 'model'],
  ['price-drift-by-model', 'price_drift', 'model'],
  ['cost-per-trace-by-name', 'cost_per_trace_usd', 'trace_name'],
  ['tool-errors-by-tool', 'failed_tool_calls', 'tool'],
  ['slowest-steps-by-name', 'step_latency_p95_ms', 'span_name'],
];

// startViews is the demo's list: the eleven presets, which have no updated_at, as bobr answers them, and two views of
// the signed-in person and one dashboard of theirs.
function startViews(): SavedView[] {
  const at = '2026-11-20T09:00:00Z';
  const view = (name: string, owner: string, query: QuerySpec): SavedView =>
    ({ project: 'demo', name, owner, page: 'analytics', query, updated_at: at, updated_by: owner });
  const preset = (name: string, query: QuerySpec): SavedView =>
    ({ project: 'demo', name, owner: '', page: 'analytics', query, updated_by: 'bobr' });
  const dashboard = (name: string, owner: string, charts: DashboardChart[]): SavedView =>
    ({ project: 'demo', name, owner, page: 'dashboard', query: {}, charts, updated_at: at, updated_by: owner });
  const support = 'operation:support.*';
  return [
    ...PRESETS.map(([name, m, b]) => preset(name, { measures: [m], by: [b] })),
    view('support-spend-week', ME, { measures: ['cost_usd'], by: ['model'], where: 'operation:support.*', window: '7d' }),
    view('slow-agents', ME, { measures: ['latency_p95_ms'], by: ['vendor'], where: 'group:agents', compare: 'previous' }),
    dashboard('support-costs', ME, [
      { title: 'Cost by model', type: 'line', query: { measures: ['cost_usd'], by: ['model'], where: support }, span: 2 },
      { title: 'Error rate', type: 'number', query: { measures: ['error_rate'], where: support }, span: 1 },
      { title: 'Calls by vendor', type: 'bar', query: { measures: ['calls'], by: ['vendor'], where: support }, span: 1 },
    ]),
  ];
}

const isPreset = (name: string) => PRESETS.some(([p]) => p === name);
const VIEW_PATH = /^\/admin\/v1\/views\/([^/?]+)(\?shared=true)?$/;

const PAGES = ['analytics', 'calls', 'traces', 'dashboard'];
const CHART_TYPES = ['line', 'bar', 'number', 'table'];
const MAX_CHARTS = 24;
const BODY_LIMIT = 64 << 10; // the server's viewBodyLimit

// A Shape is a Go type the server reads a PUT's body into: a string, an int, a bool, a time, a list of one
// shape, or a struct, named as Go's messages name it. omit marks the struct whose empty fields the server
// leaves out of its JSON (core.QuerySpec), so the demo stores and answers a query as the server does.
type Shape = 'string' | 'int' | 'bool' | 'time.Time' | readonly [Shape] | Struct;
interface Struct { go: string; fields: Record<string, Shape>; omit?: boolean }
const QUERY: Struct = {
  go: 'core.QuerySpec',
  omit: true,
  fields: {
    grain: 'string', measures: ['string'], by: ['string'], where: 'string', since: 'time.Time', until: 'time.Time', window: 'string',
    interval: 'string', compare: 'string', order: 'string', limit: 'int', raw: 'bool', saved: 'string',
  },
};
const CHART: Struct = { go: 'core.DashboardChart', fields: { title: 'string', type: 'string', query: QUERY, span: 'int' } };
const INPUT: Struct = { go: 'api.viewInput', fields: { page: 'string', query: QUERY, charts: [CHART], expected_updated_at: 'time.Time' } };
// expected_updated_at is '' when the body names none, or null.
interface ViewInput { page: string; query: QuerySpec; charts: DashboardChart[]; expected_updated_at: string }

const isStruct = (s: Shape): s is Struct => typeof s === 'object' && 'fields' in s;
const isList = (s: Shape): s is readonly [Shape] => Array.isArray(s);
const goType = (s: Shape): string => (isList(s) ? `[]${goType(s[0])}` : isStruct(s) ? s.go : s);
const jsonKind = (v: unknown) => (Array.isArray(v) ? 'array' : typeof v === 'boolean' ? 'bool' : typeof v);
const RFC3339 = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)$/;

// zeroOf is Go's zero value of a shape: what a field left out, or sent as null, holds.
function zeroOf(s: Shape): unknown {
  if (isList(s)) return [];
  if (isStruct(s)) return s.omit ? {} : Object.fromEntries(Object.entries(s.fields).map(([k, f]) => [k, zeroOf(f)]));
  return s === 'int' ? 0 : s === 'bool' ? false : '';
}
const isZero = (v: unknown) => v === '' || v === 0 || v === false || (Array.isArray(v) && !v.length);

// readInput reads the body of a PUT as the server's readJSON does (internal/api/errors.go), into the shape of its
// viewInput: a field the shape lacks is refused, null is the zero value, and a value of another type is refused
// in the words of Go's encoding/json. The first thing wrong in the body is the one named. It answers the
// input, or the message of the 400. Not copied: Go also takes a field's name in any case, and says which part
// of a time it could not read.
function readInput(text: string | undefined): ViewInput | string {
  if (!text?.trim()) return 'the body is empty; send a JSON object';
  if (new TextEncoder().encode(text).length > BODY_LIMIT) return `the body is larger than ${BODY_LIMIT} bytes`;
  let problem = '';
  const refuse = (message: string) => {
    problem ||= `the body is not the JSON this route takes: ${message}`;
  };
  const read = (shape: Shape, v: unknown, at: string, into: string): unknown => {
    const wrong = (kind = jsonKind(v)) => {
      refuse(`json: cannot unmarshal ${kind} into ${into} of type ${goType(shape)}`);
      return zeroOf(shape);
    };
    if (v === null) return zeroOf(shape);
    if (isList(shape)) return Array.isArray(v) ? v.map((x, i) => read(shape[0], x, `${at}.${i}`, `${at}.${i}`)) : wrong();
    if (isStruct(shape)) {
      if (typeof v !== 'object' || Array.isArray(v)) return wrong();
      const out = zeroOf(shape) as Record<string, unknown>;
      for (const [k, x] of Object.entries(v)) {
        if (!Object.hasOwn(shape.fields, k)) refuse(`json: unknown field "${k}"`);
        else out[k] = read(shape.fields[k], x, `${at}.${k}`, `Go struct field ${at}.${k}`);
      }
      // The fields in the struct's order, as the server writes them.
      return Object.fromEntries(Object.keys(shape.fields).filter((k) => k in out && !(shape.omit && isZero(out[k]))).map((k) => [k, out[k]]));
    }
    if (shape === 'int') return typeof v !== 'number' ? wrong() : Number.isInteger(v) ? v : wrong(`number ${v}`);
    if (shape === 'bool') return typeof v === 'boolean' ? v : wrong();
    if (typeof v !== 'string') return wrong();
    if (shape === 'time.Time' && !(RFC3339.test(v) && !Number.isNaN(Date.parse(v)))) refuse(`parsing time "${v}" as "2006-01-02T15:04:05Z07:00"`);
    return v;
  };
  let body: unknown;
  try {
    body = JSON.parse(text);
  } catch (e) {
    return `the body is not the JSON this route takes: ${(e as Error).message}`;
  }
  const input = read(INPUT, body, 'viewInput', 'Go value') as ViewInput;
  return problem || input;
}

// queryProblem is why a view or a chart cannot hold query, or '' when it can: the checks of the server's
// checkViewQuery (internal/api/views.go), in its order and its words. A by is a dimension of the first measure's
// grain, and never a key that only filters.
function queryProblem(query: QuerySpec): string {
  if (query.saved) return 'a view cannot name another view (query.saved)';
  const measures = query.measures ?? [];
  if (!measures.length) return 'query.measures needs at least one measure';
  const trace = (m: string) => TRACE_MEASURES.find((x) => x.name === m);
  for (const m of measures) if (!MEASURES.some((x) => x.name === m) && !trace(m)) return `unknown measure ${m}`;
  const by = query.by ?? [];
  if (by.length > 2) return 'query.by takes at most two dimensions';
  const grain = trace(measures[0])?.grain;
  const dimensions = grain ? TRACE_BYS.filter((b) => b.grain === grain) : BYS;
  for (const b of by) if (!dimensions.some((d) => d.name === b)) return `unknown dimension ${b}`;
  if (query.window && Number.isNaN(windowMs(query.window))) return 'query.window takes a duration like 1h or 7d';
  if (query.window && query.since) return 'a view takes window or since, not both';
  if (query.window && query.until) return 'a view takes window or until, not both';
  return '';
}

// viewProblem is why the body of a PUT cannot be stored, or '' when it can: the checks of the server's
// checkViewInput, in its order and its words. A dashboard holds charts and no query; any other page holds a query
// and no chart. A query whose every field is empty is no query: readInput has left those fields out.
function viewProblem(input: ViewInput): string {
  if (!PAGES.includes(input.page)) return 'page must be analytics, calls, traces or dashboard';
  if (input.page !== 'dashboard') return input.charts.length ? 'only a dashboard holds charts (page dashboard)' : queryProblem(input.query);
  if (Object.keys(input.query).length) return 'a dashboard holds charts, not a query';
  if (input.charts.length > MAX_CHARTS) return `a dashboard holds at most ${MAX_CHARTS} charts`;
  for (const [i, c] of input.charts.entries()) {
    if (!c.title.trim()) return `charts[${i}].title is empty`;
    if (!CHART_TYPES.includes(c.type)) return `charts[${i}].type must be line, bar, number or table`;
    if (c.span !== 1 && c.span !== 2) return `charts[${i}].span must be 1 or 2`;
    const problem = queryProblem(c.query);
    if (problem) return `charts[${i}]: ${problem}`;
  }
  return '';
}

// viewFixtures answers GET /admin/v1/views and PUT and DELETE /admin/v1/views/{name} from views,
// which PUT and DELETE change. A preset is never changed or deleted. A view of page dashboard keeps its charts.
// A PUT answers what the server's putView answers: the same checks in the same order, with its messages. So it
// refuses, 409, a dashboard over a view of one query of the same owner and name and the reverse, and with
// expected_updated_at a view that is no longer the one that was read. Each write stores a later updated_at.
export function viewFixtures(views: SavedView[] = startViews()): FixtureRoute[] {
  const forbidden = (message: string) => ({ status: 403, body: { error: { code: 'forbidden', message } } });
  const conflict = (message: string) => ({ status: 409, body: { error: { code: 'conflict', message } } });
  const isBoard = (page: string) => page === 'dashboard';
  return [
    {
      method: 'GET',
      path: '/admin/v1/views',
      reply: () => {
        const rank = (v: SavedView) => (isPreset(v.name) && v.owner === '' ? 0 : v.owner === '' ? 1 : 2);
        return { body: { views: [...views].sort((a, b) => rank(a) - rank(b) || (rank(a) ? a.name.localeCompare(b.name) : 0)) } };
      },
    },
    {
      method: 'PUT',
      path: VIEW_PATH,
      reply: (req, m) => {
        const name = decodeURIComponent(m![1]);
        const owner = m![2] ? '' : ME;
        if (!NAME.test(name)) return invalid("a view name is 1 to 128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit");
        if (owner === '' && isPreset(name)) return forbidden('presets cannot be changed');
        const input = readInput(req.body);
        if (typeof input === 'string') return invalid(input);
        const problem = viewProblem(input);
        if (problem) return invalid(problem);
        const i = views.findIndex((v) => v.name === name && v.owner === owner);
        const was = i < 0 ? undefined : views[i];
        // The store's refusals (internal/store's viewRefusal), in its order and its words.
        if (!was && input.expected_updated_at) return conflict(`view ${name} was deleted since it was read`);
        if (was && isBoard(was.page) && !isBoard(input.page)) {
          return conflict(`view ${name} is a dashboard: a view of one query does not replace it; pick another name, or delete the dashboard first`);
        }
        if (was && !isBoard(was.page) && isBoard(input.page)) {
          return conflict(`view ${name} is a view of the ${was.page} page, not a dashboard: a dashboard does not replace it; pick another name, or delete the view first`);
        }
        if (was && input.expected_updated_at && Date.parse(input.expected_updated_at) !== Date.parse(was.updated_at ?? '')) {
          return conflict(`view ${name} was changed by another write since it was read`);
        }
        // Never the updated_at it replaces, also under a test's stopped clock: the next writer's check needs it to move.
        const at = Math.max(Date.now(), was?.updated_at ? Date.parse(was.updated_at) + 1 : 0);
        const view: SavedView = {
          project: 'demo', name, owner, page: input.page as SavedView['page'], query: input.query,
          ...(input.charts.length ? { charts: input.charts } : {}), updated_at: new Date(at).toISOString(), updated_by: ME,
        };
        if (i < 0) views.push(view);
        else views[i] = view;
        return { body: view };
      },
    },
    {
      method: 'DELETE',
      path: VIEW_PATH,
      reply: (_req, m) => {
        const name = decodeURIComponent(m![1]);
        const owner = m![2] ? '' : ME;
        if (owner === '' && isPreset(name)) return forbidden('presets cannot be deleted');
        const i = views.findIndex((v) => v.name === name && v.owner === owner);
        if (i < 0) return { status: 404, body: { error: { code: 'not_found', message: `no view ${name}` } } };
        views.splice(i, 1);
        return { body: { name, deleted: true } };
      },
    },
  ];
}

// analyticsFixtures are the query and the views over one list of views, so a saved view runs.
export function analyticsFixtures(): FixtureRoute[] {
  const views = startViews();
  return [
    {
      method: 'POST',
      path: '/admin/v1/query',
      reply: (req) => {
        let spec: QuerySpec;
        try {
          spec = JSON.parse(req.body ?? '{}') as QuerySpec;
        } catch {
          return invalid('the body is not JSON');
        }
        return answer(spec, Date.now(), views, emptyDemo());
      },
    },
    ...viewFixtures(views),
  ];
}

export const fixtures: FixtureRoute[] = analyticsFixtures();
