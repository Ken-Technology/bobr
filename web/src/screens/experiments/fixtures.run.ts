// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented answers for `pnpm demo`: POST /admin/v1/experiments/{name}/start for the drafts of the page fixtures, as
// the server answers it (startExperiment in internal/api/ab_experiments.go). It refuses what the server refuses, in
// the same order and words. A dry run says what it would write; a start writes the operation's weights through the
// registry fixtures and the experiment's state through the form fixtures, so the Operations screen and Edit see them,
// then gives the experiment its phase 1 at the weights sent and a first report.
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject, OperationSpec, WriteResult } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { fixtures as registry } from '../registry/fixtures';
import { formFixtures } from './fixtures.form';
import { experiments } from './fixtures.page';

type S = components['schemas'];
type Answer = { status?: number; body?: unknown };

const conflict = (message: string) => ({ status: 409, body: { error: { code: 'conflict', message } } });
const invalid = (message: string) => ({ status: 400, body: { error: { code: 'invalid', message } } });

// call answers a request with the form fixtures, then the registry's: the writes and reads this file builds on.
async function call(method: string, path: string, opts: { body?: unknown; headers?: Record<string, string>; query?: URLSearchParams } = {}): Promise<Answer> {
  const req: ApiRequest = { method, path, query: opts.query ?? new URLSearchParams(), headers: opts.headers ?? {}, body: opts.body === undefined ? undefined : JSON.stringify(opts.body) };
  for (const r of [...formFixtures, ...registry]) {
    if (r.method !== method) continue;
    let match: RegExpMatchArray | null = null;
    if (typeof r.path === 'string') {
      if (r.path !== path) continue;
    } else {
      match = path.match(r.path);
      if (!match) continue;
    }
    return r.reply(req, match);
  }
  return { status: 404, body: { error: { code: 'not_found', message: `${method} ${path} has no fixture` } } };
}

// firstReport is a phase 1 report as the first run after a start writes it: no units yet, so the split check has too
// few and nothing is decided.
export function firstReport(d: S['ExperimentDetail']): Omit<S['Report'], 'replay'> {
  const p = d.phases[0];
  const control = d.spec.control ?? 'default';
  const sum = p.arms.reduce((n, a) => n + (p.weights[a] ?? 0), 0) || 1;
  const weighted = (p.weights[control] ?? 0) > 0;
  return {
    project: 'demo', experiment: d.name, operation: d.spec.operation, phase: 1, phases: 1, state: 'running', control,
    unit: d.spec.unit ?? 'unit', mode: d.spec.mode ?? 'sequential', alpha: d.spec.alpha || 0.05, start: p.start, computed_at: p.start,
    split_check: {
      status: 'too_few', units: Object.fromEntries(p.arms.map((a) => [a, 0])), expected: Object.fromEntries(p.arms.map((a) => [a, (p.weights[a] ?? 0) / sum])),
      crossovers: 0, leak_units: 0, no_unit_calls: 0,
    },
    arms: p.arms.map((a) => ({
      variant: a, weight: p.weights[a] ?? 0, units: 0, calls: 0, spend_usd: 0, crossovers: 0, no_unit_calls: 0, ...(a === control ? { control: true } : {}),
    })),
    metrics: [],
    // As the server reports a phase with no calls yet: the control has no units, so no_control, and its result says
    // there is none yet (internal/ab/report).
    no_control: true,
    verdict: { status: 'no_control', decided: false },
    // The result's sentence, as the server words it (noControl in internal/ab/report/result.go).
    result: {
      status: 'no_control', control,
      sentence: weighted ? `No result yet: control ${control} has had no units in this phase.` : `No result: control ${control} has weight 0 in this phase, so no arm is compared with it.`,
    },
  };
}

// start answers the start of the experiment called name.
async function start(req: ApiRequest, name: string): Promise<Answer> {
  let weights: Record<string, number>;
  try {
    weights = (JSON.parse(req.body || '{}') as { weights?: Record<string, number> }).weights ?? {};
  } catch {
    return invalid('the body is not JSON');
  }
  for (const [v, w] of Object.entries(weights)) if (!Number.isInteger(w) || w < 0) return invalid(`the weight of ${v} must be 0 or more`);
  const e = experiments[name];
  if (!e) return { status: 404, body: { error: { code: 'not_found', message: `experiment ${name} does not exist` } } };
  const spec = e.detail.spec;
  switch (spec.state ?? 'draft') {
    case 'running': return conflict(`running: experiment ${name} is already running`);
    case 'stopped': return conflict(`stopped: experiment ${name} was stopped; create a new one to test again`);
    case 'concluded': return conflict(`concluded: experiment ${name} is concluded; create a new one to test again`);
  }
  const op = spec.operation;
  const opPath = `/admin/v1/objects/operation/${encodeURIComponent(op)}`;
  const read = await call('GET', opPath);
  if ((read.status ?? 200) !== 200) return read;
  const opObject = read.body as ApiObject;
  const opSpec = opObject.spec as unknown as OperationSpec;
  const had = opSpec.variants?.length ? opSpec.variants : [{ name: 'default', weight: 100 }];
  const missing = Object.keys(weights).find((v) => !had.some((x) => x.name === v));
  if (missing) return invalid(`operation ${op} has no variant ${missing}`);
  const variants = had.map((v) => ({ ...v, weight: weights[v.name] ?? v.weight ?? 0 }));
  const control = spec.control ?? 'default';
  const c = variants.find((v) => v.name === control);
  if (!c) return conflict(`control: operation ${op} has no variant ${control}`);
  if (!(c.weight > 0)) return conflict(`control: variant ${control} of operation ${op} has weight 0`);
  const other = Object.values(experiments).find((x) => x.detail.name !== name && x.detail.spec.state === 'running' && x.detail.spec.operation === op);
  if (other) return conflict(`running: experiment ${other.detail.name} already runs on operation ${op}`);

  // The two writes, with the request's reason, on-behalf-of and dry run.
  const writes: Answer[] = [];
  if (JSON.stringify(variants) !== JSON.stringify(opSpec.variants ?? [])) {
    writes.push(await call('PUT', opPath, { body: { spec: { ...opSpec, variants }, expected_version: opObject.version }, headers: req.headers, query: req.query }));
  }
  const expPath = `/admin/v1/objects/experiment/${encodeURIComponent(name)}`;
  const stored = (await call('GET', expPath)).body as ApiObject;
  const now = new Date().toISOString();
  writes.push(await call('PUT', expPath, {
    body: { spec: { ...(stored.spec as object), state: 'running', started_at: now }, expected_version: stored.version }, headers: req.headers, query: req.query,
  }));
  const failed = writes.find((w) => (w.status ?? 200) !== 200);
  if (failed) return failed;
  const results = writes.map((w) => w.body as WriteResult);
  if (req.query.get('dry_run') !== 'true') {
    // The form fixtures put the running experiment in the page fixtures: it gets its phase 1 and a first report.
    const run = experiments[name];
    const all = Object.fromEntries(variants.map((v) => [v.name, v.weight]));
    run.detail = {
      ...run.detail,
      phases: [{
        number: 1, start: now, change_id: results.at(-1)!.change?.id ?? 0, weights: all, arms: variants.filter((v) => v.weight > 0).map((v) => v.name), variants,
      }],
    };
    run.reports = [firstReport(run.detail)];
  }
  return { body: { objects: results.map((r) => r.object), changes: results.flatMap((r) => (r.change ? [r.change] : [])) } satisfies S['ABWriteResult'] };
}

export const runFixtures: FixtureRoute[] = [
  {
    method: 'POST',
    path: /^\/admin\/v1\/experiments\/([^/]+)\/start$/,
    reply: (req, m) => start(req, decodeURIComponent(m![1])),
  },
];
