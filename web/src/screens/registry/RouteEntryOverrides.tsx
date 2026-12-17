// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A route entry's own price, capabilities, dialect, privacy claim and prompt cache rules, drawn in the entry's
// More fold of the route editor. Four of them follow what the entry inherits (the model's price and
// capabilities, the vendor's claim, the adapter's default cache rules) until their switch is on, and then
// replace it whole at this entry: RouteVendor.PriceOf and CapabilitiesOf in internal/core/registry.go, the
// claims in meets (internal/core/privacy_check.go), CacheRules in internal/core/cache.go. A switch turned on
// starts as a copy of what the entry inherited, so turning it on alone changes nothing at call time. The dialect
// merges instead: each field left at "Same as the vendor" keeps the vendor's (MergeDialect in
// internal/core/dialect.go). Styled by route-entry-overrides.css.
import './route-entry-overrides.css';
import { type ReactElement, useId } from 'react';
import type { RouteVendor, VendorSpec } from '../../api/types';
import { count } from '../../lib/format';
import { patch } from '../../lib/objects';
import { NumberField, Select, Switch } from '../../ui/form';
import type { Problem } from '../../ui/formContext';
import { Field } from '../../ui/kit';
import { CapabilitiesFields, capabilitiesProblems, PriceFields, priceProblems } from './ModelForm';
import { DialectFields, PrivacyClaimFields, privacyClaimProblems } from './VendorForm';
import type { AdapterInfo } from './VendorPreset';

type Price = NonNullable<RouteVendor['price']>;
type Capabilities = NonNullable<RouteVendor['capabilities']>;
type CacheRules = NonNullable<RouteVendor['prompt_cache_rules']>;
type CacheMode = CacheRules['mode'];
type CacheNumber = 'block_tokens' | 'min_tokens' | 'ttl_seconds' | 'long_ttl_seconds' | 'max_breakpoints' | 'lookback_blocks' | 'overflow_rpm';
type CacheKey = CacheNumber | 'readable_at' | 'affinity';
type Affinity = 'none' | 'prompt_cache_key' | 'header';

// OVERRIDE_KEYS are the keys these fields draw.
export const OVERRIDE_KEYS = ['price', 'capabilities', 'dialect', 'privacy', 'prompt_cache_rules'] as const satisfies readonly (keyof RouteVendor)[];
// setsOverrides says the entry sets one of them: the route editor opens its More for it.
export const setsOverrides = (v: RouteVendor) => OVERRIDE_KEYS.some((k) => v[k] !== undefined);

// defaultCacheRules is DefaultPromptCacheRules in internal/core/cache.go: the rules an entry follows when it
// sets none of its own.
export function defaultCacheRules(adapter: string): CacheRules {
  if (adapter === 'anthropic') {
    return {
      mode: 'breakpoints', min_tokens: 1024, ttl_seconds: 300, long_ttl_seconds: 3600, max_breakpoints: 4, lookback_blocks: 20,
      readable_at: 'first_byte', affinity: 'none',
    };
  }
  if (adapter === 'openai') {
    return { mode: 'auto', block_tokens: 128, min_tokens: 1024, ttl_seconds: 300, readable_at: 'end', affinity: 'prompt_cache_key', overflow_rpm: 15 };
  }
  return { mode: 'none' };
}

const MODES: { value: CacheMode; label: string }[] = [
  { value: 'auto', label: 'Auto: every block of a finished prompt' },
  { value: 'breakpoints', label: 'Breakpoints: only at marked positions' },
  { value: 'none', label: 'None: the vendor caches nothing' },
];
const READABLE: { value: 'end' | 'first_byte'; label: string }[] = [
  { value: 'end', label: 'At the end of the answer' },
  { value: 'first_byte', label: 'At its first byte' },
];
const AFFINITY: { value: Affinity; label: string }[] = [
  { value: 'none', label: 'None' },
  { value: 'prompt_cache_key', label: 'Body field' },
  { value: 'header', label: 'Body field and a header' },
];
// READS are the fields cache prediction reads in each mode.
const READS: Record<CacheMode, CacheKey[]> = {
  auto: ['block_tokens', 'min_tokens', 'ttl_seconds', 'long_ttl_seconds', 'readable_at', 'affinity', 'overflow_rpm'],
  breakpoints: ['min_tokens', 'max_breakpoints', 'lookback_blocks', 'ttl_seconds', 'long_ttl_seconds', 'readable_at', 'affinity', 'overflow_rpm'],
  none: [],
};
// NUMBER_WORDS name each number of the rules in a problem.
const NUMBER_WORDS: Record<CacheNumber, string> = {
  block_tokens: 'The block size', min_tokens: 'The shortest prefix', ttl_seconds: 'The lifetime', long_ttl_seconds: 'The longer lifetime',
  max_breakpoints: 'The marks per call', lookback_blocks: 'The look back', overflow_rpm: 'The spread above',
};
const HEADER_PREFIX = 'header:';
// HEADER is a header name as the server checks an affinity header (validHeaderName): 1 to 64 HTTP token characters.
const HEADER = /^[A-Za-z0-9!#$%&'*+.^_`|~-]{1,64}$/;
// reservedHeader is a header an affinity key never goes in (reservedAffinityHeader): one that carries a vendor
// key, one the HTTP client writes, or one bobr sets itself.
const reservedHeader = (name: string) =>
  ['authorization', 'x-api-key', 'api-key', 'host', 'content-length'].includes(name.toLowerCase()) || name.toLowerCase().startsWith('x-bobr-');

// cacheRulesProblems is what the server would refuse in prompt cache rules whose fields sit under at
// (PromptCacheRules.validate in internal/core/cache.go): a number below 0, a longer lifetime below the
// lifetime, an affinity header that is not a header name or carries a key.
export function cacheRulesProblems(r: CacheRules | undefined, at: string): { field: string; message: string }[] {
  if (!r) return [];
  const out: { field: string; message: string }[] = [];
  for (const key of Object.keys(NUMBER_WORDS) as CacheNumber[]) {
    if ((r[key] ?? 0) < 0) out.push({ field: `${at}.${key}`, message: `${NUMBER_WORDS[key]} is 0 or more, or empty.` });
  }
  const ttl = r.ttl_seconds ?? 0;
  const long = r.long_ttl_seconds ?? 0;
  if (long > 0 && long < ttl) out.push({ field: `${at}.long_ttl_seconds`, message: `The longer lifetime is empty or at least the lifetime, ${count(ttl)} seconds.` });
  const affinity = r.affinity ?? '';
  if (affinity.startsWith(HEADER_PREFIX)) {
    const name = affinity.slice(HEADER_PREFIX.length);
    if (!HEADER.test(name)) {
      out.push({ field: `${at}.affinity`, message: "Affinity header: name a header of 1 to 64 letters, digits and !#$%&'*+-.^_`|~ characters." });
    } else if (reservedHeader(name)) {
      out.push({ field: `${at}.affinity`, message: `Affinity header: ${name} carries a vendor key or bobr sets it. Name another header.` });
    }
  }
  return out;
}

// entryOverrideProblems is what the server would refuse in an entry's own price, capabilities, privacy claim
// and prompt cache rules, each on its field and led by the entry's label ("Tier 0, vendor 2"). A fast entry
// without its own price is said at its Fast mode (entryFieldProblems), not here.
export function entryOverrideProblems(v: RouteVendor, at: string, label: string): Problem[] {
  const own: Problem[] = [
    ...priceProblems(v.price, `${at}.price`),
    ...capabilitiesProblems(v.capabilities, `${at}.capabilities`),
    ...privacyClaimProblems(v.privacy, `${at}.privacy`),
    ...cacheRulesProblems(v.prompt_cache_rules, `${at}.prompt_cache_rules`),
  ];
  return own.map((q) => (typeof q === 'string' ? `${label}: ${q}` : { ...q, message: `${label}: ${q.message}` }));
}

// entryDialectProblem is the problem of an entry that holds a dialect its vendor's adapter does not read: the
// server refuses any, even an empty one (routeProblem in internal/store/adapter_types.go). undefined while the
// adapter is not known.
export function entryDialectProblem(v: RouteVendor, adapter: AdapterInfo | undefined, at: string, label: string):
  { field: string; message: string } | undefined {
  if (v.dialect === undefined || !adapter || adapter.dialects) return undefined;
  return { field: `${at}.dialect`, message: `${label}: the ${adapter.name} adapter reads no dialect. Set each dialect field to Same as the vendor.` };
}

export interface RouteEntryOverridesProps {
  entry: RouteVendor;
  onChange(next: RouteVendor): void;
  at: string; // the entry's data-field prefix: route.0.vendors.1
  label: string; // the entry in words: Tier 0, vendor 2
  vendor?: VendorSpec; // the entry's vendor, once the vendor list is loaded
  vendorsRead?: boolean; // the vendor list is read: a vendor not in it does not exist
  adapter?: AdapterInfo; // that vendor's adapter, once the adapter list is loaded
  modelPrice?: Price;
  modelCapabilities?: Capabilities;
  errorFor(field: string): string | undefined;
  disabled?: boolean;
}

// RouteEntryOverrides draws the five. A switch turned off removes its key; a switch on whose fields are all
// emptied stays on and writes {}, which replaces what the entry inherits with nothing. The dialect is drawn for
// an adapter that reads one, and for an entry that holds one, with why it must go when the adapter reads none.
// That problem holds the review where the route editor draws the entry (entryDialectProblem), so it holds even
// with More folded.
export function RouteEntryOverrides({
  entry, onChange, at, label, vendor, vendorsRead, adapter, modelPrice, modelCapabilities, errorFor, disabled,
}: RouteEntryOverridesProps): ReactElement {
  const id = useId();
  const put = (changes: Partial<RouteVendor>) => onChange(patch(entry, changes));
  const adapterName = adapter?.name ?? vendor?.adapter ?? '';
  const named = entry.vendor ? `${entry.vendor}'s` : "the vendor's";
  const lane = entry.lane === 'flex' ? 'Flex' : entry.lane === 'batch' ? 'Batch' : '';
  const ownPrice = entry.price !== undefined;
  const ownCaps = entry.capabilities !== undefined;
  const ownClaim = entry.privacy !== undefined;
  const ownRules = entry.prompt_cache_rules !== undefined;
  const showDialect = !!adapter?.dialects || entry.dialect !== undefined;
  const noDialect = entryDialectProblem(entry, adapter, at, label);

  // A fast entry bills its own price only for an answer that says it ran fast; the rest bill the model's
  // (RouteVendor.BilledAs). Fast mode takes the sync lane, so it never meets a lane's price.
  const priceHint = ownPrice
    ? entry.speed === 'fast'
      ? "Calls here that ran in fast mode bill this price; the rest bill the model's."
      : `${lane ? `${lane} calls` : 'Calls'} at this entry bill this price, in place of the model's whole price.`
    : entry.speed === 'fast'
      ? "A fast entry needs its own price, the vendor's fast-mode rate. Turned on, it starts as a copy of the model's."
      : lane
        ? `${lane} calls at this entry bill the model's price. Set the vendor's ${lane} rate here: turned on, it starts as a copy of the model's.`
        : "Calls at this entry bill the model's price. Turned on, it starts as a copy of it.";

  return (
    <div className="reo">
      {/* mf: PriceFields and CapabilitiesFields lay out by the model form's classes, scoped under it. */}
      <div className="reo-part mf" role="group" aria-label="Own price">
        <Switch label="Own price" checked={ownPrice} disabled={disabled} data-field={`${at}.price`} hint={priceHint}
          onChange={(on) => put({ price: on ? { ...modelPrice } : undefined })} />
        {ownPrice && (
          <PriceFields value={entry.price} at={`${at}.price`} errorFor={errorFor} disabled={disabled} onChange={(p) => put({ price: p ?? {} })} />
        )}
      </div>

      <div className="reo-part mf" role="group" aria-label="Own capabilities">
        <Switch label="Own capabilities" checked={ownCaps} disabled={disabled} data-field={`${at}.capabilities`}
          hint={ownCaps
            ? "What the model accepts at this entry, in place of the model's whole capabilities."
            : "This entry uses the model's capabilities. Turned on, they start as a copy of them."}
          onChange={(on) => put({ capabilities: on ? { ...modelCapabilities } : undefined })} />
        {ownCaps && (
          <CapabilitiesFields value={entry.capabilities} at={`${at}.capabilities`} errorFor={errorFor} disabled={disabled}
            onChange={(c) => put({ capabilities: c ?? {} })} />
        )}
      </div>

      {showDialect && (
        <div className="reo-part" role="group" aria-labelledby={`${id}-d`} data-field={`${at}.dialect`}>
          <span className="re-label" id={`${id}-d`}>Dialect</span>
          <span className="field-hint">
            A field set here replaces {named} at this entry; a field at Same as the vendor keeps {named}.
          </span>
          {noDialect && <div className="field-err">{noDialect.message}</div>}
          <DialectFields value={entry.dialect} inherit={vendor?.dialect ?? {}} at={`${at}.dialect`} errorFor={errorFor} disabled={disabled}
            onChange={(d) => put({ dialect: d })} />
        </div>
      )}

      <div className="reo-part" role="group" aria-label="Own privacy claim">
        <Switch label="Own privacy claim" checked={ownClaim} disabled={disabled || (!ownClaim && !vendor)} data-field={`${at}.privacy`}
          hint={ownClaim
            ? `Privacy checks at this entry read this claim, in place of ${named} whole claim. Declaring nothing here claims nothing.`
            : vendor
              ? `Privacy checks at this entry read ${named} claim. Turned on, it starts as a copy of it.`
              : entry.vendor && vendorsRead
                ? `There is no vendor ${entry.vendor}: pick a vendor that exists, and the claim starts as a copy of its own.`
                : entry.vendor
                  ? `The claim starts as a copy of ${named}, so this waits until its settings are read.`
                  : 'Pick the vendor first: the claim starts as a copy of its own.'}
          onChange={(on) => put({ privacy: on ? { ...vendor?.privacy } : undefined })} />
        {ownClaim && (
          <PrivacyClaimFields value={entry.privacy} at={`${at}.privacy`} errorFor={errorFor} disabled={disabled} onChange={(p) => put({ privacy: p })} />
        )}
      </div>

      <div className="reo-part" role="group" aria-label="Own prompt cache rules">
        <Switch label="Own prompt cache rules" checked={ownRules} disabled={disabled || (!ownRules && !adapterName)}
          data-field={`${at}.prompt_cache_rules`}
          hint={ownRules
            ? `Cache prediction at this entry reads these rules, in place of the ${adapterName ? `${adapterName} adapter's` : "adapter's"} defaults.`
            : adapterName
              ? `Cache prediction at this entry reads the ${adapterName} adapter's default rules. Turned on, they start as a copy of them.`
              : entry.vendor && vendorsRead && !vendor
                ? `There is no vendor ${entry.vendor}: pick a vendor that exists, and the rules start as its adapter's defaults.`
                : entry.vendor
                  ? `The rules start as the defaults of ${named} adapter, so this waits until its settings are read.`
                  : "Pick the vendor first: the rules start as its adapter's defaults."}
          onChange={(on) => put({ prompt_cache_rules: on ? defaultCacheRules(adapterName) : undefined })} />
        {ownRules && (
          <CacheRulesFields value={entry.prompt_cache_rules!} at={`${at}.prompt_cache_rules`} errorFor={errorFor} disabled={disabled}
            onChange={(r) => put({ prompt_cache_rules: r })} />
        )}
      </div>
    </div>
  );
}

// CacheRulesFields are prompt cache rules, with the fields the mode reads (READS). A number left empty is absent,
// which the server reads as 0. A field the mode does not read stays in the rules as it is, hidden, unless a problem
// names it: the server checks every field whatever the mode, so the field stays where it can be fixed.
function CacheRulesFields({ value, onChange, at, errorFor, disabled }: {
  value: CacheRules;
  onChange(next: CacheRules): void;
  at: string;
  errorFor(field: string): string | undefined;
  disabled?: boolean;
}): ReactElement {
  const set = (changes: Partial<CacheRules>) => onChange(patch(value, changes));
  const shows = (key: CacheKey) => (READS[value.mode] ?? []).includes(key) || !!errorFor(`${at}.${key}`);
  const num = (key: CacheNumber, label: string, hint: string, unit?: string) => shows(key) && (
    <Field key={key} label={label} hint={hint} data-field={`${at}.${key}`} error={errorFor(`${at}.${key}`)}>
      <NumberField value={value[key] ?? null} integer min={0} unit={unit} disabled={disabled} onChange={(n) => set({ [key]: n ?? undefined })} />
    </Field>
  );
  // row lays out the fields of one line that show; a line with none is left out.
  const row = (fields: (ReactElement | false)[]) => fields.some(Boolean) && <div className="re-grid re-three">{fields}</div>;
  const affinity = value.affinity ?? '';
  const header = affinity.startsWith(HEADER_PREFIX);
  const kind = header ? 'header' : (affinity || 'none') as Affinity;
  const name = header ? affinity.slice(HEADER_PREFIX.length) : '';
  return (
    <>
      <Field label="Cache mode" data-field={`${at}.mode`} error={errorFor(`${at}.mode`)}>
        <Select<CacheMode> value={value.mode} options={MODES} disabled={disabled} onChange={(mode) => set({ mode })} />
      </Field>
      {row([
        num('block_tokens', 'Block size', 'How finely the vendor caches a prompt.', 'tokens'),
        num('min_tokens', 'Shortest prefix', 'The shortest prompt start the vendor caches.', 'tokens'),
        num('max_breakpoints', 'Marks per call', 'The most marked positions a call may send.'),
        num('lookback_blocks', 'Look back', 'How many blocks before a mark the vendor looks for an entry.', 'blocks'),
      ])}
      {row([
        num('ttl_seconds', 'Lifetime', 'How long the vendor keeps an entry.', 'seconds'),
        num('long_ttl_seconds', 'Longer lifetime', 'Priced as a long cache write. Empty means none.', 'seconds'),
        shows('readable_at') && (
          <Field key="readable_at" label="Readable" hint="When the next call can read a new entry." data-field={`${at}.readable_at`}
            error={errorFor(`${at}.readable_at`)}>
            <Select value={value.readable_at || 'end'} options={READABLE} disabled={disabled} onChange={(r) => set({ readable_at: r })} />
          </Field>
        ),
      ])}
      {row([
        // With a header, a problem with the affinity is the header's name: it marks that field.
        shows('affinity') && (
          <Field key="affinity" label="Affinity" hint="How a caller keeps its calls on one cache: the prompt_cache_key body field, alone or with a header."
            data-field={header ? undefined : `${at}.affinity`} error={header ? undefined : errorFor(`${at}.affinity`)}>
            <Select<string> value={kind} options={AFFINITY} disabled={disabled}
              onChange={(k) => set({ affinity: k === 'header' ? `${HEADER_PREFIX}${name}` : k })} />
          </Field>
        ),
        shows('affinity') && header && (
          <Field key="header" label="Affinity header" hint="The header the key goes in, besides the body field." data-field={`${at}.affinity`}
            error={errorFor(`${at}.affinity`)}>
            <input className="input mono" value={name} autoComplete="off" spellCheck={false} disabled={disabled}
              onChange={(e) => set({ affinity: `${HEADER_PREFIX}${e.target.value.trim()}` })} />
          </Field>
        ),
        num('overflow_rpm', 'Spread above', 'Calls a minute on one key above which the vendor spreads them. Empty means never.', 'a minute'),
      ])}
    </>
  );
}
