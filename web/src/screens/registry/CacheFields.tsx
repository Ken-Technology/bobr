// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The settings form's cache block: bobr's own response cache, and how bobr plans each vendor's prompt cache.
// The server merges the block whole (a level that sets it sets every field of it), so the block is either
// inherited or set here, and Set here starts from the block above, so the person edits what runs.
// SettingsForm mounts it. Every change goes through patch, so a field it does not draw is kept. KeepAnswers,
// how long answers are kept, is the one control for that in this form and in the Cache page's table.
import { createContext, Fragment, type ReactElement, type ReactNode, useContext, useEffect, useId, useState } from 'react';
import type { Settings } from '../../api/types';
import { count } from '../../lib/format';
import { patch, specKey, unlessDefault } from '../../lib/objects';
import { MultiSelect, type Option } from '../../ui/Combobox';
import { NOT_SET, NumberField, Select, Switch, Term } from '../../ui/form';
import { useFormProblem } from '../../ui/formContext';
import { describedBy, type FieldsProps, FromName, SettingLine, notSetWords, usePageForm } from './SettingLine';
import './cache-fields.css';

export type CachePolicy = NonNullable<Settings['cache']>;
type Key = keyof CachePolicy;

// LABEL names the block's fields, in the form's order.
const LABEL: Record<Key, string> = {
  response: 'Response cache', ttl_seconds: 'Keep answers for', scope: 'Shared by', sampling: 'Share sampled answers',
  buckets: 'Answers kept per request', ignore_fields: 'Request fields to ignore', plan: 'Prompt-cache plans',
  hold_ms: 'Wait to warm the cache', predict: 'Record prompt shapes',
};

const SCOPES: { value: 'tenant' | 'project'; label: string }[] = [{ value: 'tenant', label: 'Each tenant apart' }, { value: 'project', label: 'Every tenant' }];
const PLANS: { value: 'auto' | 'off'; label: string }[] = [{ value: 'auto', label: 'Auto' }, { value: 'off', label: 'Off' }];
const NO_OPTIONS: Option[] = [];
// IGNORE is a field name the key may leave out, as the server checks it; at most MAX_IGNORE of them.
const IGNORE = /^[A-Za-z0-9_-]{1,64}$/;
const MAX_IGNORE = 32;
// UNSET_RUNS is what calls run with when no level sets a cache block.
const UNSET_RUNS = 'no response cache, prompt-cache plans on auto';
const PROMPT_CACHE = 'The vendor keeps the start of recent prompts for a few minutes and bills it at a discount when a new call starts the same way.';

const many = (n: number, one: string, more: string) => `${count(n)} ${n === 1 ? one : more}`;
const same = (a: unknown, b: unknown) => specKey(a) === specKey(b);
const copy = (c: CachePolicy): CachePolicy => JSON.parse(JSON.stringify(c)) as CachePolicy;

// cacheText is a block in words, for the line under the Cache settings choice and the operation page's Settings
// card: "response cache on, kept 1 hour, shared by every tenant". The response cache's own fields show only
// while it is on.
export function cacheText(c: CachePolicy | undefined): string {
  const parts = [c?.response ? 'response cache on' : 'no response cache'];
  if (c?.response) {
    if (c.ttl_seconds && c.ttl_seconds > 0) parts.push(`kept ${keepText(c.ttl_seconds)}`);
    if (c.scope === 'project') parts.push('shared by every tenant');
    if (c.sampling) parts.push('sampled answers shared');
    if (c.buckets && c.buckets > 1) parts.push(`${count(c.buckets)} answers per request`);
    if (c.ignore_fields?.length) parts.push(many(c.ignore_fields.length, 'request field ignored', 'request fields ignored'));
  }
  if (c?.plan === 'off') parts.push('prompt-cache plans off');
  if (c?.hold_ms) parts.push(`waits up to ${count(c.hold_ms)} ms to warm the cache`);
  if (c?.predict === false) parts.push('prompt shapes not recorded');
  return parts.join(', ');
}

// problemsOf is each value the server would refuse in a block set here, by field key, all at once.
function problemsOf(c: CachePolicy | undefined): Partial<Record<Key, string>> {
  if (!c) return {};
  const bad = (c.ignore_fields ?? []).find((f) => !IGNORE.test(f));
  return {
    ttl_seconds: c.ttl_seconds !== undefined && c.ttl_seconds < 0 ? 'Keep answers for is 0 seconds or more.' : undefined,
    buckets: c.buckets !== undefined && (c.buckets === 1 || c.buckets < 0 || c.buckets > 20)
      ? 'Answers kept per request is 0, which keeps one, or 2 to 20.' : undefined,
    ignore_fields: bad !== undefined ? `${bad} is not a field name: use 1 to 64 letters, digits, dashes and underscores.` : undefined,
    hold_ms: c.hold_ms !== undefined && (c.hold_ms < 0 || c.hold_ms > 60000) ? 'Wait to warm the cache is 0 to 60,000 ms.' : undefined,
  };
}

// KEEP_CHOICES are the "Keep answers for" choices, in seconds, the same in this form and in the Cache page's
// table; Custom takes any number of minutes, hours or days. What is stored is seconds.
export const KEEP_CHOICES: { seconds: number; label: string }[] = [
  { seconds: 300, label: '5 minutes' },
  { seconds: 3600, label: '1 hour' },
  { seconds: 86400, label: '1 day' },
  { seconds: 604800, label: '7 days' },
  { seconds: 2592000, label: '30 days' },
];
// KEEP_DEFAULT is how long a block that sets no ttl_seconds (or 0) keeps answers; KEEP_MAX is the longest the
// project lets an answer live when its cache_max_ttl_seconds is 0.
export const KEEP_DEFAULT = 604800;
export const KEEP_MAX = 2592000;
const NO_NUMBER = 'Enter how many minutes, hours or days to keep answers for.';

// A unit of Custom, in seconds. Seconds is offered only for a stored value that is no whole minute.
type KeepUnit = 1 | 60 | 3600 | 86400;
const KEEP_UNITS: { value: KeepUnit; label: string }[] = [
  { value: 1, label: 'seconds' }, { value: 60, label: 'minutes' }, { value: 3600, label: 'hours' }, { value: 86400, label: 'days' },
];

// keepText is a length in seconds in words, in its largest whole unit: "5 minutes", "2 hours", "1 day",
// "90 seconds".
export function keepText(s: number): string {
  const units: [number, string][] = [[86400, 'day'], [3600, 'hour'], [60, 'minute'], [1, 'second']];
  const [size, unit] = units.find(([n]) => s > 0 && s % n === 0) ?? [1, 'second'];
  const n = s / size;
  return `${count(n)} ${unit}${n === 1 ? '' : 's'}`;
}

// unitOf is the largest unit that divides s.
const unitOf = (s: number): KeepUnit => ([86400, 3600, 60] as KeepUnit[]).find((u) => s > 0 && s % u === 0) ?? 1;

// keepOptions are the choices for a length now of seconds: the five, then Custom. Where Custom opens elsewhere
// (the table), a length that is none of the five shows as itself among them. With the project's limit known
// (maxTTL, 0 for 30 days), a choice over it says it is cut.
export function keepOptions(seconds: number, maxTTL: number | undefined, elsewhere: boolean): { value: string; label: string }[] {
  const max = maxTTL || KEEP_MAX;
  const list = elsewhere && !KEEP_CHOICES.some((c) => c.seconds === seconds)
    ? [...KEEP_CHOICES, { seconds, label: keepText(seconds) }].sort((a, b) => a.seconds - b.seconds) : KEEP_CHOICES;
  return [
    ...list.map((c) => ({ value: String(c.seconds), label: maxTTL !== undefined && c.seconds > max ? `${c.label} (cut to ${keepText(max)})` : c.label })),
    { value: 'custom', label: elsewhere ? 'Custom…' : 'Custom' },
  ];
}

// KeepCustom opens a KeepAnswers below it on Custom, with the focus on its number: the Cache page's drawer
// sets it when the table's Custom opened it.
export const KeepCustom = createContext(false);

// KeepAnswers is how long answers are kept: the five choices and Custom, a number and a unit of minutes,
// hours or days beside them. value is seconds; nothing or 0 reads as the default, 7 days. While Custom has
// no number it writes nothing and holds the review with field's problem; the number and its unit carry
// data-field={field}. With onCustom (the table, too narrow for a number), Custom calls it instead.
export function KeepAnswers({ id, value, onChange, maxTTL, onCustom, field, error, disabled, className, ...aria }: {
  id?: string;
  value: number | undefined;
  onChange(seconds: number): void;
  maxTTL?: number; // the project's cache_max_ttl_seconds, when known: a longer choice says it is cut
  onCustom?(): void;
  field?: string; // the problem's field while Custom has no number
  error?: string; // that problem, drawn under the field as `${id}-err`, for the number to point at
  disabled?: boolean;
  className?: string;
  'aria-label'?: string;
  'aria-describedby'?: string;
}): ReactElement {
  const uid = useId();
  const own = id ?? uid;
  const seconds = value && value > 0 ? value : KEEP_DEFAULT;
  const start = useContext(KeepCustom) && !onCustom;
  const [custom, setCustom] = useState(() => !onCustom && (start || !KEEP_CHOICES.some((c) => c.seconds === seconds)));
  const [unit, setUnit] = useState<KeepUnit>(() => unitOf(seconds));
  const [num, setNum] = useState<number | null>(() => seconds / unitOf(seconds));
  // A value from outside (Load the latest version) replaces what Custom shows; one it wrote does not.
  const [seen, setSeen] = useState(seconds);
  if (seen !== seconds) {
    setSeen(seconds);
    if (num === null || num * unit !== seconds) {
      setUnit(unitOf(seconds));
      setNum(seconds / unitOf(seconds));
    }
  }
  const ok = (n: number | null): n is number => n !== null && n > 0 && Number.isInteger(n);
  useFormProblem(custom && field && !ok(num) ? { field, message: NO_NUMBER } : undefined);
  useEffect(() => {
    if (start) document.getElementById(`${own}-n`)?.focus();
    // Only the Custom the table asked for takes the focus, once, as it opens.
  }, []);

  const pick = (v: string) => {
    if (v !== 'custom') {
      setCustom(false);
      onChange(Number(v));
    } else if (onCustom) onCustom();
    else {
      setUnit(unitOf(seconds));
      setNum(seconds / unitOf(seconds));
      setCustom(true);
    }
  };
  const write = (n: number | null, u: KeepUnit) => {
    setNum(n);
    setUnit(u);
    if (ok(n)) onChange(n * u);
  };
  return (
    <div className={['cf-keep', className].filter(Boolean).join(' ')}>
      <Select id={own} aria-label={aria['aria-label']} aria-describedby={aria['aria-describedby']} value={custom ? 'custom' : String(seconds)}
        options={keepOptions(seconds, maxTTL, !!onCustom)} disabled={disabled} onChange={pick} />
      {custom && (
        <span className="cf-keep-c" data-field={field}>
          <NumberField id={`${own}-n`} className="cf-keep-n" aria-label="How many" aria-describedby={error ? `${own}-err` : undefined}
            aria-invalid={error ? true : undefined} value={num} integer above={0} disabled={disabled} onChange={(n) => write(n, unit)} />
          <Select className="cf-keep-u" aria-label="Minutes, hours or days" value={String(unit)} disabled={disabled}
            options={KEEP_UNITS.filter((u) => u.value !== 1 || unit === 1).map((u) => ({ value: String(u.value), label: u.label }))}
            onChange={(u) => write(num, Number(u) as KeepUnit)} />
        </span>
      )}
    </div>
  );
}

// CacheFields is the block: Not set or Set here, then, set here, its fields.
export function CacheFields({ value, onChange, level, inherited, disabled, path, errorFor, saved }: FieldsProps): ReactElement {
  const uid = useId();
  const page = usePageForm();
  const own = value ?? {};
  const cache = own.cache ?? undefined;
  const c: CachePolicy = cache ?? {};
  const above = inherited.cache;
  // The stored block: a default it did not hold is not written (unlessDefault).
  const start = saved?.cache ?? undefined;
  const field = (k?: Key) => `${path}.cache${k ? `.${k}` : ''}`;
  const problems = problemsOf(cache);
  const hold = (k: Key) => (problems[k] ? { field: field(k), message: problems[k]! } : undefined);
  useFormProblem(hold('ttl_seconds'));
  useFormProblem(hold('buckets'));
  useFormProblem(hold('ignore_fields'));
  useFormProblem(hold('hold_ms'));

  const write = (next: CachePolicy | undefined) => onChange(patch(own, { cache: next }));
  const put = (changes: Partial<CachePolicy>) => write(patch(c, changes));
  const keep = <K extends Key>(k: K, v: CachePolicy[K], dflt: CachePolicy[K]) => put({ [k]: unlessDefault(start, k, v, dflt) } as Partial<CachePolicy>);

  // Where the block comes from, under the choice: the block above in words and its level, or what calls run with
  // when no level sets one. Set here with nothing above, the choice says it all, so no line repeats it.
  let source: ReactNode = above
    ? <>Inherited: {cacheText(above.value as CachePolicy)}, from <FromName from={above.from} /></>
    : `${NOT_SET}: ${UNSET_RUNS}`;
  if (cache) source = !above ? undefined : same(above.value, cache) ? <>Set here, the same as <FromName from={above.from} /></> : <>Set here, instead of <FromName from={above.from} />'s</>;

  const id = (k: string) => `${uid}-${k}`;
  const err = (k: Key) => errorFor?.(field(k));
  // line is a field of the block under its label, what it is and its error.
  const line = (k: Key, idKey: string, what: ReactNode, control: (describedBy: string | undefined) => ReactElement) => (
    <SettingLine field={field(k)} id={id(idKey)} label={LABEL[k]} what={what} error={err(k)}>
      {control(describedBy(id(idKey), true, false, err(k) && `${id(idKey)}-err`))}
    </SettingLine>
  );
  // num is a number field of the block.
  const num = (k: 'buckets' | 'hold_ms', what: string, o: { max?: number; unit?: string }) => line(k, k, what, (by) => (
    <NumberField id={id(k)} aria-describedby={by} value={c[k] ?? null} integer min={0} max={o.max} unit={o.unit} placeholder="0 (default)"
      disabled={disabled} onChange={(v) => put({ [k]: v ?? undefined })} />
  ));
  const toggle = (k: 'response' | 'sampling' | 'predict', hint: string, on: boolean, dflt: boolean) => (
    <div className="field sf-f" data-field={field(k)}>
      <Switch id={id(k)} checked={on} label={LABEL[k]} hint={hint} disabled={disabled} onChange={(b) => keep(k, b, dflt)} />
    </div>
  );
  // Keep answers for: the choices the Cache table offers, and Custom. Custom's number and unit are no key of
  // the block, so a missing number is a problem of a name of their own, said under the field.
  const customField = `${field()}.ttl_custom`;
  const keepErr = err('ttl_seconds') ?? errorFor?.(customField);
  const keepLine = (
    <SettingLine field={field('ttl_seconds')} id={id('ttl')} label={LABEL.ttl_seconds} error={keepErr}
      what="How long bobr answers a repeated request from a saved answer before it asks the vendor again.">
      <KeepAnswers id={id('ttl')} aria-describedby={describedBy(id('ttl'), true, false, keepErr && `${id('ttl')}-err`)} value={c.ttl_seconds}
        field={customField} error={keepErr} disabled={disabled} onChange={(v) => keep('ttl_seconds', v, KEEP_DEFAULT)} />
    </SettingLine>
  );
  // resp is the response cache's own fields, in order: the fieldset draws them, and each one's problem (its
  // value the server would refuse, or the error drawn under it) keeps the fieldset on while the response cache
  // is off, so a field that holds the save back can always be fixed.
  const resp: { k: Key; error: string | undefined; el: ReactElement }[] = [
    { k: 'ttl_seconds', error: keepErr, el: keepLine },
    { k: 'scope', error: err('scope'), el: line('scope', 'scope', "Each tenant's answers stay apart, or every tenant of the project shares them.", (by) => (
      <Select id={id('scope')} aria-describedby={by} value={c.scope || 'tenant'} options={SCOPES} disabled={disabled}
        onChange={(v) => keep('scope', v, 'tenant')} />
    )) },
    { k: 'sampling', error: err('sampling'), el: toggle('sampling', 'Calls with a temperature above 0 may share one answer.', c.sampling === true, false) },
    { k: 'buckets', error: err('buckets'), el: num('buckets', '0 keeps one. 2 to 20 keeps several and serves them in turn.', { max: 20 }) },
    { k: 'ignore_fields', error: err('ignore_fields'), el: line('ignore_fields', 'ignore', 'Extra top-level fields that do not change the answer, such as a trace id: '
      + 'two requests that differ only in them share one saved answer.', (by) => (
      <MultiSelect id={id('ignore')} aria-describedby={by} aria-invalid={err('ignore_fields') ? true : undefined} value={c.ignore_fields ?? []} options={NO_OPTIONS}
        allowCustom max={MAX_IGNORE} placeholder="Type a field name" emptyText="Type a field name and press Enter." disabled={disabled}
        onChange={(v) => keep('ignore_fields', v, [])} />
    )) },
  ];
  const respOff = c.response !== true && !resp.some((f) => problems[f.k] !== undefined || f.error !== undefined);
  const planWhat = (
    <>
      Let bobr set up {level === 'operation' ? "this operation's calls" : 'these calls'} so the vendor reads as much of each prompt as it can from
      its <Term help={PROMPT_CACHE}>prompt cache</Term>, at a discount.
    </>
  );

  return (
    <>
      <SettingLine field={field()} id={id('where')} label="Cache settings" source={source}>
        <Select<'inherit' | 'set'> id={id('where')} aria-describedby={describedBy(id('where'), false, source !== undefined)} value={cache ? 'set' : 'inherit'}
          disabled={disabled} options={[{ value: 'inherit', label: notSetWords(page, UNSET_RUNS) }, { value: 'set', label: 'Set here' }]}
          onChange={(v) => write(v === 'set' ? copy((above?.value ?? {}) as CachePolicy) : undefined)} />
      </SettingLine>
      {cache && (
        <div className="sf-sub" role="group" aria-label="The cache settings set here">
          {toggle('response', "Answer a repeated request from bobr's own cache. A call needs a tenant and temperature 0, unless the two fields below say otherwise.",
            c.response === true, false)}
          {/* The response cache's own fields: off with it, so they never look in force while it is off, unless one holds the save back (resp). */}
          <fieldset className="cf-resp" disabled={disabled || respOff} aria-describedby={respOff ? id('resp-off') : undefined}>
            {respOff && <div className="sf-note" id={id('resp-off')}>Turn on the response cache to set these.</div>}
            {resp.map((f) => <Fragment key={f.k}>{f.el}</Fragment>)}
          </fieldset>
          {line('plan', 'plan', planWhat, (by) => (
            <Select id={id('plan')} aria-describedby={by} value={c.plan || 'auto'} options={PLANS} disabled={disabled}
              onChange={(v) => keep('plan', v, 'auto')} />
          ))}
          {num('hold_ms', "The longest a call waits for the first call of its prompt to fill the vendor's cache. 0 means no wait.", { max: 60000, unit: 'ms' })}
          {toggle('predict', 'Keep the shape of each prompt, never its text, to predict cache hits.', c.predict !== false, true)}
        </div>
      )}
    </>
  );
}
