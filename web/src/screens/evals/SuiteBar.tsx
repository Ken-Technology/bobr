// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The suite form's sections after its checks: Passing (the pass mark and the spend cap), Gate (when a candidate
// passes against its baseline), What it guards (the main suite mark, the prompts it guards and the quality floor,
// on a suite of calls) and Scoring live traffic (online). Each starts with its bar in sentences (suiteBar.ts),
// which follow the numbers. Each writes only its own keys through patch, so the rest of the spec stays as it
// was. An empty field removes its key, and an empty gate is removed. The cases the gate counts, its sample and
// seed and the repeats are in What it tests (SuiteEditor.tsx). Styled by suite-bar.css.
import { type ReactElement, type ReactNode, useState } from 'react';
import type { ApiObject, SettingsSpec } from '../../api/types';
import { count } from '../../lib/format';
import { patch, priceUsd, unlessDefault } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { ChangeLine } from '../../ui/ChangeLine';
import { NumberField, Section, Select, Switch } from '../../ui/form';
import { Field } from '../../ui/kit';
import { ObjectsPicker } from '../../ui/pickers';
import type { SuiteSpec } from './evals';
import { DEFAULT_RUN_CAP_USD, EVERY, everyLabel, type GateSpec, MAX_CAP_USD, type OnlineSpec, SETTLES, subjectOf, toPercent, toShare } from './suite';
import { gateWords, guardWords, liveWords, passingWords } from './suiteBar';
import './suite-bar.css';

const SETTINGS = '/admin/v1/objects/settings/project';
const LIVE_DEFAULT: OnlineSpec = { share: 0.05, every: '1h' };
const SETTLE_DEFAULT = 'default'; // the Select's value for no settle: '' would show its placeholder

// Each section edits spec and hands set the next one. stored is the saved spec (absent for a new suite),
// so a default picked again is written only when the saved spec named it; errorFor marks the field a
// problem names, by its dot path ("gate.max_drop").
export interface SectionProps {
  spec: SuiteSpec;
  set(s: SuiteSpec): void;
  stored?: SuiteSpec;
  errorFor?(field: string): string | undefined;
}

const usd = (v: number) => (Number.isInteger(v) ? `$${count(v)}` : priceUsd(v));

// runCap is the project's tests.run_cap_usd, 5 when it sets none; undefined until the settings are read.
function runCap(settings: ApiObject | undefined): number | undefined {
  if (!settings) return undefined;
  const cap = (settings.spec as SettingsSpec).tests?.run_cap_usd;
  return typeof cap === 'number' && cap > 0 ? cap : DEFAULT_RUN_CAP_USD;
}

// Bar is a section's bar in sentences, first in the section, so a person reads what the numbers do before
// changing one. ChangeLine draws each name in mono.
function Bar({ lines }: { lines: string[] }): ReactElement {
  return (
    <div className="sb-bar">
      {lines.map((l) => <p key={l}><ChangeLine text={l} /></p>)}
    </div>
  );
}

export function PassingSection({ spec, set, errorFor }: SectionProps): ReactElement {
  const settings = useApi<ApiObject>(SETTINGS);
  const cap = runCap(settings.data);
  const num = (key: 'item_pass' | 'cap_usd') => ({
    value: spec[key] ?? null,
    onChange: (v: number | null) => set(patch(spec, { [key]: v ?? undefined })),
  });
  return (
    <Section title="Passing" hint="A case's score is the weighted average of the checks that ran. This is where it counts as passed.">
      <Bar lines={passingWords(spec, cap)} />
      <div className="se-grid">
        <Field label="A case passes at a score of" hint="0.5 when left alone." data-field="item_pass" error={errorFor?.('item_pass')}>
          <NumberField {...num('item_pass')} above={0} max={1} step={0.05} placeholder="0.5" />
        </Field>
        <Field label="Spend cap for one run" data-field="cap_usd" error={errorFor?.('cap_usd')}
          hint={`A run stops when it has spent this. Empty: the project's ${cap === undefined ? 'cap' : usd(cap)}.`}>
          <NumberField {...num('cap_usd')} above={0} max={MAX_CAP_USD} unit="USD" placeholder={cap === undefined ? undefined : String(cap)} />
        </Field>
      </div>
    </Section>
  );
}

type GateNumber = Exclude<keyof GateSpec, 'split' | 'sample' | 'seed'>;

export function GateSection({ spec, set, errorFor }: SectionProps): ReactElement {
  const gate = spec.gate ?? {};
  const setGate = (changes: Partial<GateSpec>) => {
    const next = patch(gate, changes);
    set(patch(spec, { gate: Object.keys(next).length ? next : undefined }));
  };
  // rule is one row: the label and hint on the left, the number on the right. A share is shown in percent.
  // positive marks a field where bobr reads 0 as its default: it takes only more than 0, and empty for that.
  const rule = (key: GateNumber, label: string, hint: string,
    p: { unit?: string; placeholder?: string; max?: number; integer?: boolean; step?: number; percent?: boolean; positive?: boolean }) => {
    const v = gate[key] ?? null;
    return (
      <Field label={label} hint={hint} data-field={`gate.${key}`} error={errorFor?.(`gate.${key}`)}>
        <NumberField value={v !== null && p.percent ? toPercent(v) : v} min={p.positive ? undefined : 0} above={p.positive ? 0 : undefined} max={p.max} step={p.step} integer={p.integer} unit={p.unit}
          placeholder={p.placeholder} onChange={(n) => setGate({ [key]: n === null ? undefined : p.percent ? toShare(n) : n })} />
      </Field>
    );
  };
  return (
    <Section title="Gate" hint="Whether a candidate passes against its baseline. CI asks it with bobr eval gate; What it guards says where bobr asks it by itself.">
      <Bar lines={gateWords(spec)} />
      <div className="ss-rules">
        {rule('max_drop', 'Largest drop allowed', 'Against the baseline, on the 0 to 1 score. 0.02 lets noise through and stops real drops.',
          { unit: 'of 1', max: 1, step: 0.01, placeholder: '0' })}
        {rule('min', 'Lowest score', 'Fails when bobr is sure the candidate scores below this, whatever the baseline scored.',
          { unit: 'of 1', max: 1, step: 0.05, placeholder: 'None' })}
        {rule('min_n', 'Fewest scored cases', 'With fewer cases scored on both sides, the gate answers undecided instead of guessing.',
          { unit: 'cases', integer: true, placeholder: '20', positive: true })}
        {rule('max_errors', 'Failed calls', "With a larger share of either side's calls failing, the gate answers undecided.",
          { unit: '%', max: 100, placeholder: '10', percent: true })}
        {rule('max_grader_errors', 'Checks that could not score',
          "Such as a judge that timed out. With a larger share of either side's cases unscored, the gate answers undecided, while its judges count.",
          { unit: '%', max: 100, placeholder: '10', percent: true })}
        {rule('max_cost_usd', 'Cost per case', 'Fails when one answer of the candidate costs more than this to make, judges not counted.',
          { unit: 'USD', placeholder: 'No limit', positive: true })}
        {rule('max_latency_ms', 'Latency', "Fails when the candidate's slowest 5% of answers (p95) take longer than this.",
          { unit: 'ms', integer: true, placeholder: 'No limit', positive: true })}
      </div>
    </Section>
  );
}

// GuardSection is where bobr uses the suite by itself, besides the runs a person starts, on a suite of
// calls: whether it is its operation's main suite (default), the prompts it guards (promotes) and the
// operation's quality floor (floor), on the 0 to 1 score as the pass mark and the gate show a score. Off,
// none and empty remove the key, except a stored default: false, which stays as it was.
export function GuardSection({ spec, set, stored, errorFor }: SectionProps): ReactElement {
  return (
    <Section title="What it guards" hint="Where bobr uses this suite by itself, besides the runs you start.">
      <Bar lines={guardWords(spec)} />
      <Switch label="Main suite of the operation" checked={!!spec.default} data-field="default"
        hint="bobr runs it after the catalog moves the operation to a new model, and reports. Before a variant gets more traffic, it must pass when the operation's eval gate is required."
        onChange={(v) => set(patch(spec, { default: unlessDefault(stored, 'default', v, false) }))} />
      <Field label="Prompts it guards" data-field="promotes" error={errorFor?.('promotes')}
        hint="A protected label of these prompts, such as production, moves to a new version only when this suite's newest run on that version passed its gate.">
        <ObjectsPicker kind="prompt" value={spec.promotes ?? []} placeholder="Pick prompts"
          onChange={(v) => set(patch(spec, { promotes: v.length ? v : undefined }))} />
      </Field>
      <Field label="Quality floor" className="ss-short" data-field="floor" error={errorFor?.('floor')}
        hint="A budget moves the operation's calls to a cheaper model only when that model's newest run of this suite is sure to score at least this.">
        <NumberField value={spec.floor ?? null} above={0} max={1} step={0.05} unit="of 1" placeholder="None"
          onChange={(v) => set(patch(spec, { floor: v ?? undefined }))} />
      </Field>
    </Section>
  );
}

// withStored adds a stored value the list does not have as one more option, so it shows in its own words.
function withStored(options: { value: string; label: string }[], value: string | undefined, label: (v: string) => string) {
  return value && !options.some((o) => o.value === value) ? [...options, { value, label: label(value) }] : options;
}

export function LiveSection({ spec, set, errorFor }: SectionProps): ReactElement {
  const online = spec.online ?? undefined;
  const traces = subjectOf(spec) !== 'call';
  // What it held when it was turned off, so turning it on again brings that back.
  const [kept, setKept] = useState<OnlineSpec | undefined>(undefined);
  const toggle = (on: boolean) => {
    if (!on) setKept(online);
    const next = kept ?? LIVE_DEFAULT;
    set(patch(spec, { online: on ? (traces ? next : patch(next, { settle: undefined })) : undefined }));
  };
  const setOnline = (changes: Partial<OnlineSpec>) => online && set(patch(spec, { online: patch(online, changes) }));
  let body: ReactNode = null;
  if (online) {
    body = (
      <div className="se-grid">
        <Field label="Share of calls" hint="Each pass scores this share of the calls since the last one." data-field="online.share" error={errorFor?.('online.share')}>
          <NumberField value={typeof online.share === 'number' ? toPercent(online.share) : null} above={0} max={100} unit="%" placeholder="5"
            onChange={(v) => setOnline({ share: v === null ? undefined : toShare(v) })} />
        </Field>
        <Field label="How often" hint="A pass with no new calls starts no run." data-field="online.every">
          <Select value={online.every ?? ''} options={withStored(EVERY, online.every, everyLabel)} placeholder="Pick how often"
            onChange={(v) => setOnline({ every: v })} />
        </Field>
        <Field label="Send to people to label" hint="For the rubric of each judge check: people label a few, and bobr compares them with the judge."
          data-field="online.label_per_day" error={errorFor?.('online.label_per_day')}>
          <NumberField value={online.label_per_day ?? null} integer min={0} unit="a day" placeholder="0"
            onChange={(v) => setOnline({ label_per_day: v ?? undefined })} />
        </Field>
        {traces && (
          <Field label="Wait for a trace to finish" hint="A trace with no new step for this long counts as done." data-field="online.settle">
            <Select value={online.settle ?? SETTLE_DEFAULT}
              options={withStored([{ value: SETTLE_DEFAULT, label: 'Default (2 minutes for a trace, 10 for a session)' }, ...SETTLES], online.settle, (v) => v)}
              onChange={(v) => setOnline({ settle: v === SETTLE_DEFAULT ? undefined : v })} />
          </Field>
        )}
      </div>
    );
  }
  return (
    <Section title="Scoring live traffic"
      hint="Scores a share of real calls on a schedule, so you see quality drift between releases, not just at them. A sensitive operation keeps no text, so it has nothing to score."
      aside={<Switch label="Score live traffic" checked={!!online} onChange={toggle} className="ss-live" data-field="online" />}>
      <Bar lines={liveWords(spec)} />
      {body}
    </Section>
  );
}
