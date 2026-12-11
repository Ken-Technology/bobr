// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The mapping editor of a `mapped` vendor: each type's method, path and CEL expressions, its recorded samples,
// and a test pane that runs the samples on the server against the edited, unsaved spec. The browser checks
// only that each JSON field parses; the server runs the expressions.
import './vendor-forms.css';
import { useMemo, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject, VendorSpec } from '../../api/types';
import { Button, EmptyState, Field, Panel, Pill, Segmented } from '../../ui/kit';
import { specOf } from './registry';
import { SaveBar } from './VendorSave';

type Mapping = components['schemas']['Mapping'];
type Sample = components['schemas']['Sample'];
type TestAnswer = components['schemas']['VendorTestAnswer'];

const METHODS = ['POST', 'PUT', 'GET'];
const EXPRS: { key: 'request' | 'response' | 'usage' | 'error' | 'refuse'; label: string; hint: string }[] = [
  { key: 'request', label: 'Request', hint: "CEL over req: the vendor's request body" },
  { key: 'response', label: 'Response', hint: 'CEL over req and resp: the canonical answer' },
  { key: 'usage', label: 'Usage', hint: 'Optional. CEL: the usage of the call' },
  { key: 'error', label: 'Error', hint: 'Optional. CEL: the error kind of a non-2xx answer' },
  { key: 'refuse', label: 'Refuse', hint: 'Optional, needs Usage. CEL: a refusal message from a 2xx answer; "" means the answer stands' },
];

type MapForm = Record<'method' | 'path' | 'request' | 'response' | 'usage' | 'error' | 'refuse', string>;
interface SampleForm { id: number; type: string; request: string; response: string; status: string; headers?: Record<string, string> }
interface Run { text: string; answer?: TestAnswer; error?: string }

let nextId = 1;
const pretty = (v: unknown) => JSON.stringify(v, null, 2);

// parsed reads a JSON field: its value, or why it does not parse.
function parsed(text: string): { value: unknown } | { error: string } {
  if (!text.trim()) return { error: 'Write JSON here.' };
  try {
    return { value: JSON.parse(text) };
  } catch (err) {
    return { error: `Not valid JSON: ${(err as Error).message}` };
  }
}

const statusProblem = (s: string) => (s.trim() && !/^[1-5]\d\d$/.test(s.trim()) ? 'A status is a number from 100 to 599.' : undefined);

// VendorMappingPanel edits a mapped vendor's mapping and samples. Every other field of its spec stays as stored.
export function VendorMappingPanel({ object, onClose, onSaved }: { object: ApiObject; onClose(): void; onSaved(): void }) {
  const stored = specOf<VendorSpec>(object);
  const types = Object.keys(stored.mapping ?? {});
  const [type, setType] = useState(types[0] ?? '');
  const [maps, setMaps] = useState<Record<string, MapForm>>(() => Object.fromEntries(types.map((t) => {
    const m: Mapping = stored.mapping![t];
    return [t, {
      method: m.method ?? '', path: m.path, request: m.request, response: m.response, usage: m.usage ?? '', error: m.error ?? '', refuse: m.refuse ?? '',
    }];
  })));
  const [samples, setSamples] = useState<SampleForm[]>(() => (stored.samples ?? []).map((s) => ({
    id: nextId++, type: s.type, request: pretty(s.request), response: pretty(s.response), status: s.status === undefined ? '' : String(s.status), headers: s.headers,
  })));
  const [runs, setRuns] = useState<Record<string, Run>>({});
  const [busy, setBusy] = useState(false);

  // parsedSamples is the samples as the spec holds them, or the problem of the first that does not parse. It
  // is worked out once per edit of a sample, not on every keystroke elsewhere: samples can be megabytes.
  const parsedSamples = useMemo((): { samples: Sample[] } | { problem: string } => {
    const out: Sample[] = [];
    for (const [i, s] of samples.entries()) {
      const req = parsed(s.request);
      const resp = parsed(s.response);
      if ('error' in req || 'error' in resp || statusProblem(s.status)) {
        return { problem: `Sample ${i + 1} (${s.type}) has a field that does not parse. Fix the field marked above.` };
      }
      out.push({
        type: s.type as Sample['type'], request: req.value, ...(s.status.trim() ? { status: Number(s.status) } : {}),
        ...(s.headers ? { headers: s.headers } : {}), response: resp.value,
      });
    }
    return { samples: out };
  }, [samples]);

  // built is the edited spec: the stored spec with its mapping and samples replaced. builtText is it as JSON.
  const built = useMemo((): { spec: VendorSpec } | { problem: string } => {
    if ('problem' in parsedSamples) return parsedSamples;
    const mapping: Record<string, Mapping> = {};
    for (const t of types) {
      const m = maps[t];
      mapping[t] = {
        ...(m.method ? { method: m.method } : {}), path: m.path, request: m.request, response: m.response,
        ...(m.usage.trim() ? { usage: m.usage } : {}), ...(m.error.trim() ? { error: m.error } : {}),
        ...(m.refuse.trim() ? { refuse: m.refuse } : {}),
      };
    }
    return { spec: { ...stored, mapping, samples: parsedSamples.samples } };
  }, [parsedSamples, maps, object]); // stored and types come from object
  const builtText = useMemo(() => ('spec' in built ? JSON.stringify(built.spec) : null), [built]);

  async function runSamples() {
    if ('problem' in built) {
      setRuns((r) => ({ ...r, [type]: { text: '', error: built.problem } }));
      return;
    }
    const text = builtText!;
    setBusy(true);
    try {
      const answer = await api.send<TestAnswer>('POST', `/admin/v1/vendors/${encodeURIComponent(object.name)}/test`, { type, spec: built.spec });
      setRuns((r) => ({ ...r, [type]: { text, answer } }));
    } catch (err) {
      setRuns((r) => ({ ...r, [type]: { text, error: err instanceof ApiError ? err.message : 'Something went wrong.' } }));
    } finally {
      setBusy(false);
    }
  }

  if (!types.length) {
    return (
      <Panel title={`Mapping of ${object.name}`} onClose={onClose} className="rg-editor vf-wide">
        <EmptyState title="This vendor has no mapping yet.">Add one under Edit, in the spec's JSON.</EmptyState>
      </Panel>
    );
  }

  const m = maps[type];
  const setMap = (patch: Partial<MapForm>) => setMaps((all) => ({ ...all, [type]: { ...all[type], ...patch } }));
  const setSample = (id: number, patch: Partial<SampleForm>) => setSamples((all) => all.map((s) => (s.id === id ? { ...s, ...patch } : s)));
  const run = runs[type];
  const stale = run?.answer !== undefined && builtText !== run.text;
  const area = (label: string, value: string, onChange: (v: string) => void, more: { hint?: string; error?: string; rows?: number } = {}) => (
    <Field label={label} hint={more.hint} error={more.error}>
      <textarea className="input mono vf-code" rows={more.rows ?? 3} spellCheck={false} value={value} onChange={(e) => onChange(e.target.value)} />
    </Field>
  );

  return (
    <Panel title={`Mapping of ${object.name}`} onClose={onClose} className="rg-editor vf-wide">
      <div className="rg-form">
        {types.length > 1
          ? <Segmented className="vf-types" label="Mapping type" value={type} options={types.map((t) => ({ value: t, label: t }))} onChange={setType} />
          : <p className="vf-hint">Type: <span className="mono">{type}</span></p>}
        <div className="vf-row vf-route">
          <Field label="Method">
            <select className="input" value={m.method || 'POST'} onChange={(e) => setMap({ method: e.target.value })}>
              {(METHODS.includes(m.method || 'POST') ? METHODS : [...METHODS, m.method]).map((x) => <option key={x} value={x}>{x}</option>)}
            </select>
          </Field>
          <Field label="Path" hint="Added to the base URL">
            <input className="input mono" value={m.path} autoComplete="off" spellCheck={false} onChange={(e) => setMap({ path: e.target.value })} />
          </Field>
        </div>
        {EXPRS.map((x) => <div key={x.key}>{area(x.label, m[x.key], (v) => setMap({ [x.key]: v }), { hint: x.hint, rows: x.key === 'error' || x.key === 'refuse' ? 2 : 4 })}</div>)}

        <h3 className="vf-h">Samples</h3>
        {samples.map((s, i) => s.type === type && (
          <div key={s.id} className="vf-sample">
            <div className="vf-sample-h">
              <span>Sample {i + 1}</span>
              <Button size="xs" aria-label={`Remove sample ${i + 1}`} onClick={() => setSamples((all) => all.filter((x) => x.id !== s.id))}>Remove</Button>
            </div>
            {area(`Sample ${i + 1} request`, s.request, (v) => setSample(s.id, { request: v }), { error: errorOf(s.request), hint: 'The canonical request, as JSON' })}
            <Field label={`Sample ${i + 1} status`} error={statusProblem(s.status)} hint="Empty: 200">
              <input className="input" type="number" min={100} max={599} value={s.status} onChange={(e) => setSample(s.id, { status: e.target.value })} />
            </Field>
            {area(`Sample ${i + 1} response`, s.response, (v) => setSample(s.id, { response: v }), { error: errorOf(s.response), hint: "The vendor's answer body, as JSON" })}
          </div>
        ))}
        <div className="rg-acts">
          <Button size="sm" onClick={() => setSamples((all) => [...all, { id: nextId++, type, request: '{}', response: '{}', status: '200' }])}>Add sample</Button>
        </div>

        <div className="vf-test">
          <div className="rg-acts">
            <Button disabled={busy} onClick={() => void runSamples()}>Run samples</Button>
            <span className="muted vf-hint">Runs the {type} samples on the server against this form, unsaved. No vendor is called.</span>
          </div>
          {run?.error && <p className="rg-answer rg-err" role="alert">{run.error}</p>}
          {run?.answer && (
            <div className={stale ? 'vf-results stale' : 'vf-results'}>
              {stale && <p className="rg-answer-h">The mapping changed since this run. Run again.</p>}
              {run.answer.samples.map((r) => (
                <div key={r.index} className="vf-result">
                  <div className="vf-sample-h">
                    <span>Sample {r.index}</span>
                    <Pill tone={r.passed ? 'green' : 'amber'}>{r.passed ? 'Passed' : 'Failed'}</Pill>
                    {r.error_kind && <span className="muted">Error kind {r.error_kind}</span>}
                  </div>
                  {!r.passed && r.error && <p className="rg-err vf-problem">{r.error}</p>}
                  {r.request !== undefined && <Json label="Mapped request" value={r.request} />}
                  {r.answer !== undefined && <Json label="Canonical answer" value={r.answer} />}
                  {r.usage !== undefined && <Json label="Usage" value={r.usage} />}
                </div>
              ))}
            </div>
          )}
        </div>

        <SaveBar name={object.name} version={object.version} before={object.spec} built={built} onSaved={() => { onSaved(); onClose(); }} />
      </div>
    </Panel>
  );
}

const errorOf = (text: string) => {
  const p = parsed(text);
  return 'error' in p ? p.error : undefined;
};

function Json({ label, value }: { label: string; value: unknown }) {
  return (
    <div className="vf-json">
      <div className="rg-answer-h">{label}</div>
      <pre className="mono">{pretty(value)}</pre>
    </div>
  );
}
