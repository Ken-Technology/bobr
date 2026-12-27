// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The project settings sections besides members, access, retention and the webhook: the defaults every
// operation inherits, and the A/B, tests, batch, catalog, prompt and cache-limit settings. ProjectForm.tsx
// registers each in PROJECT_SECTIONS.
// A number left empty removes its key (the server reads 0 or nothing as the default), a block left with
// no key is removed rather than stored as {}, and every write goes through patch, so what no field draws
// stays as it was. Styled by project-form.css.
import { Fragment, type ReactNode, useMemo, useState } from 'react';
import { ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject, GroupSpec, OperationSpec, SettingsSpec } from '../../api/types';
import { count, money, units } from '../../lib/format';
import { NAME, patch, type SettingKey, useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { MultiSelect, type Option } from '../../ui/Combobox';
import { EntityLink } from '../../ui/EntityLink';
import { NOT_SET, NumberField, Select, Switch } from '../../ui/form';
import { HoverCard } from '../../ui/HoverCard';
import type { Problem } from '../../ui/formContext';
import { ChannelsPicker } from '../../ui/pickers';
import type { ProjectContext, ProjectSectionDef } from './ProjectForm';
import { ownSettings, specOf } from './registry';
import { FormRow } from './SettingLine';
import { SettingsForm } from './SettingsForm';

export type BlockSection = 'defaults' | 'ab' | 'tests' | 'batch' | 'catalog' | 'prompts' | 'cache';
type Block = 'ab' | 'tests' | 'batch' | 'catalog' | 'prompts';
type Values = Record<string, unknown>;

// ---- Units: what a field shows, and how it is stored ----

type Unit = 'usd' | 'count' | 'days' | 'minutes' | 'gib' | 'ttl' | 'percent' | 'duration';
const GIB = 2 ** 30;
// clean drops the float noise a division leaves (0.7 * 100 is 70.00000000000001).
const clean = (v: number) => Number(v.toPrecision(8));
const usd = (v: number) => money(v);
const plural = (v: number, one: string) => `${units(v)} ${v === 1 ? one : `${one}s`}`;
const same = (v: number) => v;
// label is the unit beside the field; to and from turn a shown value into the stored one and back.
const UNIT: Record<Unit, { label?: string; to(v: number): number; from(v: number): number; text(v: number): string; range(lo: number, hi?: number): string }> = {
  usd: { label: 'USD', to: same, from: same, text: usd, range: (lo, hi) => (hi === undefined ? `${usd(lo)} or more` : `${usd(lo)} to ${usd(hi)}`) },
  count: { to: same, from: same, text: count, range: (lo, hi) => (hi === undefined ? `${count(lo)} or more` : `${count(lo)} to ${count(hi)}`) },
  days: { label: 'days', to: same, from: same, text: (v) => plural(v, 'day'), range: (lo, hi) => span(lo, hi, 'days') },
  minutes: { label: 'minutes', to: (v) => Math.round(v * 60), from: (v) => clean(v / 60), text: (v) => plural(v, 'minute'), range: (lo, hi) => span(lo, hi, 'minutes') },
  gib: { label: 'GiB', to: (v) => Math.round(v * GIB), from: (v) => clean(v / GIB), text: (v) => `${units(v)} GiB`, range: (lo, hi) => span(lo, hi, 'GiB') },
  ttl: { label: 'days', to: (v) => Math.round(v * 86_400), from: (v) => clean(v / 86_400), text: (v) => plural(v, 'day'), range: (lo, hi) => span(lo, hi, 'days') },
  percent: { label: '%', to: (v) => clean(v / 100), from: (v) => clean(v * 100), text: (v) => `${units(v)}%`, range: (lo, hi) => `${units(lo)} to ${units(hi ?? 100)}%` },
  // A duration is stored in seconds and shown in seconds or minutes, as the person picks beside the field
  // (DurationField): dflt, min and max are in seconds.
  duration: {
    to: same, from: same, text: durationText,
    range: (lo, hi) => (hi === undefined ? `${durationText(lo)} or more` : `${durationText(lo)} to ${durationText(hi)}`),
  },
};
// PER is a duration field's unit choice, and how many seconds one of it is.
type Per = 'seconds' | 'minutes';
const PER: Record<Per, number> = { seconds: 1, minutes: 60 };
const PER_OPTIONS = (Object.keys(PER) as Per[]).map((value) => ({ value, label: value }));
// durationText is a stored number of seconds in the largest unit that holds it whole: "30 seconds", "5 minutes",
// "1 day".
function durationText(s: number): string {
  if (s > 0 && s % 86_400 === 0) return plural(s / 86_400, 'day');
  if (s > 0 && s % 3_600 === 0) return plural(s / 3_600, 'hour');
  if (s > 0 && s % 60 === 0) return plural(s / 60, 'minute');
  return plural(s, 'second');
}
function span(lo: number, hi: number | undefined, unit: string): string {
  return hi === undefined ? `${count(lo)} ${unit} or more` : `${count(lo)} to ${count(hi)} ${unit}`;
}

// ---- Fields ----

// A number: dflt is the default in shown units, min and max the shown range the server takes (0 is
// always taken: it means the default), in seconds for a duration. placeholder, when set, replaces the
// "<default> (default)" an empty field shows. hint is the one line under the label, more what it cannot hold.
interface Num { kind: 'num'; key: string; label: string; hint?: string; more?: string; unit: Unit; dflt: number; min?: number; max?: number; integer?: boolean; placeholder?: string }
// A list of channel names, each a channel of observability.channels or one that is not there yet.
interface Chans { kind: 'channels'; key: string; label: string; hint: string; max?: number }
// A switch whose key is on when absent: off writes false, on removes the key (or keeps a true the stored
// spec holds).
interface Toggle { kind: 'switch'; key: string; label: string; hint: string }
type Item = Num | Chans | Toggle;

const valuesOf = (d: SettingsSpec | undefined, block?: Block): Values => ((block ? d?.[block] : d) ?? {}) as Values;
const fieldOf = (block: Block | undefined, key: string) => (block ? `${block}.${key}` : key);
const isNum = (v: unknown): v is number => typeof v === 'number';
const listOf = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []);

// put writes changes into the block (or the top of the spec for no block); a block left empty is removed.
function put(draft: SettingsSpec, block: Block | undefined, changes: Values): SettingsSpec {
  if (!block) return patch(draft, changes as Partial<SettingsSpec>);
  const next = patch(valuesOf(draft, block), changes);
  return patch(draft, { [block]: Object.keys(next).length ? next : undefined } as Partial<SettingsSpec>);
}

// CHANNELS_HREF is the Channels page of Settings > Notifications, which lists the project's channels.
export const CHANNELS_HREF = href('channels');

// ChannelNote says which picked names are not channels of the project yet. The server takes any name, so
// it is a hint, not a problem.
function ChannelNote({ names, channels }: { names: string[]; channels: string[] }) {
  const missing = names.filter((n) => !channels.includes(n));
  if (!missing.length) return null;
  const link = <a href={CHANNELS_HREF}>Notifications &gt; Channels</a>;
  return (
    <div className="field-hint pb-note">
      {missing.length === 1 ? 'No channel named ' : 'No channels named '}
      {missing.map((n, i) => <span key={n}>{i ? ', ' : ''}<span className="mono">{n}</span></span>)}
      {missing.length === 1 ? <> yet: add it under {link}.</> : <> yet: add them under {link}.</>}
    </div>
  );
}

// Items draws a block's fields on the draft.
function Items({ items, block, draft, set, ctx }: { items: Item[]; block?: Block; draft: SettingsSpec; set(next: SettingsSpec): void; ctx: ProjectContext }) {
  const values = valuesOf(draft, block);
  const channels = Object.keys(draft.observability?.channels ?? {});
  const write = (key: string, v: unknown) => set(put(draft, block, { [key]: v }));
  return (
    <>
      {items.map((it) => {
        const field = fieldOf(block, it.key);
        const raw = values[it.key];
        if (it.kind === 'num' && it.unit === 'duration') {
          const { lo, hi } = rangeOf(it, valuesOf(ctx.stored, block)[it.key]);
          return (
            <DurationField key={it.key} it={it} field={field} raw={raw} lo={lo} hi={hi} error={ctx.errorFor(field)} disabled={ctx.readOnly}
              onChange={(v) => write(it.key, v)} />
          );
        }
        if (it.kind === 'num') {
          const u = UNIT[it.unit];
          const { lo, hi } = rangeOf(it, valuesOf(ctx.stored, block)[it.key]);
          return (
            <FormRow key={it.key} label={it.label} hint={it.hint} more={it.more} data-field={field} error={ctx.errorFor(field)}>
              <NumberField value={isNum(raw) ? u.from(raw) : null} unit={u.label} integer={it.integer} min={lo} max={hi}
                placeholder={it.placeholder ?? `${units(it.dflt)} (default)`} disabled={ctx.readOnly} onChange={(v) => write(it.key, v === null ? undefined : u.to(v))} />
            </FormRow>
          );
        }
        if (it.kind === 'channels') {
          const names = listOf(raw);
          return (
            <FormRow key={it.key} label={it.label} hint={it.hint} data-field={field} error={ctx.errorFor(field)} below={<ChannelNote names={names} channels={channels} />}>
              <ChannelsPicker value={names} max={it.max} disabled={ctx.readOnly} onChange={(v) => write(it.key, v.length ? v : undefined)} />
            </FormRow>
          );
        }
        return (
          <div key={it.key} data-field={field}>
            <Switch checked={raw !== false} label={it.label} hint={it.hint} disabled={ctx.readOnly}
              onChange={(on) => write(it.key, on ? (valuesOf(ctx.stored, block)[it.key] === true ? true : undefined) : false)} />
          </div>
        );
      })}
    </>
  );
}

// DurationField is a duration's number with its unit, seconds or minutes, picked beside it. It stores whole
// seconds; lo and hi bound it in seconds. A stored value that is not whole minutes opens in seconds.
function DurationField({ it, field, raw, lo, hi, error, disabled, onChange }: {
  it: Num;
  field: string;
  raw: unknown;
  lo: number;
  hi?: number;
  error?: string;
  disabled?: boolean;
  onChange(seconds: number | undefined): void;
}) {
  const [per, setPer] = useState<Per>(() => (isNum(raw) && raw % 60 !== 0 ? 'seconds' : 'minutes'));
  const f = PER[per];
  return (
    <FormRow label={it.label} hint={it.hint} more={it.more} error={error} data-field={field}>
      {(named) => (
        <div className="pb-dur">
          <NumberField {...named} value={isNum(raw) ? clean(raw / f) : null}
            min={lo / f} max={hi === undefined ? undefined : hi / f} placeholder={`${units(it.dflt / f)} (default)`} disabled={disabled}
            onChange={(v) => onChange(v === null ? undefined : Math.round(v * f))} />
          <Select<Per> aria-label={`${it.label}, unit`} value={per} options={PER_OPTIONS} disabled={disabled} onChange={setPer} />
        </div>
      )}
    </FormRow>
  );
}

const NOT_CHANNEL = 'is not a channel name: use lowercase letters, digits, dots, dashes and underscores.';

// rangeOf is the range a number field takes, in shown units: the form's own, widened to the value the
// stored spec holds, which the server took (a value set from the CLI before the form's range moved, or a 0,
// which the server reads as the default where the form starts at 1), so opening the form never marks or
// refuses it.
function rangeOf(it: Num, stored: unknown): { lo: number; hi?: number } {
  const lo = it.min ?? 0;
  if (!isNum(stored)) return { lo, hi: it.max };
  const v = UNIT[it.unit].from(stored);
  return { lo: Math.min(lo, v), hi: it.max === undefined ? undefined : Math.max(it.max, v) };
}

// itemProblems are the values of items the server would refuse, one on each field, all at once. A number
// the stored spec holds is let through, as above.
function itemProblems(items: Item[], block: Block | undefined, d: SettingsSpec, stored?: SettingsSpec): Problem[] {
  const values = valuesOf(d, block);
  const kept = valuesOf(stored, block);
  return items.flatMap((it): Problem[] => {
    const field = fieldOf(block, it.key);
    const raw = values[it.key];
    if (it.kind === 'num' && isNum(raw) && raw !== kept[it.key]) {
      const u = UNIT[it.unit];
      const v = u.from(raw);
      const lo = it.min ?? 0;
      if (v < lo || (it.max !== undefined && v > it.max) || (it.integer && !Number.isInteger(v))) {
        return [{ field, message: `${it.label}: enter ${it.integer ? 'a whole number, ' : ''}${u.range(lo, it.max)}, or leave it empty for the default.` }];
      }
    }
    if (it.kind === 'channels') {
      const names = listOf(raw);
      const bad = names.find((n) => !NAME.test(n));
      if (bad !== undefined) return [{ field, message: `${bad} ${NOT_CHANNEL}` }];
      const twice = names.find((n, i) => names.indexOf(n) !== i);
      if (twice !== undefined) return [{ field, message: `${it.label}: ${twice} is listed twice. Remove one.` }];
      if (it.max !== undefined && names.length > it.max) return [{ field, message: `${it.label}: list at most ${it.max} channels.` }];
    }
    return [];
  });
}

// ---- The blocks ----

interface BlockDef { title: string; hint: string; block?: Block; items: Item[]; extra?(d: SettingsSpec): Problem | undefined }

const AB: BlockDef = {
  title: 'A/B experiments',
  hint: 'How experiments report and how many may run at once.',
  block: 'ab',
  items: [
    { kind: 'num', key: 'report_every_seconds', label: 'Report every', hint: 'How often bobr checks running experiments for a winner.', unit: 'duration',
      dflt: 300, min: 10, max: 86_400 },
    { kind: 'num', key: 'max_running', label: 'Running at once', hint: 'More experiments than this cannot start.', unit: 'count', dflt: 50, integer: true },
    { kind: 'num', key: 'replay_cap_usd', label: 'Replay spend cap', hint: "The most one replay's eval run may spend.", unit: 'usd', dflt: 2 },
    { kind: 'channels', key: 'notify', label: 'Notify', hint: 'Where experiment results are sent.' },
  ],
};

const TESTS: BlockDef = {
  title: 'Tests and evals',
  hint: 'Spend caps for eval runs and the playground, and how long eval outputs are kept.',
  block: 'tests',
  items: [
    { kind: 'num', key: 'run_cap_usd', label: 'Per run', hint: 'The most one eval run spends.', unit: 'usd', dflt: 5, max: 1_000_000 },
    { kind: 'num', key: 'daily_cap_usd', label: 'Per day', hint: 'The most all test calls spend in one UTC day.', unit: 'usd', dflt: 50, max: 1_000_000 },
    { kind: 'num', key: 'playground_daily_cap_usd', label: 'Playground per day', hint: 'The most the playground spends in one UTC day.', unit: 'usd', dflt: 5,
      max: 1_000_000 },
    { kind: 'num', key: 'output_days', label: 'Keep eval outputs for', hint: "From the run's start. 0 or empty means 90 days.", unit: 'days',
      dflt: 90, max: 36_500, integer: true },
    { kind: 'num', key: 'imported_output_days', label: 'Keep imported eval outputs for', unit: 'days', dflt: 0, max: 36_500, integer: true,
      placeholder: NOT_SET,
      hint: 'From the import. 0 keeps them for good.',
      more: 'Left empty, imports follow Keep eval outputs for when that is set, and are kept when it is not. Applies to imports made after it is set.' },
  ],
};

const BATCH: BlockDef = {
  title: 'Batch jobs',
  hint: 'Limits for batch jobs, and where a finished job is announced.',
  block: 'batch',
  items: [
    { kind: 'num', key: 'results_days', label: 'Keep results for', hint: 'After a job ends.', unit: 'days', dflt: 7, min: 1, max: 30, integer: true },
    { kind: 'num', key: 'max_stored_bytes', label: 'Stored request text', hint: "Across all the project's jobs.", unit: 'gib', dflt: 20 },
    { kind: 'num', key: 'max_running_jobs', label: 'Jobs at once', hint: 'Draft and running jobs together.', unit: 'count', dflt: 100, integer: true },
    { kind: 'channels', key: 'notify', label: 'Notify', hint: "Where a job's end is sent.", max: 5 },
  ],
};

const CATALOG: BlockDef = {
  title: 'Model catalog',
  hint: 'How bobr checks a model move the catalog proposes.',
  block: 'catalog',
  items: [
    { kind: 'switch', key: 'probe', label: 'Send a probe call before a move', hint: 'One real call to the new model, to check it answers.', },
    { kind: 'num', key: 'eval_monthly_cap_usd', label: 'Move evals per month', hint: 'The most move evals spend in one UTC month.', unit: 'usd', dflt: 100,
      max: 1_000_000 },
    { kind: 'channels', key: 'notify', label: 'Notify', hint: 'Where catalog notices go. None keeps them on the Catalog page only.', max: 20 },
  ],
};

const DEFAULT_HOT = 0.8;
const DEFAULT_WARM = 0.5;
const CACHE: BlockDef = {
  title: 'Cache limits',
  hint: 'Limits for the response cache and the thresholds for prompt-cache health.',
  items: [
    { kind: 'num', key: 'cache_max_bytes', label: 'Response cache size', hint: 'The least recently used entries go first.', unit: 'gib', dflt: 1 },
    { kind: 'num', key: 'cache_max_ttl_seconds', label: 'Longest an entry may live', hint: "An operation's own setting is cut to this.", unit: 'ttl', dflt: 30 },
    { kind: 'num', key: 'cache_hot_share', label: 'Hot from', unit: 'percent', dflt: 80, max: 100,
      hint: "The share of input tokens read from the vendor's cache.", more: 'An operation counts as hot from this share, and as warm from the one below.' },
    { kind: 'num', key: 'cache_warm_share', label: 'Warm from', unit: 'percent', dflt: 50, max: 100 },
    { kind: 'num', key: 'cache_fingerprint_days', label: 'Keep prompt shapes for', hint: 'Used to predict cache hits. No prompt text is kept.', unit: 'days',
      dflt: 14, min: 1, max: 90, integer: true },
    { kind: 'channels', key: 'cache_notify', label: 'Notify', hint: 'Where cache alerts go.', max: 8 },
  ],
  // Warm must be at most hot, each read with its default when empty or 0, as the server reads them.
  extra(d) {
    const hot = d.cache_hot_share || DEFAULT_HOT;
    const warm = d.cache_warm_share || DEFAULT_WARM;
    if (hot < 0 || hot > 1 || warm < 0 || warm > 1 || warm <= hot) return undefined;
    return { field: 'cache_warm_share', message: `Warm must be at most hot (${UNIT.percent.text(UNIT.percent.from(hot))}).` };
  },
};

function blockSection(def: BlockDef): ProjectSectionDef {
  const { title, hint, block, items } = def;
  return {
    title,
    hint,
    keys: items.map((it) => it.key),
    draw: (draft, set, ctx) => <Items items={items} block={block} draft={draft} set={set} ctx={ctx} />,
    problem(d, stored) {
      const extra = def.extra?.(d);
      return [...itemProblems(items, block, d, stored), ...(extra ? [extra] : [])];
    },
  };
}

// ---- Prompt rules ----

type PromptList = components['schemas']['PromptList'];
const PROMPTS_TITLE = 'Prompt rules';
const LABEL = /^[a-z0-9_-]{1,64}$/;
// validPromptName is the server's ValidPromptName: 1 to 256 characters of names joined by /, with no "..".
const validPromptName = (s: string) => s.length <= 256 && !s.includes('..') && s.split('/').every((seg) => NAME.test(seg));

function labelProblem(l: string): string | undefined {
  if (l === 'latest') return 'latest always names the newest version, so it cannot be protected.';
  if (/^v\d+$/.test(l)) return `${l} reads as a version: a label is not v and digits.`;
  return LABEL.test(l) ? undefined : `${l} is not a label name: use lowercase letters, digits, _ and -, at most 64 characters.`;
}
const lockedOk = (e: string) => validPromptName(e) || (e.endsWith('/') && validPromptName(e.slice(0, -1)));

// PromptRules picks the protected labels and the locked prompts, from the project's prompts and their
// folders, or typed.
function PromptRules({ draft, set, ctx }: { draft: SettingsSpec; set(next: SettingsSpec): void; ctx: ProjectContext }) {
  const list = useApi<PromptList>('/admin/v1/prompts');
  const values = valuesOf(draft, 'prompts');
  const { labels, names } = useMemo(() => {
    const prompts = list.data?.prompts ?? [];
    const sorted = prompts.map((p) => p.name).sort();
    const folders = [...new Set(sorted.flatMap((n) => n.split('/').slice(0, -1).map((_, i, segs) => `${segs.slice(0, i + 1).join('/')}/`)))].sort();
    return {
      labels: [...new Set(['production', ...prompts.flatMap((p) => Object.keys(p.labels ?? {}))])].sort().map((value): Option => ({ value })),
      // Folders first: typing support/ and Enter then locks the folder, not the first prompt in it.
      names: [...folders.map((value): Option => ({ value, group: 'Folders' })), ...sorted.map((value): Option => ({ value, group: 'Prompts' }))],
    };
  }, [list.data]);
  const loading = list.loading && !list.data;
  // A list that cannot be read still takes a typed name, so the form is never stuck on it.
  const unread = list.error === undefined ? undefined
    : `The prompts could not be read: ${list.error instanceof ApiError ? list.error.message : 'something went wrong'}. Type a name instead.`;
  const none = list.data && !list.data.prompts?.length ? 'No prompt is saved yet. Type a name or a folder.' : undefined;
  const write = (key: string, v: string[]) => set(put(draft, 'prompts', { [key]: v.length ? v : undefined }));
  return (
    <>
      <FormRow label="Protected labels" data-field="prompts.protected_labels" error={ctx.errorFor('prompts.protected_labels')}
        hint="Moving one of these labels needs an admin. Empty means production only." more="To protect none, list a label nobody uses.">
        <MultiSelect value={listOf(values.protected_labels)} options={labels} allowCustom loading={loading} disabled={ctx.readOnly} emptyText={unread}
          placeholder="production (default)" onChange={(v) => write('protected_labels', v)} />
      </FormRow>
      <FormRow label="Locked prompts" data-field="prompts.locked" error={ctx.errorFor('prompts.locked')}
        hint="Only an admin, or a key granted them, may save these." more="A key may save a locked prompt when its prompts grant covers it. End a name with / to lock a folder, like support/.">
        <MultiSelect value={listOf(values.locked)} options={names} allowCustom loading={loading} disabled={ctx.readOnly} emptyText={unread ?? none}
          placeholder="Pick or type a prompt or a folder" onChange={(v) => write('locked', v)} />
      </FormRow>
    </>
  );
}

const PROMPTS: ProjectSectionDef = {
  title: PROMPTS_TITLE,
  hint: 'Which prompt labels and prompts only an admin may change.',
  draw: (draft, set, ctx) => <PromptRules draft={draft} set={set} ctx={ctx} />,
  // Both fields' problems at once, the first of each.
  problem(d) {
    const v = valuesOf(d, 'prompts');
    const label = listOf(v.protected_labels).map(labelProblem).find((p) => p !== undefined);
    const bad = listOf(v.locked).find((e) => !lockedOk(e));
    return [
      ...(label ? [{ field: 'prompts.protected_labels', message: label }] : []),
      ...(bad === undefined ? [] : [{
        field: 'prompts.locked',
        message: `${bad} is not a prompt name: use lowercase letters, digits, dots, dashes and underscores, with / between folders.`,
      }]),
    ];
  },
};

// ---- Defaults ----

// Setter is a group or an operation that sets a default field itself, so its calls do not take the default.
export interface Setter { kind: 'group' | 'operation'; name: string }

// settersOf is, for each default field, the groups and then the operations that set it themselves, by name.
export function settersOf(groups: ApiObject[], operations: ApiObject[]): Partial<Record<SettingKey, Setter[]>> {
  const out: Partial<Record<SettingKey, Setter[]>> = {};
  const add = (kind: Setter['kind'], objects: ApiObject[]) => {
    for (const o of [...objects].sort((a, b) => (a.name < b.name ? -1 : 1))) {
      for (const [k] of ownSettings(specOf<GroupSpec | OperationSpec>(o).settings)) (out[k] ??= []).push({ kind, name: o.name });
    }
  };
  add('group', groups);
  add('operation', operations);
  return out;
}

// setterText is a setter in words: "group support", "search.embed".
const setterText = (x: Setter) => (x.kind === 'group' ? `group ${x.name}` : x.name);

// SetBy says how many groups and operations set a default themselves, as a link beside the field's label: "6 set
// their own". Its card names each, a link to its page (a group has none, so its link opens the Operations list
// filtered to it), and so does its own name for a screen reader. The link goes to the Operations list, which draws
// every group with its operations.
export function SetBy({ setters }: { setters: Setter[] }) {
  const of = (kind: Setter['kind']) => setters.filter((x) => x.kind === kind);
  const names = (kind: Setter['kind']) => of(kind).map((x, i) => <Fragment key={x.name}>{i > 0 && ', '}<EntityLink kind={kind} name={x.name} preview={false} /></Fragment>);
  const said = `${count(setters.length)} ${setters.length === 1 ? 'sets its own' : 'set their own'}`;
  return (
    <HoverCard title={said} icon="ops"
      rows={[...(of('group').length ? [['Groups', <>{names('group')}</>] as [string, ReactNode]] : []), ...(of('operation').length ? [['Operations', <>{names('operation')}</>] as [string, ReactNode]] : [])]}>
      <a className="pb-by" href={href('operations')} aria-label={`${said}: ${setters.map(setterText).join(', ')}`}>{said}</a>
    </HoverCard>
  );
}

// DefaultsForm is the settings form on the project defaults, and beside each field that a group or an operation sets
// itself how many do, so the admin sees where the default does not reach.
function DefaultsForm({ draft, set, ctx }: { draft: SettingsSpec; set(next: SettingsSpec): void; ctx: ProjectContext }) {
  const groups = useObjects('group');
  const operations = useObjects('operation');
  const below = useMemo(() => {
    const by = settersOf(groups.data ?? [], operations.data ?? []);
    return Object.fromEntries(Object.entries(by).map(([k, v]) => [k, <SetBy key={k} setters={v} />]));
  }, [groups.data, operations.data]);
  // The project is the top level: nothing above it gives a value, so nothing is inherited (inheritedFor
  // answers {} for level project).
  return (
    <SettingsForm value={draft.defaults} level="project" inherited={{}} admin={ctx.admin} disabled={ctx.readOnly} path="defaults"
      errorFor={ctx.errorFor} below={below} onChange={(next) => set(patch(draft, { defaults: next }))} />
  );
}

const DEFAULTS: ProjectSectionDef = {
  title: 'Defaults for every operation',
  hint: 'What a call uses when its operation, group and variant set nothing. A setting on any of those wins.',
  draw: (draft, set, ctx) => <DefaultsForm draft={draft} set={set} ctx={ctx} />,
};

export const BLOCK_SECTIONS: Record<BlockSection, ProjectSectionDef> = {
  defaults: DEFAULTS,
  ab: blockSection(AB),
  tests: blockSection(TESTS),
  batch: blockSection(BATCH),
  catalog: blockSection(CATALOG),
  prompts: PROMPTS,
  cache: blockSection(CACHE),
};
