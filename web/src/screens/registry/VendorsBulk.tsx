// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The vendor list's bulk actions. Price setting sets what bobr does when a ticked vendor changes a price, or sets
// its prices by hand, on every ticked vendor, as one change set. Rotate key stores a new key for one vendor,
// checked with the vendor first; it is a secret change, so it has no undo. Rename renames one vendor everywhere
// it is named.
import { Fragment, type ReactElement, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject, SettingsSpec, VendorSpec } from '../../api/types';
import { type BulkResult, howMany, type SendOptions, sendWrites, specWrite } from '../../lib/changeSets';
import { andList, code } from '../../lib/describeChange';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { Select } from '../../ui/form';
import { Field, Icon } from '../../ui/kit';
import { renameAction } from '../../ui/RenameDrawer';
import { type Rule, RULE_WORDS, RULES, ruleOf, ruleSentence, withVendorRules } from '../upstream/rules';
import { type Registry, specOf } from './registry';
import { vendorLimitsAction } from './VendorLimits';
import './vendors-bulk.css';

// The rules in words are the upstream screen's, so the list, the vendor page and the settings word them alike.
export { RULE_SHORT, RULE_WORDS } from '../upstream/rules';

type VendorKeyResult = components['schemas']['VendorKeyResult'];

export type PriceRule = Rule;
export type PriceChoice = PriceRule | 'project';

// priceRule is the vendor's own rule for a price change, or undefined when it takes the project's.
export const priceRule = (spec: VendorSpec | null | undefined): PriceRule | undefined => spec?.upstream?.price_change;

// projectPriceRule is the project's rule for a price change: settings.catalog.upstream, else ask.
export const projectPriceRule = (r: Registry): PriceRule => ruleOf(specOf<SettingsSpec>(r.settings).catalog?.upstream, 'price_change');

// withPriceRule is a copy of spec with its own price rule set to choice. 'project' removes the vendor's own
// rule, and an upstream block left with no rule goes, so the vendor takes the project's rule.
export function withPriceRule(spec: VendorSpec, choice: PriceChoice): VendorSpec {
  return withVendorRules(spec, { ...spec.upstream, price_change: choice === 'project' ? undefined : choice });
}

export type PriceSetting = PriceChoice | 'manual';

// pricesByHand: the vendor's catalog block says its prices are set by hand (catalog.prices manual), so bobr never
// writes a catalog price for it and asks nothing when its prices change.
export const pricesByHand = (spec: VendorSpec | null | undefined): boolean => spec?.catalog?.prices === 'manual';

// followsCatalogPrices: a catalog price can reach the vendor's models. It needs a catalog block (the vendor is bound
// to the catalog), prices not set by hand, and a price rule, its own or else the project's, that is not ignore.
export function followsCatalogPrices(spec: VendorSpec | null | undefined, projectRule: PriceRule): boolean {
  return !!spec?.catalog && !pricesByHand(spec) && (priceRule(spec) ?? projectRule) !== 'ignore';
}

// withPriceSetting is a copy of spec with its price setting set. 'manual' sets catalog.prices to manual and keeps
// the vendor's rule; a vendor with no catalog block is returned as it is, since it takes no catalog price and a
// block would bind it to the catalog. A rule or 'project' also takes a vendor off manual (catalog.prices catalog),
// so it follows catalog prices by that rule again.
export function withPriceSetting(spec: VendorSpec, setting: PriceSetting): VendorSpec {
  if (setting === 'manual') return spec.catalog ? { ...spec, catalog: { ...spec.catalog, prices: 'manual' } } : spec;
  const back = pricesByHand(spec) ? { ...spec, catalog: { ...spec.catalog, prices: 'catalog' as const } } : spec;
  return withPriceRule(back, setting);
}

// VendorPriceChoice is one vendor's price setting in a select: '' takes the project's rule, 'manual' is By hand.
export type VendorPriceChoice = PriceRule | 'manual' | '';

// priceSettingOf is the vendor's price setting: By hand, its own rule, or '' for the project's.
export const priceSettingOf = (spec: VendorSpec): VendorPriceChoice => (pricesByHand(spec) ? 'manual' : priceRule(spec) ?? '');

// priceSettingOptions are one vendor's price settings, the project's rule named with what it is.
export const priceSettingOptions = (project: PriceRule): { value: VendorPriceChoice; label: string }[] => [
  { value: '', label: `Project's rule (${RULE_WORDS[project]})` },
  ...RULES.map((x) => ({ value: x, label: RULE_WORDS[x] })),
  { value: 'manual', label: 'By hand' },
];

// NoPrice is why bobr writes no price for a vendor: short for a list cell, why for its title and the vendor page.
export interface NoPrice { short: string; why: string }

// noPriceWhy: bobr never writes a price for a vendor with no catalog block, or with its prices set by hand (newPrice in
// internal/modelcat/pass_facts.go), whatever price rule the vendor stores, so a rule there does nothing. Undefined
// when a catalog price can reach the vendor.
export function noPriceWhy(spec: VendorSpec | null | undefined): NoPrice | undefined {
  if (!spec?.catalog) return { short: 'No catalog', why: 'bobr never writes a price for this vendor: it has no catalog settings.' };
  if (pricesByHand(spec)) return { short: 'By hand', why: 'Prices are set by hand: bobr never writes a catalog price for this vendor.' };
  return undefined;
}

// settingWords is a vendor's price setting in the Now list and the review: By hand, its own rule, or the project's.
const settingWords = (spec: VendorSpec | null | undefined, project: PriceRule) => {
  if (pricesByHand(spec)) return 'By hand';
  const own = priceRule(spec);
  return own ? RULE_WORDS[own] : `Project's rule (${RULE_WORDS[project]})`;
};

const BY_HAND = 'A price set by hand is never changed without asking.';
const TO_PROJECT = "Each vendor drops its own setting and takes the project's rule, now and whenever it changes.";
const MANUAL = 'bobr never writes a catalog price for these vendors and asks nothing when their prices change: their prices stay as people set them.';
const NONE_BOUND = 'None of these vendors takes its prices from the catalog, so there is nothing to set by hand.';

// settingTitle names a setting in the change set's title.
const settingTitle = (s: PriceSetting) => (s === 'project' ? "project's rule" : s === 'manual' ? 'set by hand' : RULE_WORDS[s]);

// doneText is the banner after Price setting: "Price changes at 2 vendors are now ignored.", "Prices at fake-a are now
// set by hand."
function doneText(picked: ApiObject[], choice: PriceSetting): string {
  const one = picked.length === 1;
  const who = one ? picked[0].name : howMany(picked.length, 'vendor');
  if (choice === 'manual') return `Prices at ${who} are now set by hand.`;
  if (choice === 'project') return `${who} now ${one ? 'follows' : 'follow'} the project's rule for price changes.`;
  const does: Record<PriceRule, string> = { auto: 'now apply automatically', ask: 'now wait in the inbox', ignore: 'are now ignored' };
  return `Price changes at ${who} ${does[choice]}.`;
}

function PriceDrawer({ picked, onClose, onApplied, project }: ActionProps<ApiObject> & { project: PriceRule }): ReactElement {
  const [choice, setChoice] = useState<PriceSetting | ''>('');
  const options: { value: PriceSetting; label: string }[] = [
    ...RULES.map((v) => ({ value: v, label: RULE_WORDS[v] })),
    { value: 'manual', label: 'By hand' },
    { value: 'project', label: `Project's rule (${RULE_WORDS[project]})` },
  ];
  // By hand leaves a vendor with no catalog block as it is: it takes no catalog price to begin with.
  const left = choice === 'manual' ? picked.filter((o) => !specOf<VendorSpec>(o).catalog) : [];
  const changed = picked.filter((o) => !left.includes(o));
  const writes = choice ? changed.map((o) => specWrite(o, withPriceSetting(specOf<VendorSpec>(o), choice))) : [];
  const noun = choice === 'manual' ? 'Prices' : 'Price changes';
  const title = choice ? `${noun} at ${howMany(changed.length, 'vendor')}: ${settingTitle(choice)}` : undefined;
  const does = choice === 'manual' ? MANUAL : choice === 'project' ? `${TO_PROJECT} ${BY_HAND}` : choice ? `${ruleSentence('price_change', choice)} ${BY_HAND}` : BY_HAND;
  let problem: string | undefined;
  if (!choice) problem = 'Pick what bobr does when one of these vendors changes a price.';
  else if (!writes.length) problem = NONE_BOUND;
  return (
    <BulkDrawer
      title="Price setting"
      noun={howMany(picked.length, 'vendor')}
      problem={problem}
      send={sendWrites(writes, title)}
      describe={(c) => (c.kind === 'vendor'
        ? [`Price changes: ${settingWords(c.before as VendorSpec | null, project)} → ${settingWords(c.after as VendorSpec | null, project)}.`]
        : undefined)}
      onClose={onClose}
      onApplied={(res) => choice && onApplied(res, doneText(changed, choice))}
    >
      <div className="vb-block">
        <p className="vb-l">Now</p>
        <ul className="vb-now" aria-label="Now">
          {picked.map((o) => (
            <li key={o.name}><span className="mono">{o.name}</span><span>{settingWords(specOf<VendorSpec>(o), project)}</span></li>
          ))}
        </ul>
      </div>
      <Field label="When a vendor changes a price" hint={does}>
        <Select<PriceSetting> value={choice} options={options} placeholder="Pick one" onChange={setChoice} />
      </Field>
      {/* With nothing to write, the problem already says it of every vendor. */}
      {left.length > 0 && writes.length > 0 && (
        <p className="vb-hint" role="note">
          {left.map((o, i) => <Fragment key={o.name}>{i > 0 && ', '}<span className="mono">{o.name}</span></Fragment>)}
          {left.length === 1 ? ' takes no price from the catalog, so By hand leaves it as it is.' : ' take no price from the catalog, so By hand leaves them as they are.'}
        </p>
      )}
    </BulkDrawer>
  );
}

// noKeyWhy greys Rotate key for a vendor no secret holds a key for: the route has nowhere to store one.
export const noKeyWhy = (o: ApiObject): string | undefined =>
  (specOf<VendorSpec>(o).key_ref ? undefined : `${o.name} has no key secret. Set one under Edit first.`);

// plainRefusal says a refusal in this drawer's words: the server tells an API caller to send "check": false,
// and the drawer has a box for that.
function plainRefusal(e: unknown, vendor: string): unknown {
  if (!(e instanceof ApiError)) return e;
  const m = e.message.replace(/; send "check": false to store it unchecked$/, `. Untick "Check the key with ${vendor} first" to store it unchecked.`);
  return m === e.message ? e : new ApiError(e.status, e.code, m, e.kind, e.checks);
}

const verb = (n: number, one: string, more: string) => (n === 1 ? one : more);

// keyLines are the review's sentences for a key change: where the key goes, whether the vendor took it, and
// which other vendors send it too.
function keyLines(vendor: string, secret: string, check: boolean, a: VendorKeyResult): string[] {
  const lines = [`New key for ${code(vendor)}, stored in the secret ${code(secret)}.`];
  if (a.checked) lines.push(`${code(vendor)} took it: it listed its models with the new key.`);
  else if (check) lines.push(`Not checked: bobr cannot list ${code(vendor)}'s models.`);
  else lines.push(`Not checked with ${code(vendor)}.`);
  const also = a.also_used_by;
  if (also.length) {
    lines.push(`${andList(also.map(code))} ${verb(also.length, 'uses', 'use')} the same secret and ${verb(also.length, 'sends', 'send')} the new key too.`);
  }
  return lines;
}

// RotateKeyDrawer stores a new key for one vendor, in the secret its key_ref names. The dry run checks the key
// with the vendor, so a refused key is caught before anything is stored. The key lives only in this drawer's
// state, in a password field, and goes when the drawer closes.
export function RotateKeyDrawer({ vendor, secret, onClose, onDone }: {
  vendor: string; secret: string; onClose(): void; onDone(res: BulkResult, message: string): void;
}): ReactElement {
  const [value, setValue] = useState('');
  const [check, setCheck] = useState(true);
  // last is the server's last answer, which the review's sentences and the banner read.
  const last = useRef<VendorKeyResult | undefined>(undefined);

  async function send(o: SendOptions): Promise<BulkResult> {
    try {
      const a = await api.send<VendorKeyResult>('POST', `/admin/v1/vendors/${encodeURIComponent(vendor)}/key`, { value, check },
        { dryRun: o.dryRun, reason: o.reason, onBehalfOf: o.onBehalfOf });
      last.current = a;
      return { change_set: null, changes: [a.change], warnings: a.warnings };
    } catch (e) {
      throw plainRefusal(e, vendor);
    }
  }

  function done(res: BulkResult) {
    const also = last.current?.also_used_by ?? [];
    onDone(res, [
      `Stored a new key for ${vendor}.`,
      last.current?.checked ? `${vendor} took it.` : 'It was not checked.',
      also.length ? `${andList(also)} ${verb(also.length, 'sends', 'send')} it too.` : '',
    ].filter(Boolean).join(' '));
  }

  return (
    <BulkDrawer
      title="Rotate key"
      noun={vendor}
      problem={value ? undefined : 'Paste the new key.'}
      send={send}
      describe={(c) => (c.kind === 'secret' && last.current ? keyLines(vendor, secret, check, last.current) : undefined)}
      applyLabel={() => 'Store the new key'}
      footnote="No undo: history records that the key changed, never the key."
      onClose={onClose}
      onApplied={done}
    >
      <p className="note warn">
        <Icon name="warn" size={14} />
        <span>Storing a new key cannot be undone. bobr sends it to <span className="mono">{vendor}</span> from then on and keeps no copy of the old one.</span>
      </p>
      <Field label="New key" hint={`Stored sealed in the secret ${secret}. It is never shown again.`}>
        <input className="input mono" type="password" autoComplete="new-password" spellCheck={false} value={value}
          onChange={(e) => setValue(e.target.value)} />
      </Field>
      <label className="check">
        <input type="checkbox" checked={check} onChange={(e) => setCheck(e.target.checked)} />
        <span>Check the key with <span className="mono">{vendor}</span> first</span>
      </label>
      <p className="vb-hint">
        {check
          ? `bobr lists ${vendor}'s models with the new key and stores nothing if ${vendor} refuses it.`
          : `bobr stores the key without trying it. A wrong key fails every call to ${vendor} until it is replaced.`}
      </p>
    </BulkDrawer>
  );
}

// vendorActions are the vendor list's bulk actions, in bar order. Set limits writes models, which the change
// role may; the rest write a vendor or its key, which needs admin.
export function vendorActions(r: Registry, admin: boolean): ListAction<ApiObject>[] {
  const own: ListAction<ApiObject>[] = admin ? [
    { key: 'prices', label: 'Price setting', icon: 'spend', Drawer: (p) => <PriceDrawer {...p} project={projectPriceRule(r)} /> },
    {
      key: 'key', label: 'Rotate key', icon: 'key',
      why: (picked) => (picked.length !== 1 ? 'Rotate one key at a time' : noKeyWhy(picked[0])),
      Drawer: ({ picked, onClose, onApplied }) => (
        <RotateKeyDrawer vendor={picked[0].name} secret={specOf<VendorSpec>(picked[0]).key_ref ?? ''} onClose={onClose} onDone={onApplied} />
      ),
    },
    renameAction<ApiObject>({ target: (o) => ({ kind: 'vendor', name: o.name }) }),
  ] : [];
  return [vendorLimitsAction(r), ...own];
}
