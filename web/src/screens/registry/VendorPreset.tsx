// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Add a vendor from a preset: the preset fills the panel, the person edits it, and Continue opens the vendor
// form (VendorEditor) with the spec built from it and the name fixed. Nothing is written until the person
// reviews it there.
import './vendor-forms.css';
import { useState } from 'react';
import type { paths } from '../../api/schema';
import type { VendorSpec } from '../../api/types';
import { useApi } from '../../lib/useApi';
import { Button, EmptyState, ErrorState, Field, Panel } from '../../ui/kit';
import { NAME } from './registry';

type Json<P extends keyof paths, M extends 'get' | 'post'> = paths[P][M] extends {
  responses: { 200: { content: { 'application/json': infer T } } };
} ? T : never;
export type Preset = Json<'/admin/v1/presets', 'get'>[number];
export type AdapterInfo = Json<'/admin/v1/adapters', 'get'>[number];
type Dialect = NonNullable<VendorSpec['dialect']>;

const BAD_NAME = 'A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.';
const NO_REGION = 'A region is needed for this auth or platform.';

// The dialect values, the default first. A value the app does not know is added to its select.
const DIALECT: Record<keyof Dialect, [string, string][]> = {
  thinking: ['reasoning_effort', 'reasoning', 'thinking_type', 'enable_thinking', 'chat_template_kwargs', 'none'].map((v) => [v, v]),
  stream_usage: ['include_usage', 'always', 'none'].map((v) => [v, v]),
  cost_field: [['', 'None'], ['openrouter', 'openrouter']],
  image_options: ['top_level', 'provider_options'].map((v) => [v, v]),
  image_api: ['images', 'chat'].map((v) => [v, v]),
  image_inputs: ['image_url', 'url'].map((v) => [v, v]),
  speed: [['', 'None'], ['provider_options', 'provider_options']],
};
const DIALECT_LABEL: Record<keyof Dialect, string> = {
  thinking: 'Thinking field', stream_usage: 'Stream usage', cost_field: 'Cost field', image_options: 'Image options', image_api: 'Image API',
  image_inputs: 'Image inputs', speed: 'Fast mode',
};
const PLATFORMS: Record<string, [string, string][]> = {
  gemini: [['ai_studio', 'ai_studio'], ['vertex', 'vertex']],
  anthropic: [['', 'Anthropic API'], ['vertex', 'vertex']],
};

// PresetForm is the form's text, field by field. dialect is undefined when the adapter reads none.
export interface PresetForm {
  adapter: string;
  base_url: string;
  key_header: string;
  auth: string;
  platform: string;
  region: string;
  service: string;
  project: string;
  query: string; // one key=value per line
  dialect?: Required<Dialect>;
}

// formOf is a preset as the form starts it.
function formOf(p: Preset): PresetForm {
  return {
    adapter: p.adapter, base_url: p.base_url, key_header: p.key_header ?? '', auth: p.auth || 'header',
    platform: p.platform ?? (p.adapter === 'gemini' ? 'ai_studio' : ''), region: '', service: '', project: '',
    query: Object.entries(p.query ?? {}).map(([k, v]) => `${k}=${v}`).join('\n'),
    dialect: {
      thinking: p.dialect?.thinking || 'reasoning_effort', stream_usage: p.dialect?.stream_usage || 'include_usage', cost_field: p.dialect?.cost_field ?? '',
      image_options: p.dialect?.image_options || 'top_level', image_api: p.dialect?.image_api || 'images',
      image_inputs: p.dialect?.image_inputs || 'image_url', speed: p.dialect?.speed ?? '',
    },
  };
}

// shownOf says which fields the adapter and auth take.
function shownOf(f: PresetForm) {
  const vertex = f.platform === 'vertex';
  return {
    keyHeader: f.auth === 'header',
    platform: f.adapter in PLATFORMS,
    region: f.auth === 'aws_sigv4' || vertex || f.base_url.includes('{region}'),
    service: f.auth === 'aws_sigv4',
    project: vertex || f.auth === 'google_service_account',
  };
}

// buildSpec turns the form into the vendor's spec: only the keys that are set, the auth header (the default)
// left out, {region} in the base URL replaced by the region. A dialect field the preset gives (preset) is kept,
// as bobr vendor add --preset keeps it, so both store the same spec; any other dialect field at its default is
// left out.
export function buildSpec(name: string, f: PresetForm, preset: Dialect = {}): { spec: VendorSpec } | { problem: string } {
  if (!NAME.test(name)) return { problem: BAD_NAME };
  const shown = shownOf(f);
  const region = shown.region ? f.region.trim() : '';
  if (shown.region && !region) return { problem: NO_REGION };
  const base = f.base_url.trim().replaceAll('{region}', region);
  if (!base) return { problem: 'A base URL is needed: this preset has none. Its docs say which to use.' };
  const query: Record<string, string> = {};
  for (const [i, line] of f.query.split('\n').entries()) {
    if (!line.trim()) continue;
    const at = line.indexOf('=');
    if (at < 1) return { problem: `Static query line ${i + 1}: write key=value.` };
    query[line.slice(0, at).trim()] = line.slice(at + 1).trim();
  }
  const spec: VendorSpec = { adapter: f.adapter, base_url: base, key_ref: name };
  const set = (k: 'key_header' | 'auth' | 'platform' | 'region' | 'service' | 'project', v: string, on: boolean) => {
    if (on && v.trim()) spec[k] = v.trim();
  };
  set('key_header', f.key_header, shown.keyHeader);
  set('auth', f.auth, f.auth !== 'header');
  set('platform', f.platform, shown.platform);
  set('region', region, shown.region);
  set('service', f.service, shown.service);
  set('project', f.project, shown.project);
  if (Object.keys(query).length) spec.query = query;
  const dialect: Dialect = {};
  for (const k of Object.keys(DIALECT) as (keyof Dialect)[]) {
    const v = f.dialect?.[k];
    if (v && (preset[k] || v !== DIALECT[k][0][0])) dialect[k] = v;
  }
  if (Object.keys(dialect).length) spec.dialect = dialect;
  return { spec };
}

// VendorPresetPanel starts a vendor from one of the presets the server ships. Continue hands the vendor's name
// and its spec to onContinue, which opens the vendor form on them.
export function VendorPresetPanel({ onClose, onContinue }: { onClose(): void; onContinue(name: string, spec: VendorSpec): void }) {
  const presets = useApi<Json<'/admin/v1/presets', 'get'>>('/admin/v1/presets');
  const adapters = useApi<Json<'/admin/v1/adapters', 'get'>>('/admin/v1/adapters');
  const error = presets.error ?? adapters.error;
  return (
    <Panel title="Add a vendor from a preset" onClose={onClose} className="rg-editor">
      {error ? <ErrorState error={error} onRetry={() => { presets.reload(); adapters.reload(); }} />
        : presets.data?.length === 0 ? <EmptyState title="The server lists no presets." />
        : presets.data && adapters.data && <PresetFields presets={presets.data} adapters={adapters.data} onContinue={onContinue} />}
    </Panel>
  );
}

function PresetFields({ presets, adapters, onContinue }: { presets: Preset[]; adapters: AdapterInfo[]; onContinue(name: string, spec: VendorSpec): void }) {
  const [chosen, setChosen] = useState(presets[0]?.name ?? '');
  const [name, setName] = useState('');
  const [form, setForm] = useState<PresetForm>(() => formOf(presets[0]));
  // problem is what stopped the last Continue, shown only while the name and the form are as they were then.
  const [problem, setProblem] = useState<{ message: string; at: string } | null>(null);
  const preset = presets.find((p) => p.name === chosen);
  if (!preset) return null;
  const info = adapters.find((a) => a.name === form.adapter);
  const now = JSON.stringify([name, form]);
  const go = () => {
    const built = buildSpec(name, { ...form, dialect: info?.dialects ? form.dialect : undefined }, preset.dialect);
    if ('problem' in built) setProblem({ message: built.problem, at: now });
    else onContinue(name, built.spec);
  };
  const shown = shownOf(form);
  const auths = [...new Set([preset.auth || 'header', ...(info?.auth ?? [])])];
  const edit = (patch: Partial<PresetForm>) => setForm((f) => ({ ...f, ...patch }));
  const text = (label: string, key: 'base_url' | 'key_header' | 'region' | 'service' | 'project', more: { hint?: string; placeholder?: string } = {}) => (
    <Field label={label} hint={more.hint}>
      <input className="input mono" value={form[key]} placeholder={more.placeholder} autoComplete="off" spellCheck={false} onChange={(e) => edit({ [key]: e.target.value })} />
    </Field>
  );
  const select = (label: string, value: string, options: [string, string][], onChange: (v: string) => void) => (
    <Field label={label}>
      <select className="input" value={value} onChange={(e) => onChange(e.target.value)}>
        {(options.some(([v]) => v === value) ? options : [...options, [value, value] as [string, string]]).map(([v, words]) => (
          <option key={v} value={v}>{words}</option>
        ))}
      </select>
    </Field>
  );

  return (
    <div className="rg-form">
      <div className="vf-group">
        {select('Preset', chosen, presets.map((p) => [p.name, p.adapter === p.name ? p.name : `${p.name} (${p.adapter})`]), (v) => {
          setChosen(v);
          setForm(formOf(presets.find((p) => p.name === v)!));
        })}
        <p className="vf-about">
          Types: {preset.types.join(', ') || 'none'}. Docs: <a href={preset.docs_url} target="_blank" rel="noreferrer">{preset.docs_url}</a>
        </p>
      </div>
      <Field label="Name" hint="The vendor's name, also the name of the secret that holds its key">
        <input className="input mono" value={name} autoComplete="off" spellCheck={false} onChange={(e) => setName(e.target.value)} />
      </Field>
      {text('Base URL', 'base_url', {
        placeholder: 'https://',
        hint: form.base_url.includes('{region}') ? '{region} is replaced by the region.' : undefined,
      })}
      {select('Auth', form.auth, auths.map((a) => [a, a]), (v) => edit({ auth: v }))}
      {shown.keyHeader && text('Key header', 'key_header', {
        placeholder: info?.key_header || 'Authorization',
        hint: `Empty: the adapter's default, ${info?.key_header || 'Authorization: Bearer'}`,
      })}
      {shown.platform && select('Platform', form.platform, PLATFORMS[form.adapter], (v) => edit({ platform: v }))}
      {shown.region && text('Region', 'region', { placeholder: form.auth === 'aws_sigv4' ? 'us-east-1' : 'us-central1' })}
      {shown.service && text('Service', 'service', { placeholder: 'bedrock', hint: 'Empty: bedrock' })}
      {shown.project && text('Project', 'project', { hint: 'Empty: the project_id of the service account key.' })}
      <Field label="Static query" hint="Sent on every request: one key=value per line">
        <textarea className="input mono" rows={2} spellCheck={false} value={form.query} onChange={(e) => edit({ query: e.target.value })} />
      </Field>
      {info?.dialects && form.dialect && (
        <div className="vf-row">
          {(Object.keys(DIALECT) as (keyof Dialect)[]).map((k) => (
            <div key={k}>{select(DIALECT_LABEL[k], form.dialect![k], DIALECT[k], (v) => edit({ dialect: { ...form.dialect!, [k]: v } }))}</div>
          ))}
        </div>
      )}
      <p className="vf-note">
        The vendor's key is the secret named after it, as <span className="mono">bobr vendor add</span> sets it. Store it in the next step,
        or from the CLI: <span className="mono">bobr vendor key set {name || '<name>'} --value -</span>.
      </p>
      {problem?.at === now && <p className="field-err" role="alert">{problem.message}</p>}
      <div className="rg-acts">
        <Button variant="primary" onClick={go}>Continue</Button>
      </div>
    </div>
  );
}
