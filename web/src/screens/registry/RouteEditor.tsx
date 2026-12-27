// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The route editor: tiers tried in order, and in each tier the vendors that share its calls by weight, each
// with its lane, limits, timeout, what bobr does on each kind of failure, its stream waits, retry time and call
// options (RouteEntryFields), its own price, capabilities, dialect, privacy claim and prompt cache rules
// (RouteEntryOverrides), and whether the tier shares its load as a pool. Every change goes through patch on the
// tier or the entry it is in, so what the editor does not draw (an entry's body fields, a key a later release
// adds) is written back as it was.
// RouteEditorDrawer edits a stored model's route in the object editor, with its aliases and the time kept for
// its last tier. Styled by route-editor.css.
import './route-editor.css';
import { type ReactElement, useCallback, useId, useMemo, useState } from 'react';
import type { components } from '../../api/schema';
import type { ApiObject, ModelSpec, RouteVendor, Tier, VendorSpec } from '../../api/types';
import { ordinal } from '../../lib/describeChange';
import { count, percent } from '../../lib/format';
import { patch, unlessDefault, useObjects, useSharedGet } from '../../lib/objects';
import { MultiSelect, type Option } from '../../ui/Combobox';
import { NOT_SET, NumberField, RowList, Section, Select, Switch } from '../../ui/form';
import { type FormContext, type Problem, useFormProblem } from '../../ui/formContext';
import { Icon } from '../../ui/Icon';
import { Button, Field, Segmented } from '../../ui/kit';
import { ObjectEditor } from '../../ui/ObjectEditor';
import { ObjectPicker } from '../../ui/pickers';
import type { VendorPrivacy } from './registry';
import { ENTRY_FIELD_KEYS, entryFieldProblems, RouteEntryFields, setsEntryFields } from './RouteEntryFields';
import { entryDialectProblem, entryOverrideProblems, RouteEntryOverrides, setsOverrides } from './RouteEntryOverrides';
import type { AdapterInfo } from './VendorPreset';

type ErrorKind = components['schemas']['ErrorKind'];
type Action = components['schemas']['Action'];
type Limits = NonNullable<RouteVendor['limits']>;
type Price = NonNullable<ModelSpec['price']>;
type Capabilities = NonNullable<ModelSpec['capabilities']>;
type PoolSpec = NonNullable<Tier['pool']>;
type Lane = 'sync' | 'flex' | 'batch';
type Choice = '' | 'keep' | 'remove';
interface Rule { kind: string; action: string }

export const MAX_TIMEOUT_S = 3600;
const MAX_QUEUE_S = 600; // MaxQueueMS in internal/core/capacity.go
const MAX_RESERVE_S = 600; // MaxReserveMS in internal/core/reserve.go
const MAX_ALIASES = 64; // MaxModelAliases in internal/core/alias.go
// ALIAS is a name a caller may use for the model: 1 to 248 bytes of printable ASCII with no space, @ or comma (ValidAlias).
const ALIAS = /^[!-+\--?A-~]{1,248}$/;

const LANES: { value: Lane; label: string }[] = [{ value: 'sync', label: 'Live' }, { value: 'flex', label: 'Flex' }, { value: 'batch', label: 'Batch' }];
export const LANE_WORDS: Record<string, string> = Object.fromEntries(LANES.map((l) => [l.value, l.label]));

export const KIND_WORDS: Record<ErrorKind, string> = {
  rate_limit: 'Too many requests', server_error: 'Vendor error', timeout: 'No answer in time', empty_output: 'Empty answer',
  bad_output: 'Unreadable answer', billing: 'Out of credit', refused: 'Content refused', auth: 'Key refused',
  bad_request: 'Request refused as wrong', canceled: 'Canceled by the caller', circuit_open: 'Vendor paused after many failures',
  limited: "bobr's own limit reached", context_length: 'Prompt too long for this model', unavailable: 'Model not served here',
  budget: 'A budget refused it', expired: 'Batch ended without an answer', privacy: 'Does not meet the privacy need',
};
const KINDS = Object.keys(KIND_WORDS) as ErrorKind[];

export const ACTION_WORDS: Record<Action, string> = {
  retry: 'Retry the same vendor', next_vendor: 'Try the next vendor in the tier', next_tier: 'Go to the next tier', stop: 'Stop and return the error',
};
const ACTIONS = (Object.keys(ACTION_WORDS) as Action[]).map((value) => ({ value, label: ACTION_WORDS[value] }));
// What bobr does for a kind no rule names (DefaultActions in internal/core/registry.go).
const STOPS: string[] = ['refused', 'bad_request', 'canceled'];
const defaultAction = (kind: string): Action => (STOPS.includes(kind) ? 'stop' : 'next_vendor');

// KEPT are the keys of an entry this editor keeps as they are without drawing them, with their words. A save
// writes each back as stored: calls run on them. An entry's other keys are drawn, its stream waits, retry time,
// call options and own price, capabilities, dialect, privacy claim and prompt cache rules under its More.
const KEPT: [keyof RouteVendor, string][] = [['body', 'body fields']];
// MORE_KEYS are the keys drawn under an entry's More: a problem on one opens it. A problem inside an own price,
// capabilities, claim or cache rules opens it too (VendorRow).
const MORE_KEYS: (keyof RouteVendor)[] = ['service_tier', 'on', ...ENTRY_FIELD_KEYS, 'dialect'];

// SERVER_SET are the keys of an entry only bobr writes, in a resolved route: a write that holds one is refused.
const SERVER_SET = ['credential', 'send'] as const;

// withoutServerFields is spec without them, the same object when no entry holds one, so the drawer never
// sends them and an untouched spec is not a change.
export function withoutServerFields(spec: ModelSpec): ModelSpec {
  const held = (v: RouteVendor) => SERVER_SET.some((k) => v[k] !== undefined);
  if (!(spec.route ?? []).some((t) => (t.vendors ?? []).some(held))) return spec;
  return {
    ...spec,
    route: spec.route.map((t) => ({ ...t, vendors: (t.vendors ?? []).map((v) => (held(v) ? patch(v, { credential: undefined, send: undefined }) : v)) })),
  };
}

const blankVendor = (): RouteVendor => ({ vendor: '', vendor_model: '' });
const noError = () => undefined;
// weightOf is an entry's weight in the shares: 0 or empty means 1, as on the server, and so does a weight
// below 0 while its field is marked, so no share reads below 0% or past 100%.
const weightOf = (v: RouteVendor) => (v.weight && v.weight > 0 ? v.weight : 1);
const laneOf = (v: RouteVendor) => v.lane || 'sync';
// laneTotals is the weight of each lane of a tier: an entry shares only its own lane's calls, since live
// calls run only on Live entries (EffectiveRoute in internal/core/registry.go), as the model's page draws it.
function laneTotals(vs: RouteVendor[]): Record<string, { weight: number; n: number }> {
  const out: Record<string, { weight: number; n: number }> = {};
  for (const v of vs) {
    const t = (out[laneOf(v)] ??= { weight: 0, n: 0 });
    t.weight += weightOf(v);
    t.n++;
  }
  return out;
}
// shareText is an entry's share of its lane's calls: "75% of the calls", "50% of the Flex calls".
const shareText = (v: RouteVendor, total: number) =>
  `${percent(weightOf(v) / total)} of the ${laneOf(v) === 'sync' ? '' : `${LANE_WORDS[laneOf(v)] ?? laneOf(v)} `}calls`;

// canReserve says the route can keep time for its last tier: two or more tiers have a Live entry (CanReserve in
// internal/core/reserve.go).
export const canReserve = (route: Tier[]): boolean => route.filter((t) => (t.vendors ?? []).some((v) => laneOf(v) === 'sync')).length >= 2;

// VIA_CHAT are the types a via chat entry serves through a chat vendor (viaChatTypes in internal/store).
const VIA_CHAT = ['chat', 'evaluation', 'ocr'];
// servedTypes is what a vendor serves, as the server reads it (core.ServedTypes): a mapped vendor its mappings'
// types, a Gemini vendor on Vertex no embedding, any other its adapter's types. undefined when the adapter is
// not in the list.
export function servedTypes(spec: VendorSpec, adapters: AdapterInfo[]): string[] | undefined {
  const info = adapters.find((a) => a.name === spec.adapter);
  if (!info) return undefined;
  if (spec.adapter === 'mapped') return Object.keys(spec.mapping ?? {}).filter((t) => (info.types as string[]).includes(t));
  if (spec.adapter === 'gemini' && spec.platform === 'vertex') return info.types.filter((t) => t !== 'embedding');
  return info.types;
}
// serves says a vendor can serve a model's types on an entry, as the server checks a route (routeProblem in
// internal/store/adapter_types.go); an entry that goes via chat needs a chat vendor.
function serves(o: ApiObject, adapters: AdapterInfo[] | undefined, types: string[], via: string | undefined): boolean {
  const served = adapters && servedTypes(o.spec as unknown as VendorSpec, adapters);
  if (!served) return true;
  if (via === 'chat') return served.includes('chat') && types.every((t) => VIA_CHAT.includes(t));
  return types.every((t) => served.includes(t));
}
const adapterHint = (o: ApiObject) => (o.spec as unknown as VendorSpec).adapter;

// claimWords is a privacy claim in words: "zero data retention and no training on request, evidence: fake-a
// contract 4.2", without the evidence when evidence is false.
export function claimWords(p: VendorPrivacy, evidence = true): string {
  const level = (l: string | undefined, words: string) => (l === 'account' ? [words] : l === 'request' ? [`${words} on request`] : []);
  const parts = [...level(p.zdr, 'zero data retention'), ...level(p.no_training, 'no training')];
  if (p.regions?.length) parts.push(`region${p.regions.length > 1 ? 's' : ''} ${p.regions.join(', ')}`);
  const what = parts.join(' and ') || 'nothing declared';
  return evidence && p.evidence ? `${what}, evidence: ${p.evidence}` : what;
}

// tierTitle names a tier by its place, counted from 0 as the ledger, the call filter, the CLI and the API count
// tiers, in the words the route drawing uses: "Tier 0 · First choice", "Tier 1 · If the first tier fails".
export const tierTitle = (i: number): string => (i === 0 ? 'Tier 0 · First choice' : `Tier ${i} · If the ${ordinal(i - 1)} tier fails`);

// part is obj with changes, or undefined when nothing is left, so an emptied block leaves the entry.
function part<T extends object>(obj: T | undefined, changes: Partial<T>): T | undefined {
  const next = patch(obj ?? ({} as T), changes);
  return Object.keys(next).length ? next : undefined;
}

export interface RouteEditorProps {
  value: Tier[];
  onChange(next: Tier[]): void;
  // model is the model's name, for the fields that name it.
  model?: string;
  // types are the model's types: the vendor pickers offer only vendors that serve every one.
  types?: string[];
  // modelPrice and modelCapabilities are the model's own: an entry's own price and capabilities start as a copy.
  modelPrice?: Price;
  modelCapabilities?: Capabilities;
  disabled?: boolean;
  // errorFor marks a field with a problem; a field's key is its full path, route.0.vendors.1.lane.
  errorFor?(field: string): string | undefined;
}

// RouteEditor edits a model's route: add, remove and reorder tiers and their vendors, set each vendor's lane,
// weight, limits, timeout, error rules, stream waits, retry time, call options and own price, capabilities,
// dialect, privacy claim and prompt cache rules, and whether a tier shares its load as a pool.
export function RouteEditor({ value, onChange, model, disabled, errorFor, types, modelPrice, modelCapabilities }: RouteEditorProps): ReactElement {
  return (
    <RowList<Tier> label="Tiers" className="re" rows={value} onChange={onChange} reorder min={1} addLabel="Add tier"
      blank={() => ({ vendors: [blankVendor()] })}
      render={(tier, setTier, i) => (
        <TierRows tier={tier} i={i} set={setTier} model={model} disabled={disabled} errorFor={errorFor} types={types}
          modelPrice={modelPrice} modelCapabilities={modelCapabilities} />
      )} />
  );
}

interface Common {
  model?: string;
  disabled?: boolean;
  errorFor?(field: string): string | undefined;
  types?: string[];
  modelPrice?: Price;
  modelCapabilities?: Capabilities;
}

const POOL_ON = "Calls spread over these vendors by what each can take, and bobr learns each one's real limit.";
const POOL_OFF = 'Each call picks a vendor by weight, and bobr learns no limits here.';

function TierRows({ tier, i, set, model, disabled, errorFor, types, modelPrice, modelCapabilities }: {
  tier: Tier;
  i: number;
  set(next: Tier): void;
} & Common): ReactElement {
  const id = useId();
  const vendors = tier.vendors ?? [];
  const totals = laneTotals(vendors);
  const error = errorFor?.(`route.${i}.vendors`);
  return (
    <div className="re-tier" role="group" aria-labelledby={`${id}-t`} data-field={`route.${i}.vendors`}>
      <h4 className="re-tier-t" id={`${id}-t`}>{tierTitle(i)}</h4>
      <Switch label="Share load as a pool" hint={tier.pool ? POOL_ON : POOL_OFF} checked={!!tier.pool} disabled={disabled}
        data-field={`route.${i}.pool`} onChange={(on) => set(patch(tier, { pool: on ? {} : undefined }))} />
      {tier.pool && <PoolFields i={i} pool={tier.pool} disabled={disabled} errorFor={errorFor} set={(pool) => set(patch(tier, { pool }))} />}
      <RowList<RouteVendor> label={`Vendors of tier ${i}`} className="re-vendors" rows={vendors} reorder min={1} addLabel="Add vendor"
        blank={blankVendor} onChange={(next) => set(patch(tier, { vendors: next }))}
        render={(v, setV, j) => (
          <VendorRow v={v} set={setV} at={`route.${i}.vendors.${j}`} n={j + 1} label={`Tier ${i}, vendor ${j + 1}`} hints={i === 0 && j === 0}
            share={shareText(v, totals[laneOf(v)].weight)} pooled={!!tier.pool} model={model} disabled={disabled} errorFor={errorFor} types={types}
            modelPrice={modelPrice} modelCapabilities={modelCapabilities} />
        )} />
      {error && <div className="field-err">{error}</div>}
    </div>
  );
}

// PoolFields are a pool's three settings. Each is empty when the pool leaves it to bobr's default, and emptying
// one removes its key. The wait is shown in seconds and written in whole milliseconds.
function PoolFields({ i, pool, set, disabled, errorFor }: {
  i: number;
  pool: PoolSpec;
  set(next: PoolSpec): void;
  disabled?: boolean;
  errorFor?(field: string): string | undefined;
}): ReactElement {
  const at = (k: keyof PoolSpec) => `route.${i}.pool.${k}`;
  return (
    <div className="re-pool">
      <Field label="Start limit" hint="Where each vendor starts, in calls at once, before bobr learns its real limit. Empty means 4."
        data-field={at('initial')} error={errorFor?.(at('initial'))}>
        <NumberField value={pool.initial ?? null} integer min={0} unit="at once" placeholder="4" disabled={disabled}
          onChange={(n) => set(patch(pool, { initial: n ?? undefined }))} />
      </Field>
      <Field label="Lowest limit" hint="bobr never learns a limit below this. Empty means 1." data-field={at('min')} error={errorFor?.(at('min'))}>
        <NumberField value={pool.min ?? null} integer min={0} unit="at once" placeholder="1" disabled={disabled}
          onChange={(n) => set(patch(pool, { min: n ?? undefined }))} />
      </Field>
      <Field label="Wait for a free vendor" data-field={at('queue_ms')} error={errorFor?.(at('queue_ms'))}
        hint={i === 0 ? 'How long a call waits while every vendor is full. Up to 600 s. Empty means no wait.' : 'Only the first tier a call tries makes it wait.'}>
        <NumberField value={pool.queue_ms === undefined ? null : pool.queue_ms / 1000} min={0} max={MAX_QUEUE_S} step={0.1} unit="seconds"
          placeholder={NOT_SET} disabled={disabled} onChange={(s) => set(patch(pool, { queue_ms: s === null ? undefined : Math.round(s * 1000) }))} />
      </Field>
    </div>
  );
}

// Switched is what an entry held for the vendor it had before a person picked another: its own privacy claim
// and price, which belong to that vendor, and what the person chose for each ('' until they choose).
interface Switched { from: string; privacy?: VendorPrivacy; price?: Price; claim: Choice; cost: Choice }

function VendorRow({ v, set, at, n, label, share, hints, pooled, model, disabled, errorFor, types, modelPrice, modelCapabilities }: {
  v: RouteVendor;
  set(next: RouteVendor): void;
  at: string; // the entry's path, route.0.vendors.1
  n: number;
  label: string;
  share: string;
  hints: boolean; // the route's first entry explains each field; the entries after it repeat no help
  pooled?: boolean; // the entry's tier shares its load as a pool
} & Common): ReactElement {
  const id = useId();
  const hint = (text: string) => (hints ? text : undefined);
  const err = (key: string) => errorFor?.(`${at}.${key}`);
  // More starts open for an entry that sets something under it, and opens on a problem about a field in it. It
  // stays open once that problem is fixed, so editing the field does not fold it away.
  const inside = MORE_KEYS.some((k) => !!err(k))
    || entryOverrideProblems(v, at, label).some((q) => typeof q !== 'string' && !!errorFor?.(q.field));
  const [more, setMore] = useState(() => !!v.service_tier || Object.keys(v.on ?? {}).length > 0 || setsEntryFields(v) || setsOverrides(v) || inside);
  const [wasInside, setWasInside] = useState(inside);
  if (inside !== wasInside) {
    setWasInside(inside);
    if (inside) setMore(true);
  }
  const [switched, setSwitched] = useState<Switched | null>(null);
  const vendors = useObjects('vendor');
  const adapters = useSharedGet<AdapterInfo[]>('/admin/v1/adapters');
  const typesKey = (types ?? []).join(',');
  const filter = useCallback((o: ApiObject) => serves(o, adapters.data, typesKey ? typesKey.split(',') : [], v.via),
    [adapters.data, typesKey, v.via]);
  const spec = vendors.data?.find((o) => o.name === v.vendor)?.spec as VendorSpec | undefined;
  const adapter = spec && adapters.data?.find((a) => a.name === spec.adapter);
  // A dialect the vendor's adapter does not read holds the review here, where the entry is always drawn, so it
  // holds with More folded too.
  useFormProblem(entryDialectProblem(v, adapter, at, label));
  const limits = v.limits ?? {};
  const setLimits = (changes: Partial<Limits>) => set(patch(v, { limits: part(v.limits, changes) }));
  const kept = KEPT.filter(([k]) => v[k] !== undefined).map(([, w]) => w);
  const limit = (key: keyof Limits, name: string) => (
    <Field label={name}>
      <NumberField value={limits[key] ?? null} integer min={0} disabled={disabled} onChange={(n) => setLimits({ [key]: n ?? undefined })} />
    </Field>
  );

  // A privacy claim and a price on an entry stand in for its vendor's (internal/tenancy/privacy.go), so they
  // do not follow a new vendor unasked: the claim is removed until the person keeps it, and the review waits
  // until they choose for each. Picking the old vendor again puts both back as they were.
  const pickVendor = (name: string) => {
    const held = switched ?? { from: v.vendor, privacy: v.privacy, price: v.price, claim: '' as Choice, cost: '' as Choice };
    if (!held.from || name === held.from || (held.privacy === undefined && held.price === undefined)) {
      setSwitched(null);
      set(patch(v, { vendor: name, ...(switched && { privacy: switched.privacy, price: switched.price }) }));
      return;
    }
    setSwitched(held);
    set(patch(v, { vendor: name, privacy: held.claim === 'keep' ? held.privacy : undefined, price: held.cost === 'remove' ? undefined : held.price }));
  };
  const choose = (key: 'claim' | 'cost', c: Choice) => {
    const next = { ...switched!, [key]: c };
    setSwitched(next);
    if (key === 'claim') set(patch(v, { privacy: c === 'keep' ? next.privacy : undefined }));
    else set(patch(v, { price: c === 'keep' ? next.price : undefined }));
  };
  const claimAsked = !!switched && switched.privacy !== undefined;
  const costAsked = !!switched && switched.price !== undefined;
  useFormProblem(claimAsked && !switched.claim ? {
    field: `${at}.privacy`,
    message: `${label}: this entry claims ${claimWords(switched.privacy!, false)} for ${switched.from}. Keep that claim for ${v.vendor}, or remove it to use ${v.vendor}'s own.`,
  } : undefined);
  useFormProblem(costAsked && !switched.cost ? {
    field: `${at}.price`,
    message: `${label}: this entry has its own price, set for ${switched.from}. Keep it for ${v.vendor}, or remove it to use the model's price.`,
  } : undefined);
  const question = (key: 'claim' | 'cost', field: string, title: string, removeLabel: string) => {
    const e = err(field);
    return (
      <div className="re-ask" data-field={`${at}.${field}`}>
        <span className="re-label" id={`${id}-${key}`}>{title}</span>
        <Segmented<Choice> label={title} aria-describedby={`${id}-${key}-h`} value={switched![key]}
          options={[{ value: 'remove', label: removeLabel }, { value: 'keep', label: 'Keep it' }]} onChange={(c) => choose(key, c)} />
        {e ? <div className="field-err" id={`${id}-${key}-h`}>{e}</div> : <div className="field-hint" id={`${id}-${key}-h`}>
          {key === 'claim' ? `Until you choose, it is removed. Calls that need it go to ${v.vendor} only if ${v.vendor} claims it.`
            : 'Until you choose, it stays.'}
        </div>}
      </div>
    );
  };

  return (
    <div className="re-vendor" role="group" aria-label={label}>
      <div className="re-vendor-t" aria-hidden="true">Vendor {n}</div>
      <div className="re-grid">
        <Field label="Vendor" data-field={`${at}.vendor`} error={err('vendor')}>
          <ObjectPicker kind="vendor" value={v.vendor || null} placeholder="Pick a vendor" disabled={disabled} filter={filter} hint={adapterHint}
            noneText="No vendor serves this model's types yet." onChange={(x) => pickVendor(x ?? '')} />
        </Field>
        <Field label="Vendor's model id" hint={hint("The id this vendor gives the model.")} data-field={`${at}.vendor_model`} error={err('vendor_model')}>
          <input className="input mono" value={v.vendor_model ?? ''} autoComplete="off" spellCheck={false} disabled={disabled}
            onChange={(e) => set(patch(v, { vendor_model: e.target.value }))} />
        </Field>
        <Field label="Lane" hint={hint("Live calls run on Live entries. Flex is the vendor's slower, cheaper tier; Batch serves batch jobs.")}
          data-field={`${at}.lane`} error={err('lane')}>
          <Select<Lane> value={(v.lane || 'sync') as Lane} options={LANES} disabled={disabled}
            onChange={(l) => set(patch(v, { lane: l === 'sync' ? undefined : l }))} />
        </Field>
        <Field label="Weight" hint={hint("This vendor's share of its lane's calls in the tier.")} data-field={`${at}.weight`} error={err('weight')}>
          <NumberField value={v.weight ?? null} integer min={0} unit={share} disabled={disabled}
            onChange={(n) => set(patch(v, { weight: n ?? undefined }))} />
        </Field>
      </div>
      {laneOf(v) === 'batch' && spec && !spec.batch && (
        <p className="note warn">
          <Icon name="warn" size={14} />
          <span>
            Vendor {v.vendor} takes no batch jobs, so batch jobs skip this entry. Turn on Takes batch jobs in its Batch section on
            the <a className="link" href="#/vendors">Vendors</a> screen, or pick another lane.
          </span>
        </p>
      )}
      {claimAsked && question('claim', 'privacy', `Privacy claim set for ${switched!.from}`, `Remove it (use ${v.vendor}'s own)`)}
      {costAsked && question('cost', 'price', `Price set for ${switched!.from}`, "Remove it (use the model's price)")}
      <div className="re-limits" role="group" aria-labelledby={`${id}-l`} aria-describedby={hints || err('limits') ? `${id}-h` : undefined} data-field={`${at}.limits`}>
        <span className="re-label" id={`${id}-l`}>Limits</span>
        <div className="re-grid re-three">
          {limit('concurrency', 'At once')}
          {limit('rpm', 'Requests a minute')}
          {limit('tpm', 'Tokens a minute')}
        </div>
        {err('limits')
          ? <div className="field-err" id={`${id}-h`}>{err('limits')}</div>
          : hints && <div className="field-hint" id={`${id}-h`}>Caps on calls to this vendor. Empty means no limit.</div>}
      </div>
      <div className="re-grid">
        <Field label="Timeout per attempt" data-field={`${at}.timeout_ms`} error={err('timeout_ms')}
          hint={hint("The most one attempt may take, up to the first chunk of a stream. Empty means only the call's own deadline.")}>
          <NumberField value={v.timeout_ms === undefined ? null : v.timeout_ms / 1000} min={0} max={MAX_TIMEOUT_S} unit="seconds" disabled={disabled}
            onChange={(s) => set(patch(v, { timeout_ms: s === null ? undefined : Math.round(s * 1000) }))} />
        </Field>
      </div>
      <Button size="sm" variant="ghost" icon="chev" className="re-fold" aria-expanded={more} aria-controls={`${id}-more`} onClick={() => setMore(!more)}>
        More
      </Button>
      {more && (
        <div className="re-more" id={`${id}-more`}>
          <div className="re-grid">
            <Field label="Service tier" hint="A vendor's own tier name, sent as is. Leave empty unless the vendor documents one."
              data-field={`${at}.service_tier`}>
              <input className="input mono" value={v.service_tier ?? ''} autoComplete="off" spellCheck={false} disabled={disabled}
                onChange={(e) => set(patch(v, { service_tier: e.target.value || undefined }))} />
            </Field>
          </div>
          <ErrorRules value={v.on} at={`${at}.on`} disabled={disabled} onChange={(on) => set(patch(v, { on }))} />
          <RouteEntryFields entry={v} set={set} at={at} types={types} pooled={pooled} model={model} hints={hints} disabled={disabled}
            errorFor={errorFor} />
          <RouteEntryOverrides entry={v} onChange={set} at={at} label={label} vendor={spec} vendorsRead={vendors.data !== undefined}
            adapter={adapter} modelPrice={modelPrice} modelCapabilities={modelCapabilities} errorFor={errorFor ?? noError} disabled={disabled} />
        </div>
      )}
      {kept.length > 0 && <p className="re-note">Also set on this entry, kept as they are: {kept.join(', ')}.</p>}
    </div>
  );
}

// ErrorRules edits an entry's on map, a rule per row: a kind of failure, each kind once, and what bobr
// does then. A new rule takes the first kind not used yet, with what bobr does for it by default.
function ErrorRules({ value, onChange, at, disabled }: {
  value: RouteVendor['on'];
  onChange(next: RouteVendor['on']): void;
  at: string;
  disabled?: boolean;
}): ReactElement {
  const id = useId();
  const rows: Rule[] = Object.entries(value ?? {}).map(([kind, action]) => ({ kind, action }));
  const used = new Set(rows.map((r) => r.kind));
  const write = (next: Rule[]) => onChange(next.length ? Object.fromEntries(next.map((r) => [r.kind, r.action as Action])) : undefined);
  const blank = (): Rule => {
    const kind = KINDS.find((k) => !used.has(k)) ?? KINDS[0];
    return { kind, action: defaultAction(kind) };
  };
  return (
    <div className="re-group" data-field={at}>
      <span className="re-label" id={`${id}-l`}>When an attempt fails</span>
      <span className="field-hint" id={`${id}-h`}>What bobr does next, by kind of failure. A kind not listed does the default.</span>
      <RowList<Rule> label="When an attempt fails" aria-describedby={`${id}-h`} rows={rows} max={KINDS.length} addLabel="Add a rule" blank={blank}
        onChange={write}
        render={(r, setRule, k) => (
          <div className="re-rule">
            <Select aria-label={`Failure ${k + 1}`} value={r.kind} disabled={disabled}
              options={KINDS.filter((x) => x === r.kind || !used.has(x)).map((x) => ({ value: x, label: KIND_WORDS[x] }))}
              onChange={(kind) => setRule({ ...r, kind })} />
            <span className="re-then" aria-hidden="true">then</span>
            <Select aria-label={`Then ${k + 1}`} value={r.action as Action} options={ACTIONS} disabled={disabled}
              onChange={(action) => setRule({ ...r, action })} />
          </div>
        )} />
      <div className="field-hint">By default: refused, bad request and canceled stop; every other failure tries the next vendor.</div>
    </div>
  );
}

// ---- The check and the drawer.

// routeProblems is the drawer's check before the dry run, every problem at once, each on the field it is about,
// in the words of the server's rules (ModelSpec.validate in internal/core/registry.go): at least one tier, at
// least one vendor in each, a vendor and its model id on each entry, no negative number, a timeout of at most an
// hour, each entry's waits, retry time and call options (entryFieldProblems, which lets through a value stored
// out of bounds that the entry carries unchanged), its own price, capabilities, privacy claim and prompt cache
// rules (entryOverrideProblems), a vendor at most once in each lane of the whole route, a pool's lowest limit not
// above its start and a wait of at most 600 seconds, the time kept for the last tier, and the aliases. stored is
// the model as saved.
export function routeProblems(spec: ModelSpec, stored?: ModelSpec): Problem[] | undefined {
  const out: Problem[] = [];
  const route = spec.route ?? [];
  if (!route.length) out.push({ field: 'route', message: 'The route needs at least one tier. Add one.' });
  const seen = new Map<string, string>(); // vendor and lane to where it is first: "tier 0"
  for (const [i, tier] of route.entries()) {
    if (!tier.vendors?.length) {
      out.push({ field: `route.${i}.vendors`, message: `Tier ${i} needs at least one vendor. Add one, or remove the tier.` });
      continue;
    }
    for (const [j, v] of tier.vendors.entries()) {
      const at = (key: string, message: string) => out.push({ field: `route.${i}.vendors.${j}.${key}`, message: `Tier ${i}, vendor ${j + 1}: ${message}` });
      if (!v.vendor) at('vendor', 'the vendor is required. Pick the vendor that serves this model.');
      if (!v.vendor_model?.trim()) at('vendor_model', "the vendor's model id is required. Enter the id this vendor gives the model.");
      if ((v.weight ?? 0) < 0) at('weight', 'the weight is 0 or more.');
      if (Object.values(v.limits ?? {}).some((n) => (n ?? 0) < 0)) at('limits', 'a limit is 0 or more, or empty for no limit.');
      if ((v.timeout_ms ?? 0) < 0) at('timeout_ms', 'the timeout per attempt is 0 or more, or empty.');
      if ((v.timeout_ms ?? 0) > MAX_TIMEOUT_S * 1000) at('timeout_ms', `the timeout per attempt is at most ${count(MAX_TIMEOUT_S)} seconds.`);
      out.push(...entryFieldProblems(v, { at: `route.${i}.vendors.${j}`, label: `Tier ${i}, vendor ${j + 1}`, types: spec.types, pooled: !!tier.pool, stored }));
      out.push(...entryOverrideProblems(v, `route.${i}.vendors.${j}`, `Tier ${i}, vendor ${j + 1}`));
      if (!v.vendor) continue;
      const lane = laneOf(v);
      const first = seen.get(`${v.vendor} ${lane}`);
      if (first) {
        at('lane', `vendor ${v.vendor} already serves the ${LANE_WORDS[lane] ?? lane} lane in ${first}, and a route uses a vendor once per lane. ` +
          'Pick another lane here, or another vendor.');
      } else seen.set(`${v.vendor} ${lane}`, tier.vendors.length === 1 ? `tier ${i}` : `tier ${i}, vendor ${j + 1}`);
    }
    const p = tier.pool;
    if (p && (p.initial ?? 0) > 0 && (p.min ?? 0) > 0 && p.min! > p.initial!) {
      out.push({ field: `route.${i}.pool.min`, message: `Tier ${i}: the lowest limit cannot be above the start limit.` });
    }
    if (p && (p.queue_ms ?? 0) > MAX_QUEUE_S * 1000) {
      out.push({ field: `route.${i}.pool.queue_ms`, message: `Tier ${i}: a call can wait at most ${count(MAX_QUEUE_S)} seconds.` });
    }
  }
  const reserve = spec.reserve_ms ?? 0;
  if (reserve > MAX_RESERVE_S * 1000) out.push({ field: 'reserve_ms', message: `The time kept for the last tier is at most ${count(MAX_RESERVE_S)} seconds.` });
  else if (reserve > 0 && !canReserve(route)) {
    out.push({ field: 'reserve_ms', message: 'Keeping time for the last tier needs at least two tiers with Live entries. Add a tier, or clear this.' });
  }
  const aliases = spec.aliases ?? [];
  if (aliases.length > MAX_ALIASES) out.push({ field: 'aliases', message: `A model has at most ${MAX_ALIASES} aliases.` });
  const names = new Set<string>();
  for (const a of aliases) {
    if (!ALIAS.test(a)) out.push({ field: 'aliases', message: `Alias "${a}" is 1 to 248 characters of printable ASCII, with no space, @ or comma.` });
    else if (names.has(a.toLowerCase())) out.push({ field: 'aliases', message: `Alias "${a}" is listed twice: aliases match in any case.` });
    names.add(a.toLowerCase());
  }
  return out.length ? out : undefined;
}

const NO_MODEL = { types: [], route: [] } as unknown as ModelSpec; // never drawn: the drawer edits a stored model
const NO_OPTIONS: Option[] = []; // aliases are typed, not picked
const routeProblem = (draft: ModelSpec, _name: string, stored?: ModelSpec) => routeProblems(draft, stored);

// RouteEditorDrawer edits a stored model's route, aliases and the time kept for its last tier. Saving writes the
// whole model, so it opens on the stored spec without the keys only bobr writes and changes only what the form draws.
export function RouteEditorDrawer({ model, onClose, onSaved }: { model: ApiObject; onClose(): void; onSaved(saved: ApiObject): void }): ReactElement {
  const object = useMemo(
    () => ({ ...model, spec: withoutServerFields(model.spec as unknown as ModelSpec) as unknown as ApiObject['spec'] }),
    [model],
  );
  return (
    <ObjectEditor<ModelSpec> kind="model" noun="model" object={object} wide initial={NO_MODEL} problem={routeProblem}
      title={<>Route of <span className="mono">{model.name}</span></>} onClose={onClose} onSaved={onSaved}>
      {(draft, set, ctx) => <RouteForm name={model.name} draft={draft} set={set} ctx={ctx} />}
    </ObjectEditor>
  );
}

function RouteForm({ name, draft, set, ctx }: { name: string; draft: ModelSpec; set(next: ModelSpec): void; ctx: FormContext<ModelSpec> }): ReactElement {
  const route = draft.route ?? [];
  const reserveOk = canReserve(route);
  return (
    <div className="rf">
      <p className="rf-lede">
        Every operation that runs <span className="mono">{name}</span> calls this route. An operation with its own vendor order calls
        only those vendors, one tier each in that order, with no pool. Saving writes the whole model: its price and capabilities stay
        as they are.
      </p>
      <Section title="Tiers" data-field="route"
        hint="Tiers are tried in order: when every vendor of a tier fails, the next tier takes the call. Inside a tier, vendors share the calls by weight.">
        <RouteEditor value={route} model={name} types={draft.types} modelPrice={draft.price} modelCapabilities={draft.capabilities}
          disabled={ctx.readOnly} errorFor={ctx.errorFor} onChange={(next) => set(patch(draft, { route: next }))} />
        {ctx.errorFor('route') && <div className="field-err">{ctx.errorFor('route')}</div>}
      </Section>
      <Section title="Last tier">
        <Field label="Time kept for the last tier" data-field="reserve_ms" error={ctx.errorFor('reserve_ms')}
          hint={reserveOk
            ? "Part of each call's deadline kept for the last tier: an attempt on an earlier tier ends that long before the deadline. Empty keeps none."
            : 'Needs at least two tiers with Live entries.'}>
          <NumberField value={draft.reserve_ms === undefined ? null : draft.reserve_ms / 1000} min={0} max={MAX_RESERVE_S} step={0.1} unit="seconds"
            disabled={ctx.readOnly || (!reserveOk && draft.reserve_ms === undefined)}
            onChange={(s) => set(patch(draft, { reserve_ms: s === null ? undefined : Math.round(s * 1000) }))} />
        </Field>
      </Section>
      <Section title="Other names">
        <Field label="Aliases" data-field="aliases" error={ctx.errorFor('aliases')}
          hint="Names a caller may use for this model, matched in any case. A caller may add @ and a thinking level, such as @low.">
          <MultiSelect value={draft.aliases ?? []} options={NO_OPTIONS} allowCustom max={MAX_ALIASES} placeholder="Add a name"
            emptyText="Type a name and press Enter." disabled={ctx.readOnly}
            onChange={(next) => set(patch(draft, { aliases: next.length ? next : unlessDefault(ctx.stored, 'aliases', [] as string[], []) }))} />
        </Field>
      </Section>
    </div>
  );
}
