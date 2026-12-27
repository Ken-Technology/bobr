// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The call types and samples of a `mapped` vendor. MappingFields draws them in the vendor form and in the
// Mapping drawer (MappingEditor). A call type is a method, a path and five CEL expressions; a sample is a
// recorded request, the vendor's status and headers, and its answer. The two bodies are JSON by nature, so each
// is a checked code field, parsed only when its own text is edited: a keystroke elsewhere draws no body again.
// The Mapping drawer adds a test pane that runs the samples on the server against the unsaved form; no vendor
// is called. Every other field of the vendor is written back as stored.
import './vendor-forms.css';
import { memo, type ReactElement, useCallback, useEffect, useId, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject, VendorSpec } from '../../api/types';
import { count } from '../../lib/format';
import { patch, specKey, unlessDefault } from '../../lib/objects';
import { CodeField } from '../../ui/CodeField';
import { KeyValueRows, NumberField, Section, Select, TextArea } from '../../ui/form';
import { Button, Field, Icon } from '../../ui/kit';
import { type FormContext, ObjectEditor, type Problem, ProblemScope, useFormProblem } from '../../ui/ObjectEditor';
import { StatusMark } from '../../ui/StatusIcon';
import { ValueRows } from '../../ui/ValueRows';
import { TYPE_LABEL } from './OperationForm';
import { VendorEditor } from './VendorForm';

type S = components['schemas'];
type Mapping = S['Mapping'];
type Sample = S['Sample'];
type OperationType = S['OperationType'];
type TestAnswer = S['VendorTestAnswer'];
type Expr = 'request' | 'response' | 'usage' | 'error' | 'refuse';
type Part = 'request' | 'response';

// MAPPABLE are the call types the server takes in a mapping (MappableTypes in internal/core/mapping.go), in the
// form's order.
export const MAPPABLE: OperationType[] = ['chat', 'embedding', 'rerank', 'transcription', 'ocr', 'image', 'evaluation'];
const METHODS = ['POST', 'PUT', 'GET'].map((m) => ({ value: m, label: m }));
const EXPRS: { key: Expr; label: string; hint: string; rows: number }[] = [
  { key: 'request', label: 'Request expression', hint: "Builds the vendor's request body from req.", rows: 3 },
  { key: 'response', label: 'Response expression', hint: "Builds bobr's answer from req and resp.", rows: 3 },
  { key: 'usage', label: 'Usage expression', hint: 'Optional. Builds the usage of the call.', rows: 1 },
  { key: 'error', label: 'Error expression', hint: 'Optional. Names the error kind of an answer that is not a 2xx.', rows: 1 },
  {
    key: 'refuse', label: 'Refuse expression', rows: 1,
    hint: 'Optional, needs a usage expression. A refusal message from a 2xx answer; "" means the answer stands.',
  },
];
const VARS = 'Each expression is CEL, a short formula language. req is the request your app sent to bobr; resp is the '
  + "vendor's answer, with its status, headers and body.";
const MAX_SAMPLES = 32; // MaxSamples in internal/core/mapping.go
const MAX_HEADERS = 32; // maxSampleHeaders in the same file
const EMPTY_BODY = 'Write the body as JSON, like {} for an empty one.';
const NO_HEADERS: Record<string, string> = {};
const NEW_MAPPED: VendorSpec = { adapter: 'mapped', base_url: '' };
const typeWords = (t: string) => TYPE_LABEL[t as OperationType] ?? t;
const pretty = (v: unknown) => JSON.stringify(v, null, 2);
const messageOf = (p: Problem) => (typeof p === 'string' ? p : p.message);
// ordered is call types in the form's order: the mappable ones, then any other the spec holds.
const ordered = (keys: string[]) => [...MAPPABLE.filter((t) => keys.includes(t)), ...keys.filter((t) => !MAPPABLE.includes(t as OperationType))];
let seq = 0;

// pathProblem checks a path as the server does: it starts with one /, holds no ? or # or control character,
// and is at most 512 bytes.
function pathProblem(path: string): string | undefined {
  if (!path.startsWith('/')) return 'start the path with /, like /v1/score.';
  if (path.startsWith('//')) return 'start the path with one /, not two: // would send the key to another host.';
  if (/[?#]/.test(path)) return 'take the ? or # out of the path. A query goes in Static query.';
  if (/[\u0000-\u001f\u007f]/.test(path)) return 'take the control character out of the path.';
  return new TextEncoder().encode(path).length > 512 ? 'the path is at most 512 bytes.' : undefined;
}

// mappingProblems is what the server would refuse in a mapped vendor's call types and samples, said before
// any request, in the form's order.
export function mappingProblems(d: VendorSpec): { field: string; message: string }[] {
  const out: { field: string; message: string }[] = [];
  const types = ordered(Object.keys(d.mapping ?? {}));
  const samples = d.samples ?? [];
  if (!types.length) out.push({ field: 'mapping', message: 'Add a call type: a mapped vendor needs at least one.' });
  for (const t of types) {
    const m = d.mapping![t];
    const w = typeWords(t);
    const path = pathProblem(m.path ?? '');
    if (path) out.push({ field: `mapping.${t}.path`, message: `${w}: ${path}` });
    for (const k of ['request', 'response'] as const) {
      if (!m[k]?.trim()) out.push({ field: `mapping.${t}.${k}`, message: `${w}: write the ${k} expression.` });
    }
    if (m.refuse?.trim() && !m.usage?.trim()) {
      out.push({
        field: `mapping.${t}.refuse`,
        message: `${w}: a refuse expression needs a usage expression, so a refused answer is still billed. Write one, or clear the refuse expression.`,
      });
    }
    if (!samples.some((s) => s.type === t)) out.push({ field: `mapping.${t}.samples`, message: `${w} needs at least one sample: add one with Add a sample.` });
  }
  if (samples.length > MAX_SAMPLES) out.push({ field: 'samples', message: `At most ${MAX_SAMPLES} samples: remove ${count(samples.length - MAX_SAMPLES)}.` });
  samples.forEach((s, i) => {
    if (s.status !== undefined && !(Number.isInteger(s.status) && s.status >= 100 && s.status <= 599)) {
      out.push({ field: `samples.${i}.status`, message: `Sample ${i + 1}: a status is a whole number from 100 to 599.` });
    }
    if (Object.keys(s.headers ?? {}).length > MAX_HEADERS) {
      out.push({ field: `samples.${i}.headers`, message: `Sample ${i + 1}: at most ${MAX_HEADERS} response headers.` });
    }
  });
  return out;
}

// SampleBody is one JSON body of a sample, in a code field. The person's text stays as typed; it is parsed
// on its own edits only, and made again from the value only when the value changes from outside (Load the
// latest version). It is memoized and its props are stable, so a keystroke in another field does not draw it,
// and its code field does not parse it, again. Text that is not JSON is the code field's own problem; empty
// text or null is this one's, as the server refuses a sample without a body.
const SampleBody = memo(function SampleBody({ label, hint, value, at, error, index, part, onBody }: {
  label: string; hint: string; value: unknown; at: string; error?: string; index: number; part: Part;
  onBody(index: number, part: Part, v: unknown): void;
}): ReactElement {
  const [text, setText] = useState(() => pretty(value));
  const [seen, setSeen] = useState<unknown>(value);
  if (seen !== value) {
    setSeen(value);
    if (specKey(seen) !== specKey(value)) setText(pretty(value));
  }
  const empty = !text.trim() || text.trim() === 'null';
  useFormProblem(empty ? { field: at, message: `${label}: ${EMPTY_BODY}` } : undefined);
  return (
    <div data-field={at}>
      <CodeField label={label} hint={hint} rows={5} value={text} error={error ?? (empty ? EMPTY_BODY : undefined)}
        onChange={(t) => {
          setText(t);
          let v: unknown = null;
          try {
            v = JSON.parse(t);
          } catch {
            // The code field says why.
          }
          if (v === null) return;
          setSeen(v);
          onBody(index, part, v);
        }} />
    </div>
  );
});

// MappingFields edits a mapped vendor's call types and samples in its spec; every other field stays as it is.
// vendor, a stored vendor's name, adds the test pane.
export function MappingFields({ draft, set, ctx, vendor }: {
  draft: VendorSpec; set(next: VendorSpec): void; ctx: FormContext<VendorSpec>; vendor?: string;
}): ReactElement {
  const uid = useId();
  const root = useRef<HTMLDivElement>(null);
  const err = ctx.errorFor;
  const mapping = draft.mapping ?? {};
  const samples = draft.samples ?? [];
  const types = ordered(Object.keys(mapping));
  const free = MAPPABLE.filter((t) => !types.includes(t));
  const [pick, setPick] = useState('');
  // ids follow the samples, so a body's text stays with its sample when one before it goes.
  const [ids, setIds] = useState(() => samples.map(() => ++seq));
  if (ids.length !== samples.length) setIds(samples.map(() => ++seq));
  // focusNext is where the focus goes once the change it follows is drawn.
  const focusNext = useRef<string | null>(null);
  useEffect(() => {
    if (!focusNext.current) return;
    root.current?.querySelector<HTMLElement>(focusNext.current)?.focus();
    focusNext.current = null;
  });
  // held: the bodies' problems, kept here for the test pane and passed on to the editor's review.
  const [held, setHeld] = useState<Record<string, Problem>>({});
  const hold = useCallback((id: string, p: Problem | undefined) => setHeld((h) => {
    if (p === undefined) {
      if (!(id in h)) return h;
      const { [id]: _, ...rest } = h;
      return rest;
    }
    return h[id] === p ? h : { ...h, [id]: p };
  }), []);
  const blocked = Object.values(held)[0];
  useFormProblem(blocked);
  // latest is this render's draft and set, so onBody, made once, always writes onto the current draft.
  const latest = useRef({ draft, set });
  latest.current = { draft, set };
  const onBody = useCallback((i: number, part: Part, v: unknown) => {
    const { draft: d, set: write } = latest.current;
    write(patch(d, { samples: (d.samples ?? []).map((s, j) => (j === i ? patch(s, { [part]: v }) : s)) }));
  }, []);

  const toAdd = free.includes(pick as OperationType) ? pick : free[0] ?? '';
  const setMapping = (t: string, m: Mapping) => set(patch(draft, { mapping: { ...mapping, [t]: m } }));
  const addType = () => {
    set(patch(draft, { mapping: { ...mapping, [toAdd]: { path: '', request: '', response: '' } } }));
    focusNext.current = `[data-field="mapping.${toAdd}.method"] select`;
  };
  const removeType = (t: string) => {
    const { [t]: _, ...rest } = mapping;
    const left = samples.filter((s) => s.type !== t);
    set(patch(draft, { mapping: Object.keys(rest).length ? rest : undefined, samples: left.length ? left : undefined }));
    setIds(ids.filter((_, j) => samples[j].type !== t));
    focusNext.current = '.vf-add-type select';
  };
  const setSample = (i: number, s: Sample) => set(patch(draft, { samples: samples.map((x, j) => (j === i ? s : x)) }));
  const addSample = (t: string) => {
    set(patch(draft, { samples: [...samples, { type: t as Sample['type'], request: {}, response: {} }] }));
    setIds([...ids, ++seq]);
    focusNext.current = `[data-field="samples.${samples.length}.status"] input`;
  };
  const removeSample = (i: number) => {
    const left = samples.filter((_, j) => j !== i);
    set(patch(draft, { samples: left.length ? left : undefined }));
    setIds(ids.filter((_, j) => j !== i));
    focusNext.current = `[data-field="mapping.${samples[i].type}.samples"] .vf-add-s`;
  };

  return (
    <div ref={root} className="vf-map">
      <Section title="Call types" hint={VARS} data-field="mapping">
        {!types.length && <p className="vf-hint">No call types yet.</p>}
        {err('mapping') && <p className="field-err">{err('mapping')}</p>}
        <ProblemScope hold={hold}>
          {types.map((t) => {
            const m = mapping[t];
            const w = typeWords(t);
            const f = (k: string) => `mapping.${t}.${k}`;
            return (
              <div key={t} className="vf-type" role="group" aria-labelledby={`${uid}-${t}`} data-field={`mapping.${t}`}>
                <div className="vf-sample-h">
                  <span id={`${uid}-${t}`} className="vf-h">{w}</span>
                  <Button size="xs" aria-label={`Remove call type ${w}`} onClick={() => removeType(t)}>Remove</Button>
                </div>
                <div className="vf-row vf-route">
                  <Field label="Method" data-field={f('method')} error={err(f('method'))}>
                    <Select value={m.method || 'POST'} options={METHODS}
                      onChange={(v) => setMapping(t, patch(m, { method: unlessDefault(ctx.stored?.mapping?.[t], 'method', v, 'POST') }))} />
                  </Field>
                  <Field label="Path" hint="Added to the base URL. It starts with /, like /v1/score." data-field={f('path')} error={err(f('path'))}>
                    <input className="input mono" value={m.path ?? ''} autoComplete="off" spellCheck={false}
                      onChange={(e) => setMapping(t, patch(m, { path: e.target.value }))} />
                  </Field>
                </div>
                {EXPRS.map((x) => (
                  <Field key={x.key} label={x.label} hint={x.hint} data-field={f(x.key)} error={err(f(x.key))}>
                    <TextArea mono rows={x.rows} spellCheck={false} value={m[x.key] ?? ''}
                      onChange={(v) => setMapping(t, patch(m, { [x.key]: x.key === 'request' || x.key === 'response' ? v : v || undefined }))} />
                  </Field>
                ))}
                <div className="vf-samples" data-field={f('samples')}>
                  <span className="vf-h">Samples</span>
                  <p className="vf-hint">A recorded request and the vendor's answer to it. On every save bobr runs each one through this call type, with no vendor call.</p>
                  {samples.map((s, i) => s.type === t && (
                    <div key={ids[i]} className="vf-sample" role="group" aria-label={`Sample ${i + 1}`} data-field={`samples.${i}`}>
                      <div className="vf-sample-h">
                        <span>Sample {i + 1}</span>
                        <Button size="xs" aria-label={`Remove sample ${i + 1}`} onClick={() => removeSample(i)}>Remove</Button>
                      </div>
                      <SampleBody label={`Sample ${i + 1} request`} hint="The request your app sends to bobr, as JSON." value={s.request}
                        at={`samples.${i}.request`} error={err(`samples.${i}.request`)} index={i} part="request" onBody={onBody} />
                      <Field label={`Sample ${i + 1} status`} hint="The vendor's HTTP status. Empty means 200." data-field={`samples.${i}.status`}
                        error={err(`samples.${i}.status`)}>
                        <NumberField value={s.status ?? null} integer min={100} max={599} placeholder="200"
                          onChange={(v) => setSample(i, patch(s, { status: v ?? undefined }))} />
                      </Field>
                      <Field label={`Sample ${i + 1} response headers`} hint="The vendor's response headers, when an expression reads them."
                        data-field={`samples.${i}.headers`} error={err(`samples.${i}.headers`)}>
                        <KeyValueRows value={s.headers ?? NO_HEADERS} keyLabel={`Sample ${i + 1} header`} valueLabel={`Sample ${i + 1} header value`}
                          addLabel="Add a response header" onChange={(h) => setSample(i, patch(s, { headers: Object.keys(h).length ? h : undefined }))} />
                      </Field>
                      <SampleBody label={`Sample ${i + 1} response`} hint="The body the vendor answers with, as JSON." value={s.response}
                        at={`samples.${i}.response`} error={err(`samples.${i}.response`)} index={i} part="response" onBody={onBody} />
                    </div>
                  ))}
                  {err(f('samples')) && <p className="field-err">{err(f('samples'))}</p>}
                  <div className="rg-acts">
                    <Button size="sm" icon="plus" className="vf-add-s" aria-label={`Add a sample to ${w}`} onClick={() => addSample(t)}>Add a sample</Button>
                  </div>
                </div>
              </div>
            );
          })}
        </ProblemScope>
        {err('samples') && <p className="field-err">{err('samples')}</p>}
        {free.length > 0 && (
          <div className="vf-add-type">
            <Field label="Call type to add">
              <Select value={toAdd} options={free.map((t) => ({ value: t, label: typeWords(t) }))} onChange={setPick} />
            </Field>
            <Button size="sm" icon="plus" onClick={addType}>Add a call type</Button>
          </div>
        )}
      </Section>
      {vendor !== undefined && <TestPane vendor={vendor} draft={draft} blocked={blocked} />}
    </div>
  );
}

// TestPane runs every sample on the server against the form as it is, unsaved. It calls no vendor.
function TestPane({ vendor, draft, blocked }: { vendor: string; draft: VendorSpec; blocked?: Problem }): ReactElement {
  const [run, setRun] = useState<{ of?: VendorSpec; answer?: TestAnswer; error?: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const stale = run?.answer !== undefined && run.of !== draft;
  async function go() {
    if (blocked) {
      setRun({ error: `${messageOf(blocked)} Fix it, then run again.` });
      return;
    }
    setBusy(true);
    try {
      setRun({ of: draft, answer: await api.send<TestAnswer>('POST', `/admin/v1/vendors/${encodeURIComponent(vendor)}/test`, { spec: draft }) });
    } catch (err) {
      setRun({ of: draft, error: err instanceof ApiError ? err.message : 'bobr did not answer. Try again.' });
    } finally {
      setBusy(false);
    }
  }
  return (
    <Section title="Test" hint="Runs every sample through its call type on the server, against this form unsaved. No vendor is called.">
      <div><Button disabled={busy} onClick={() => void go()}>Run samples</Button></div>
      {run?.error && <div className="dlg-err" role="alert">{run.error}</div>}
      {run?.answer && (
        <div className={stale ? 'vf-results stale' : 'vf-results'}>
          {stale && <p className="note warn"><Icon name="warn" size={14} /><span>The mapping changed since this run. Run again.</span></p>}
          {run.answer.samples.map((r) => (
            <div key={r.index} className="vf-result">
              <div className="vf-sample-h">
                <span>Sample {r.index} · {typeWords(r.type)}</span>
                {/* Green passes and red fails, in the kit's status mark: amber is for a warning, and a failed sample is none. */}
                <StatusMark tone={r.passed ? 'ok' : 'fail'} word={r.passed ? 'Passed' : 'Failed'} size={14} />
              </div>
              {r.error_kind && <p className="vf-hint">bobr would answer this as an error of kind <span className="mono">{r.error_kind}</span>.</p>}
              {!r.passed && r.error && <p className="field-err vf-problem">{r.error}</p>}
              {r.request !== undefined && <Json label="Request to the vendor" value={r.request} />}
              {r.answer !== undefined && <Json label="bobr's answer" value={r.answer} />}
              {r.usage !== undefined && <Usage value={r.usage} />}
            </div>
          ))}
        </div>
      )}
    </Section>
  );
}

// Json shows a body the test run built, read only, as the JSON it is: the request bobr would send the vendor
// and bobr's answer, the other side of a sample's request and response code fields.
function Json({ label, value }: { label: string; value: unknown }) {
  return (
    <div className="vf-json">
      <div className="rg-answer-h">{label}</div>
      <pre className="mono">{pretty(value)}</pre>
    </div>
  );
}

// Usage is the usage the test run read from a sample, as rows of its keys and values: a count, not a body.
function Usage({ value }: { value: unknown }) {
  return (
    <div className="vf-json">
      <div className="rg-answer-h">Usage</div>
      <ValueRows value={value} />
    </div>
  );
}

export interface MappingEditorProps {
  object?: ApiObject;
  name?: string;
  onClose(): void;
  onSaved(saved: ApiObject): void;
  onDeleted?(): void;
}

// MappingEditor is the Mapping drawer of a stored mapped vendor: its call types, samples and test pane in an
// ObjectEditor, so it saves like every other editor, through the review, with an optional note. With no
// object it is New vendor with the mapped adapter picked: a new mapped vendor needs its base URL too.
export function MappingEditor(p: MappingEditorProps): ReactElement {
  const { object } = p;
  if (!object) return <VendorEditor name={p.name} initial={NEW_MAPPED} onClose={p.onClose} onSaved={p.onSaved} onDeleted={p.onDeleted} />;
  const deleted = p.onDeleted;
  return (
    <ObjectEditor<VendorSpec> kind="vendor" noun="vendor" object={object} wide initial={NEW_MAPPED}
      title={<>Mapping of <span className="mono">{object.name}</span></>}
      problem={(d) => {
        const all = mappingProblems(d);
        return all.length ? all : undefined;
      }}
      onClose={p.onClose}
      onSaved={(saved) => {
        p.onSaved(saved);
        p.onClose();
      }}
      onDeleted={deleted && (() => {
        deleted();
        p.onClose();
      })}>
      {(draft, set, ctx) => <MappingFields draft={draft} set={set} ctx={ctx} vendor={object.name} />}
    </ObjectEditor>
  );
}
