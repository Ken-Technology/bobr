// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The settings form's privacy and picks block: what a vendor must offer to serve the calls (zero data
// retention, no training, the regions they may be processed in), the models a caller may pick, how calls use
// tenant keys, and the flex lane. Requirements only narrow across levels, so the line above them says what
// the levels above require, never that this level sets one over them. Below admin a requirement this level
// already stores cannot be turned off: the server answers 403 for any write that loosens one, and the editor
// shows that answer. SettingsForm mounts it. Every change goes through patch, so a field it does not draw is kept.
import { type ReactElement, type ReactNode, useId, useMemo, useState } from 'react';
import type { ApiObject, Settings } from '../../api/types';
import { patch, specKey, useObjects } from '../../lib/objects';
import { MultiSelect, type Option } from '../../ui/Combobox';
import { NOT_SET, NumberField, RowList, Select, Switch } from '../../ui/form';
import { type Problem, useFormProblem } from '../../ui/formContext';
import { ModelPicker } from '../../ui/pickers';
import { needWords, type PickPolicy, type PrivacyNeed, privacyText, specOf, type VendorPrivacy } from './registry';
import { describedBy, type FieldsProps, FromName, SettingLine, sourceText, notSetWords, usePageForm } from './SettingLine';

type PickModel = PickPolicy['models'][number];
type Flex = NonNullable<Settings['flex']>;
type Use = 'use' | 'required' | 'off';

const ADMIN_ONLY = 'Removing a requirement needs the admin role.';
const REGIONS_ADMIN = 'Adding a region or emptying the list needs the admin role.';
const MAX_REGIONS = 16;
const MAX_PICKS = 50;
const MAX_FLEX_SECONDS = 600;

const NEEDS = { zdr: 'Require zero data retention', no_training: 'Require no training' } as const;
const NEED_HINT = {
  zdr: 'Only vendors that keep no data serve these calls.',
  no_training: 'Only vendors that do not train on the data serve these calls.',
} as const;

// USE_WORDS names each tenant_keys choice as the form's list does; the operation page says them the same way.
export const USE_WORDS: Record<Use, string> = { use: 'Use', required: 'Required', off: 'Off' };
const USES: { value: Use; label: string }[] = (Object.keys(USE_WORDS) as Use[]).map((value) => ({ value, label: USE_WORDS[value] }));
const useWord = (v: unknown) => USE_WORDS[v as Use] ?? String(v);
// USE_LINE says what each tenant_keys choice does.
const USE_LINE: Record<Use, string> = {
  use: "A tenant's own key first; when it fails, the operator's key serves unless that key is exclusive.",
  required: "Calls need the tenant's own key.",
  off: 'Tenant keys are ignored.',
};

// UNSET_RUNS is what a call does when no level sets the field.
const UNSET_RUNS = {
  picks: "no picks, so calls run the operation's model", tenant_keys: "use a tenant's own key first", flex: 'calls do not try the flex lane first',
} as const;

const same = (a: unknown, b: unknown) => specKey(a) === specKey(b);
const copy = <T,>(v: T): T => JSON.parse(JSON.stringify(v)) as T;

// A region label as the server checks it: lowercase letters and digits, single dashes between them, at most
// 64 bytes. none, and a label starting none-, is what two requirements with no region in common narrow to.
const REGION = /^[a-z0-9]+(-[a-z0-9]+)*$/;
function regionProblem(r: string): string | undefined {
  if (!REGION.test(r) || r.length > 64) return `${r} is not a region: use lowercase letters, digits and single dashes, like eu or eu-west-1.`;
  if (r === 'none' || r.startsWith('none-')) return `${r} is not a region: none is what two requirements with no region in common narrow to.`;
  return undefined;
}

// picksText is an allow-list in words: "small-2, small-1 (own key only)"; an empty one turns picks off.
export function picksText(p: PickPolicy | null | undefined): string {
  const models = p?.models ?? [];
  return models.length ? models.map((m) => (m.own_key ? `${m.model} (own key only)` : m.model)).join(', ') : 'none, so picks are off';
}

const seconds = (ms: number) => String(Math.round(ms) / 1000);
const flexText = (f: unknown) => `${seconds((f as Flex).min_deadline_ms)} seconds`;

// regionHint names the vendors that claim a region, for the list of regions to pick from.
function useRegionOptions(): Option[] {
  const vendors = useObjects('vendor');
  return useMemo(() => {
    const by = new Map<string, string[]>();
    for (const v of vendors.data ?? []) {
      for (const r of specOf<{ privacy?: VendorPrivacy }>(v).privacy?.regions ?? []) by.set(r, [...(by.get(r) ?? []), v.name]);
    }
    return [...by].sort(([a], [b]) => (a < b ? -1 : 1)).map(([value, names]) => ({ value, hint: `claimed by ${names.join(', ')}` }));
  }, [vendors.data]);
}

// RowModel is one row's model: it offers the models no other row picked, and its own. taken is every
// row's model.
function RowModel({ taken, value, ...p }: { taken: string[]; value: string | null; onChange(m: string | null): void; disabled?: boolean; 'aria-label': string }) {
  const key = taken.join('\n');
  const filter = useMemo(() => {
    const picked = new Set(key.split('\n'));
    return (o: ApiObject) => o.name === value || !picked.has(o.name);
  }, [key, value]);
  return <ModelPicker {...p} value={value} filter={filter} />;
}

// PickRows is the allow-list: a row per model, each a model and whether only a tenant's own key may run it. A
// row with no model yet stays in the form, not in the spec, and holds the review back. field is the
// data-field its problem names.
function PickRows({ value, onChange, disabled, id, field, describedBy: by }: {
  value: PickModel[];
  onChange(v: PickModel[]): void;
  disabled?: boolean;
  id: string;
  field: string;
  describedBy?: string;
}) {
  const [rows, setRows] = useState<PickModel[]>(value);
  // A value that is not these rows (the latest version loaded) replaces them.
  if (!same(rows.filter((r) => r.model), value)) setRows(value);
  const names = rows.map((r) => r.model).filter(Boolean);
  // The pickers offer no model another row picked; this stays as a guard for a list written elsewhere.
  const twice = names.find((n, i) => names.indexOf(n) !== i);
  let problem: Problem | undefined;
  if (rows.some((r) => !r.model)) problem = { field, message: 'Pick a model in each row of the models callers may pick, or remove the row.' };
  else if (twice) problem = { field, message: `${twice} is listed twice in the models callers may pick.` };
  useFormProblem(problem);
  return (
    <RowList<PickModel> id={id} aria-describedby={by} rows={rows} label="Models callers may pick" addLabel="Add a model" max={MAX_PICKS}
      blank={() => ({ model: '' })}
      onChange={(next) => {
        setRows(next);
        const picked = next.filter((r) => r.model);
        if (!same(picked, value)) onChange(picked);
      }}
      render={(row, set, i) => (
        <div className="sf-pick">
          <RowModel aria-label={`Model ${i + 1}`} taken={names} value={row.model || null} disabled={disabled} onChange={(m) => set(patch(row, { model: m ?? '' }))} />
          <Switch label="Only on the tenant's own key" aria-label={`Model ${i + 1} only on the tenant's own key`} checked={row.own_key === true}
            disabled={disabled} onChange={(b) => set(patch(row, { own_key: b ? true : undefined }))} />
        </div>
      )} />
  );
}

// PrivacyFields is the block: the requirements, the allow-list, tenant keys and the flex lane.
export function PrivacyFields({ value, onChange, level, inherited, admin, disabled, path, errorFor, saved }: FieldsProps): ReactElement {
  const uid = useId();
  const page = usePageForm();
  const own = value ?? {};
  const privacy: PrivacyNeed = own.privacy ?? {};
  // The stored requirement: below admin, a requirement it holds cannot be turned off.
  const stored: PrivacyNeed = saved?.privacy ?? {};
  const [flexOn, setFlexOn] = useState(false);
  const regionOptions = useRegionOptions();

  const write = (changes: Partial<Settings>) => onChange(patch(own, changes));
  // An empty requirement is removed, so the spec never holds privacy: {}.
  const need = (changes: Partial<PrivacyNeed>) => {
    const next = patch(privacy, changes);
    write({ privacy: Object.keys(next).length ? next : undefined });
  };
  const locked = (k: 'zdr' | 'no_training') => !admin && stored[k] === true;

  const above = inherited.privacy;
  const required = above ? privacyText(above.value as PrivacyNeed) : '';
  const regions = privacy.regions ?? [];
  const badRegion = regions.map(regionProblem).find(Boolean);

  const picks = own.picks ?? undefined;
  const abovePicks = inherited.picks?.value as PickPolicy | undefined;
  const use = own.tenant_keys || undefined;
  const inForce = (use ?? (inherited.tenant_keys?.value as Use | undefined) ?? 'use') as Use;
  const flex = own.flex ?? undefined;
  const flexSet = flex !== undefined || flexOn;

  const field = (k: string) => `${path}.${k}`;
  let flexProblem: string | undefined;
  if (flexSet && !flex) flexProblem = `Enter how long a call must be able to wait for the flex lane, or pick ${NOT_SET}.`;
  else if (flex && !(flex.min_deadline_ms >= 0 && flex.min_deadline_ms <= MAX_FLEX_SECONDS * 1000)) flexProblem = 'Flex lane first is 0 to 600 seconds.';
  useFormProblem(badRegion ? { field: field('privacy.regions'), message: badRegion } : undefined);
  useFormProblem(flexProblem ? { field: field('flex'), message: flexProblem } : undefined);

  const id = (k: string) => `${uid}-${k}`;
  const err = (k: string) => errorFor?.(field(k));
  const errId = (k: string, idKey: string) => err(k) && `${id(idKey)}-err`;
  const req = id('req');
  const toggle = (k: 'zdr' | 'no_training') => (
    <div className="field sf-f" data-field={field(`privacy.${k}`)}>
      <Switch id={id(k)} checked={privacy[k] === true} label={NEEDS[k]} hint={NEED_HINT[k]} aria-describedby={req}
        disabled={disabled || locked(k)} onChange={(b) => need({ [k]: b ? true : undefined })} />
      {locked(k) && <div className="sf-note">{ADMIN_ONLY}</div>}
    </div>
  );

  let picksSource: ReactNode = sourceText(picks, inherited.picks, (v) => picksText(v as PickPolicy), UNSET_RUNS.picks);
  if (picks && !(picks.models ?? []).length) picksSource = 'Set here: none, so picks are off';

  return (
    <>
      <div className="sf-note sf-req" id={req}>{required ? <>Required above: {needWords(required)}, from <FromName from={above!.from} /></> : level === 'project' ? 'Nothing is required yet.' : 'No level above requires anything.'}</div>
      {toggle('zdr')}
      {toggle('no_training')}
      <SettingLine field={field('privacy.regions')} id={id('regions')} label="Allowed regions" error={err('privacy.regions')}
        what="Where calls may be processed, like eu or eu-west-1. Empty means any."
        notes={!admin && (stored.regions ?? []).length > 0 && <div className="sf-note">{REGIONS_ADMIN}</div>}>
        <MultiSelect id={id('regions')} aria-describedby={describedBy(id('regions'), true, false, errId('privacy.regions', 'regions'), req)}
          aria-invalid={err('privacy.regions') ? true : undefined} value={regions}
          options={regionOptions} allowCustom max={MAX_REGIONS} placeholder={NOT_SET} emptyText="Type a region, like eu, and press Enter." disabled={disabled}
          onChange={(v) => {
            const next = [...new Set(v.map((r) => r.trim().toLowerCase()).filter(Boolean))];
            need({ regions: next.length ? next : undefined });
          }} />
      </SettingLine>
      <SettingLine field={field('picks')} id={id('picks')} label="Models callers may pick" source={picksSource} error={err('picks')}
        what="A caller may pick one of these per call, or store one as a tenant's pick. An empty list turns picks off here.">
        <Select<'inherit' | 'list'> id={id('picks')} aria-describedby={describedBy(id('picks'), true, true, errId('picks', 'picks'))}
          value={picks ? 'list' : 'inherit'} disabled={disabled} options={[{ value: 'inherit', label: notSetWords(page, UNSET_RUNS.picks) }, { value: 'list', label: 'This list' }]}
          onChange={(v) => write({ picks: v === 'list' ? { models: copy(abovePicks?.models ?? []) } : undefined })} />
        {picks && (
          <PickRows id={id('rows')} field={field('picks')} describedBy={errId('picks', 'picks') || undefined} value={picks.models ?? []} disabled={disabled}
            onChange={(models) => write({ picks: patch(picks, { models }) })} />
        )}
      </SettingLine>
      <SettingLine field={field('tenant_keys')} id={id('keys')} label="Tenant keys" what="How calls use a tenant's own vendor key."
        source={sourceText(use, inherited.tenant_keys, useWord, UNSET_RUNS.tenant_keys)} notes={<div className="sf-note" id={id('keys-line')}>{USE_LINE[inForce]}</div>}
        // No level sets it: the line of what the option in force does says what calls do, once.
        quiet={use === undefined && !inherited.tenant_keys}>
        <Select<'inherit' | Use> id={id('keys')} aria-describedby={describedBy(id('keys'), true, true, id('keys-line'))} value={use ?? 'inherit'}
          options={[{ value: 'inherit', label: notSetWords(page, UNSET_RUNS.tenant_keys) }, ...USES]}
          disabled={disabled} onChange={(v) => write({ tenant_keys: v === 'inherit' ? undefined : v })} />
      </SettingLine>
      <SettingLine field={field('flex')} id={id('flex')} label="Flex lane first" error={err('flex')}
        source={sourceText(flex, inherited.flex, flexText, UNSET_RUNS.flex)}
        what="Flex is a vendor's slower, cheaper tier. A call that can wait at least this long tries it first.">
        <Select<'inherit' | 'set'> id={id('flex')} aria-describedby={describedBy(id('flex'), true, true)} value={flexSet ? 'set' : 'inherit'} disabled={disabled}
          options={[{ value: 'inherit', label: notSetWords(page, UNSET_RUNS.flex) }, { value: 'set', label: 'Set here' }]}
          onChange={(v) => {
            setFlexOn(v === 'set');
            if (v === 'inherit') write({ flex: undefined });
            else if (inherited.flex) write({ flex: copy(inherited.flex.value as Flex) });
          }} />
        {flexSet && (
          <NumberField aria-label="Calls that can wait at least" aria-describedby={errId('flex', 'flex') || undefined} className="sf-flex"
            value={flex ? flex.min_deadline_ms / 1000 : null} min={0} max={MAX_FLEX_SECONDS} unit="seconds" disabled={disabled}
            onChange={(v) => {
              // An emptied field keeps Set here chosen, and holds the review until it has a number.
              setFlexOn(true);
              write({ flex: v === null ? undefined : patch(flex ?? ({} as Flex), { min_deadline_ms: Math.round(v * 1000) }) });
            }} />
        )}
      </SettingLine>
    </>
  );
}
