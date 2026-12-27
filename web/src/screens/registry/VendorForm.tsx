// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The vendor form: New vendor and Edit in one drawer (ObjectEditor), with every field of a vendor: where
// its calls go and how they are signed, its key as a secret, static headers and query, the dialect of an
// OpenAI-compatible host, its privacy claim, and the catalog, upstream, batch and traces blocks, which start
// closed. A mapped vendor's call types and samples are the Mapping drawer's form part (MappingFields in
// VendorMapping.tsx), drawn here too, so a new mapped vendor gets its first call type in the same form. Every
// change goes through patch, so a field the form does not show (a key a later release adds) is written back as
// it was. DialectFields and PrivacyClaimFields are exported for a route entry's own dialect and claim. Styled
// by vendor-form.css.
import './vendor-form.css';
import { type ReactElement, type ReactNode, type RefObject, useEffect, useId, useRef, useState } from 'react';
import { ApiError } from '../../api/client';
import type { ApiObject, ModelSpec, VendorSpec } from '../../api/types';
import { count } from '../../lib/format';
import { patch, specKey, unlessDefault, useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { CodeField, jsonProblem } from '../../ui/CodeField';
import { MultiSelect } from '../../ui/Combobox';
import { KeyValueRows, NumberField, RowList, Section, Select, Switch, TextArea } from '../../ui/form';
import { Field, Panel } from '../../ui/kit';
import { type FormContext, ObjectEditor, type Problem, useFormProblem } from '../../ui/ObjectEditor';
import { SecretField } from '../../ui/pickers';
import { RULE_KINDS, RULE_WORDS, RULES } from '../upstream/rules';
import type { VendorPrivacy } from './registry';
import { MappingFields, mappingProblems } from './VendorMapping';
import type { AdapterInfo } from './VendorPreset';
import { AUTH_WORDS, CLAIM_LEVELS, DIALECT, DIALECT_LABEL, PLATFORM_WORDS, PLATFORMS } from './vendorWords';

type Dialect = NonNullable<VendorSpec['dialect']>;
type DialectKey = keyof Dialect;
type Catalog = NonNullable<VendorSpec['catalog']>;
type Upstream = NonNullable<VendorSpec['upstream']>;
type Batch = NonNullable<VendorSpec['batch']>;
type BatchText = 'upload_path' | 'file_purpose' | 'file_name_field';
type BatchNumber = Exclude<keyof Batch, 'api' | BatchText>;
type Text = Record<string, string>;
type TextKey = 'key_header' | 'region' | 'service' | 'project' | 'otel_provider';

const NAME_HINT = "Like openai-main: the name a model's route uses.";
const INITIAL: VendorSpec = { adapter: 'openai', base_url: '' };
const EMPTY: Text = {};
// ABSENT stands for an absent value in a select, whose options each need a value.
const ABSENT = '-';
const MAX_QUERY = 16;
const MAX_REGIONS = 16;
const MAX_MAP = 1000;
const MAX_WINDOW = 168;
const OTEL = /^[a-z][a-z0-9._]{0,63}$/;
const BAD_URL = 'Base URL: an http or https address with no login, query or fragment, like https://api.example.com/v1.';

const PRICES = [{ value: 'catalog', label: 'From the catalog' }, { value: 'manual', label: 'Set by hand only' }];
const RULE_OPTIONS = [{ value: ABSENT, label: "The project's rule" }, ...RULES.map((r) => ({ value: r, label: RULE_WORDS[r] }))];
const BATCH_APIS = [{ value: ABSENT, label: "The adapter's own" }, { value: 'openai', label: 'openai' }, { value: 'anthropic', label: 'anthropic' }];
const BATCH_NUMBERS: { key: BatchNumber; label: string; hint: string; unit?: string; max?: number }[] = [
  { key: 'max_rows', label: 'Rows per batch', hint: "0 means the API's own limit.", unit: 'rows' },
  { key: 'max_bytes', label: 'Bytes per batch', hint: "0 means the API's own limit.", unit: 'bytes' },
  { key: 'max_active', label: 'Batches in flight', hint: '0 means 20.' },
  { key: 'queued_tokens', label: 'Queued input tokens', hint: '0 means no cap.', unit: 'tokens' },
  { key: 'window_hours', label: 'Completion window', hint: '0 means 24; the anthropic API takes only 24.', unit: 'hours', max: MAX_WINDOW },
  { key: 'expected_minutes', label: 'Assumed turnaround', hint: '0 means the window, until 10 batches are measured.', unit: 'minutes' },
  { key: 'cancel_minutes', label: 'Cancel takes', hint: '0 means 10.', unit: 'minutes' },
];
// BATCH_TEXTS are the openai batch API's upload fields, for a host whose files endpoint differs from OpenAI's.
const BATCH_TEXTS: { key: BatchText; label: string; hint: string; placeholder?: string }[] = [
  { key: 'upload_path', label: 'Upload path', hint: 'Where the batch file is uploaded, under the base URL. Empty means /files.', placeholder: '/files' },
  { key: 'file_purpose', label: 'Upload purpose', hint: "The upload's purpose field. Empty means batch.", placeholder: 'batch' },
  { key: 'file_name_field', label: 'File name field', hint: "A form field holding the file's name, for a host that asks for one. Empty sends none." },
];
const UPLOAD_PATH = /^\/[A-Za-z0-9/._-]{1,127}$/;
const FORM_NAME = /^[a-z0-9_-]{1,64}$/;
// The fields of each closed section: a problem that names one opens it.
const CATALOG_FIELDS = ['catalog.provider', 'catalog.list', 'catalog.prices', 'catalog.templates', 'catalog.map'];
const UPSTREAM_FIELDS = RULE_KINDS.map((k) => `upstream.${k.kind}`);
const BATCH_FIELDS = ['batch', 'batch.api', ...BATCH_NUMBERS.map((f) => `batch.${f.key}`), ...BATCH_TEXTS.map((f) => `batch.${f.key}`)];

const nonEmpty = <T extends object>(o: T): T | undefined => (Object.keys(o).length ? o : undefined);
const hasMapped = (d: VendorSpec) => Object.keys(d.mapping ?? {}).length > 0 || (d.samples ?? []).length > 0;

// shownFor says which connection fields a vendor's adapter, signing and platform take.
function shownFor(d: VendorSpec) {
  const auth = d.auth || 'header';
  const vertex = d.platform === 'vertex';
  return {
    keyHeader: auth === 'header',
    platform: d.adapter in PLATFORMS,
    region: auth === 'aws_sigv4' || vertex || (d.base_url ?? '').includes('{region}'),
    service: auth === 'aws_sigv4',
    project: vertex || auth === 'google_service_account',
  };
}

// tidy drops what the adapter, signing or platform a person just picked does not take, so a field the
// form hides is not sent: a key header with AWS signing, a region with neither AWS nor Vertex.
function tidy(d: VendorSpec, adapters: AdapterInfo[]): VendorSpec {
  const info = adapters.find((a) => a.name === d.adapter);
  const out = info && d.auth && d.auth !== 'header' && !info.auth.includes(d.auth) ? patch(d, { auth: undefined }) : d;
  const s = shownFor(out);
  return patch(out, {
    ...(!s.keyHeader && { key_header: undefined }),
    ...(!s.platform && { platform: undefined }),
    ...(!s.region && { region: undefined }),
    ...(!s.service && { service: undefined }),
    ...(!s.project && { project: undefined }),
    ...(out.adapter === 'anthropic' && { max_tokens_field: undefined }),
    ...(info && !info.dialects && { dialect: undefined }),
  });
}

function urlProblem(raw: string): string | undefined {
  if (!raw.trim()) return "Base URL: enter where bobr sends this vendor's calls, like https://api.example.com/v1.";
  let u: URL;
  try {
    u = new URL(raw);
  } catch {
    return BAD_URL;
  }
  return !/^https?:$/.test(u.protocol) || u.username || u.password || /[?#]/.test(raw) ? BAD_URL : undefined;
}

// vendorReady is whether a new vendor's always-required fields are filled, so Review and create can run: the
// adapter and the base URL, which the server asks of every vendor. What depends on other fields (a region with
// AWS signing, a mapped vendor's call types) is said on the press, by vendorProblem.
export const vendorReady = (d: VendorSpec): boolean => !!d.adapter && (d.base_url ?? '').trim() !== '';

// vendorProblem is every problem the server would refuse, said before any request, in the form's order,
// so the person fixes them in one pass. Each field gets its first problem only.
export function vendorProblem(d: VendorSpec, adapters: AdapterInfo[]): Problem[] {
  const out: { field: string; message: string }[] = [];
  const add = (field: string, message: string) => {
    if (!out.some((q) => q.field === field)) out.push({ field, message });
  };
  const info = adapters.find((a) => a.name === d.adapter);
  if (!d.adapter) add('adapter', 'Pick the adapter: the API format the vendor speaks.');
  if (d.adapter && d.adapter !== 'mapped' && hasMapped(d)) {
    add('adapter', "Adapter: this vendor's call types and samples work only with the mapped adapter. Pick mapped again, or remove each call type under Call types.");
  }
  if (d.adapter === 'mapped') for (const q of mappingProblems(d)) add(q.field, q.message);
  // A preset's base URL holds {region} until the region fills it. Once the person edits the base URL it no
  // longer follows the region, so with a region set, a {region} left in it is the base URL's to fix.
  const templated = (d.base_url ?? '').includes('{region}');
  const url = templated ? undefined : urlProblem(d.base_url ?? '');
  if (url) add('base_url', url);
  if (templated && d.region) add('base_url', `Base URL: replace {region} with the region, ${d.region}.`);
  const auth = d.auth || 'header';
  const keyHeader = (d.key_header || info?.key_header || 'Authorization').toLowerCase();
  for (const name of Object.keys(d.headers ?? {})) {
    const lower = name.toLowerCase();
    if (lower.startsWith('x-bobr-')) add('headers', `Static headers: remove ${name}. bobr sets the X-Bobr-* headers itself.`);
    else if (auth !== 'header' && lower === 'authorization') add('headers', `Static headers: remove ${name}. ${AUTH_WORDS[auth] ?? auth} signing signs the request with it.`);
    else if (lower === keyHeader) add('headers', `Static headers: ${name} carries the vendor's key. Remove it: store the key as a secret and name it in Key.`);
  }
  if (Object.keys(d.query ?? {}).length > MAX_QUERY) add('query', `Static query: at most ${MAX_QUERY} parameters.`);
  if (templated && !d.region) add('region', 'Region: required, the base URL takes it in place of {region}.');
  if (!d.region && auth === 'aws_sigv4') add('region', 'Region: required with AWS signing.');
  if (!d.region && d.platform === 'vertex') add('region', 'Region: required with Vertex AI.');

  for (const q of privacyClaimProblems(d.privacy, 'privacy')) add(q.field, q.message);

  for (const [i, t] of (d.catalog?.templates ?? []).entries()) {
    if (!t.labs?.length) add('catalog.templates', `Id template ${i + 1}: name at least one lab.`);
    const parts = (t.template ?? '').split('{model}');
    if (parts.length !== 2 || /[{}]/.test(parts.join(''))) {
      add('catalog.templates', `Id template ${i + 1}: the template holds {model} once and no other brace, like acme-{model}.`);
    }
  }
  if (Object.keys(d.catalog?.map ?? {}).length > MAX_MAP) add('catalog.map', `Id map: at most ${count(MAX_MAP)} ids.`);

  const b = d.batch;
  if (b) {
    for (const f of BATCH_NUMBERS) if ((b[f.key] ?? 0) < 0) add(`batch.${f.key}`, `${f.label}: 0 or more.`);
    if ((b.window_hours ?? 0) > MAX_WINDOW) add('batch.window_hours', `Completion window: at most ${MAX_WINDOW} hours.`);
    else if ((b.api || d.adapter) === 'anthropic' && b.window_hours && b.window_hours !== 24) {
      add('batch.window_hours', 'Completion window: the anthropic batch API takes only 24 hours. Enter 24, or 0 for the default.');
    }
    const api = b.api || d.adapter;
    for (const f of BATCH_TEXTS) {
      if (b[f.key] && api !== 'openai') add(`batch.${f.key}`, `${f.label}: only the openai batch API takes it. Pick openai as the batch API, or clear it.`);
    }
    if (b.upload_path && (!UPLOAD_PATH.test(b.upload_path) || b.upload_path.includes('..'))) {
      add('batch.upload_path', 'Upload path: a path such as /files/upload: a leading /, then letters, digits, /, -, _ and ., no "..", at most 128 characters.');
    }
    if (b.file_purpose && !FORM_NAME.test(b.file_purpose)) add('batch.file_purpose', 'Upload purpose: 1 to 64 characters of a-z, 0-9, - and _.');
    if (b.file_name_field && !FORM_NAME.test(b.file_name_field)) add('batch.file_name_field', 'File name field: 1 to 64 characters of a-z, 0-9, - and _.');
    else if (b.file_name_field === 'file' || b.file_name_field === 'purpose') {
      add('batch.file_name_field', 'File name field: not file or purpose, which the upload already sends.');
    }
  }
  if (d.otel_provider && !OTEL.test(d.otel_provider)) {
    add('otel_provider', 'Span provider name: lowercase letters, digits, dots and underscores, starting with a letter, like openai or aws.bedrock.');
  }
  return out;
}

// batchUsers are the models whose route has a Batch entry on vendor.
export function batchUsers(models: ApiObject[], vendor: string): string[] {
  return models.filter((o) => ((o.spec as unknown as ModelSpec).route ?? []).some((t) => (t.vendors ?? []).some((v) => v.vendor === vendor && v.lane === 'batch')))
    .map((o) => o.name);
}

// ---- The form.

// VendorEditor creates a vendor, or edits object. It reads the adapters first, for the adapter list and
// what each takes. name fixes a new vendor's name; initial is a new vendor's starting spec. focus 'privacy'
// puts the focus on the Privacy section when the drawer opens, for the list's Privacy button. With
// onDeleted, a stored vendor has Delete in the More menu; a vendor a model's route uses is refused, and the
// server's answer, which names the models, shows as it is.
export function VendorEditor(p: {
  object?: ApiObject;
  name?: string;
  initial?: VendorSpec;
  focus?: 'privacy';
  onClose(): void;
  onSaved(saved: ApiObject): void;
  onDeleted?(): void;
}): ReactElement {
  const { object, focus } = p;
  const adapters = useApi<AdapterInfo[]>('/admin/v1/adapters');
  const models = useObjects('model');
  const titleId = useId();
  const root = useRef<HTMLDivElement>(null);
  const ready = adapters.data !== undefined || adapters.error !== undefined;

  // The server takes a vendor with batch off while routes still have Batch entries on it, and batch jobs
  // then skip those entries: the review names the models, so nothing is stranded unseen.
  const batchNotice = (before: VendorSpec | undefined, after: VendorSpec) => {
    if (!object || !before?.batch || after.batch) return undefined;
    const users = batchUsers(models.data ?? [], object.name);
    if (!users.length) return undefined;
    return (
      <>
        {users.length === 1 ? 'Model ' : 'Models '}
        {users.map((m, i) => <span key={m}>{i > 0 && ', '}<span className="mono">{m}</span></span>)}
        {users.length === 1 ? ' has' : ' have'} Batch entries on {object.name}. With batch off, batch jobs skip them: move them to another
        vendor or lane in each model's route, or keep batch on.
      </>
    );
  };
  if (!ready) {
    return (
      <Panel size="wide" modal initialFocus="title" className="oe" aria-labelledby={titleId} onClose={p.onClose}
        title={(
          <span id={titleId} className="oe-title">
            {object ? <><span className="oe-kind">vendor</span> <span className="mono">{object.name}</span></> : 'New vendor'}
          </span>
        )}>
        <div className="oe-scroll"><p className="vf-hint">Loading the adapters</p></div>
      </Panel>
    );
  }
  const list = adapters.data ?? [];
  return (
    <ObjectEditor<VendorSpec> kind="vendor" noun="vendor" object={object} name={p.name} wide initial={p.initial ? tidy(p.initial, list) : INITIAL}
      nameHint={NAME_HINT} ready={vendorReady}
      problem={(d) => {
        const all = vendorProblem(d, list);
        return all.length ? all : undefined;
      }} notice={batchNotice} onClose={p.onClose}
      onSaved={(saved) => {
        p.onSaved(saved);
        p.onClose();
      }}
      onDeleted={p.onDeleted && (() => {
        p.onDeleted!();
        p.onClose();
      })}>
      {(draft, set, ctx) => (
        <div ref={root} className="vf">
          <VendorFields draft={draft} set={set} ctx={ctx} adapters={list} listError={adapters.error} />
          {focus === 'privacy' && <FocusOn field="privacy.zdr" root={root} />}
        </div>
      )}
    </ObjectEditor>
  );
}

// FocusOn puts the focus in the select of field when the form draws, scrolled into view. It sits inside the
// drawer, so its effect runs before the drawer's own first focus, which then leaves the focus where it is. In
// development React runs a new drawer's effects twice: this runs again too, before the drawer's, so the focus
// stays on field. An effect of VendorEditor's, outside the drawer, would not run again and lose it.
function FocusOn({ field, root }: { field: string; root: RefObject<HTMLElement | null> }): null {
  useEffect(() => {
    const at = root.current?.querySelector<HTMLElement>(`[data-field="${field}"] select`);
    at?.scrollIntoView?.({ block: 'center' });
    at?.focus({ preventScroll: true });
  }, [field, root]);
  return null;
}

function VendorFields({ draft, set, ctx, adapters, listError }: {
  draft: VendorSpec;
  set(next: VendorSpec): void;
  ctx: FormContext<VendorSpec>;
  adapters: AdapterInfo[];
  listError: unknown;
}): ReactElement {
  const err = ctx.errorFor;
  const info = adapters.find((a) => a.name === draft.adapter);
  const auth = draft.auth || 'header';
  const shown = shownFor(draft);
  const auths = [...new Set(['header', ...(info?.auth ?? [])])];
  const platforms = PLATFORMS[draft.adapter] ?? [];
  const c = draft.catalog ?? {};
  const u = draft.upstream ?? {};
  const b = draft.batch ?? {};

  const up = (changes: Partial<VendorSpec>) => set(patch(draft, changes));
  // retidy is up for the adapter, signing and platform, which decide what the other fields may hold.
  const retidy = (changes: Partial<VendorSpec>) => set(tidy(patch(draft, changes), adapters));
  const setCatalog = (changes: Partial<Catalog>) => up({ catalog: nonEmpty(patch(c, changes)) });
  const setUpstream = (changes: Partial<Upstream>) => up({ upstream: nonEmpty(patch(u, changes)) });
  const setBatch = (changes: Partial<Batch>) => up({ batch: patch(b, changes) });

  const text = (key: TextKey, label: string, hint: string, placeholder?: string) => (
    <Field label={label} hint={hint} data-field={key} error={err(key)}>
      <input className="input mono" value={draft[key] ?? ''} placeholder={placeholder} autoComplete="off" spellCheck={false}
        onChange={(e) => up({ [key]: e.target.value.trim() || undefined } as Partial<VendorSpec>)} />
    </Field>
  );
  const typesOf = (a: AdapterInfo) => (a.types.length ? a.types.join(', ') : 'types from its mappings');

  return (
    <>
      <Section title="Connection" hint="Where bobr sends this vendor's calls and how it signs them.">
        <Field label="Adapter" data-field="adapter" error={err('adapter')}
          hint={listError === undefined ? 'The API format the vendor speaks.'
            : `The API format the vendor speaks. The adapter list could not be read (${listError instanceof ApiError ? listError.message : 'no answer'}).`}>
          <Select value={draft.adapter} options={adapters.map((a) => ({ value: a.name, label: `${a.name} (${typesOf(a)})` }))}
            onChange={(v) => retidy({ adapter: v })} />
        </Field>
        <Field label="Base URL" hint="Like https://api.example.com/v1." data-field="base_url" error={err('base_url')}>
          <input className="input mono" value={draft.base_url ?? ''} placeholder="https://" autoComplete="off" spellCheck={false}
            onChange={(e) => up({ base_url: e.target.value.trim() })} />
        </Field>
        <Field label="Key" hint="The secret that holds the vendor's API key. Store a new one here; its value is never shown again." data-field="key_ref"
          error={err('key_ref')}>
          <SecretField value={draft.key_ref ?? null} suggestedName={ctx.name ? `${ctx.name}-key` : undefined}
            onChange={(name) => up({ key_ref: name ?? undefined })} />
        </Field>
        {(auths.length > 1 || auth !== 'header') && (
          <Field label="Signing" hint="How a request is signed. Header sends the key in a header." data-field="auth" error={err('auth')}>
            <Select value={auth} options={auths.map((a) => ({ value: a, label: AUTH_WORDS[a] ?? a }))}
              onChange={(v) => retidy({ auth: v === 'header' ? undefined : v })} />
          </Field>
        )}
        {shown.keyHeader && text('key_header', 'Key header',
          `The header that carries the key. Empty uses the adapter's own (${info?.key_header || 'Authorization: Bearer'}).`, info?.key_header || 'Authorization')}
        {shown.platform && (
          <Field label="Platform" hint="Where the model runs: the vendor's own API, or Google's Vertex AI." data-field="platform" error={err('platform')}>
            <Select value={draft.platform ?? (platforms.some(([v]) => v === '') ? ABSENT : '')} placeholder="Pick a platform"
              options={platforms.map(([v, l]) => ({ value: v || ABSENT, label: PLATFORM_WORDS[v] ?? l }))}
              onChange={(v) => retidy({ platform: v === ABSENT ? undefined : v })} />
          </Field>
        )}
        {shown.region && text('region', 'Region', 'Required with AWS signing and with Vertex.', auth === 'aws_sigv4' ? 'us-east-1' : 'us-central1')}
        {shown.service && text('service', 'AWS service', 'Empty means bedrock.', 'bedrock')}
        {shown.project && text('project', 'Google project', "Empty means the service account's own.")}
        <Field label="Static headers" hint="Sent on every request. Not secret: anyone with read access sees them. The key never goes here."
          data-field="headers" error={err('headers')}>
          <KeyValueRows value={draft.headers ?? EMPTY} keyLabel="Header" valueLabel="Value" addLabel="Add header"
            onChange={(r) => up({ headers: nonEmpty(r) })} />
        </Field>
        <Field label="Static query" hint={`Query parameters sent on every request, at most ${MAX_QUERY}.`} data-field="query" error={err('query')}>
          <KeyValueRows value={draft.query ?? EMPTY} keyLabel="Parameter" valueLabel="Parameter value" addLabel="Add parameter"
            onChange={(r) => up({ query: nonEmpty(r) })} />
        </Field>
        {draft.adapter !== 'anthropic' && (
          <div data-field="max_tokens_field">
            <Switch label="Send the limit as max_completion_tokens" hint="For OpenAI models that refuse max_tokens."
              checked={draft.max_tokens_field === 'max_completion_tokens'}
              onChange={(on) => up({ max_tokens_field: on ? 'max_completion_tokens' : undefined })} />
          </div>
        )}
      </Section>

      {/* A mapped vendor's call types and samples; also shown while another adapter is picked, to remove them. */}
      {(draft.adapter === 'mapped' || hasMapped(draft)) && <MappingFields draft={draft} set={set} ctx={ctx} />}

      {info?.dialects && (
        <Section title="Dialect" hint="How an OpenAI-compatible host differs from OpenAI. Each field starts at its default.">
          <DialectFields value={draft.dialect} at="dialect" errorFor={err} stored={ctx.stored?.dialect} onChange={(dialect) => up({ dialect })} />
        </Section>
      )}

      <Section title="Privacy" hint="What the vendor offers about where data goes, with your evidence. bobr never infers a claim.">
        <PrivacyClaimFields value={draft.privacy} at="privacy" errorFor={err} onChange={(next) => up({ privacy: nonEmpty(next) })} />
      </Section>

      <Fold title="Catalog" hint="How the model catalog knows this vendor." badge={draft.catalog && 'Set'} fields={CATALOG_FIELDS} ctx={ctx}>
        <div className="vf-row">
          <Field label="Provider" hint="The catalog provider whose offers it serves." data-field="catalog.provider" error={err('catalog.provider')}>
            <input className="input mono" value={c.provider ?? ''} autoComplete="off" spellCheck={false}
              onChange={(e) => setCatalog({ provider: e.target.value.trim() || undefined })} />
          </Field>
          <Field label="Lister" hint="Empty uses the one named like the adapter; off lists nothing." data-field="catalog.list" error={err('catalog.list')}>
            <input className="input mono" value={c.list ?? ''} placeholder={draft.adapter} autoComplete="off" spellCheck={false}
              onChange={(e) => setCatalog({ list: e.target.value.trim() || undefined })} />
          </Field>
          <Field label="Prices" hint="Where its models' prices come from." data-field="catalog.prices" error={err('catalog.prices')}>
            <Select value={c.prices || 'catalog'} options={PRICES}
              onChange={(v) => setCatalog({ prices: unlessDefault(ctx.stored?.catalog, 'prices', v, 'catalog') as Catalog['prices'] })} />
          </Field>
        </div>
        <Field label="Id templates" data-field="catalog.templates" error={err('catalog.templates')}
          hint="For a vendor that lists a lab's model ids as they are or with a prefix. A template holds {model} once, like acme-{model}.">
          <RowList label="Id templates" rows={c.templates ?? []} blank={() => ({ labs: [], template: '' })} addLabel="Add a template"
            onChange={(rows) => setCatalog({ templates: rows.length ? rows : undefined })}
            render={(t, setRow, i) => (
              <div className="vf-tpl">
                {/* Its own data-field, so a lab typed but not added is a problem of this row, said once by its own line. */}
                <MultiSelect aria-label={`Labs ${i + 1}`} data-field={`catalog.templates.${i}.labs`} value={t.labs ?? []} options={[]} allowCustom
                  placeholder="Type a lab" emptyText="Type a lab and press Enter." onChange={(labs) => setRow({ ...t, labs })} />
                <input className="input mono" aria-label={`Template ${i + 1}`} value={t.template ?? ''} placeholder="acme-{model}" autoComplete="off"
                  spellCheck={false} onChange={(e) => setRow({ ...t, template: e.target.value })} />
              </div>
            )} />
        </Field>
        <Field label="Id map" hint={`A listed id to its identity, as <lab>/<model>. It wins over every other rule. At most ${count(MAX_MAP)}.`}
          data-field="catalog.map" error={err('catalog.map')}>
          <KeyValueRows value={c.map ?? EMPTY} keyLabel="Listed id" valueLabel="Identity" addLabel="Add an id" onChange={(r) => setCatalog({ map: nonEmpty(r) })} />
        </Field>
      </Fold>

      <Fold title="Upstream changes" badge={draft.upstream && 'Set'} fields={UPSTREAM_FIELDS} ctx={ctx}
        hint="What bobr does with a change it finds at this vendor. A kind on the project's rule follows the project settings.">
        <div className="vf-two">
          {RULE_KINDS.map((k) => (
            <Field key={k.kind} label={k.label} data-field={`upstream.${k.kind}`} error={err(`upstream.${k.kind}`)}>
              <Select value={u[k.kind] ?? ABSENT} options={RULE_OPTIONS}
                onChange={(v) => setUpstream({ [k.kind]: v === ABSENT ? undefined : v })} />
            </Field>
          ))}
        </div>
      </Fold>

      <Fold title="Batch" badge={draft.batch && 'On'} fields={BATCH_FIELDS} ctx={ctx}
        hint="The vendor's batch API: cheaper, slower calls in bulk. Without it, batch jobs skip this vendor's Batch entries in a model's route.">
        <div data-field="batch">
          <Switch label="Takes batch jobs" checked={draft.batch !== undefined} onChange={(on) => up({ batch: on ? ctx.stored?.batch ?? {} : undefined })} />
        </div>
        {draft.batch && (
          <>
            <Field label="Batch API" hint="Which batch API the vendor speaks." data-field="batch.api" error={err('batch.api')}>
              <Select value={b.api || ABSENT} options={BATCH_APIS} onChange={(v) => setBatch({ api: v === ABSENT ? undefined : (v as Batch['api']) })} />
            </Field>
            <div className="vf-row">
              {BATCH_NUMBERS.map((f) => (
                <Field key={f.key} label={f.label} hint={f.hint} data-field={`batch.${f.key}`} error={err(`batch.${f.key}`)}>
                  <NumberField value={b[f.key] ?? null} integer min={0} max={f.max} unit={f.unit} onChange={(v) => setBatch({ [f.key]: v ?? undefined })} />
                </Field>
              ))}
            </div>
            {/* The upload fields are the openai batch API's: shown for it, and while one holds a value, so it can be cleared. */}
            {(b.api || draft.adapter) === 'openai' || b.upload_path || b.file_purpose || b.file_name_field ? (
              <div className="vf-row">
                {BATCH_TEXTS.map((f) => (
                  <Field key={f.key} label={f.label} hint={f.hint} data-field={`batch.${f.key}`} error={err(`batch.${f.key}`)}>
                    <input className="input mono" value={b[f.key] ?? ''} placeholder={f.placeholder} autoComplete="off" spellCheck={false}
                      onChange={(e) => setBatch({ [f.key]: e.target.value.trim() || undefined })} />
                  </Field>
                ))}
              </div>
            ) : null}
          </>
        )}
      </Fold>

      <Fold title="Traces" hint="How this vendor's calls are named in the spans bobr exports." badge={draft.otel_provider && 'Set'} fields={['otel_provider']}
        ctx={ctx}>
        {text('otel_provider', 'Span provider name',
          "The gen_ai.provider.name of this vendor's spans, like openai or aws.bedrock. Empty means the adapter's name.", draft.adapter)}
      </Fold>
    </>
  );
}

// DialectFields draws a dialect's selects, one a field. On a vendor each select starts at the field's default,
// and a default is left out of the spec unless the stored spec holds it. On a route entry, inherit is the
// vendor's own dialect: each select starts with "Same as the vendor", which leaves the field out so the vendor's
// value applies (a route entry's dialect overrides the vendor's field by field). A value the app does not know
// stays in its select.
export function DialectFields({ value, onChange, at, errorFor, stored, inherit, disabled }: {
  value: Dialect | undefined;
  onChange(next: Dialect | undefined): void;
  at: string;
  errorFor(field: string): string | undefined;
  stored?: Dialect;
  inherit?: Dialect;
  disabled?: boolean;
}): ReactElement {
  const d = value ?? {};
  const words = (k: DialectKey, v: string) => DIALECT[k].find(([x]) => x === v)?.[1] ?? v;
  const set = (k: DialectKey, picked: string) => {
    const v = picked === ABSENT ? '' : picked;
    const next = inherit ? patch(d, { [k]: v || undefined }) : patch(d, { [k]: unlessDefault(stored, k, v, DIALECT[k][0][0]) });
    onChange(Object.keys(next).length ? next : undefined);
  };
  return (
    <div className="vf-row vf-two-up">
      {(Object.keys(DIALECT_LABEL) as DialectKey[]).map((k) => {
        const options = inherit
          ? [
            { value: ABSENT, label: `Same as the vendor: ${words(k, inherit[k] ?? DIALECT[k][0][0])}` },
            ...DIALECT[k].filter(([v]) => v !== '').map(([v, l]) => ({ value: v, label: l })),
          ]
          : DIALECT[k].map(([v, l], i) => ({ value: v || ABSENT, label: i === 0 ? `${l} (default)` : l }));
        const current = inherit ? d[k] || ABSENT : (d[k] ?? DIALECT[k][0][0]) || ABSENT;
        if (!options.some((o) => o.value === current)) options.push({ value: current, label: current });
        return (
          <Field key={k} label={DIALECT_LABEL[k]} data-field={`${at}.${k}`} error={errorFor(`${at}.${k}`)}>
            <Select value={current} options={options} disabled={disabled} onChange={(v) => set(k, v)} />
          </Field>
        );
      })}
    </div>
  );
}

// ---- A privacy claim: a vendor's own, or a route entry's.

const RESERVED = ['authorization', 'x-api-key', 'content-type', 'content-length', 'host'];
const NOT_OBJECT = 'Write a JSON object, like {"zdr": true}.';

// bodyText is a request body as its code field shows it; '' for none.
const bodyText = (b: Record<string, unknown> | undefined) => (b && Object.keys(b).length ? JSON.stringify(b, null, 2) : '');

// readBody reads the request body's code field: the object it holds (none when empty), or why it is not one.
function readBody(text: string): { body?: Record<string, unknown> } | { error: string } {
  if (!text.trim()) return {};
  const bad = jsonProblem(text);
  if (bad) return { error: bad };
  const v: unknown = JSON.parse(text);
  return v !== null && typeof v === 'object' && !Array.isArray(v) ? { body: v as Record<string, unknown> } : { error: NOT_OBJECT };
}

// privacyClaimProblems is what the server would refuse in a privacy claim whose fields sit under at ('privacy' on a
// vendor, 'route.0.vendors.1.privacy' on a route entry), said before any request.
export function privacyClaimProblems(p: VendorPrivacy | undefined, at: string): { field: string; message: string }[] {
  if (!p) return [];
  const out: { field: string; message: string }[] = [];
  const levels = [p.zdr, p.no_training];
  if (levels.includes('account') && !p.evidence?.trim()) {
    out.push({ field: `${at}.evidence`, message: 'An Account claim needs evidence: name the source and the date you checked it, or say the claim is assumed and not proven.' });
  }
  if (levels.includes('request') && !Object.keys(p.request?.headers ?? {}).length && !Object.keys(p.request?.body ?? {}).length) {
    out.push({ field: `${at}.request.headers`, message: 'An On request claim needs a request header or body field: what a call sends to ask the vendor for it.' });
  }
  for (const name of Object.keys(p.request?.headers ?? {})) {
    const lower = name.toLowerCase();
    if (RESERVED.includes(lower) || lower.startsWith('x-bobr-')) {
      out.push({ field: `${at}.request.headers`, message: `Request headers: remove ${name}. It carries the key or bobr sets it.` });
    }
  }
  if ((p.regions?.length ?? 0) > MAX_REGIONS) out.push({ field: `${at}.regions`, message: `Regions: at most ${MAX_REGIONS}.` });
  return out;
}

// PrivacyClaimFields draws a privacy claim. onChange gets the claim with empty parts left out ({} when nothing
// is declared). A level other than On request drops the request fields when the other level is not On request
// either. The request body is a JSON object in a code field: while its text is not one, the review waits.
export function PrivacyClaimFields({ value, onChange, at, errorFor, disabled }: {
  value: VendorPrivacy | undefined;
  onChange(next: VendorPrivacy): void;
  at: string;
  errorFor(field: string): string | undefined;
  disabled?: boolean;
}): ReactElement {
  const p = value ?? {};
  const onRequest = p.zdr === 'request' || p.no_training === 'request';
  const body = p.request?.body;
  const [text, setText] = useState(() => bodyText(body));
  const read = readBody(text);
  // The claim changed from outside this field (Load the latest version, a level that dropped the request): show its body.
  if (!('error' in read) && specKey(read.body ?? {}) !== specKey(body ?? {})) setText(bodyText(body));
  // Text that is not JSON: the CodeField says why and holds the review itself. JSON that is not an object: this does.
  const notObject = 'error' in read && read.error === NOT_OBJECT;
  useFormProblem(onRequest && notObject ? { field: `${at}.request.body`, message: `Request body: ${NOT_OBJECT}` } : undefined);

  const setClaim = (changes: Partial<VendorPrivacy>) => onChange(patch(p, changes));
  const setRequest = (changes: Partial<NonNullable<VendorPrivacy['request']>>) => setClaim({ request: nonEmpty(patch(p.request ?? {}, changes)) });
  const setLevel = (key: 'zdr' | 'no_training', v: string) => {
    const level = (v === ABSENT ? undefined : v) as VendorPrivacy['zdr'];
    const other = key === 'zdr' ? p.no_training : p.zdr;
    setClaim({ [key]: level, ...(level !== 'request' && other !== 'request' && { request: undefined }) });
  };
  const levels = CLAIM_LEVELS.map(([v, l]) => ({ value: v || ABSENT, label: l }));

  return (
    <>
      <div className="vf-two">
        <Field label="Zero data retention" data-field={`${at}.zdr`} error={errorFor(`${at}.zdr`)}>
          <Select value={p.zdr || ABSENT} options={levels} disabled={disabled} onChange={(v) => setLevel('zdr', v)} />
        </Field>
        <Field label="No training" data-field={`${at}.no_training`} error={errorFor(`${at}.no_training`)}>
          <Select value={p.no_training || ABSENT} options={levels} disabled={disabled} onChange={(v) => setLevel('no_training', v)} />
        </Field>
      </div>
      <Field label="Regions" hint="Where the vendor processes data, like eu-west-1. None declared means unknown." data-field={`${at}.regions`}
        error={errorFor(`${at}.regions`)}>
        <MultiSelect value={p.regions ?? []} options={[]} allowCustom max={MAX_REGIONS} placeholder="Type a region" disabled={disabled}
          emptyText="Type a region and press Enter." onChange={(r) => setClaim({ regions: r.length ? r : undefined })} />
      </Field>
      <Field label="Evidence" data-field={`${at}.evidence`} error={errorFor(`${at}.evidence`)}
        hint="Name the source and the date you checked it (a contract and its section, a settings page), or say the claim is assumed and not proven. Needed for an account claim.">
        <TextArea value={p.evidence ?? ''} disabled={disabled} onChange={(t) => setClaim({ evidence: t || undefined })} />
      </Field>
      {onRequest && (
        <>
          <Field label="Request headers" hint="Sent to the vendor on a call that needs an On request claim." data-field={`${at}.request.headers`}
            error={errorFor(`${at}.request.headers`)}>
            <KeyValueRows value={p.request?.headers ?? EMPTY} keyLabel="Request header" valueLabel="Request header value"
              addLabel="Add request header" onChange={(r) => setRequest({ headers: nonEmpty(r) })} />
          </Field>
          <div data-field={`${at}.request.body`}>
            <CodeField label="Request body" rows={4} value={text} disabled={disabled}
              hint='A JSON object added to the request body on a call that needs an On request claim, like {"zdr": true}.'
              error={errorFor(`${at}.request.body`) ?? (notObject ? NOT_OBJECT : undefined)}
              onChange={(t) => {
                setText(t);
                const r = readBody(t);
                if (!('error' in r)) setRequest({ body: r.body && Object.keys(r.body).length ? r.body : undefined });
              }} />
          </div>
        </>
      )}
    </>
  );
}

// Fold is the kit's folded Section, closed at first, for a block most vendors leave alone. It opens when a problem
// names one of its fields, so the editor can show that field. badge says, while it is closed, that the block holds
// something.
function Fold({ title, hint, badge, fields, ctx, children }: {
  title: string;
  hint: string;
  badge?: string;
  fields: string[];
  ctx: FormContext<VendorSpec>;
  children: ReactNode;
}): ReactElement {
  const [open, setOpen] = useState(false);
  const named = fields.some((f) => ctx.errorFor(f) !== undefined);
  if (named && !open) setOpen(true);
  return <Section title={title} hint={hint} fold open={open || named} onOpenChange={setOpen} foldNote={badge}>{children}</Section>;
}
