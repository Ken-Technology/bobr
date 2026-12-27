// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// RouteEntryFields are a route entry's stream waits, retry time and call options, drawn under the entry's More
// in the route editor. entryFieldProblems is the route check's part for them, in the server's rules
// (ModelSpec.validate and RouteVendor.validate in internal/core/registry.go, checkTimeouts in
// internal/store/vendors.go), so a saved entry does at call time what its fields say.
import { type ReactElement, useId } from 'react';
import type { ApiObject, ModelSpec, RouteVendor, ThinkingLevel } from '../../api/types';
import { count } from '../../lib/format';
import { patch } from '../../lib/objects';
import { NOT_SET, NumberField, Select, Switch } from '../../ui/form';
import type { Problem } from '../../ui/formContext';
import { Field } from '../../ui/kit';
import { ObjectPicker } from '../../ui/pickers';
import { ThinkingSelect } from '../../ui/ThinkingSelect';

const MAX_WAIT_S = 3600; // MaxTimeoutMS in internal/core/registry.go
const MAX_RETRY_S = 240; // MaxRetryMS: four minutes, under a proxy's 300-second timeout
const MIN_RETRY_LEFT_MS = 5000; // MinRetryLeftMS: no retry starts with 5 s or less of the retry time left
const MAX_ENTRY_MAX_TOKENS = 1_000_000; // MaxEntryMaxTokens
const VIA_CHAT = ['chat', 'evaluation', 'ocr']; // viaChatTypes in internal/store/adapter_types.go

// ENTRY_FIELD_KEYS are the keys these fields draw.
export const ENTRY_FIELD_KEYS = [
  'first_token_ms', 'first_answer_ms', 'idle_ms', 'retry_ms', 'max_tokens', 'max_input_tokens', 'reasoning', 'no_temperature', 'speed',
  'rate_limit', 'via',
] as const satisfies readonly (keyof RouteVendor)[];
// setsEntryFields says the entry sets one of them: the route editor opens its More for it.
export const setsEntryFields = (v: RouteVendor) => ENTRY_FIELD_KEYS.some((k) => v[k] !== undefined);

type Wait = 'timeout_ms' | 'first_token_ms' | 'first_answer_ms' | 'idle_ms';
const WAIT_WORDS: Record<Wait, string> = {
  timeout_ms: 'timeout per attempt', first_token_ms: 'first token wait', first_answer_ms: 'first answer wait', idle_ms: 'idle wait',
};
// WAIT_ORDER are the pairs of an entry's waits a write keeps in order when both are set (waitOrder in
// internal/store/vendors.go): otherwise the upper one ends the wait first and the lower never does.
const WAIT_ORDER: { below: Wait; above: Wait; why: string }[] = [
  { below: 'first_token_ms', above: 'timeout_ms', why: 'both bound the same wait' },
  { below: 'first_answer_ms', above: 'timeout_ms', why: 'both bound the same wait' },
  { below: 'first_token_ms', above: 'first_answer_ms', why: 'the first answer wait would end the wait first' },
];

const laneOf = (v: RouteVendor) => v.lane || 'sync';
const retries = (v: RouteVendor) => Object.values(v.on ?? {}).includes('retry');
// boundKey is an entry with the values of its retry time or of one wait pair, matched as checkTimeouts matches
// a write's entries to the stored ones: by vendor, vendor model, lane, service tier and speed.
const boundKey = (what: string, v: RouteVendor, ...ms: number[]) =>
  JSON.stringify([what, v.vendor, v.vendor_model, laneOf(v), v.service_tier ?? '', v.speed ?? '', ...ms]);
// keptBounds are the stored model's retry times and wait pairs. A write that carries one unchanged goes through
// even out of bounds, so a model stored that way still takes other changes.
function keptBounds(stored?: ModelSpec): Set<string> {
  const out = new Set<string>();
  for (const tier of stored?.route ?? []) {
    for (const v of tier.vendors ?? []) {
      out.add(boundKey('retry', v, v.retry_ms ?? 0));
      WAIT_ORDER.forEach((w, i) => out.add(boundKey(`wait${i}`, v, v[w.below] ?? 0, v[w.above] ?? 0)));
    }
  }
  return out;
}

// EntryCheck is where an entry sits: at is its path (route.0.vendors.1), label its words (Tier 0, vendor 2),
// types the model's types, pooled whether its tier is a pool, stored the model as saved.
export interface EntryCheck { at: string; label: string; types?: string[]; pooled?: boolean; stored?: ModelSpec }

// entryFieldProblems are the problems of an entry's eleven fields, each on its field, in plain words.
export function entryFieldProblems(v: RouteVendor, o: EntryCheck): Problem[] {
  const out: Problem[] = [];
  const add = (key: keyof RouteVendor, message: string) => out.push({ field: `${o.at}.${key}`, message: `${o.label}: ${message}` });
  const known = !!o.types?.length;
  const chat = !known || o.types!.includes('chat');
  const sized = chat || o.types!.includes('evaluation');
  // The model's types (ModelSpec.validate): request caps shape a chat request only.
  if (!chat) {
    if (v.max_tokens) add('max_tokens', "max output tokens applies to chat calls only, and this model's types include no chat. Clear it.");
    if (v.reasoning) add('reasoning', "the thinking level applies to chat calls only, and this model's types include no chat. Clear it.");
    if (v.speed) add('speed', "fast mode applies to chat calls only, and this model's types include no chat. Turn it off.");
  }
  if (!sized) {
    if (v.max_input_tokens !== undefined) {
      add('max_input_tokens', "max input tokens applies to chat and evaluation calls only, and this model's types include neither. Clear it.");
    }
    if (v.rate_limit) add('rate_limit', "the rate limit applies to chat and evaluation calls only, and this model's types include neither. Clear it.");
  }
  // The waits (RouteVendor.validate, checkTimeouts): 0 to an hour always, in order unless the stored entry has the same pair.
  const kept = keptBounds(o.stored);
  for (const key of ['first_token_ms', 'first_answer_ms', 'idle_ms'] as const) {
    const ms = v[key] ?? 0;
    if (ms < 0) add(key, `the ${WAIT_WORDS[key]} is 0 or more, or empty.`);
    else if (ms > MAX_WAIT_S * 1000) add(key, `the ${WAIT_WORDS[key]} is at most ${count(MAX_WAIT_S)} seconds.`);
  }
  WAIT_ORDER.forEach((w, i) => {
    const lo = v[w.below] ?? 0;
    const hi = v[w.above] ?? 0;
    if (lo > 0 && hi > 0 && lo >= hi && !kept.has(boundKey(`wait${i}`, v, lo, hi))) {
      add(w.below, `the ${WAIT_WORDS[w.below]} must be shorter than the ${WAIT_WORDS[w.above]}: ${w.why}.`);
    }
  });
  // The retry time: 0 or more and a rule that retries always (RouteVendor.validate), the bounds unless stored as it is.
  const retry = v.retry_ms ?? 0;
  if (retry < 0) add('retry_ms', 'the retry time is 0 or more, or empty.');
  else if (retry > 0 && !retries(v)) {
    add('retry_ms', 'the retry time needs a failure rule that says Retry the same vendor: it bounds those retries.');
  } else if (!kept.has(boundKey('retry', v, retry))) {
    if (retry > 0 && retry <= MIN_RETRY_LEFT_MS) {
      add('retry_ms', 'the retry time is more than 5 seconds, or empty: no retry starts with 5 seconds or less of it left.');
    } else if (retry > MAX_RETRY_S * 1000) {
      add('retry_ms', `the retry time is at most ${MAX_RETRY_S} seconds, under a proxy's 300-second timeout.`);
    }
  }
  // The call options (RouteVendor.validate, ModelSpec.validate).
  const maxTokens = v.max_tokens ?? 0;
  if (maxTokens < 0 || maxTokens > MAX_ENTRY_MAX_TOKENS) add('max_tokens', `max output tokens is from 0 (no bound) to ${count(MAX_ENTRY_MAX_TOKENS)}.`);
  if (v.max_input_tokens !== undefined) {
    if (v.max_input_tokens < 1) add('max_input_tokens', 'max input tokens is at least 1, or empty for no limit.');
    else if (laneOf(v) === 'batch') {
      add('max_input_tokens', "max input tokens applies to live calls only: a Batch entry's batch lines are never checked against it. Clear it, or pick another lane.");
    }
  }
  if (v.rate_limit && laneOf(v) === 'batch') {
    add('rate_limit', "the rate limit applies to live calls only: a Batch entry's batch lines are never counted. Clear it, or pick another lane.");
  } else if (v.rate_limit && o.pooled) {
    add('rate_limit', 'a rate limit does not work on a pool tier: the pool has its own queue and slot accounting. Clear it, or turn the pool off.');
  }
  if (v.speed && laneOf(v) !== 'sync') add('speed', 'fast mode serves live calls only, so it needs the Live lane.');
  else if (v.speed && !v.price) add('speed', "fast mode needs this entry's own price, the vendor's fast-mode rate. Set one, or turn fast mode off.");
  return out;
}

type Temperature = 'caps' | 'never' | 'always';
const TEMPERATURE: { value: Temperature; label: string }[] = [
  { value: 'caps', label: 'As the capabilities say' },
  { value: 'never', label: 'Never send it' },
  { value: 'always', label: 'Always send it' },
];
const temperatureOf = (v: RouteVendor): Temperature => (v.no_temperature === undefined ? 'caps' : v.no_temperature ? 'never' : 'always');
const NO_TEMPERATURE: Record<Temperature, boolean | undefined> = { caps: undefined, never: true, always: false };
// atEntry keeps the rate limits that count tries at an entry: an entry can name no other.
const atEntry = (o: ApiObject) => (o.spec as { at?: string }).at === 'entry';

export interface RouteEntryFieldsProps {
  entry: RouteVendor;
  set(next: RouteVendor): void;
  at: string; // the entry's path, route.0.vendors.1
  types?: string[]; // the model's types; undefined draws every field
  pooled?: boolean; // the entry's tier is a pool
  model?: string; // the model's name, for the thinking level
  hints?: boolean; // explain each field (the route's first entry); why a field is off shows on every entry
  disabled?: boolean;
  errorFor?(field: string): string | undefined;
}

// RouteEntryFields draws a field only where the model's types can use it, and a stored value always, so it can
// be cleared. A field the lane or the tier cannot use is off, with why as its hint, unless it holds a value.
// Empty, Not set and a switch turned off remove the key.
export function RouteEntryFields({ entry: v, set, at, types, pooled, model, hints, disabled, errorFor }: RouteEntryFieldsProps): ReactElement {
  const id = useId();
  const err = (key: keyof RouteVendor) => errorFor?.(`${at}.${key}`);
  const hint = (text: string) => (hints ? text : undefined);
  const known = !!types?.length;
  const has = (t: string) => !known || types!.includes(t);
  const chat = has('chat');
  const sized = chat || has('evaluation');
  const bridged = !known || (types!.some((t) => t === 'evaluation' || t === 'ocr') && types!.every((t) => VIA_CHAT.includes(t)));
  const shows = (key: keyof RouteVendor, applies: boolean) => applies || v[key] !== undefined;
  const batch = laneOf(v) === 'batch';
  const inputOff = batch ? "Live calls only: a Batch entry's batch lines are never checked against it." : undefined;
  const rateOff = batch
    ? "Live calls only: a Batch entry's batch lines are never counted."
    : pooled ? 'Not on a pool tier: a pool has its own queue and slot accounting.' : undefined;
  const fastOff = laneOf(v) !== 'sync' ? 'Live lane only: fast mode serves live calls.' : undefined;
  const seconds = (key: 'first_token_ms' | 'first_answer_ms' | 'idle_ms' | 'retry_ms', label: string, max: number, text?: string, off = false) => (
    <Field label={label} hint={text} data-field={`${at}.${key}`} error={err(key)}>
      <NumberField value={v[key] === undefined ? null : v[key]! / 1000} min={0} max={max} step={0.1} unit="seconds" disabled={disabled || off}
        onChange={(s) => set(patch(v, { [key]: s === null ? undefined : Math.round(s * 1000) }))} />
    </Field>
  );
  // toggle is a switch over a key that holds one value when on; off removes the key.
  const toggle = (key: 'speed' | 'via', label: string, write: (on: boolean) => Partial<RouteVendor>, text: string | undefined, off: boolean) => {
    const e = err(key);
    return (
      <div data-field={`${at}.${key}`}>
        <Switch label={label} hint={text} checked={v[key] !== undefined} disabled={disabled || (off && v[key] === undefined)}
          aria-invalid={e ? true : undefined} aria-describedby={e ? `${id}-${key}-e` : undefined} onChange={(x) => set(patch(v, write(x)))} />
        {e && <div className="field-err" id={`${id}-${key}-e`}>{e}</div>}
      </div>
    );
  };
  const waits = chat || v.first_token_ms !== undefined || v.first_answer_ms !== undefined || v.idle_ms !== undefined;
  const options = {
    max_tokens: shows('max_tokens', chat), max_input_tokens: shows('max_input_tokens', sized), reasoning: shows('reasoning', chat),
    no_temperature: shows('no_temperature', chat), rate_limit: shows('rate_limit', sized), speed: shows('speed', chat), via: shows('via', bridged),
  };

  return (
    <>
      {waits && (
        <div className="re-group" role="group" aria-labelledby={`${id}-w`}>
          <span className="re-label" id={`${id}-w`}>Waits for a stream</span>
          <div className="re-grid re-three">
            {seconds('first_token_ms', 'First token wait', MAX_WAIT_S, hint('The most an attempt waits for its first output, reasoning included. Empty means no bound of its own.'))}
            {seconds('first_answer_ms', 'First answer wait', MAX_WAIT_S, hint("The most an attempt waits for its first text or tool call, where the caller's stream begins. Reasoning does not end it."))}
            {seconds('idle_ms', 'Idle wait', MAX_WAIT_S, hint("The longest gap between two chunks once output has started. Empty means the server's idle timeout."))}
          </div>
          {hints && <div className="field-hint">Streamed calls only: a call that is not streamed ignores them.</div>}
        </div>
      )}
      <div className="re-grid">
        {seconds('retry_ms', 'Retry time', MAX_RETRY_S,
          retries(v)
            ? hint('How long retries may go on in one call, from the first try: more than 5 s, up to 240 s. Empty means two retries, each waiting at most 10 seconds.')
            : 'Needs a failure rule that says Retry the same vendor.',
          !retries(v) && v.retry_ms === undefined)}
      </div>
      {Object.values(options).some(Boolean) && (
        <div className="re-group" role="group" aria-labelledby={`${id}-c`}>
          <span className="re-label" id={`${id}-c`}>Call options</span>
          <div className="re-grid">
            {options.max_tokens && (
              <Field label="Max output tokens" data-field={`${at}.max_tokens`} error={err('max_tokens')}
                hint={hint('The most output tokens a call asks for here: a call that asks for more is lowered to this. Empty means no bound.')}>
                <NumberField value={v.max_tokens ?? null} integer min={0} max={MAX_ENTRY_MAX_TOKENS} unit="tokens" placeholder={NOT_SET} disabled={disabled}
                  onChange={(n) => set(patch(v, { max_tokens: n ?? undefined }))} />
              </Field>
            )}
            {options.max_input_tokens && (
              <Field label="Max input tokens" data-field={`${at}.max_input_tokens`} error={err('max_input_tokens')}
                hint={inputOff ?? hint("The most input this vendor takes, as bobr estimates it: a longer call skips this entry. Set it about a quarter below the vendor's limit. Empty means no limit.")}>
                <NumberField value={v.max_input_tokens ?? null} integer min={1} unit="tokens" placeholder={NOT_SET}
                  disabled={disabled || (!!inputOff && v.max_input_tokens === undefined)} onChange={(n) => set(patch(v, { max_input_tokens: n ?? undefined }))} />
              </Field>
            )}
            {options.reasoning && (
              <Field label="Thinking level" data-field={`${at}.reasoning`} error={err('reasoning')}
                hint={hint("The level a call runs with here, in place of its own. Not set keeps the call's.")}>
                <ThinkingSelect model={model} value={v.reasoning} disabled={disabled}
                  onChange={(l) => set(patch(v, { reasoning: l as ThinkingLevel | undefined }))} />
              </Field>
            )}
            {options.no_temperature && (
              <Field label="Temperature" data-field={`${at}.no_temperature`} hint={hint('Whether a call here sends its temperature. Most reasoning models take none.')}>
                <Select<Temperature> value={temperatureOf(v)} options={TEMPERATURE} disabled={disabled}
                  onChange={(t) => set(patch(v, { no_temperature: NO_TEMPERATURE[t] }))} />
              </Field>
            )}
            {options.rate_limit && (
              <Field label="Rate limit" data-field={`${at}.rate_limit`} error={err('rate_limit')}
                hint={rateOff ?? hint('Counts each try at this entry: when its bucket is full, the next entry takes the call. Only rate limits that count tries at an entry are offered.')}>
                <ObjectPicker kind="rate_limit" value={v.rate_limit ?? null} clearable filter={atEntry} placeholder={NOT_SET}
                  noneText="No rate limit counts tries at an entry yet." disabled={disabled || (!!rateOff && !v.rate_limit)}
                  onChange={(name) => set(patch(v, { rate_limit: name ?? undefined }))} />
              </Field>
            )}
          </div>
          {options.speed && toggle('speed', 'Fast mode', (x) => ({ speed: x ? 'fast' : undefined }),
            fastOff ?? (v.speed ? "Calls here run in the vendor's fast mode and bill this entry's own price."
              : hint("The vendor's faster mode, at a higher rate. The entry needs its own price, the vendor's fast-mode rate.")),
            !!fastOff)}
          {options.via && toggle('via', 'Serve through chat', (x) => ({ via: x ? 'chat' : undefined }),
            hint("This chat model serves the model's evaluation or OCR calls through bobr's bridge. The vendor must serve chat, and the capabilities need JSON schema."),
            false)}
        </div>
      )}
    </>
  );
}
