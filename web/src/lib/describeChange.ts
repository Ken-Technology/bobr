// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// describeChange says what a change did to a registry object, one sentence a line: the editor's review, the
// history and the revert preview all read it. A name or an identifier value is in backticks, which ChangeLine
// draws in mono. A value it cannot say in a few words is never written as JSON: its line says only what changed
// ("Changed the mapping for `chat` calls."). Tiers count from 0 everywhere in bobr, so a sentence names a tier by
// its place instead of its number: tier 0 is "the first tier".
import { type AlertSpec, OVER, valueText, windowWords } from '../screens/alerts/alerts';
import { RULE_KINDS, RULE_WORDS } from '../screens/upstream/rules';
import type { EntityKind } from '../ui/EntityLink';
import { count, dateShort, duration, money, percent, timeOfDay } from './format';
import { lookup } from './lookup';
import { priceUsd, specKey } from './objects';

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);
const same = (a: unknown, b: unknown) => specKey(a) === specKey(b);
// unset is how a stored value reads: null and "" mean not set, as the server reads them.
const unset = (v: unknown) => v === undefined || v === null || v === '';

// code is s as a name in a sentence: in backticks, with any backtick in it made a quote so ChangeLine can split it.
export const code = (s: string): string => '`' + s.replace(/`/g, "'") + '`';

// NAME_KEYS are the spec keys whose value names objects of the project, and of what kind: a string, or a list of
// them (what a budget counts, the channels an alert notifies). A prompt is named by a string or by its settings
// block ({ name, label, version }), whose label and version are no name.
const NAME_KEYS: Record<string, EntityKind> = {
  vendor: 'vendor', vendors: 'vendor',
  model: 'model', models: 'model', budget_model: 'model', switch_to: 'model', current: 'model', panel: 'model',
  group: 'group', groups: 'group', operation: 'operation', operations: 'operation', tenant: 'tenant', caller: 'caller',
  prompt: 'prompt', dataset: 'dataset', judge: 'judge', rubric: 'label', suite: 'suite', family: 'family',
  notify: 'channel', cache_notify: 'channel',
};

// OWN_NAME are the kinds of change whose spec may hold the object's own name (a key's), which is then a name of
// that kind: every kind of change that is an object with a page of its own.
const OWN_NAME: Record<string, EntityKind> = {
  operation: 'operation', group: 'group', model: 'model', vendor: 'vendor', prompt: 'prompt', budget: 'budget', dataset: 'dataset',
  judge: 'judge', alert: 'alert', suite: 'suite', family: 'family', key: 'key', channel: 'channel', experiment: 'experiment',
};

// FREE_MAPS are the spec keys whose own keys a person or a vendor picks (a vendor's query parameters and headers, its
// id map, mappings and samples, a project's members, a prompt's labels, a budget's buckets and former names): a key
// in them named model or vendor is no name of the project.
const FREE_MAPS = new Set(['query', 'headers', 'map', 'mapping', 'samples', 'members', 'labels', 'bucket_limits', 'former_names']);

// namesIn is each object of the project a change's specs name, by the keys that hold them: a route entry's vendor,
// an operation's group, model and prompt, the models a caller may pick, a vendor order, an override's tenant, a
// suite's dataset, a judge's rubric, what a budget counts and the channels it notifies. kind is the kind of the
// changed object, when the caller knows it: its own name in the spec (a key's) is then a name too. A sentence of
// the change writes such a name in backticks, and ChangeLine sets the ones this holds in the text face, as links
// where the line links. A catalog identity (acme/swift-4), a pattern (support.*), a vendor's own id
// (vendor_model), an address and a secret's reference are no object of the project: they stay in the code font.
export function namesIn(before: unknown, after: unknown, kind?: string): Map<string, EntityKind> {
  const names = new Map<string, EntityKind>();
  const put = (v: unknown, as: EntityKind) => {
    if (typeof v === 'string' && v && !/[/*]/.test(v) && !names.has(v)) names.set(v, as);
  };
  const walk = (v: unknown): void => {
    if (Array.isArray(v)) return v.forEach(walk);
    if (!isObj(v)) return;
    for (const [k, x] of Object.entries(v)) {
      if (FREE_MAPS.has(k)) continue;
      const as = lookup(NAME_KEYS, k);
      if (!as) walk(x);
      else if (as === 'prompt' && isObj(x)) put(x.name, as);
      // A list under such a key is the names themselves, or objects that hold them (the models a caller may pick).
      else if (Array.isArray(x)) x.forEach((e) => (typeof e === 'string' ? put(e, as) : walk(e)));
      else if (isObj(x)) walk(x);
      else put(x, as);
    }
  };
  const own = kind === undefined ? undefined : lookup(OWN_NAME, kind);
  for (const side of [before, after]) {
    if (own && isObj(side)) put(side.name, own);
    walk(side);
  }
  return names;
}

const ORDINALS = ['first', 'second', 'third', 'fourth', 'fifth', 'sixth', 'seventh', 'eighth', 'ninth', 'tenth'];

// ordinal is the place of tier i, counted from 0: 0 is "first", 9 is "tenth", 10 is "11th", 20 is "21st".
export function ordinal(i: number): string {
  if (i < ORDINALS.length) return ORDINALS[i];
  const n = i + 1;
  const teen = n % 100 >= 11 && n % 100 <= 13;
  return `${n}${teen ? 'th' : (['th', 'st', 'nd', 'rd'][n % 10] ?? 'th')}`;
}

// andList joins words as a sentence does: "a", "a and b", "a, b and c".
export function andList(items: string[]): string {
  return items.length < 2 ? items.join('') : `${items.slice(0, -1).join(', ')} and ${items[items.length - 1]}`;
}

// FAILURE_WORDS name each failure kind of a route rule (RouteVendor.on), as "a timeout" reads in "On a timeout".
export const FAILURE_WORDS: Record<string, string> = {
  rate_limit: "the vendor's rate limit", server_error: 'a server error', timeout: 'a timeout', empty_output: 'an empty answer',
  bad_output: 'a bad answer', billing: 'a billing error', refused: 'a refusal', auth: 'a refused key', bad_request: 'a bad request',
  canceled: 'a canceled call', circuit_open: 'a paused vendor', limited: "bobr's own limit", context_length: 'a prompt too long for the model',
  unavailable: 'a model the vendor no longer serves', budget: 'a budget', expired: 'an expired batch row', privacy: 'a privacy requirement',
};

// ACTION_WORDS say each action of a route rule.
export const ACTION_WORDS: Record<string, string> = {
  retry: 'retry the same vendor', next_vendor: 'try another vendor of the tier', next_tier: 'go to the next tier', stop: 'stop the call',
};

// A Say writes a stored value in words, or undefined when a few words cannot say it. spec is the side of the
// change the value comes from, for a value whose unit another field sets (a budget's limit and its metric).
type Say = (v: unknown, spec: Obj) => string | undefined;

// A Field is how one path reads. label names it ("the model"); {*} in it is the path's map key, written by key
// (code by default); {who} is the route entry, for an entry's fields. to holds a whole sentence for a new value,
// keyed by String(value), dflt being what an absent value means. zero: 0 or an empty list means not set. whole: a
// value said whole, never path by path.
interface Field {
  label: string;
  say?: Say;
  to?: Record<string, string>;
  dflt?: unknown;
  zero?: true;
  whole?: true;
  key?(k: string): string;
}
type Table = [pattern: string, field: Field][];

// spaced writes a key as words; a backtick in it becomes a quote, so ChangeLine draws no stray mono.
const spaced = (s: string) => s.replace(/_/g, ' ').replace(/`/g, "'");
const quote = (s: string) => `"${(s.length > 60 ? `${s.slice(0, 60)}...` : s).replace(/`/g, "'")}"`;

// plain says a string as a name when it is one, else quoted; a number with commas; a list of either joined.
const plain: Say = (v) => {
  if (typeof v === 'string') return /^[\w.:/@+-]{1,128}$/.test(v) ? code(v) : quote(v);
  if (typeof v === 'number') return Number.isInteger(v) ? count(v) : String(v);
  if (typeof v === 'boolean') return v ? 'on' : 'off';
  if (Array.isArray(v) && v.every((x) => typeof x === 'string' || typeof x === 'number')) {
    return v.length ? andList(v.map((x) => plain(x, {})!)) : 'none';
  }
  return undefined;
};
// text says free text a person wrote (a note, evidence): always quoted, cut at 60 characters.
const text: Say = (v) => (typeof v === 'string' ? quote(v) : undefined);
// words says a value through a table of words, and any other value as plain says it.
const words = (table: Record<string, string>): Say => (v, s) => {
  if (Array.isArray(v) && v.length && v.every((x) => typeof x === 'string')) return andList(v.map((x) => (Object.hasOwn(table, x) ? table[x] : code(x))));
  return typeof v === 'string' && Object.hasOwn(table, v) ? table[v] : plain(v, s);
};
const num = (f: (n: number) => string): Say => (v) => (typeof v === 'number' ? f(v) : undefined);
// NB is the no-break space lib/format.ts writes between a number and its unit, so the two never part at the end
// of a line.
const NB = '\u00a0';
// timeSpan is a time in its largest whole unit: "1.5 s", "30 s", "2 min", "1 h", "7 days". A number and its unit
// have that space between them, as duration's have.
export function timeSpan(ms: number): string {
  const day = 86_400_000;
  if (ms >= day && ms % day === 0) return `${count(ms / day)} ${ms === day ? 'day' : 'days'}`;
  if (ms >= 3_600_000 && ms % 3_600_000 === 0) return `${count(ms / 3_600_000)}${NB}h`;
  if (ms >= 60_000 && ms % 60_000 === 0) return `${count(ms / 60_000)}${NB}min`;
  return duration(ms);
}
const ms = num(timeSpan);
const secs = num((s) => timeSpan(s * 1000));
const days = num((d) => `${count(d)} ${d === 1 ? 'day' : 'days'}`);
const usd = num(priceUsd);
// muteEnd is when a mute ends, in the person's time zone, as the alerts panel and its bulk review say it:
// "Dec 19, 00:00". A value that is not a time stays as written, as a name.
export const muteEnd = (t: string): string => (Number.isNaN(Date.parse(t)) ? code(t) : `${dateShort(t)}, ${timeOfDay(t).slice(0, 5)}`);
// alertTime is an alert's window, hold or repeat in words, as the alert list says it: "10 minutes". A value the
// form would not write ("1h30m") stays as written.
const alertTime: Say = (v) => (typeof v !== 'string' ? undefined : /^\d+[smh]$/.test(v) ? windowWords(v) : code(v));
// threshold is an alert's condition value in the unit of that side's measure, or a percent change with compare.
const threshold: Say = (v, s) => (typeof v === 'number' && typeof s.measure === 'string' ? valueText(v, s as unknown as AlertSpec) : plain(v, s));
// The upstream rules as the vendor form and Settings > Upstream changes offer them, in a sentence: "apply automatically".
const lower = (s: string) => s.charAt(0).toLowerCase() + s.slice(1);
const rule = words(Object.fromEntries(Object.entries(RULE_WORDS).map(([k, w]) => [k, lower(w)])));
const levels = words({ none: 'none', minimal: 'minimal', low: 'low', medium: 'medium', high: 'high', max: 'max' });
const TYPES = words(Object.fromEntries(['chat', 'embedding', 'rerank', 'transcription', 'speech', 'image', 'video', 'ocr', 'evaluation', 'external', 'realtime'].map((t) => [t, t])));
const DIMS: Record<string, string> = { vendor: 'vendors', model: 'models', group: 'groups', operation: 'operations', tenant: 'tenants', payer: 'payers' };
const dims = (k: string) => DIMS[k] ?? spaced(k);
const turned = (label: string) => ({ true: `Turned on ${label}.`, false: `Turned off ${label}.` });
const declares = (label: string) => ({ true: `Now declares ${label}.`, false: `No longer declares ${label}.` });

// SETTINGS is one settings block, as an operation, a group, an override, a variant and the project's defaults hold it.
const SETTINGS: Table = [
  ['model', { label: 'the model' }],
  ['vendors', { label: 'the vendor order', zero: true, say: (v) => (Array.isArray(v) ? v.map((x) => code(String(x))).join(', then ') : undefined) }],
  ['thinking', { label: 'the thinking level', say: levels }],
  ['max_tokens', { label: 'the max tokens', zero: true }],
  ['temperature', { label: 'the temperature' }],
  ['prompt', {
    label: 'the prompt', whole: true,
    say: (v) => (isObj(v) && typeof v.name === 'string'
      ? code(v.name) + (v.label ? ` at label ${code(String(v.label))}` : v.version ? ` version ${count(Number(v.version))}` : '') : undefined),
  }],
  ['cache.response', { label: 'the response cache', to: turned('the response cache'), dflt: false }],
  ['cache.ttl_seconds', { label: 'the time a cached response is kept', zero: true, say: secs }],
  ['cache.scope', { label: 'the sharing of cached responses', say: words({ tenant: 'each tenant apart', project: 'every tenant of the project' }) }],
  ['cache.sampling', { label: 'the answer sharing for sampled calls', to: turned('the answer sharing for sampled calls'), dflt: false }],
  ['cache.buckets', { label: 'the answers kept per cache key' }],
  ['cache.ignore_fields', { label: 'the request fields the cache ignores' }],
  ['cache.plan', { label: 'the prompt-cache plans', say: words({ auto: 'auto', off: 'off' }) }],
  ['cache.hold_ms', { label: 'the wait for the first call of a prompt to warm the cache', say: ms }],
  ['cache.predict', { label: 'the recording of prompt shapes for cache prediction', to: turned('the recording of prompt shapes for cache prediction'), dflt: true }],
  ['capture', { label: 'the capture of request and response text', to: turned('the capture of request and response text'), dflt: false }],
  ['eval_gate', { label: 'the eval gate', say: words({ required: 'required', advisory: 'advisory', off: 'off' }) }],
  ['privacy.zdr', { label: 'the zero data retention requirement', to: turned('the zero data retention requirement'), dflt: false }],
  ['privacy.no_training', { label: 'the no-training requirement', to: turned('the no-training requirement'), dflt: false }],
  ['privacy.regions', { label: 'the allowed regions' }],
  ['picks', {
    label: 'the models a caller may pick', whole: true,
    say: (v) => (isObj(v) ? (Array.isArray(v.models) && v.models.length
      ? andList(v.models.filter(isObj).map((m) => code(String(m.model)) + (m.own_key ? ' (own key)' : ''))) : 'none') : undefined),
  }],
  ['tenant_keys', { label: 'the use of tenant keys', say: words({ use: 'where the tenant has one', required: 'required', off: 'off' }) }],
  ['flex.min_deadline_ms', { label: 'the shortest deadline that runs on flex first', say: ms }],
];

// under puts a table under prefix, each label changed by relabel.
function under(prefix: string, table: Table, relabel: (l: string) => string = (l) => l): Table {
  return table.map(([p, f]) => {
    const label = relabel(f.label);
    const to = f.to && Object.fromEntries(Object.entries(f.to).map(([k, t]) => [k, t.replace(f.label, () => label)]));
    return [`${prefix}.${p}`, { ...f, label, to }];
  });
}
const asDefault = (l: string) => l.replace(/^the /, 'the default ');

const PRICE: Table = [
  ['input', { label: 'the input price', say: usd }], ['output', { label: 'the output price', say: usd }],
  ['cache_read', { label: 'the cache read price', say: usd }], ['cache_write', { label: 'the cache write price', say: usd }],
  ['cache_write_long', { label: 'the 1-hour cache write price', say: usd }], ['reasoning', { label: 'the reasoning price', say: usd }],
  ['audio_input', { label: 'the audio input price', say: usd }], ['image_input', { label: 'the image input price', say: usd }],
  ['audio_output', { label: 'the audio output price', say: usd }], ['image_output', { label: 'the image output price', say: usd }],
  ['per_unit', { label: 'the unit price', say: usd }], ['unit_kind', { label: 'the unit', say: words({}) }],
  ['unit_name', { label: 'the vendor unit name' }], ['unit_rules', { label: 'the unit prices by call facts', whole: true, say: () => undefined }],
  ['included', { label: 'the plan', to: { true: 'Marked the price as paid by a plan: each call costs $0.00.', false: 'The price is no longer paid by a plan.' }, dflt: false }],
  ['source_url', { label: 'the price source' }], ['as_of', { label: 'the price date' }],
  ['source', { label: 'where the price comes from', say: words({ manual: 'set by hand', catalog: 'the catalog', listing: "the vendor's listing", carried: 'carried over' }) }],
];

const CAPABILITIES: Table = [
  ['thinking_levels', { label: 'the thinking levels', say: levels }],
  ['thinking_budgets.*', { label: 'the thinking budget for {*}', say: num((n) => `${count(n)} tokens`) }],
  ['tools', { label: 'tool calls', to: declares('tool calls'), dflt: false }],
  ['json_schema', { label: 'JSON schema output', to: declares('JSON schema output'), dflt: false }],
  ['streaming', { label: 'streaming', to: declares('streaming'), dflt: false }],
  ['prompt_cache', { label: 'a prompt cache', to: declares('a prompt cache'), dflt: false }],
  ['no_temperature', { label: 'that it takes no temperature', to: declares('that it takes no temperature'), dflt: false }],
  ['max_output_tokens', { label: 'the most output tokens', zero: true }],
  ['context_window', { label: 'the context window', zero: true, say: num((n) => `${count(n)} tokens`) }],
];

const PRIVACY: Table = [
  ['zdr', { label: 'the zero data retention claim', say: words({ account: "every call on the operator's account", request: 'on request' }) }],
  ['no_training', { label: 'the no-training claim', say: words({ account: "every call on the operator's account", request: 'on request' }) }],
  ['regions', { label: 'the regions claimed' }],
  ['evidence', { label: 'the evidence for the claims', say: text }],
  ['request', { label: 'what a request adds for the claims', whole: true, say: () => undefined }],
];

const at = (l: string) => `${l} at {who}`;
// ENTRY is one route entry. vendor and lane are who it is, so they are never a line of their own; credential and
// send are set by bobr and never written.
const ENTRY: Table = [
  ['vendor_model', { label: 'the vendor model at {who}' }],
  ['weight', { label: 'the weight of {who}', dflt: 1, zero: true, say: num((n) => count(n || 1)) }],
  ['limits.concurrency', { label: 'the concurrency limit of {who}', zero: true, say: num((n) => `${count(n)} at once`) }],
  ['limits.rpm', { label: 'the request limit of {who}', zero: true, say: num((n) => `${count(n)} a minute`) }],
  ['limits.tpm', { label: 'the token limit of {who}', zero: true, say: num((n) => `${count(n)} tokens a minute`) }],
  ['on.*', { label: 'the rule for {*} at {who}', key: (k) => lookup(FAILURE_WORDS, k) ?? code(k), say: words(ACTION_WORDS) }],
  ['timeout_ms', { label: 'the timeout of {who}', zero: true, say: ms }],
  ['first_token_ms', { label: 'the wait for the first output at {who}', zero: true, say: ms }],
  ['first_answer_ms', { label: 'the wait for the first answer text at {who}', zero: true, say: ms }],
  ['idle_ms', { label: 'the longest gap between chunks at {who}', zero: true, say: ms }],
  ['retry_ms', { label: 'how long {who} may be retried', zero: true, say: ms }],
  ['max_tokens', { label: 'the max tokens cap at {who}', zero: true }],
  ['reasoning', { label: 'the thinking level sent to {who}', say: levels }],
  ['max_input_tokens', { label: 'the input limit of {who}', zero: true, say: num((n) => `${count(n)} tokens`) }],
  ['rate_limit', { label: 'the rate limit at {who}' }],
  ['no_temperature', {
    label: 'the temperature at {who}', dflt: '',
    to: { true: "{who} no longer gets the call's temperature.", false: "{who} now always gets the call's temperature.", '': '{who} now gets the temperature when its capabilities take one.' },
  }],
  ['service_tier', { label: 'the service tier asked of {who}' }],
  ['speed', { label: 'the speed asked of {who}', say: words({ fast: 'fast' }) }],
  ['via', { label: 'the call type {who} serves through', say: words({ chat: 'chat' }) }],
  ['body', { label: 'the body fields sent to {who}', whole: true, say: () => undefined }],
  // An entry's price source reads as what the entry now does; the model's own (MODEL) keeps "Set where the price
  // comes from to ...". Empty means set by hand.
  ...under('price', PRICE.filter(([p]) => p !== 'source'), at),
  ['price.source', {
    label: 'where the price comes from at {who}', dflt: '',
    to: {
      '': '{who} now has its price set by hand.', manual: '{who} now has its price set by hand.',
      catalog: '{who} now takes its price from the catalog.', listing: "{who} now takes its price from the vendor's listing.",
      carried: '{who} now keeps a price carried over from before.',
    },
  }],
  ...under('capabilities', CAPABILITIES, at),
  ...under('privacy', PRIVACY, at),
  // readable_at would read "the prompt cache readable at at": it says when instead. Empty means end.
  ['prompt_cache_rules.readable_at', {
    label: 'when the prompt cache can be read at {who}', dflt: 'end', say: words({ end: 'once the answer ends', first_byte: 'from the first byte' }),
  }],
  ['prompt_cache_rules.*', { label: 'the prompt cache {*} at {who}', key: spaced }],
  ['dialect.*', { label: 'the {*} dialect at {who}', key: spaced }],
];

const POOL: Table = [
  ['initial', { label: 'the limit a new vendor starts at in {tier}', zero: true, say: num((n) => `${count(n)} at once`) }],
  ['min', { label: 'the lowest limit in {tier}', zero: true, say: num((n) => `${count(n)} at once`) }],
  ['queue_ms', { label: 'the longest wait for a free vendor in {tier}', zero: true, say: ms }],
];

const OPERATION: Table = [
  ['group', { label: 'the group' }],
  ['type', { label: 'the type', say: TYPES }],
  ['sensitive', { label: 'sensitive', to: { true: 'Marked the operation sensitive: bobr stores none of its text.', false: 'The operation is no longer marked sensitive.' }, dflt: false }],
  ...under('settings', SETTINGS),
  ['budget_model', { label: 'the model calls switch to when a budget is spent' }],
  ['no_batch', { label: 'batch', to: { true: 'The operation now refuses batch jobs.', false: 'The operation takes batch jobs again.' }, dflt: false }],
];

const GROUP: Table = [...under('settings', SETTINGS), ['owners', { label: 'the owners' }]];

const OVERRIDE: Table = [
  ['tenant', { label: 'the tenant' }], ['entity', { label: 'the entity' }],
  ['operation', { label: 'the operation it applies to' }], ['group', { label: 'the group it applies to' }],
  ...under('settings', SETTINGS),
];

const PROJECT: Table = [
  ...under('defaults', SETTINGS, asDefault),
  ...RULE_KINDS.map(({ kind, label }): [string, Field] => [`catalog.upstream.${kind}`, { label: `the rule for ${lower(label)}`, say: rule }]),
  ['members.*', { label: 'the role of {*}', say: words({ read: 'read', change: 'change', admin: 'admin' }) }],
  ['admin_only', { label: 'the operations and groups only an admin may change' }],
  ['capture_days', { label: 'how long captures are kept', zero: true, say: days }],
  ['verdict_days', { label: 'how long verdicts are kept', zero: true, say: days }],
  ['change_webhook_url', { label: 'the change webhook address' }],
  ['webhook_secret_ref', { label: 'the secret that signs change webhooks' }],
  ['cache_max_bytes', { label: 'the most bytes the response cache keeps', zero: true, say: num((n) => `${count(n)} bytes`) }],
  ['cache_max_ttl_seconds', { label: 'the longest a cached response may be kept', zero: true, say: secs }],
  ['cache_hot_share', { label: "the response cache's hot share", say: num(percent) }],
  ['cache_warm_share', { label: "the response cache's warm share", say: num(percent) }],
  ['cache_fingerprint_days', { label: 'how long cache fingerprints are kept', zero: true, say: days }],
  ['cache_notify', { label: 'the channels cache alerts go to' }],
  ['ab.report_every_seconds', { label: 'how often an A/B test reports', zero: true, say: secs }],
  ['ab.max_running', { label: 'the most A/B tests that run at once', zero: true }],
  ['ab.notify', { label: 'the channels A/B results go to' }],
  ['ab.replay_cap_usd', { label: 'the spending cap of an A/B replay', zero: true, say: num(money) }],
];

const MODEL: Table = [
  ['family', { label: 'the family' }], ['catalog', { label: 'the catalog identity' }], ['aliases', { label: 'the aliases' }],
  ['types', { label: 'the types', say: TYPES }],
  ...under('price', PRICE),
  ...under('capabilities', CAPABILITIES),
  ['reserve_ms', { label: 'the time kept for the last tier', zero: true, say: ms }],
];

const VENDOR: Table = [
  ['adapter', { label: 'the adapter' }], ['base_url', { label: 'the address' }],
  ['key_ref', { label: 'the secret that holds the key' }], ['key_header', { label: 'the header the key goes in' }],
  ['auth', { label: 'how bobr signs in' }], ['region', { label: 'the region' }], ['service', { label: 'the service' }],
  ['platform', { label: 'the platform' }], ['project', { label: 'the cloud project' }],
  ['headers.*', { label: 'the header {*}' }], ['query.*', { label: 'the query parameter {*}' }],
  ['max_tokens_field', {
    label: 'the field max tokens goes in', dflt: 'max_tokens',
    to: { max_tokens: 'Now sends max tokens as `max_tokens`.', max_completion_tokens: 'Now sends max tokens as `max_completion_tokens`.' },
  }],
  ['dialect.*', { label: 'the {*} dialect', key: spaced }],
  ...under('privacy', PRIVACY),
  ['mapping.*', { label: 'the mapping for {*} calls', whole: true, say: () => undefined }],
  ['samples', { label: 'the sample requests', whole: true, say: () => undefined }],
  // Absent is the catalog; manual means bobr never writes a catalog price there (newPrice in pass_facts.go).
  ['catalog.prices', { label: 'where its prices come from', dflt: 'catalog', to: {
    manual: 'Set its prices by hand: bobr never writes a catalog price for this vendor.', catalog: 'Its prices may come from the catalog again.' } }],
  ['catalog.*', { label: 'the catalog {*}', key: spaced }],
  // A vendor's own upstream rule wins over the project's; removing it leaves the project's in force.
  ...RULE_KINDS.map(({ kind, label }): [string, Field] => [`upstream.${kind}`, {
    label: `its own rule for ${lower(label)}`, say: rule, to: { '': `Now follows the project's rule for ${lower(label)}.` },
  }]),
  ['batch.*', { label: 'the batch {*}', key: spaced }],
  ['otel_provider', { label: 'the provider name in traces' }],
];

const amount: Say = (v, s) => (typeof v !== 'number' ? undefined
  : s.metric === 'tokens' ? `${count(v)} tokens` : s.metric === 'calls' ? `${count(v)} calls` : money(v));
const BUDGET: Table = [
  ['match.*', { label: 'the {*} it counts', key: dims }], ['exclude.*', { label: 'the {*} it leaves out', key: dims }],
  ['split_by', { label: 'what it splits the limit by', say: words(DIMS) }],
  ['metric', { label: 'what it counts', dflt: 'usd', say: words({ usd: 'dollars', tokens: 'tokens', calls: 'calls' }) }],
  ['limit', { label: 'the limit', say: amount }],
  ['bucket_limits.*', { label: 'the limit for {*}', say: amount }],
  ['window', { label: 'the window', say: words({ day: 'one day', week: 'one week', month: 'one month', total: 'one fixed period' }) }],
  ['starts_at', { label: 'when the period starts' }], ['timezone', { label: 'the time zone' }],
  ['alert_at', { label: 'the alert points', say: (v) => (Array.isArray(v) ? `${andList(v.map((x) => percent(Number(x))))} of the limit` : undefined) }],
  ['notify', { label: 'the channels its alerts go to' }],
  ['mode', { label: 'the mode', dflt: 'enforce', to: { enforce: 'The budget now acts on calls.', observe: 'The budget now only counts and alerts.' } }],
  ['hard', { label: 'hard', dflt: false, to: { true: 'Made the budget hard: it refuses a call that would spend past its limit.', false: 'Made the budget soft: it never blocks a call.' } }],
  ['switch_to', { label: 'the model calls switch to when it is spent' }],
  ['fail', {
    label: 'what it does when bobr cannot read it', dflt: '',
    to: { open: 'When bobr cannot read the budget, calls now go through.', closed: 'When bobr cannot read the budget, calls are now refused.', '': 'When bobr cannot read the budget, a soft one now lets calls through and a hard one refuses them.' },
  }],
  ['exempt', {
    label: 'the exemptions', whole: true,
    say: (v) => (Array.isArray(v) ? (v.length ? andList(v.filter(isObj).map((e) => `${plain(e.models, {})} until ${plain(e.until, {})}`)) : 'none') : undefined),
  }],
  ['note', { label: 'the note', say: text }],
];

// An alert's comparison reads as its form and its list write it (OVER): over and under.
const ALERT: Table = [
  ['measure', { label: 'the measure' }], ['where', { label: 'the filter' }], ['by', { label: 'what it splits by' }],
  ['window', { label: 'the window', say: alertTime }],
  ['condition', { label: 'the condition', whole: true, say: (v, s) => (isObj(v) ? `${OVER[String(v.op)] ?? plain(v.op, {})} ${threshold(v.value, s)}` : undefined) }],
  ['compare', { label: 'what it compares with', say: words({ previous: 'the window before', week: 'the same window a week earlier' }) }],
  ['min_calls', { label: 'the fewest calls it decides on' }],
  ['for', { label: 'how long the condition must hold', say: alertTime }], ['repeat', { label: 'how often it notifies again', say: alertTime }],
  ['notify', { label: 'the channels it notifies' }],
  ['severity', { label: 'the severity', dflt: 'warning', say: words({ warning: 'warning', critical: 'critical' }) }],
  ['mute_reason', { label: 'the mute note', say: text }],
  ['disabled', { label: 'disabled', dflt: false, to: { true: 'Turned the alert off.', false: 'Turned the alert back on.' } }],
];

const RATE_LIMIT: Table = [
  ['match.*', { label: 'the {*} it counts', key: dims }], ['exclude.*', { label: 'the {*} it leaves out', key: dims }],
  ['split_by', { label: 'what it splits by', say: words(DIMS) }],
  ['rpm', { label: 'the limit', say: num((n) => `${count(n)} a minute`) }],
  ['bucket_limits.*', { label: 'the limit for {*}', say: num((n) => `${count(n)} a minute`) }],
  ['wait_ms', { label: 'how long a call may wait for room', zero: true, say: ms }],
  ['no_tenant', { label: 'calls with no tenant', dflt: 'skip', to: { skip: 'Calls that name no tenant are no longer counted.', count: 'Calls that name no tenant now count, in one bucket.' } }],
  ['mode', { label: 'the mode', dflt: 'enforce', to: { enforce: 'The rate limit now holds calls to the limit.', observe: 'The rate limit now only counts and reports.' } }],
  ['at', { label: 'where it counts', dflt: 'call', to: { call: 'The rate limit now counts each call once, before a vendor is picked.', entry: 'The rate limit now counts each try at the route entries that name it.' } }],
  ['note', { label: 'the note', say: text }],
];

// SUITE names a suite's fields as the suite editor does: its scorers are its checks, its repeats how many times each
// case runs. The rest read by their own words.
const SUITE: Table = [
  ['operation', { label: 'the operation' }], ['dataset', { label: 'the dataset' }],
  ['scorers', { label: 'the checks', whole: true, say: () => undefined }],
  ['repeats', { label: 'how many times each case runs', zero: true }],
  ['cap_usd', { label: 'the spend cap', zero: true, say: num(money) }],
];

// FAMILY names a family's fields as the family form does. follow "" is off on the server, as "off" is, so a write
// between the two says nothing.
const FAMILY: Table = [
  ['catalog_family', { label: 'the catalog family' }],
  ['current', { label: 'the model it runs' }],
  ['follow', {
    label: 'following', dflt: 'off',
    to: { latest: 'Now follows each new release that passes the checks.', off: 'Does not follow new releases: it moves only when someone moves it.' },
  }],
  ['locked', { label: 'the lock', dflt: false, to: { true: 'Locked it: only an admin changes, moves or reverts it now.', false: 'Unlocked it.' } }],
];

const TABLES: Record<string, Table> = {
  operation: OPERATION, group: GROUP, override: OVERRIDE, settings: PROJECT, model: MODEL, vendor: VENDOR,
  budget: BUDGET, alert: ALERT, rate_limit: RATE_LIMIT, suite: SUITE,
  family: FAMILY,
};

const NOUNS: Record<string, string> = { settings: 'project settings', rate_limit: 'rate limit', prompt_labels: 'prompt labels', catalog_source: 'catalog source' };

// match finds the field of path in table, and its place there; * matches one segment, its map key.
function match(table: Table, path: string[]): { field?: Field; rank: number; key?: string } {
  for (const [i, [pattern, field]] of table.entries()) {
    const p = pattern.split('.');
    if (p.length !== path.length) continue;
    if (p.every((s, j) => s === '*' || s === path[j])) return { field, rank: i, key: path[p.indexOf('*')] };
  }
  return { rank: table.length };
}

interface Leaf { path: string[]; before: unknown; after: unknown }

// leaves are the paths whose values differ, objects walked key by key unless the table says a path is whole.
// Arrays compare whole; null and "" read as not set.
function leaves(table: Table, b: unknown, a: unknown, path: string[], out: Leaf[]): void {
  const bv = unset(b) ? undefined : b;
  const av = unset(a) ? undefined : a;
  const whole = path.length > 0 && match(table, path).field?.whole;
  if (!whole && (isObj(bv) || isObj(av)) && (isObj(bv) || bv === undefined) && (isObj(av) || av === undefined)) {
    const bo = bv ?? {};
    const ao = av ?? {};
    for (const k of new Set([...Object.keys(bo), ...Object.keys(ao)])) leaves(table, lookup(bo, k), lookup(ao, k), [...path, k], out);
    return;
  }
  if (!same(bv, av)) out.push({ path, before: bv, after: av });
}

// line says one leaf with its field: a whole sentence for its new value when the field has one, else
// "Set {label} to {value}.", "Cleared {label} (was {value}).", "Raised", "Lowered" or "Changed {label} to {value}
// (was {value})." A value the field cannot say leaves the value out: "Changed {label}.".
function line(f: Field, l: Leaf, sides: [Obj, Obj], fill: (s: string) => string): string | undefined {
  const none = (v: unknown) => f.zero && (v === 0 || (Array.isArray(v) && !v.length));
  const b = none(l.before) ? undefined : l.before;
  const a = none(l.after) ? undefined : l.after;
  if (same(b, a)) return undefined;
  // A value moved to or from what an absent one means is stored another way and means the same.
  if (f.dflt !== undefined && same(b ?? f.dflt, a ?? f.dflt)) return undefined;
  const label = fill(f.label);
  if (f.to) {
    const now = String(a ?? f.dflt ?? '');
    if (now === String(b ?? f.dflt ?? '')) return undefined; // stored another way, means the same
    if (Object.hasOwn(f.to, now)) return fill(f.to[now]);
  }
  const say = f.say ?? plain;
  const was = b === undefined ? undefined : say(b, sides[0]);
  const is = a === undefined ? undefined : say(a, sides[1]);
  if (b === undefined) return is === undefined ? `Set ${label}.` : `Set ${label} to ${is}.`;
  if (a === undefined) return was === undefined ? `Cleared ${label}.` : `Cleared ${label} (was ${was}).`;
  if (is === undefined || was === undefined) return `Changed ${label}.`;
  if (typeof a === 'number' && typeof b === 'number') return `${a > b ? 'Raised' : 'Lowered'} ${label} to ${is} (was ${was}).`;
  return `Changed ${label} to ${is} (was ${was}).`;
}

// tableLines says each leaf that differs, in the table's order (a form's order), then by path. A path the
// table does not name reads by its own words: "Changed the observability trace url to ...".
function tableLines(table: Table, b: Obj, a: Obj, vars: Record<string, string> = {}): string[] {
  const out: Leaf[] = [];
  leaves(table, b, a, [], out);
  const said = out.map((l) => ({ l, ...match(table, l.path) }));
  said.sort((x, y) => x.rank - y.rank || (x.l.path.join('.') < y.l.path.join('.') ? -1 : 1));
  return said.flatMap(({ l, field, key }) => {
    const f = field ?? { label: `the ${l.path.map(spaced).join(' ')}${vars.who ? ' at {who}' : ''}` };
    // Each name goes in as a function's result, so a $ in it is never read as a replacement pattern.
    const fill = (s: string) => s.replace('{*}', () => (key === undefined ? '' : (f.key ?? code)(key))).replace('{who}', () => vars.who ?? '').replace('{tier}', () => vars.tier ?? '');
    return line(f, l, [b, a], fill) ?? [];
  });
}

const tiersOf = (route: unknown): Obj[] => (Array.isArray(route) ? route.filter(isObj) : []);
const laneOf = (e: Obj) => (e.lane === 'flex' || e.lane === 'batch' ? e.lane : 'sync');
// who names a route entry: its vendor, and its lane when that is not sync.
const who = (e: Obj) => code(String(e.vendor ?? '')) + (laneOf(e) === 'sync' ? '' : ` in the ${laneOf(e)} lane`);
const tierAt = (i: number) => `the ${ordinal(i)} tier`;
const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
const without = (o: Obj, keys: string[]) => Object.fromEntries(Object.entries(o).filter(([k]) => !keys.includes(k)));

const vendorsOf = (t: Obj): Obj[] => (Array.isArray(t.vendors) ? t.vendors.filter(isObj) : []);
const keyOf = (e: Obj) => `${String(e.vendor)}\n${laneOf(e)}`;

// entriesOf are a route's entries by vendor and lane, as the server tells them apart (a vendor is in a lane
// once), each with its tier.
function entriesOf(route: unknown): Map<string, { tier: number; e: Obj }> {
  const out = new Map<string, { tier: number; e: Obj }>();
  tiersOf(route).forEach((t, tier) => {
    for (const e of vendorsOf(t)) out.set(keyOf(e), { tier, e });
  });
  return out;
}

// kept are the entries of route that other holds in the same tier, in route's order, each as tier and key.
const kept = (route: unknown, other: Map<string, { tier: number }>) =>
  tiersOf(route).flatMap((t, tier) => vendorsOf(t).map(keyOf).filter((k) => other.get(k)?.tier === tier).map((k) => `${tier}\n${k}`));

// routeLines says a route's change entry by entry: added to a tier, moved to another, removed, and each field of
// an entry that stays; then each tier that became a pool, stopped being one, or changed its pool.
function routeLines(before: unknown, after: unknown): string[] {
  const was = entriesOf(before);
  const now = entriesOf(after);
  const lines: string[] = [];
  const own = (e: Obj) => without(e, ['vendor', 'lane', 'credential', 'send']);
  for (const [k, { tier, e }] of now) {
    const old = was.get(k);
    if (!old) {
      const as = typeof e.vendor_model === 'string' && e.vendor_model ? `, as ${code(e.vendor_model)}` : '';
      lines.push(`Added ${who(e)} to ${tierAt(tier)}${as}.`, ...tableLines(ENTRY, {}, without(own(e), ['vendor_model']), { who: who(e) }));
      continue;
    }
    if (old.tier !== tier) lines.push(`Moved ${who(e)} to ${tierAt(tier)}.`);
    lines.push(...tableLines(ENTRY, own(old.e), own(e), { who: who(e) }));
  }
  for (const [k, { tier, e }] of was) if (!now.has(k)) lines.push(`Removed ${who(e)} from ${tierAt(tier)}.`);
  // A reorder is an entry that stays in its tier changing places there; a route that differs in no way a line
  // says (a lane written "sync", an empty tier) is left to describeChange's "Saved the model with no change in
  // effect.".
  if (!same(kept(before, now), kept(after, was))) lines.push('Reordered the vendors inside a tier.');
  const tb = tiersOf(before);
  tiersOf(after).forEach((t, i) => {
    const pb = isObj(tb[i]?.pool) ? (tb[i].pool as Obj) : undefined;
    const pa = isObj(t.pool) ? t.pool : undefined;
    if (!pb && pa) lines.push(`Made ${tierAt(i)} a pool: its vendors share the load by the limits bobr learns.`);
    if (pb && !pa) lines.push(`${cap(tierAt(i))} is no longer a pool: each call picks its vendor by weight.`);
    if (pa) lines.push(...tableLines(POOL, pb ?? {}, pa, { tier: tierAt(i) }));
  });
  return lines;
}

// CATALOG_GONE says a vendor's catalog block removed: with no catalog binding, bobr writes it no price at all
// (newPrice in internal/modelcat/pass_facts.go), so the block's fields are not said one by one.
const CATALOG_GONE = 'Removed its catalog settings: bobr never writes a price for a vendor with none.';

// vendorLines says a vendor's change, its catalog block removed, and its batch block turned on or off: the batch
// block's presence is what takes batch jobs, and an empty block has no field to say it by. A block turned off or
// removed says so once, not field by field.
function vendorLines(b: Obj, a: Obj): string[] {
  if (isObj(b.catalog) && !isObj(a.catalog)) return [...vendorLines(without(b, ['catalog']), a), CATALOG_GONE];
  const was = isObj(b.batch);
  const now = isObj(a.batch);
  if (was === now) return tableLines(VENDOR, b, a);
  const lines = tableLines(VENDOR, without(b, ['batch']), without(a, ['batch']));
  if (!now) return [...lines, turned('batch jobs').false];
  return [...lines, turned('batch jobs').true, ...tableLines(VENDOR, { batch: {} }, { batch: a.batch })];
}

// alertLines says an alert's change, its mute first and as the alerts panel says it: "Muted until Dec 19, 00:00.".
// ALERT leaves muted_until out: this one line says it.
function alertLines(b: Obj, a: Obj): string[] {
  const end = (o: Obj) => (typeof o.muted_until === 'string' && o.muted_until ? o.muted_until : undefined);
  const lines = tableLines(ALERT, without(b, ['muted_until']), without(a, ['muted_until']));
  const [was, now] = [end(b), end(a)];
  if (was === now) return lines;
  return [now ? `Muted until ${muteEnd(now)}${was ? ` (was until ${muteEnd(was)})` : ''}.` : 'Unmuted.', ...lines];
}

// variantLines says an operation's A/B variants by name: added, removed, reordered, and each one's weight and settings.
function variantLines(before: unknown, after: unknown): string[] {
  const list = (v: unknown) => (Array.isArray(v) ? v.filter(isObj) : []);
  const b = list(before);
  const a = list(after);
  const lines: string[] = [];
  for (const v of a) {
    const name = String(v.name);
    const old = b.find((x) => x.name === v.name);
    if (!old) lines.push(`Added variant ${code(name)}.`);
    const of = (l: string) => `${l} of variant ${code(name)}`;
    lines.push(...tableLines([['weight', { label: of('the weight') }], ...under('settings', SETTINGS, of)], without(old ?? {}, ['name']), without(v, ['name'])));
  }
  for (const v of b) if (!a.some((x) => x.name === v.name)) lines.push(`Removed variant ${code(String(v.name))}.`);
  const order = (l: Obj[]) => l.map((v) => v.name).filter((n) => b.some((x) => x.name === n) && a.some((x) => x.name === n));
  if (!same(order(b), order(a))) lines.push('Reordered the variants.');
  return lines;
}

// describeChange is what a change of an object of kind did, a sentence a line. before null or undefined is a
// new object ("Created the operation.", then each field it sets); after null or undefined a deleted one
// ("Deleted the operation."). It never returns JSON, and never an empty list for a change of the spec: a change
// it cannot say otherwise is "Saved the {kind} with no change in effect.".
export function describeChange(kind: string, before: unknown, after: unknown): string[] {
  const noun = NOUNS[kind] ?? spaced(kind);
  const created = before === null || before === undefined;
  if (after === null || after === undefined) return created ? [] : [`Deleted the ${noun}.`];
  const b = isObj(before) ? before : {};
  const a = isObj(after) ? after : {};
  let lines: string[];
  if (kind === 'model') lines = [...routeLines(b.route, a.route), ...tableLines(MODEL, without(b, ['route']), without(a, ['route']))];
  else if (kind === 'operation') lines = [...tableLines(OPERATION, without(b, ['variants']), without(a, ['variants'])), ...variantLines(b.variants, a.variants)];
  else if (kind === 'vendor') lines = vendorLines(b, a);
  else if (kind === 'alert') lines = alertLines(b, a);
  else lines = tableLines(TABLES[kind] ?? [], b, a);
  if (created) return [`Created the ${noun}.`, ...lines];
  // Nothing to say but not the same: a value moved to or from what its absence means, so the save changed nothing
  // in effect.
  return lines.length || same(b, a) ? lines : [`Saved the ${noun} with no change in effect.`];
}

// PRESENT is each verb a sentence of a change starts with, as a review writes it while nothing is saved.
const PRESENT: Record<string, string> = {
  Added: 'Adds', Changed: 'Changes', Cleared: 'Clears', Created: 'Creates', Deleted: 'Deletes', Locked: 'Locks', Lowered: 'Lowers', Made: 'Makes',
  Marked: 'Marks', Moved: 'Moves', Muted: 'Mutes', Put: 'Puts', Raised: 'Raises', Removed: 'Removes', Renamed: 'Renames', Reordered: 'Reorders', Revoked: 'Revokes',
  Saved: 'Saves', Set: 'Sets', Took: 'Takes', Turned: 'Turns', Unlocked: 'Unlocks', Unmuted: 'Unmutes',
};

// asReview is a change's sentences for a review, where the change is checked and not made: "Creates the alert.",
// "Sets the measure to Cost." The history keeps the past tense of the same sentences. A verb with nothing after it
// to act on gets "it": "Deletes it.", "Mutes it until Dec 19, 00:00.", "Renames it from `a`.". A sentence that
// starts with no such verb says what is so after the change, and stays as it is.
export function asReview(lines: string[]): string[] {
  return lines.map((l) => {
    const [, verb, rest] = /^([A-Z][a-z]+)\b(.*)$/s.exec(l) ?? [];
    const now = verb && lookup(PRESENT, verb);
    return now ? `${now}${/^(\.| until | from )/.test(rest) ? ' it' : ''}${rest}` : l;
  });
}
