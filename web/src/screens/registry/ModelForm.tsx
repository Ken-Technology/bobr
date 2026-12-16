// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The model form, drawn inside ObjectEditor: what the model does (its types, family and catalog
// identity), what it can do (thinking levels and budgets, tools, output limits), what it costs (per
// token or per unit, with unit rules and where the price was read, or included in a plan), and for a new
// model its first vendor. A stored model's route is never drawn here: it is written back as stored. Every
// change goes through patch, so a field the form does not show is kept. The editor words the change
// (describeChange). PriceFields and CapabilitiesFields draw a price and capabilities anywhere a spec holds
// them: at names their place in the spec, for the data-field of each field and the problems about it.
import './model-form.css';
import { type ReactElement, useId, useMemo, useState } from 'react';
import type { components } from '../../api/schema';
import type { ApiObject, ModelSpec, RouteVendor, ThinkingLevel } from '../../api/types';
import { patch, unlessDefault, useObjects } from '../../lib/objects';
import { Combobox, MultiSelect, type Option } from '../../ui/Combobox';
import { DateField } from '../../ui/DateField';
import { ButtonTabs, KeyValueRows, NumberField, RowList, Section, Select, Switch } from '../../ui/form';
import type { FormContext, Problem } from '../../ui/formContext';
import { Button, Field } from '../../ui/kit';
import { ObjectEditor } from '../../ui/ObjectEditor';
import { ObjectPicker } from '../../ui/pickers';
import { LEVEL_WORDS } from '../../ui/ThinkingSelect';
import { THINKING_LADDER } from './registry';

type S = components['schemas'];
type Capabilities = S['Capabilities'];
type Price = S['Price'];
type UnitRule = S['UnitRule'];

const NAME_HINT = 'The name operations use, like large-2.';
// A new model serves chat and names one vendor, both of which the person fills in.
const INITIAL = { types: ['chat'], route: [{ vendors: [{ vendor: '', vendor_model: '' }] }] } as ModelSpec;
const NONE = {};

// TYPE_WORDS names each operation type a model can serve.
export const TYPE_WORDS: Record<string, string> = {
  chat: 'Chat', embedding: 'Embedding', rerank: 'Rerank', transcription: 'Transcription', speech: 'Speech', image: 'Image', video: 'Video',
  ocr: 'OCR', evaluation: 'Evaluation', external: 'External', realtime: 'Realtime',
};
const TYPES: Option[] = Object.entries(TYPE_WORDS).map(([value, label]) => ({ value, label }));

const LEVELS: Option[] = THINKING_LADDER.map((value) => ({ value, label: LEVEL_WORDS[value], hint: value === 'none' ? 'Thinking off' : undefined }));
const MAX_BUDGET = 1_000_000;

type Flag = 'tools' | 'json_schema' | 'streaming' | 'prompt_cache' | 'no_temperature';
const FLAGS: { key: Flag; label: string; hint?: string }[] = [
  { key: 'tools', label: 'Tools' },
  { key: 'json_schema', label: 'JSON schema output' },
  { key: 'streaming', label: 'Streaming' },
  { key: 'prompt_cache', label: 'Prompt cache', hint: 'The vendor caches repeated prompt prefixes.' },
  { key: 'no_temperature', label: 'Takes no temperature', hint: 'Most reasoning models: bobr leaves the field out.' },
];

type TokenKey = 'input' | 'output' | 'cache_read' | 'cache_write' | 'cache_write_long' | 'reasoning' | 'audio_input' | 'image_input'
  | 'audio_output' | 'image_output';
// TOKEN_PRICES are the prices per 1M tokens, in the form's order; more are under "More token prices".
const TOKEN_PRICES: { key: TokenKey; label: string; hint?: string; more?: boolean }[] = [
  { key: 'input', label: 'Input' },
  { key: 'output', label: 'Output' },
  { key: 'cache_read', label: 'Cache read', hint: '0 bills at the input price.' },
  // The cache write pair has the model page's names.
  { key: 'cache_write', label: 'Cache write, 5 minutes', hint: 'Writes with the default lifetime. 0 bills at the input price.' },
  {
    key: 'cache_write_long', label: 'Cache write, 1 hour',
    hint: 'Writes with the long lifetime: 1 hour at Anthropic, 12 hours at OpenAI. 0 bills as a 5-minute write.',
  },
  { key: 'reasoning', label: 'Reasoning', hint: '0 bills reasoning tokens as output.' },
  { key: 'audio_input', label: 'Audio input', hint: '0 bills them at the input price.', more: true },
  { key: 'image_input', label: 'Image input', hint: '0 bills them at the input price.', more: true },
  { key: 'audio_output', label: 'Audio output', hint: '0 bills them at the output price.', more: true },
  { key: 'image_output', label: 'Image output', hint: '0 bills them at the output price.', more: true },
];

const UNITS: { value: string; label: string }[] = [
  { value: 'second', label: 'Second' }, { value: 'character', label: 'Character' }, { value: 'image', label: 'Image' }, { value: 'page', label: 'Page' },
  { value: 'request', label: 'Request' }, { value: 'item', label: 'Item' }, { value: 'vendor_unit', label: "The vendor's own unit" },
];
const UNIT_KEYS = ['per_unit', 'unit_kind', 'unit_name'];
const UNIT_NAME = /^[a-z0-9_]{1,64}$/;
// FACTS are the facts a unit rule can match (FactKeys in internal/core/units.go). LIST_FACTS hold every value
// a call used, joined with ',', so a rule names one of them (ListFacts there).
const FACTS = ['agent_listen', 'agent_speak', 'agent_think', 'bridge', 'diarize', 'language', 'quality', 'realtime', 'resolution', 'size', 'voice'];
const LIST_FACTS = ['agent_listen', 'agent_speak', 'agent_think'];
const FACT_LIST = `${FACTS.slice(0, -1).join(', ')} or ${FACTS[FACTS.length - 1]}`;
const MAX_RULES = 32;
const MAX_FACTS = 8;

type Source = Exclude<NonNullable<Price['source']>, ''>;
const SOURCES: { value: Source; label: string }[] = [
  { value: 'manual', label: 'Set by a person' }, { value: 'catalog', label: 'The catalog' }, { value: 'listing', label: "The vendor's list" },
  { value: 'carried', label: 'Carried from an older model' },
];
// A price's values: changing one makes the price a person's, so the catalog no longer writes over it.
const PRICE_VALUES = new Set<string>([...TOKEN_PRICES.map((f) => f.key), 'per_unit', 'unit_kind', 'unit_name', 'unit_rules', 'included']);
// RATES are a price's keys that bill: an included price takes none of them (Price.validate in internal/core/registry.go).
const RATES = [...TOKEN_PRICES.map((f) => f.key), 'per_unit', 'unit_rules'] as const;
const NO_RATES = Object.fromEntries(RATES.map((k) => [k, undefined])) as Partial<Price>;

// Each field's data-field is its full dot path under at: a budget per level and a unit rule per row.
const budgetField = (at: string, level: string) => `${at}.thinking_budgets.${level}`;
const ruleField = (at: string, i: number) => `${at}.unit_rules.${i}`;

// part is obj with changes, or undefined when nothing is left, so an emptied block leaves the spec.
function part<T extends object>(obj: T | undefined, changes: Partial<T>): T | undefined {
  const next = patch(obj ?? ({} as T), changes);
  return Object.keys(next).length ? next : undefined;
}

const rankOf = (level: string) => {
  const i = THINKING_LADDER.indexOf(level as ThinkingLevel);
  return i < 0 ? THINKING_LADDER.length : i;
};
// ladder puts levels in the ladder's order, from none to max; a level it does not know goes last.
const ladder = (levels: string[]) => [...levels].sort((a, b) => rankOf(a) - rankOf(b));
const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`;
// unitWord is what one unit is called after "USD per": "second", or the vendor's own unit by its name.
export function unitWord(price: Price): string {
  if (price.unit_kind === 'vendor_unit') return price.unit_name || 'unit';
  return price.unit_kind ? (UNITS.find((u) => u.value === price.unit_kind)?.label.toLowerCase() ?? price.unit_kind) : 'unit';
}

export interface ModelEditorProps {
  object?: ApiObject; // the stored model; absent for a new one
  name?: string; // fixes a new model's name; without it the drawer asks for one
  onClose(): void;
  onSaved(saved: ApiObject): void;
  onDeleted?(): void; // when set, a stored model shows Delete
}

const problem = (draft: ModelSpec, _name: string, stored?: ModelSpec) => modelProblem(draft, stored);

// ModelEditor edits a stored model, or creates one from its first vendor, in the editor's drawer.
export function ModelEditor(p: ModelEditorProps): ReactElement {
  return (
    <ObjectEditor<ModelSpec> kind="model" noun="model" object={p.object} name={p.name} wide initial={INITIAL} nameHint={NAME_HINT}
      problem={problem} onClose={p.onClose} onSaved={p.onSaved} onDeleted={p.onDeleted}>
      {(draft, set, ctx) => <ModelForm draft={draft} set={set} ctx={ctx} />}
    </ObjectEditor>
  );
}

interface FormProps { draft: ModelSpec; set(next: ModelSpec): void; ctx: FormContext<ModelSpec> }

function ModelForm({ draft, set, ctx }: FormProps): ReactElement {
  const families = useObjects('family');
  const familyOptions = useMemo<Option[]>(() => (families.data ?? []).map((o) => ({ value: o.name })), [families.data]);
  const { errorFor, readOnly } = ctx;
  return (
    <div className="mf">
      <Section title="What it does" hint="The kinds of operation this model serves.">
        <Field label="Types" hint="An operation runs only on a model that lists its type." data-field="types" error={errorFor('types')}>
          <MultiSelect value={draft.types ?? []} options={TYPES} placeholder="Pick a type" disabled={readOnly}
            onChange={(v) => set(patch(draft, { types: v as ModelSpec['types'] }))} />
        </Field>
        <div className="mf-grid">
          <Field label="Family" hint="Versions of one model line. An operation can name the family and follow its current model."
            data-field="family" error={errorFor('family')}>
            <Combobox value={draft.family ?? null} options={familyOptions} allowCustom clearable placeholder="No family" disabled={readOnly}
              loading={families.loading && !families.data} onChange={(v) => set(patch(draft, { family: v || undefined }))} />
          </Field>
          <Field label="Catalog identity" hint="This model's id in the public model catalog, like acme/swift-3. The catalog sets it; leave it as is."
            data-field="catalog" error={errorFor('catalog')}>
            <input className="input mono" value={draft.catalog ?? ''} maxLength={256} autoComplete="off" spellCheck={false} disabled={readOnly}
              onChange={(e) => set(patch(draft, { catalog: e.target.value || undefined }))} />
          </Field>
        </div>
      </Section>

      <Section title="Capabilities" hint="What the model accepts. bobr leaves out what a model cannot take.">
        <CapabilitiesFields value={draft.capabilities} stored={ctx.stored?.capabilities} at="capabilities" errorFor={errorFor} disabled={readOnly}
          onChange={(c) => set(patch(draft, { capabilities: c }))} />
      </Section>
      <Section title="Price" hint="What bobr charges each call at. 0 is not free for a cache price: it bills at the input price.">
        <PriceFields value={draft.price} stored={ctx.stored?.price} at="price" errorFor={errorFor} disabled={readOnly}
          onChange={(pr) => set(patch(draft, { price: pr }))} />
      </Section>
      {ctx.isNew && <FirstVendor draft={draft} set={set} ctx={ctx} />}
    </div>
  );
}

export interface CapabilitiesFieldsProps {
  value: Capabilities | undefined;
  onChange(next: Capabilities | undefined): void;
  stored?: Capabilities;
  at: string; // the data-field prefix: capabilities on the model
  errorFor(field: string): string | undefined;
  disabled?: boolean;
}

// CapabilitiesFields draws what a model accepts: its thinking levels with a budget per level, its switches
// and its token limits. onChange gets undefined when nothing is left, so the key leaves the spec.
export function CapabilitiesFields({ value, onChange, stored, at, errorFor, disabled }: CapabilitiesFieldsProps): ReactElement {
  const caps = value ?? {};
  const levels = caps.thinking_levels ?? [];
  const budgets = caps.thinking_budgets ?? {};
  const budgetsId = useId();
  const setCaps = (changes: Partial<Capabilities>) => onChange(part(value, changes));
  // A level that is no longer picked drops its budget.
  const pickLevels = (picked: string[]) => {
    const next = ladder(picked) as ThinkingLevel[];
    const kept = Object.fromEntries(Object.entries(budgets).filter(([l]) => next.includes(l as ThinkingLevel)));
    setCaps({
      thinking_levels: unlessDefault(stored, 'thinking_levels', next, []),
      thinking_budgets: caps.thinking_budgets === undefined ? undefined : unlessDefault(stored, 'thinking_budgets', kept, {}),
    });
  };
  const setBudget = (level: string, v: number | null) =>
    setCaps({ thinking_budgets: unlessDefault(stored, 'thinking_budgets', patch(budgets, { [level]: v ?? undefined }), {}) });

  return (
    <>
      <Field label="Thinking levels it accepts" hint="The levels it accepts. Leave it empty when the model has no thinking control." data-field={`${at}.thinking_levels`}
        error={errorFor(`${at}.thinking_levels`)}>
        <MultiSelect value={levels} options={LEVELS} placeholder="No thinking control" disabled={disabled} onChange={pickLevels} />
      </Field>
      {levels.length > 0 && (
        <div className="mf-group" role="group" aria-labelledby={`${budgetsId}-l`} aria-describedby={`${budgetsId}-h`}
          data-field={`${at}.thinking_budgets`}>
          <span className="mf-label" id={`${budgetsId}-l`}>Thinking budgets</span>
          <div className="mf-budgets">
            {levels.map((l) => (
              <Field key={l} label={LEVEL_WORDS[l] ?? l} data-field={budgetField(at, l)} error={errorFor(budgetField(at, l))}>
                <NumberField value={budgets[l] ?? null} integer min={0} max={MAX_BUDGET} unit="tokens" disabled={disabled}
                  onChange={(v) => setBudget(l, v)} />
              </Field>
            ))}
          </div>
          <div className="field-hint" id={`${budgetsId}-h`}>A token budget per level, for models that take one (Gemini style). Empty means none.</div>
        </div>
      )}
      <div className="mf-grid">
        {FLAGS.map((f) => (
          <Switch key={f.key} label={f.label} hint={f.hint} checked={!!caps[f.key]} data-field={`${at}.${f.key}`} disabled={disabled}
            onChange={(on) => setCaps({ [f.key]: unlessDefault(stored, f.key, on, false) })} />
        ))}
      </div>
      <div className="mf-grid">
        <Field label="Max output tokens" data-field={`${at}.max_output_tokens`} error={errorFor(`${at}.max_output_tokens`)}>
          <NumberField value={caps.max_output_tokens ?? null} integer min={0} unit="tokens" disabled={disabled}
            onChange={(v) => setCaps({ max_output_tokens: v ?? undefined })} />
        </Field>
        <Field label="Context window" hint="Input and output tokens together. Empty means unknown." data-field={`${at}.context_window`}
          error={errorFor(`${at}.context_window`)}>
          <NumberField value={caps.context_window ?? null} integer min={0} unit="tokens" disabled={disabled}
            onChange={(v) => setCaps({ context_window: v ?? undefined })} />
        </Field>
      </div>
    </>
  );
}

export interface PriceFieldsProps {
  value: Price | undefined;
  onChange(next: Price | undefined): void;
  stored?: Price;
  at: string; // the data-field prefix: price on the model, route.0.vendors.1.price on a route entry
  errorFor(field: string): string | undefined;
  disabled?: boolean;
}

// PriceFields draws one price: included in a plan, or per token and per unit with unit rules, and where it
// was read and who set it. onChange gets undefined when the price is left empty, so its key leaves the spec.
export function PriceFields({ value, onChange, stored, at, errorFor, disabled }: PriceFieldsProps): ReactElement {
  const price = value ?? {};
  const tabsId = useId();
  // A person who changes a price the catalog, the vendor's list or an older model set makes it theirs:
  // Set by turns to a person, unless they picked Set by themselves, so the catalog does not write over it.
  const [pickedSource, setPickedSource] = useState(false);
  const setPrice = (changes: Partial<Price>) => {
    const theirs = !pickedSource && !!price.source && price.source !== 'manual' && Object.keys(changes).some((k) => PRICE_VALUES.has(k));
    onChange(part(value, theirs ? { ...changes, source: 'manual' } : changes));
  };
  // It starts on Per unit for a model priced only per unit. The tabs only change which fields show.
  const [tab, setTab] = useState<'token' | 'unit'>(() => (price.per_unit && !price.input && !price.output ? 'unit' : 'token'));
  const [more, setMore] = useState(() => TOKEN_PRICES.some((f) => f.more && price[f.key] !== undefined));
  // A problem with a field this view hides shows that field, once, as the problem appears: the first
  // in the form's order, the one the editor marks and focuses. The person can still switch tabs after.
  const tokenError = TOKEN_PRICES.find((f) => errorFor(`${at}.${f.key}`));
  const unitError = UNIT_KEYS.map((k) => `${at}.${k}`).find((f) => errorFor(f))
    ?? (price.unit_rules ?? []).map((_, i) => ruleField(at, i)).find((f) => errorFor(f));
  const shown = tokenError ? `${at}.${tokenError.key}` : unitError;
  const [seen, setSeen] = useState<string>();
  if (shown !== seen) {
    setSeen(shown);
    if (tokenError) setTab('token');
    else if (unitError) setTab('unit');
    if (tokenError?.more) setMore(true);
  }

  // An included price takes no rate: its rate fields are off and its unit rules are not drawn.
  const included = !!price.included;
  const tokensSet = TOKEN_PRICES.filter((f) => price[f.key] !== undefined).length;
  const unitsSet = (price.per_unit !== undefined ? 1 : 0) + (price.unit_rules?.length ?? 0);
  const also = tab === 'unit'
    ? tokensSet > 0 && `Also set: ${plural(tokensSet, 'price')} per token.`
    : unitsSet > 0 && `Also set: ${plural(unitsSet, 'price')} per unit.`;
  const tokenField = (f: (typeof TOKEN_PRICES)[number]) => (
    <Field key={f.key} label={f.label} hint={f.hint} data-field={`${at}.${f.key}`} error={errorFor(`${at}.${f.key}`)}>
      <NumberField value={price[f.key] ?? null} min={0} unit="USD per 1M tokens" disabled={disabled || included}
        onChange={(v) => setPrice({ [f.key]: v ?? undefined })} />
    </Field>
  );

  return (
    <>
      <Switch label="Included in a plan" checked={included} disabled={disabled} data-field={`${at}.included`}
        hint="The operator's plan pays for these calls: each costs 0 and records the cost source subscription. It takes no rate."
        onChange={(on) => setPrice(on ? { included: true, ...NO_RATES } : { included: undefined })} />
      {included && <p className="mf-note">Included in a plan: each call costs 0, so the price takes no rate.</p>}
      <ButtonTabs value={tab} label="Price by" controls={tabsId} onChange={setTab}
        tabs={[{ value: 'token', label: 'Per token' }, { value: 'unit', label: 'Per unit' }]} />
      <div role="tabpanel" id={`${tabsId}-${tab}`} aria-labelledby={`${tabsId}-${tab}-tab`} className="mf-panel">
        {also && <p className="mf-note">{also}</p>}
        {tab === 'token' ? (
          <>
            <div className="mf-grid">{TOKEN_PRICES.filter((f) => !f.more).map(tokenField)}</div>
            <Button size="sm" variant="ghost" icon="chev" className="mf-more" aria-expanded={more} onClick={() => setMore(!more)}>
              More token prices
            </Button>
            {more && <div className="mf-grid">{TOKEN_PRICES.filter((f) => f.more).map(tokenField)}</div>}
          </>
        ) : (
          <>
            <div className="mf-grid">
              <Field label="Price per unit" data-field={`${at}.per_unit`} error={errorFor(`${at}.per_unit`)}>
                <NumberField value={price.per_unit ?? null} min={0} unit={`USD per ${unitWord(price)}`} disabled={disabled || included}
                  onChange={(v) => setPrice({ per_unit: v ?? undefined })} />
              </Field>
              <Field label="Unit" data-field={`${at}.unit_kind`} error={errorFor(`${at}.unit_kind`)}>
                <Select value={price.unit_kind ?? ''} options={UNITS} placeholder="Pick a unit" disabled={disabled}
                  onChange={(v) => setPrice({ unit_kind: v })} />
              </Field>
              {(price.unit_kind === 'vendor_unit' || price.unit_name !== undefined) && (
                <Field label="Unit name" hint="What the vendor calls it, like credits. Shown, never priced." data-field={`${at}.unit_name`}
                  error={errorFor(`${at}.unit_name`)}>
                  <input className="input mono" value={price.unit_name ?? ''} autoComplete="off" spellCheck={false} disabled={disabled}
                    onChange={(e) => setPrice({ unit_name: e.target.value || undefined })} />
                </Field>
              )}
            </div>
            {!included && (
              <UnitRules rules={price.unit_rules ?? []} at={at} errorFor={errorFor} disabled={disabled}
                onChange={(next) => setPrice({ unit_rules: next.length ? next : unlessDefault(stored, 'unit_rules', [], []) })} />
            )}
          </>
        )}
      </div>
      <div className="mf-group">
        <h4 className="mf-h">Price source</h4>
        <div className="mf-grid mf-three">
          <Field label="Source page" hint="Where the price was read, for people; bobr never fetches it." data-field={`${at}.source_url`}
            error={errorFor(`${at}.source_url`)}>
            <input className="input" type="url" value={price.source_url ?? ''} autoComplete="off" spellCheck={false} placeholder="https://"
              disabled={disabled} onChange={(e) => setPrice({ source_url: e.target.value || undefined })} />
          </Field>
          <Field label="Read on" hint="The day it was read." data-field={`${at}.as_of`} error={errorFor(`${at}.as_of`)}>
            <DateField value={price.as_of ?? null} disabled={disabled} onChange={(d) => setPrice({ as_of: d ?? undefined })} />
          </Field>
          <Field label="Set by" hint="The catalog never writes over a price a person set." data-field={`${at}.source`} error={errorFor(`${at}.source`)}>
            <Select<Source> value={(price.source || 'manual') as Source} options={SOURCES} disabled={disabled}
              onChange={(v) => {
                setPickedSource(true);
                setPrice({ source: unlessDefault(stored, 'source', v, 'manual') });
              }} />
          </Field>
        </div>
      </div>
    </>
  );
}

// UnitRules edits the unit rules: per rule the facts a call must match and the price per unit they set.
// A rule with a problem is marked as a whole: its data-field is <at>.unit_rules.<i>, and its message
// shows under it.
function UnitRules({ rules, at, errorFor, disabled, onChange }: {
  rules: UnitRule[];
  at: string;
  errorFor(field: string): string | undefined;
  disabled?: boolean;
  onChange(next: UnitRule[]): void;
}): ReactElement {
  const id = useId();
  return (
    <div className="mf-group" data-field={`${at}.unit_rules`} aria-describedby={`${id}-h`}>
      <span className="mf-label" id={`${id}-l`}>Unit rules</span>
      <RowList<UnitRule> label="Unit rules" rows={rules} max={MAX_RULES} reorder addLabel="Add a rule" blank={() => ({ when: {} }) as UnitRule}
        onChange={onChange}
        render={(rule, setRule, i) => {
          const error = errorFor(ruleField(at, i));
          return (
            <div className="mf-rule" data-field={ruleField(at, i)} role="group" aria-label={`Rule ${i + 1}`}
              aria-describedby={error ? `${id}-e${i}` : undefined}>
              <Field label="When" hint={`Facts: ${FACTS.join(', ')}`}>
                <KeyValueRows value={rule.when ?? NONE} keyLabel="Fact" valueLabel="Value" addLabel="Add a fact"
                  onChange={(when) => setRule({ ...rule, when })} />
              </Field>
              <Field label="Price per unit">
                <NumberField aria-label={`Price per unit, rule ${i + 1}`} value={rule.per_unit ?? null} min={0} unit="USD" disabled={disabled}
                  onChange={(v) => setRule(patch(rule, { per_unit: v ?? undefined }))} />
              </Field>
              {error && <div className="field-err mf-rule-err" id={`${id}-e${i}`}>{error}</div>}
            </div>
          );
        }} />
      <div className="field-hint" id={`${id}-h`}>The first rule whose facts all match sets the price.</div>
    </div>
  );
}

// FirstVendor is a new model's route: one vendor and its id for the model, the least the server takes. Edit
// route on the model's page adds tiers, vendors and their limits once the model is saved.
function FirstVendor({ draft, set, ctx }: FormProps): ReactElement {
  const route = draft.route ?? [];
  const tier = route[0] ?? { vendors: [] };
  const entry: RouteVendor = tier.vendors?.[0] ?? { vendor: '', vendor_model: '' };
  const setEntry = (changes: Partial<RouteVendor>) =>
    set(patch(draft, { route: [patch(tier, { vendors: [patch(entry, changes), ...(tier.vendors ?? []).slice(1)] }), ...route.slice(1)] }));
  return (
    <Section title="First vendor" hint="A model needs a vendor to save. Once it is saved, Edit route on its page adds tiers, vendors and their limits.">
      <div className="mf-grid">
        <Field label="Vendor" data-field="route.0.vendors.0.vendor" error={ctx.errorFor('route.0.vendors.0.vendor')}>
          <ObjectPicker kind="vendor" value={entry.vendor || null} placeholder="Pick a vendor" noneText="No vendor yet. Add one on the Vendors screen first."
            disabled={ctx.readOnly} onChange={(v) => setEntry({ vendor: v ?? '' })} />
        </Field>
        <Field label="Vendor's model id" hint="The id this vendor gives the model." data-field="route.0.vendors.0.vendor_model"
          error={ctx.errorFor('route.0.vendors.0.vendor_model')}>
          <input className="input mono" value={entry.vendor_model} autoComplete="off" spellCheck={false} disabled={ctx.readOnly}
            onChange={(e) => setEntry({ vendor_model: e.target.value })} />
        </Field>
      </div>
    </Section>
  );
}

// urlProblem says why a price's source page is not one the server takes: an http or https address
// with a host and no login.
function urlProblem(s: string): string | undefined {
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    return 'Enter the page as a web address that starts with https://.';
  }
  if ((u.protocol !== 'https:' && u.protocol !== 'http:') || !u.host) return 'Enter the page as a web address that starts with https://.';
  if (u.username || u.password) return 'Leave the user name and password out of the address.';
  return s.length > 2048 ? 'The address is too long: at most 2,048 characters.' : undefined;
}

// ruleProblem says what is wrong with one unit rule, or undefined.
function ruleProblem(rule: UnitRule): string | undefined {
  const facts = Object.entries(rule.when ?? {});
  const unknown = facts.find(([k]) => !FACTS.includes(k));
  if (unknown) return `"${unknown[0]}" is not a fact a rule can match. Use ${FACT_LIST}.`;
  if (!facts.length || facts.length > MAX_FACTS) return `give it 1 to ${MAX_FACTS} facts.`;
  if (facts.some(([, v]) => !v.trim() || [...v].length > 64)) return 'give each fact a value of 1 to 64 characters.';
  const listed = facts.find(([k, v]) => LIST_FACTS.includes(k) && v.includes(','));
  if (listed) return `${listed[0]} names one value, with no comma.`;
  if (typeof rule.per_unit !== 'number') return 'enter its price per unit.';
  return rule.per_unit < 0 ? 'a price cannot be below 0.' : undefined;
}

// capabilitiesProblems is what the form checks in capabilities before the dry run, each problem on its
// field under at: a thinking budget out of range, a negative token limit.
export function capabilitiesProblems(caps: Capabilities | undefined, at: string): Problem[] {
  const out: Problem[] = [];
  for (const [level, b] of Object.entries(caps?.thinking_budgets ?? {})) {
    if (b < 0 || b > MAX_BUDGET) out.push({ field: budgetField(at, level), message: `The thinking budget at ${LEVEL_WORDS[level] ?? level} is 0 to 1,000,000 tokens.` });
  }
  for (const k of ['max_output_tokens', 'context_window'] as const) {
    if ((caps?.[k] ?? 0) < 0) out.push({ field: `${at}.${k}`, message: 'Enter 0 tokens or more, or leave it empty.' });
  }
  return out;
}

// priceProblems is what the form checks in a price before the dry run, each problem on its field under at:
// a negative price, a unit name without the vendor's own unit or of the wrong shape, a unit rule the server
// would refuse, a source page that is not a web address. The server checks the rest (an included price with
// a rate) and the editor shows its message as it is.
export function priceProblems(price: Price | undefined, at: string): Problem[] {
  const out: Problem[] = [];
  const add = (field: string, message: string) => out.push({ field, message });
  const p = price ?? {};
  for (const k of [...TOKEN_PRICES.map((f) => f.key), 'per_unit'] as const) {
    if ((p[k] ?? 0) < 0) add(`${at}.${k}`, 'A price cannot be below 0.');
  }
  if (p.unit_name !== undefined && p.unit_kind !== 'vendor_unit') {
    add(`${at}.unit_name`, "A unit name is only for the vendor's own unit. Pick that unit, or clear the name.");
  } else if (p.unit_name !== undefined && !UNIT_NAME.test(p.unit_name)) {
    add(`${at}.unit_name`, 'A unit name is 1 to 64 characters of a-z, 0-9 and _.');
  }
  (p.unit_rules ?? []).forEach((rule, i) => {
    const bad = ruleProblem(rule);
    if (bad) add(ruleField(at, i), `Rule ${i + 1}: ${bad}`);
  });
  const bad = p.source_url ? urlProblem(p.source_url) : undefined;
  if (bad) add(`${at}.source_url`, bad);
  return out;
}

// modelProblem is the form's own check before the dry run: every problem, in the form's order, each with
// the field it is about, so the person fixes them in one pass. stored is absent for a new model, which
// must name its first vendor.
export function modelProblem(spec: ModelSpec, stored?: ModelSpec): Problem[] | undefined {
  const out: Problem[] = [];
  if (!spec.types?.length) out.push({ field: 'types', message: 'Pick at least one type.' });
  out.push(...capabilitiesProblems(spec.capabilities, 'capabilities'), ...priceProblems(spec.price, 'price'));
  // A new model's route is its first vendor: the server refuses a model with no route.
  if (!stored) {
    const first = spec.route?.[0]?.vendors?.[0];
    if (!first?.vendor) out.push({ field: 'route.0.vendors.0.vendor', message: 'Pick the vendor that serves this model.' });
    if (!first?.vendor_model?.trim()) out.push({ field: 'route.0.vendors.0.vendor_model', message: 'Enter the id this vendor gives the model.' });
  }
  return out.length ? out : undefined;
}
