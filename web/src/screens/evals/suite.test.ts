// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { SuiteSpec } from './evals';
import {
  CHECK_TYPES, checkName, checkSummary, newCheck, readSchema, type Scorer, type ScorerType, schemaText, suiteLine, suiteProblem, suiteProblems,
} from './suite';

const GREETS: Scorer = { name: 'greets', type: 'regex', pattern: '^Hello' };
const LENGTH: Scorer = { name: 'length', type: 'length', max: 600 };
const HELPFUL: Scorer = { name: 'helpful', type: 'judge', judge: 'helpful' };
const call = (over: Partial<SuiteSpec> = {}): SuiteSpec => ({ operation: 'support.reply', dataset: 'support-gold', scorers: [GREETS], ...over });
const trace = (scorers: Scorer[]): SuiteSpec => ({ subject: 'trace', scorers });
const message = (spec: SuiteSpec) => {
  const p = suiteProblem(spec);
  return typeof p === 'string' ? p : p?.message;
};
const field = (spec: SuiteSpec) => {
  const p = suiteProblem(spec);
  return typeof p === 'string' ? undefined : p?.field;
};

describe('suiteProblem', () => {
  it('finds nothing wrong with a valid suite', () => {
    expect(suiteProblem(call({ scorers: [GREETS, LENGTH, HELPFUL] }))).toBeUndefined();
    expect(suiteProblem(trace([{ name: 'tools', type: 'trace_tools', tools: ['lookup_order'] }]))).toBeUndefined();
  });

  it('says each problem in words, with the field it is about', () => {
    expect(message(call({ operation: undefined }))).toBe('Pick the operation this suite tests.');
    expect(field(call({ operation: undefined }))).toBe('operation');
    expect(message(call({ dataset: undefined }))).toBe('Pick a dataset.');
    expect(field(call({ dataset: undefined }))).toBe('dataset');
    expect(message(call({ scorers: [] }))).toBe('Add at least one check.');
    expect(field(call({ scorers: [] }))).toBe('scorers');
    expect(message(call({ scorers: [GREETS, { ...LENGTH, name: 'greets' }] }))).toBe('Two checks are named greets.');
    expect(field(call({ scorers: [GREETS, { ...LENGTH, name: 'greets' }] }))).toBe('scorers.1.name');
    expect(message(call({ scorers: [{ ...GREETS, name: 'Greets!' }] }))).toBe('Greets!: use lowercase letters, digits, dots and dashes.');
    expect(message(call({ scorers: [{ name: 'greets', type: 'regex' }] }))).toBe('greets: write a pattern.');
    expect(field(call({ scorers: [{ name: 'greets', type: 'regex' }] }))).toBe('scorers.0.pattern');
    expect(message(call({ scorers: [{ name: 'helpful', type: 'judge' }] }))).toBe('helpful: pick a judge.');
    expect(message(call({ scorers: [{ name: 'prefer', type: 'pairwise' }] }))).toBe('prefer: pick a judge.');
    expect(message(trace([{ name: 'tools', type: 'trace_tools', tools: [] }]))).toBe('tools: add at least one tool.');
    expect(message(call({ scorers: [{ name: 'length', type: 'length', min: 700, max: 600 }] }))).toBe('length: the shortest is longer than the longest.');
    expect(field(call({ scorers: [{ name: 'length', type: 'length', min: 700, max: 600 }] }))).toBe('scorers.0.min');
    expect(message(trace([{ name: 'limits', type: 'trace_limits' }]))).toBe('limits: set at least one limit.');
    expect(field(trace([{ name: 'limits', type: 'trace_limits' }]))).toBe('scorers.0.limits');
    expect(message(trace([{ name: 'limits', type: 'trace_limits', limits: {} }]))).toBe('limits: set at least one limit.');
  });

  it('needs no operation or dataset on a trace suite', () => {
    expect(suiteProblem({ subject: 'session', scorers: [GREETS] })).toBeUndefined();
  });

  it('checks the first problem first', () => {
    expect(message({ scorers: [] })).toBe('Pick the operation this suite tests.');
    expect(message(call({ scorers: [{ name: 'a', type: 'regex' }, { name: 'a', type: 'judge' }] }))).toBe('a: write a pattern.');
  });

  it('lists every problem at once, one for each check, in the form\'s order', () => {
    expect(suiteProblems({ scorers: [] })).toEqual([
      { field: 'operation', message: 'Pick the operation this suite tests.' },
      { field: 'dataset', message: 'Pick a dataset.' },
      { field: 'scorers', message: 'Add at least one check.' },
    ]);
    expect(suiteProblems(call({ scorers: [{ name: 'a', type: 'regex' }, GREETS, { name: 'a', type: 'judge', weight: 0 }] }))).toEqual([
      { field: 'scorers.0.pattern', message: 'a: write a pattern.' },
      { field: 'scorers.2.name', message: 'Two checks are named a.' },
    ]);
    expect(suiteProblems(call({ scorers: [GREETS, LENGTH, HELPFUL] }))).toEqual([]);
  });

  it('refuses a trace check on a calls suite, and numbers below their floor', () => {
    expect(message(call({ scorers: [{ name: 'tools', type: 'trace_tools', tools: ['x'] }] }))).toBe('tools: needs a suite that scores agent traces or sessions.');
    expect(message(call({ scorers: [{ ...GREETS, weight: -1 }] }))).toBe('greets: a weight is more than 0. Empty counts as 1.');
    // bobr reads a weight of 0 as 1, so 0 is refused rather than saved as something else.
    expect(message(call({ scorers: [{ ...GREETS, weight: 0 }] }))).toBe('greets: a weight is more than 0. Empty counts as 1.');
    expect(field(call({ scorers: [{ ...GREETS, weight: 0 }] }))).toBe('scorers.0.weight');
    expect(suiteProblem(call({ scorers: [{ ...GREETS, weight: 0.5 }] }))).toBeUndefined();
    expect(message(call({ scorers: [{ name: 'length', type: 'length', min: -1 }] }))).toBe('length: a length is 0 or more.');
    expect(message(trace([{ name: 'loops', type: 'trace_loops', limits: { max_in_a_row: 0 } }]))).toBe('loops: a limit is 1 or more.');
    expect(field(trace([{ name: 'loops', type: 'trace_loops', limits: { max_in_a_row: 0 } }]))).toBe('scorers.0.limits.max_in_a_row');
    expect(message(trace([{ name: 'limits', type: 'trace_limits', limits: { max_errors: -2 } }]))).toBe('limits: a limit is 0 or more.');
    expect(field(trace([{ name: 'limits', type: 'trace_limits', limits: { max_errors: -2 } }]))).toBe('scorers.0.limits.max_errors');
  });

  it('checks the passing, gate and live fields in the form\'s order, with their fields', () => {
    const at = (over: Partial<SuiteSpec>) => [message(call(over)), field(call(over))];
    expect(at({ item_pass: 1.5 })).toEqual(['A case passes at a score above 0 and at most 1. Empty counts as 0.5.', 'item_pass']);
    // bobr reads a 0 here as the default, so the form takes only more than 0, and empty for the default.
    expect(at({ item_pass: 0 })).toEqual(['A case passes at a score above 0 and at most 1. Empty counts as 0.5.', 'item_pass']);
    expect(at({ repeats: 0 })).toEqual(['Run each case 1 to 10 times.', 'repeats']);
    expect(at({ repeats: 11 })).toEqual(['Run each case 1 to 10 times.', 'repeats']);
    expect(at({ cap_usd: 0 })).toEqual(["A spend cap is more than $0 and at most $1,000,000. Empty uses the project's cap.", 'cap_usd']);
    expect(at({ cap_usd: 1_000_001 })).toEqual(["A spend cap is more than $0 and at most $1,000,000. Empty uses the project's cap.", 'cap_usd']);
    expect(at({ gate: { max_drop: 2 } })).toEqual(['The largest drop is from 0 to 1.', 'gate.max_drop']);
    expect(at({ gate: { min: -0.1 } })).toEqual(['The lowest score is from 0 to 1.', 'gate.min']);
    expect(at({ gate: { min_n: 0 } })).toEqual(['The fewest scored cases is 1 or more. Empty counts as 20.', 'gate.min_n']);
    expect(at({ gate: { max_errors: 1.2 } })).toEqual(['Failed calls are from 0% to 100%.', 'gate.max_errors']);
    expect(at({ gate: { max_grader_errors: 1.2 } })).toEqual(['Checks that could not score are from 0% to 100%.', 'gate.max_grader_errors']);
    expect(at({ gate: { max_cost_usd: 0 } })).toEqual(['The cost per case is more than $0. Empty is no limit.', 'gate.max_cost_usd']);
    expect(at({ gate: { max_latency_ms: 0 } })).toEqual(['The latency is more than 0 ms. Empty is no limit.', 'gate.max_latency_ms']);
    expect(at({ online: { share: 0, every: '1h' } })).toEqual(['Score more than 0% and at most 100% of live calls.', 'online.share']);
    expect(at({ online: { share: 1.5, every: '1h' } })).toEqual(['Score more than 0% and at most 100% of live calls.', 'online.share']);
    expect(at({ online: { every: '1h' } as NonNullable<SuiteSpec['online']> })).toEqual(['Score more than 0% and at most 100% of live calls.', 'online.share']);
    expect(at({ online: { share: 0.05, every: '1h', label_per_day: -1 } })).toEqual(['Send 0 or more calls a day to label.', 'online.label_per_day']);
    // gate.sample: 0 means every case, so the form takes 1 or more, and empty for every case.
    const sample = 'Only some cases takes a whole number of cases, at least 1. Empty counts every case.';
    expect(at({ gate: { sample: 0 } })).toEqual([sample, 'gate.sample']);
    expect(at({ gate: { sample: 2.5 } })).toEqual([sample, 'gate.sample']);
    // gate.seed: any whole number the browser holds exactly, negative too.
    const seed = 'The seed is a whole number from -9,007,199,254,740,991 to 9,007,199,254,740,991.';
    expect(at({ gate: { seed: 1e20 } })).toEqual([seed, 'gate.seed']);
    expect(at({ gate: { seed: 1.5 } })).toEqual([seed, 'gate.seed']);
    expect(at({ promotes: ['support/reply-system', 'support/reply-system'] })).toEqual(['Name each prompt it guards once, with no empty name.', 'promotes']);
    expect(at({ promotes: [''] })).toEqual(['Name each prompt it guards once, with no empty name.', 'promotes']);
    // floor: 0 means none, so the form takes more than 0, and empty for none.
    const floor = 'The quality floor is a score above 0 and at most 1. Empty sets none.';
    expect(at({ floor: 0 })).toEqual([floor, 'floor']);
    expect(at({ floor: 1.5 })).toEqual([floor, 'floor']);
    // The guard section sits between the gate and live scoring.
    expect(suiteProblems(call({ gate: { seed: 0.5 }, floor: 2, online: { share: 0, every: '1h' } })).map((p) => p.field))
      .toEqual(['gate.seed', 'floor', 'online.share']);
    // The first in the form's order wins, and a check comes before them all.
    expect(at({ item_pass: 2, gate: { max_drop: 2 } })[1]).toBe('item_pass');
    expect(message(call({ item_pass: 2, scorers: [{ name: 'greets', type: 'regex' }] }))).toBe('greets: write a pattern.');
    expect(suiteProblem(call({
      item_pass: 1, repeats: 10, cap_usd: 0.01,
      gate: { sample: 1, seed: -Number.MAX_SAFE_INTEGER, max_drop: 0, min: 0, min_n: 1, max_errors: 1, max_grader_errors: 0, max_cost_usd: 0.001, max_latency_ms: 1 },
      default: false, promotes: ['support/reply-system', 'support/tone'], floor: 1, online: { share: 1, every: '1m', label_per_day: 0 },
    }))).toBeUndefined();
  });

  it('refuses a filter over 2,048 bytes', () => {
    expect(message({ subject: 'trace', where: 'é'.repeat(1025), scorers: [GREETS] })).toBe('Shorten the filter: it holds at most 2,048 bytes, and this is 2,050.');
    expect(suiteProblem({ subject: 'trace', where: 'a'.repeat(2048), scorers: [GREETS] })).toBeUndefined();
  });
});

describe('a new check', () => {
  it('is named after its type, skipping taken names', () => {
    expect(checkName('regex', [])).toBe('pattern');
    expect(checkName('regex', [{ name: 'pattern' }])).toBe('pattern-2');
    expect(checkName('regex', [{ name: 'pattern' }, { name: 'pattern-2' }, { name: 'pattern-3' }])).toBe('pattern-4');
    expect(checkName('json_valid', [{ name: 'pattern' }])).toBe('valid-json');
  });

  it('holds its name and type, and a schema check an object schema', () => {
    expect(newCheck('regex', [])).toEqual({ name: 'pattern', type: 'regex' });
    expect(newCheck('json_schema', [])).toEqual({ name: 'schema', type: 'json_schema', schema: { type: 'object' } });
  });

  it('has a slug for each of the 13 types', () => {
    const slugs = Object.values(CHECK_TYPES).map((t) => t.slug);
    expect(slugs).toEqual(['pattern', 'equals', 'contains', 'length', 'valid-json', 'schema', 'fields', 'in-range', 'judged', 'preferred', 'tools', 'no-loops', 'limits']);
    expect((Object.keys(CHECK_TYPES) as ScorerType[]).filter((t) => CHECK_TYPES[t].trace)).toEqual(['trace_tools', 'trace_loops', 'trace_limits']);
  });
});

describe('a check in words', () => {
  it('says what each type passes on', () => {
    expect(checkSummary({ name: 'a', type: 'exact' })).toBe("equals the case's expected answer");
    expect(checkSummary({ name: 'a', type: 'contains', value: 'order' })).toBe('contains "order"');
    expect(checkSummary({ name: 'a', type: 'length', min: 40, max: 1200 })).toBe('is between 40 and 1,200 characters');
    expect(checkSummary({ name: 'a', type: 'numeric', min: 1 })).toBe('is a number at least 1');
    expect(checkSummary({ name: 'a', type: 'json_schema', schema: { type: 'object', properties: { category: {}, priority: {} } } }))
      .toBe('matches a schema with the fields category, priority');
    expect(checkSummary({ name: 'a', type: 'trace_tools', tools: ['lookup_order', 'refund'], match: 'in_order' })).toBe('these in order: lookup_order, refund');
    expect(checkSummary({ name: 'a', type: 'trace_loops' })).toBe('no step runs more than 9 times under one parent or 4 times in a row');
    expect(checkSummary({ name: 'a', type: 'trace_loops', limits: { max_in_parent: 1, max_in_a_row: 1 } }))
      .toBe('no step runs more than 1 time under one parent or 1 time in a row');
  });
});

describe('suiteLine', () => {
  it('says a suite in one line', () => {
    expect(suiteLine(call({ scorers: [GREETS, LENGTH, HELPFUL, GREETS] }))).toBe('support.reply · support-gold · 4 checks');
    expect(suiteLine(trace([GREETS]))).toBe('Agent traces · 1 check');
  });
});

describe('a schema check in words', () => {
  it('says what it checks and the fields of its schema, with no table of them', () => {
    expect(CHECK_TYPES.json_schema.desc).toBe('The JSON answer matches a JSON Schema you write.');
    expect(checkSummary({ name: 'shape', type: 'json_schema', schema: { type: 'object' } })).toBe('matches a schema');
    expect(checkSummary({ name: 'shape', type: 'json_schema', schema: { type: 'object', properties: { answer: { type: 'string' } } }, required: true }))
      .toBe('matches a schema with the fields answer, required');
  });
});

describe('a JSON Schema in text', () => {
  it('reads empty as no schema, a JSON object as the schema, and refuses any other text', () => {
    expect(readSchema('')).toEqual({ ok: true });
    expect(readSchema('  \n')).toEqual({ ok: true });
    expect(readSchema('{"type": "object"}')).toEqual({ ok: true, schema: { type: 'object' } });
    // Text that is not JSON has no problem of its own: the code field says why.
    expect(readSchema('{"type": ')).toEqual({ ok: false });
    const notObject = 'A JSON Schema is a JSON object, such as {"type": "object"}.';
    expect(readSchema('[1]')).toEqual({ ok: false, problem: notObject });
    expect(readSchema('null')).toEqual({ ok: false, problem: notObject });
    expect(readSchema('"object"')).toEqual({ ok: false, problem: notObject });
  });

  it('writes a schema as indented JSON, and none as empty', () => {
    expect(schemaText(undefined)).toBe('');
    expect(schemaText(null)).toBe('');
    expect(schemaText({ type: 'object', required: ['answer'] })).toBe('{\n  "type": "object",\n  "required": [\n    "answer"\n  ]\n}');
  });

  it('asks a schema check for its schema', () => {
    expect(suiteProblem(call({ scorers: [{ name: 'shape', type: 'json_schema' }] }))).toEqual({ field: 'scorers.0.schema', message: 'shape: write a JSON Schema.' });
    expect(suiteProblem(call({ scorers: [{ name: 'shape', type: 'json_schema', schema: {} }] }))).toBeUndefined();
  });
});
