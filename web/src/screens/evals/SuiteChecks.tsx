// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The checks of a suite (its scorers), drawn as cards in the order they run: each card has its number,
// its type, its name, Run earlier, Run later and Remove, the fields of its type and the cascade's
// switches and weight. Add a check opens a menu of the thirteen types. A card writes only its type's
// fields, as the server refuses a field its type does not read. A judge check offers only the judges whose
// rubric scores what the suite scores. A schema check's JSON Schema is a code field, the one value of a suite
// written as JSON. Styled by suite-checks.css.
import { type KeyboardEvent, type ReactElement, useCallback, useEffect, useId, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import { ApiError } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { patch, specKey, useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { CodeField } from '../../ui/CodeField';
import { MultiSelect } from '../../ui/Combobox';
import { entityHref } from '../../ui/EntityLink';
import { NumberField, Select, Switch } from '../../ui/form';
import { useFormProblem } from '../../ui/formContext';
import { Button, Field, Icon, IconButton } from '../../ui/kit';
import { ObjectPicker } from '../../ui/pickers';
import type { CalibrationAnswer, JudgeStatus } from './evals';
import { OptionalField } from './OptionalField';
import {
  CHECK_GROUPS, CHECK_TYPES, checkField, type EvalSubject, LOOP_DEFAULTS, MATCHES, newCheck, readSchema, type Scorer, type ScorerType,
  schemaText, SUBJECTS, type TraceLimits,
} from './suite';
import './suite-checks.css';

const cx = (...names: (string | false | undefined)[]) => names.filter(Boolean).join(' ');
type ErrorFor = (field: string) => string | undefined;

let seq = 0;

// Checks edits a suite's scorers. errorFor marks the field a problem names (checkField(i, key), the
// field's dot path such as "scorers.1.pattern", or "scorers" when there is none).
export function Checks({ scorers, subject, onChange, errorFor }: {
  scorers: Scorer[];
  subject: EvalSubject;
  onChange(s: Scorer[]): void;
  errorFor?: ErrorFor;
}): ReactElement {
  const root = useRef<HTMLDivElement>(null);
  // Each card keeps its key when the cards move, so its fields (and the focus) move with it.
  const [keys, setKeys] = useState(() => scorers.map(() => ++seq));
  let ks = keys;
  if (ks.length !== scorers.length) {
    ks = scorers.map((_, i) => keys[i] ?? ++seq);
    setKeys(ks);
  }

  const commit = (next: Scorer[], nextKeys: number[]) => {
    flushSync(() => {
      setKeys(nextKeys);
      onChange(next);
    });
  };
  const card = (key: number) => root.current?.querySelector<HTMLElement>(`[data-key="${key}"]`);
  const add = (type: ScorerType) => {
    const key = ++seq;
    commit([...scorers, newCheck(type, scorers)], [...ks, key]);
    const el = card(key);
    el?.scrollIntoView?.({ block: 'nearest' });
    el?.querySelector<HTMLElement>('.se-cname')?.focus({ preventScroll: true });
  };
  const remove = (i: number) => {
    commit(scorers.filter((_, j) => j !== i), ks.filter((_, j) => j !== i));
    const left = [...(root.current?.querySelectorAll<HTMLElement>('.se-rm') ?? [])];
    (left[i] ?? left[i - 1] ?? root.current?.querySelector<HTMLElement>('.se-add'))?.focus();
  };
  const move = (i: number, d: 1 | -1) => {
    const next = [...scorers];
    const nextKeys = [...ks];
    [next[i], next[i + d]] = [next[i + d], next[i]];
    [nextKeys[i], nextKeys[i + d]] = [nextKeys[i + d], nextKeys[i]];
    commit(next, nextKeys);
    // The focus stays on the button pressed, or on the other one at the end of the list.
    const el = card(ks[i]);
    const same = el?.querySelector<HTMLButtonElement>(d < 0 ? '.se-up' : '.se-down');
    (same && !same.disabled ? same : el?.querySelector<HTMLElement>(d < 0 ? '.se-down' : '.se-up'))?.focus();
  };

  const none = errorFor?.('scorers');
  return (
    <div ref={root} className="se-checks">
      {scorers.length === 0 && (
        <p className="se-none">No checks yet. Most suites start with a cheap pattern or JSON check, then a judge for what code cannot see.</p>
      )}
      {none && <div className="field-err">{none}</div>}
      {scorers.map((c, i) => (
        <CheckCard key={ks[i]} id={ks[i]} check={c} at={i} total={scorers.length} subject={subject} errorFor={errorFor}
          onSet={(next) => onChange(scorers.map((x, j) => (j === i ? next : x)))} onMove={(d) => move(i, d)} onRemove={() => remove(i)} />
      ))}
      <AddCheck subject={subject} onAdd={add} />
    </div>
  );
}

function CheckCard({ id, check, at, total, subject, errorFor, onSet, onMove, onRemove }: {
  id: number;
  check: Scorer;
  at: number;
  total: number;
  subject: EvalSubject;
  errorFor?: ErrorFor;
  onSet(c: Scorer): void;
  onMove(d: 1 | -1): void;
  onRemove(): void;
}) {
  const t = CHECK_TYPES[check.type];
  const label = t?.label ?? String(check.type);
  const uid = useId();
  const nameErr = errorFor?.(checkField(at, 'name'));
  return (
    <div className={cx('se-card', t?.group === 'Judged by a model' && 'judged')} role="group" aria-label={`Check ${at + 1}: ${label}`} data-key={id}
      data-field={checkField(at)}>
      <div className="se-ch">
        <span className="se-cn" aria-hidden="true">{at + 1}</span>
        <span className="se-cnf" data-field={checkField(at, 'name')}>
          <input className="input mono se-cname" aria-label="Check name" value={check.name ?? ''} autoComplete="off" spellCheck={false}
            aria-invalid={nameErr ? true : undefined} aria-describedby={nameErr ? `${uid}-err` : undefined}
            onChange={(e) => onSet(patch(check, { name: e.target.value }))} />
        </span>
        <span className="se-ct">{label}</span>
        <span className="se-acts">
          <IconButton icon="chev" className="se-up" label="Run earlier" disabled={at === 0} onClick={() => onMove(-1)} />
          <IconButton icon="chev" className="se-down" label="Run later" disabled={at === total - 1} onClick={() => onMove(1)} />
          <IconButton icon="trash" className="se-rm" label="Remove" onClick={onRemove} />
        </span>
      </div>
      {nameErr && <div id={`${uid}-err`} className="field-err se-cerr">{nameErr}</div>}
      <div className="se-cb">
        <CheckBody check={check} set={onSet} at={at} subject={subject} errorFor={errorFor} />
      </div>
      <div className="se-cf">
        <Switch label="Required" hint="If it fails, the case fails and later checks skip." checked={!!check.required}
          onChange={(v) => onSet(patch(check, { required: v || undefined }))} />
        <Switch label="Enough by itself" hint="If it passes, the case passes and later checks skip." checked={!!check.sufficient}
          onChange={(v) => onSet(patch(check, { sufficient: v || undefined }))} />
        <Field label="Weight" hint="How much it counts in the case's score." className="se-weight"
          data-field={checkField(at, 'weight')} error={errorFor?.(checkField(at, 'weight'))}>
          <NumberField value={check.weight ?? null} above={0} placeholder="1" onChange={(v) => onSet(patch(check, { weight: v ?? undefined }))} />
        </Field>
      </div>
    </div>
  );
}

// AddCheck is the Add a check button and its menu, grouped by kind. On a calls suite the agent trace
// types are off, and say why. The arrow keys, Home and End move in the menu, Enter adds, Escape closes it.
function AddCheck({ subject, onAdd }: { subject: EvalSubject; onAdd(t: ScorerType): void }) {
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLDivElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const button = () => wrap.current?.querySelector<HTMLButtonElement>('.se-add');
  const uid = useId();
  const items = () => [...(menu.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];

  useEffect(() => {
    if (!open) return;
    menu.current?.scrollIntoView?.({ block: 'nearest' });
    items()[0]?.focus({ preventScroll: true });
    const away = (e: MouseEvent) => {
      const at = e.target as Node;
      if (!wrap.current?.contains(at)) setOpen(false);
    };
    document.addEventListener('mousedown', away);
    return () => document.removeEventListener('mousedown', away);
  }, [open]);

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const all = items();
    const at = all.indexOf(document.activeElement as HTMLElement);
    const to: number | undefined = ({ ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: all.length - 1 } as Record<string, number>)[e.key];
    if (to !== undefined) {
      e.preventDefault();
      all[(to + all.length) % all.length]?.focus();
    } else if (e.key === 'Escape') {
      // Kept from the drawer, which would close on it.
      e.preventDefault();
      e.stopPropagation();
      setOpen(false);
      button()?.focus();
    } else if (e.key === 'Tab') {
      setOpen(false);
    }
  };
  const pick = (t: ScorerType) => {
    if (CHECK_TYPES[t].trace && subject === 'call') return;
    setOpen(false);
    onAdd(t);
  };

  return (
    <div ref={wrap} className="se-addw">
      <Button size="sm" icon="plus" className="se-add" aria-haspopup="menu" aria-expanded={open}
        aria-controls={open ? `${uid}-menu` : undefined} onClick={() => setOpen((o) => !o)}>
        Add a check
      </Button>
      {open && (
        <div ref={menu} id={`${uid}-menu`} role="menu" aria-label="Add a check" className="se-menu" onKeyDown={onKeyDown}>
          {CHECK_GROUPS.map((g, n) => (
            <div key={g} role="group" aria-labelledby={`${uid}-g${n}`} className="se-mg">
              <div id={`${uid}-g${n}`} className="se-mgh">
                {g}
                {g === 'Judged by a model' && <span className="se-faint"> - costs a model call</span>}
              </div>
              {(Object.keys(CHECK_TYPES) as ScorerType[]).filter((t) => CHECK_TYPES[t].group === g).map((t) => {
                const off = !!CHECK_TYPES[t].trace && subject === 'call';
                return (
                  <button key={t} type="button" role="menuitem" tabIndex={-1} className="se-mi" aria-disabled={off || undefined}
                    aria-labelledby={`${uid}-${t}`} aria-describedby={`${uid}-${t}-d`} onClick={() => pick(t)}>
                    <span className={cx('se-tile', g === 'Judged by a model' && 'judged')} aria-hidden="true">
                      <Icon name={g === 'Judged by a model' ? 'scale' : g === 'Agent traces' ? 'bot' : 'check'} size={14} />
                    </span>
                    <span className="se-mt">
                      <b id={`${uid}-${t}`}>{CHECK_TYPES[t].label}</b>
                      <small id={`${uid}-${t}-d`}>{off ? 'Needs a suite that scores agent traces or sessions.' : CHECK_TYPES[t].desc}</small>
                    </span>
                  </button>
                );
              })}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

// CheckBody draws the fields of one check's type and writes only those. at is the check's place in the
// list, for the data-field of each field (checkField); subject is what the suite scores (calls when
// absent); errorFor marks the field a problem names.
export function CheckBody({ check, set, at = 0, subject = 'call', errorFor }: {
  check: Scorer;
  set(c: Scorer): void;
  at?: number;
  subject?: EvalSubject;
  errorFor?: ErrorFor;
}): ReactElement {
  const f = (key: string) => checkField(at, key);
  const err = (key: string) => errorFor?.(f(key));
  const uid = useId();
  switch (check.type) {
    case 'regex':
      return <PatternBody check={check} set={set} f={f} err={err} />;
    case 'exact':
    case 'contains': {
      const equal = check.type === 'exact';
      return (
        <OptionalField label={equal ? 'The answer must equal' : 'The answer must contain'} data-field={f('value')} error={err('value')}
          hint={equal ? "Empty: compare with the case's expected answer." : "Empty: look for the case's expected answer."}>
          <input className="input" value={check.value ?? ''} placeholder="The case's expected answer" autoComplete="off"
            onChange={(e) => set(patch(check, { value: e.target.value || undefined }))} />
        </OptionalField>
      );
    }
    case 'length':
    case 'numeric': {
      const length = check.type === 'length';
      const bound = (key: 'min' | 'max', label: string) => (
        <Field label={label} data-field={f(key)} error={err(key)}>
          <NumberField value={check[key] ?? null} unit={length ? 'characters' : undefined} min={length ? 0 : undefined} integer={length}
            placeholder="No limit" onChange={(v) => set(patch(check, { [key]: v ?? undefined }))} />
        </Field>
      );
      return (
        <>
          <div className="se-grid">
            {bound('min', length ? 'Shortest' : 'Lowest')}
            {bound('max', length ? 'Longest' : 'Highest')}
          </div>
          <div className="field-hint">{length ? 'Characters, not words or tokens.' : 'The whole answer must be one number.'}</div>
        </>
      );
    }
    case 'json_valid':
      return <p className="se-quiet">Nothing to set. It passes when the whole answer parses as JSON.</p>;
    case 'json_schema':
      return <SchemaBody check={check} set={set} f={f} err={err} />;
    case 'json_fields':
      return (
        <OptionalField label="Fields to compare" data-field={f('fields')} error={err('fields')}
          hint="Each must hold the same value as in the expected answer. Empty: every field of the expected answer.">
          <MultiSelect value={check.fields ?? []} options={[]} allowCustom placeholder="Type a field, then Enter" emptyText="Type a field's name, then press Enter."
            onChange={(v) => set(patch(check, { fields: v.length ? v : undefined }))} />
        </OptionalField>
      );
    case 'judge':
    case 'pairwise':
      return <JudgeBody check={check} set={set} f={f} err={err} subject={subject} />;
    case 'trace_tools':
      return (
        <div className="se-grid">
          <Field label="Tools" data-field={f('tools')} error={err('tools')}>
            <MultiSelect value={check.tools ?? []} options={[]} allowCustom placeholder="Type a tool, then Enter" emptyText="Type a tool's name, then press Enter."
              onChange={(v) => set(patch(check, { tools: v.length ? v : undefined }))} />
          </Field>
          <Field label="Passes when the agent" data-field={f('match')}>
            <Select value={check.match ?? 'superset'} options={MATCHES} onChange={(m) => set(patch(check, { match: m === 'superset' ? undefined : m }))} />
          </Field>
        </div>
      );
    case 'trace_loops':
      return (
        <>
          <div className="se-grid">
            <LimitField check={check} set={set} f={f} err={err} k="max_in_parent" label="Most runs of a step under one parent" min={1}
              placeholder={String(LOOP_DEFAULTS.max_in_parent)} unit="times" integer />
            <LimitField check={check} set={set} f={f} err={err} k="max_in_a_row" label="Most runs of a step in a row" min={1}
              placeholder={String(LOOP_DEFAULTS.max_in_a_row)} unit="times" integer />
          </div>
          <div className="field-hint">A step past either limit is a loop, and the check fails. Empty uses the default shown.</div>
        </>
      );
    case 'trace_limits':
      return (
        // The five limits are one group: its problem (none set) shows under it, and the group points at it.
        <div data-field={f('limits')} role="group" aria-label="Limits" aria-describedby={`${uid}-limits`}>
          <div className="se-grid three">
            <LimitField check={check} set={set} f={f} err={err} k="max_steps" label="Steps" integer />
            <LimitField check={check} set={set} f={f} err={err} k="max_calls" label="Model calls" integer />
            <LimitField check={check} set={set} f={f} err={err} k="max_errors" label="Errors" integer />
            <LimitField check={check} set={set} f={f} err={err} k="max_cost_usd" label="Cost" unit="USD" />
            <LimitField check={check} set={set} f={f} err={err} k="max_duration_ms" label="Time" unit="ms" integer />
          </div>
          {err('limits')
            ? <div id={`${uid}-limits`} className="field-err">{err('limits')}</div>
            : <div id={`${uid}-limits`} className="field-hint">Set at least one. A trace past any of them fails.</div>}
        </div>
      );
    default:
      return <p className="se-quiet">This form has no fields for this type yet. Saving keeps the check as it is.</p>;
  }
}

interface BodyProps { check: Scorer; set(c: Scorer): void; f(key: string): string; err(key: string): string | undefined }

// LimitField is one limit of a trace_loops or trace_limits check. A check with no limit left holds no limits.
function LimitField({ check, set, f, err, k, label, unit, min = 0, integer, placeholder = 'No limit' }: BodyProps & {
  k: keyof TraceLimits;
  label: string;
  unit?: string;
  min?: number;
  integer?: boolean;
  placeholder?: string;
}) {
  const limits = check.limits ?? {};
  return (
    <Field label={label} data-field={f(`limits.${k}`)} error={err(`limits.${k}`)}>
      <NumberField value={limits[k] ?? null} unit={unit} min={min} integer={integer} placeholder={placeholder}
        onChange={(v) => {
          const next = patch(limits, { [k]: v ?? undefined });
          set(patch(check, { limits: Object.keys(next).length ? next : undefined }));
        }} />
    </Field>
  );
}

// jsRegExp reads a pattern as the browser can: a leading (?i), (?m) or (?s), which bobr's patterns may
// start with, becomes a flag.
function jsRegExp(pattern: string): RegExp {
  const lead = /^\(\?([ims]+)\)/.exec(pattern);
  return lead ? new RegExp(pattern.slice(lead[0].length), [...new Set(lead[1])].join('')) : new RegExp(pattern);
}

function PatternBody({ check, set, f, err }: BodyProps) {
  const [sample, setSample] = useState('');
  const pattern = check.pattern ?? '';
  let result: { tone: 'yes' | 'no' | 'bad'; text: string } | undefined;
  if (pattern) {
    try {
      const re = jsRegExp(pattern);
      if (sample) result = re.test(sample) ? { tone: 'yes', text: 'Matches' } : { tone: 'no', text: 'Does not match' };
    } catch {
      result = { tone: 'bad', text: 'Not a valid pattern' };
    }
  }
  return (
    <>
      <div className="se-grid">
        <Field label="Pattern" hint="A regular expression. ^ is the start of the answer." data-field={f('pattern')} error={err('pattern')}>
          <input className="input mono" value={pattern} placeholder="^Hello" autoComplete="off" spellCheck={false} aria-required="true"
            onChange={(e) => set(patch(check, { pattern: e.target.value || undefined }))} />
        </Field>
        <div className="se-try">
          <Field label="Try it on">
            <input className="input" value={sample} autoComplete="off" placeholder="An answer to try the pattern on" onChange={(e) => setSample(e.target.value)} />
          </Field>
          <div className={cx('se-tryr', result?.tone)} role="status">
            {result && <Icon name={result.tone === 'yes' ? 'check' : result.tone === 'no' ? 'x' : 'info'} size={14} />}
            {result && <span>{result.text}</span>}
          </div>
        </div>
      </div>
      <div className="field-hint">Checked in your browser. bobr checks the pattern itself when you review.</div>
    </>
  );
}

// SchemaBody is a schema check's JSON Schema, the one value of a suite written as JSON: a code field that says
// why its text does not parse. It keeps the person's own text while that text holds the check's schema, and
// shows the schema afresh when it changes under it (Load the latest version). Text that is not JSON, or JSON
// that is not an object, leaves the schema as it was and holds the review; empty removes it, and the form
// then asks for one.
function SchemaBody({ check, set, f, err }: BodyProps) {
  const key = specKey(check.schema);
  const [own, setOwn] = useState({ key, text: schemaText(check.schema) });
  let text = own.text;
  if (own.key !== key) {
    text = schemaText(check.schema);
    setOwn({ key, text });
  }
  const read = readSchema(text);
  useFormProblem(!read.ok && read.problem ? { field: f('schema'), message: `${check.name || 'This check'}: ${read.problem}` } : undefined);
  const change = (next: string) => {
    const r = readSchema(next);
    setOwn({ key: r.ok ? specKey(r.schema) : key, text: next });
    if (r.ok) set(patch(check, { schema: r.schema }));
  };
  return (
    <div data-field={f('schema')}>
      <CodeField label="JSON Schema" value={text} onChange={change} rows={8} error={err('schema')}
        hint='The answer must parse as JSON and match this schema, such as {"type": "object", "required": ["answer"]}.' />
    </div>
  );
}

const JUDGE_LINE: Record<JudgeStatus, string> = {
  uncalibrated: 'Its scores show on runs but do not count in a gate yet.',
  advisory: 'Calibrated, below the bar: its scores do not count yet.',
  gate: 'Calibrated: its scores count in the gate.',
};

type JudgeSpecLike = { kind?: string; rubric?: string; model?: string; runner?: string; panel?: string[] };
const judgeSpec = (o: ApiObject) => o.spec as unknown as JudgeSpecLike;
const subjectWords = (s: EvalSubject) => SUBJECTS.find((x) => x.value === s)?.words ?? s;
// Kept at module level, so the picker's options are built once (see ObjectPicker).
const isClassify = (o: ApiObject) => judgeSpec(o).kind === 'classify';
const isPairwise = (o: ApiObject) => judgeSpec(o).kind === 'pairwise';
const judgeHint = (o: ApiObject) => {
  const s = judgeSpec(o);
  const by = s.model ?? s.runner ?? (s.panel?.length ? `a panel of ${s.panel.length}` : undefined);
  return [s.rubric && `rubric ${s.rubric}`, by].filter(Boolean).join(' · ') || undefined;
};

// JudgeBody picks the judge of a judge or pairwise check: a judge of that kind whose rubric scores what the
// suite scores (a rubric with no subject scores calls), as a run refuses any other. While the rubrics are
// not read, or cannot be, the kind alone decides. A stored judge that cannot score the suite still shows,
// with a line that says why, and holds the review back.
function JudgeBody({ check, set, f, err, subject }: BodyProps & { subject: EvalSubject }) {
  const pairwise = check.type === 'pairwise';
  const judges = useObjects('judge');
  const rubrics = useObjects('rubric').data;
  // judgeSubject is what a judge's rubric scores; undefined until the rubrics are read.
  const judgeSubject = useCallback((o: ApiObject): EvalSubject | undefined => {
    if (!rubrics) return undefined;
    const r = rubrics.find((x) => x.name === judgeSpec(o).rubric);
    return (r?.spec as { subject?: EvalSubject } | undefined)?.subject ?? 'call';
  }, [rubrics]);
  const fits = useCallback((o: ApiObject) => (pairwise ? isPairwise(o) : isClassify(o)) && (judgeSubject(o) ?? subject) === subject,
    [pairwise, judgeSubject, subject]);
  const none = judges.data !== undefined && !judges.data.some(fits);
  const name = check.judge;
  const picked = name ? judges.data?.find((o) => o.name === name) : undefined;
  const pickedSubject = picked && judgeSubject(picked);
  // A trace or session suite's run is refused with such a judge (internal/eval/trace_runs.go); a call suite's
  // run is not, but the judge finds no transcript in any case.
  const outcome = subject === 'call' ? 'it would find no transcript to score in any case' : 'every run of this suite would be refused';
  const wrong = picked && pickedSubject && pickedSubject !== subject
    ? `${name} answers the rubric ${judgeSpec(picked).rubric}, which scores ${subjectWords(pickedSubject)}, so it cannot score ${subjectWords(subject)}: ${outcome}. Pick a judge whose rubric scores ${subjectWords(subject)}.`
    : undefined;
  useFormProblem(wrong ? { field: f('judge'), message: wrong } : undefined);
  const cal = useApi<CalibrationAnswer>(name ? `/admin/v1/eval/judges/${encodeURIComponent(name)}/calibration` : null);
  const status = cal.data?.status;
  return (
    <>
      <div className="se-grid">
        <Field label="Judge" data-field={f('judge')} error={err('judge') ?? wrong}>
          <ObjectPicker kind="judge" value={name ?? null} filter={fits} hint={judgeHint}
            placeholder={pairwise ? 'Pick a pairwise judge' : 'Pick a judge'} onChange={(v) => set(patch(check, { judge: v ?? undefined }))} />
        </Field>
        {name && (
          <div className="field se-jstat">
            <span className="se-lbl">Status</span>
            <div className="se-jline">
              {status && <span>{JUDGE_LINE[status]}</span>}
              {cal.error !== undefined && <span className="se-faint">{cal.error instanceof ApiError ? cal.error.message : 'Its status could not be read.'}</span>}
              <a className="se-link" href={entityHref('judge', name)}>Open judge</a>
            </div>
          </div>
        )}
      </div>
      {none && (
        <p className="field-hint">
          {subject === 'call'
            ? (pairwise ? 'No pairwise judges yet.' : 'No judges yet.')
            : `No ${pairwise ? 'pairwise judge' : 'judge'} scores ${subjectWords(subject)} yet: its rubric must score them.`}{' '}
          <a href={href('judges')}>Make one on the Judges page</a>.
        </p>
      )}
      {pairwise && <p className="field-hint">Needs a baseline in the run. Scores 1 when the judge prefers the candidate.</p>}
    </>
  );
}
