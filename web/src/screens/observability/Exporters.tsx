// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Exporters tab: each exporter with its health merged across processes, Send test, the sheet
// that adds and edits one, and the trace link. The page above it holds which form is open: its header has
// "New exporter", and its tab says Exporters, so the card repeats no title. With no exporter the card is the empty
// state, whose New exporter is then the page's filled button.
import { type FormEvent, useEffect, useMemo, useState } from 'react';
import { ago, count, percent } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { Button, Card, EmptyState, Field } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { SecretField } from '../../ui/pickers';
import { StatusIcon } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import {
  BAD_NAME, exporterForm, type ExporterForm, type ExporterSpec, exporterSpec, healthTone, type MergedHealth, mergeHealth, messageOf, NAME, type Obs,
  reasonProblem, TONE_LABEL, traceUrlProblem,
} from './observability';
import { DeletePanel, FormSheet, TestLine, useSendTest, useWrite } from './parts';

const CONTENT: [string, string][] = [['ref', 'a link to the stored text'], ['none', 'no text'], ['full', 'the text itself']];
const CONTENT_LINE: Record<string, string> = Object.fromEntries(CONTENT);

export function Exporters({ o, edit, onEdit }: { o: Obs; edit: { name?: string } | null; onEdit(edit: { name?: string } | null): void }) {
  const admin = can(useSession(), 'admin');
  const [remove, setRemove] = useState<string | null>(null);
  const health = useMemo(() => mergeHealth(o.status?.exporters ?? []), [o.status]);
  const exporters = o.obs.exporters ?? {};
  const names = Object.keys(exporters).sort();
  return (
    <>
      <div className="scroll">
        <div className="content obs-stack">
          <Card>
            {names.length > 0 && <p className="obs-note obs-lead">Each call goes out as OpenTelemetry spans to every exporter. Counts are for today, in UTC.</p>}
            {names.length > 0 && o.statusError !== undefined && <p className="obs-note obs-err">Health did not load: {messageOf(o.statusError)}</p>}
            {names.length ? (
              <div className="obs-rows">
                {names.map((n) => (
                  <ExporterRow
                    key={n} name={n} spec={exporters[n]} health={health[n]} admin={admin}
                    onEdit={() => onEdit({ name: n })} onDelete={() => setRemove(n)}
                  />
                ))}
              </div>
            ) : (
              <EmptyState icon="ext" title="No exporters yet" action={admin && <Button variant="primary" onClick={() => onEdit({})}>New exporter</Button>}>
                Add one to send each call as spans to your trace tool.
              </EmptyState>
            )}
          </Card>
          <TraceLink o={o} admin={admin} />
        </div>
      </div>
      {edit && <ExporterPanel o={o} name={edit.name} onClose={() => onEdit(null)} />}
      {remove && <DeletePanel o={o} what="exporter" name={remove} field="exporters" onClose={() => setRemove(null)} />}
    </>
  );
}

function ExporterRow({ name, spec, health, admin, onEdit, onDelete }: {
  name: string;
  spec: ExporterSpec;
  health?: MergedHealth;
  admin: boolean;
  onEdit(): void;
  onDelete(): void;
}) {
  const test = useSendTest(`/admin/v1/otel/exporters/${encodeURIComponent(name)}/test`, `Sent a test to the exporter ${name}.`);
  const tone = healthTone(health);
  return (
    <article className="obs-row" aria-label={name}>
      <div className="obs-line">
        <StatusIcon tone={spec.disabled ? 'off' : tone} label={spec.disabled ? 'Off' : TONE_LABEL[tone]} />
        <span className="obs-name">{name}</span>
        <span className="obs-url mono" title={spec.endpoint}>{spec.endpoint}</span>
        <span className="obs-meta">
          <span title="Protocol">{spec.protocol ?? 'http/protobuf'}</span>
          <span title={`Content: ${CONTENT_LINE[spec.content ?? 'ref'] ?? spec.content}`}>Content {spec.content ?? 'ref'}</span>
          <span title="The share of clean calls kept">Sample {percent(spec.sample || 1)}</span>
        </span>
        {admin && (
          <span className="obs-acts">
            <Button size="xs" disabled={test.busy} onClick={() => void test.run()}>Send test</Button>
            <Button size="xs" variant="ghost" onClick={onEdit}>Edit</Button>
            <Button size="xs" variant="ghost" onClick={onDelete}>Delete</Button>
          </span>
        )}
      </div>
      <div className="obs-sub">
        {health ? (
          <>
            <span>{count(health.sent)} sent</span>
            <span>{count(health.dropped)} dropped</span>
            <span>{count(health.failed)} failed today</span>
            <span>Last success {health.last_success_at ? ago(health.last_success_at) : 'never'}</span>
            {health.last_error_at && <span>Last error {ago(health.last_error_at)}</span>}
          </>
        ) : (
          <span>No process reported this exporter today</span>
        )}
      </div>
      {health?.last_error && <div className={tone === 'fail' ? 'obs-error' : 'obs-error old'}>{health.last_error}</div>}
      <TestLine ok={test.ok} text={test.text} />
    </article>
  );
}

function ExporterPanel({ o, name: editing, onClose }: { o: Obs; name?: string; onClose(): void }) {
  const old = editing === undefined ? undefined : o.obs.exporters?.[editing];
  const [name, setName] = useState(editing ?? '');
  const [f, setF] = useState(() => exporterForm(old));
  const [errors, setErrors] = useState<Partial<Record<keyof ExporterForm | 'name', string>>>({});
  const up = <K extends keyof ExporterForm>(k: K, v: ExporterForm[K]) => setF((p) => ({ ...p, [k]: v }));

  function submit() {
    const out = exporterSpec(f, old);
    const e = { ...out.errors };
    let nameError: string | undefined;
    if (editing === undefined) {
      if (!NAME.test(name)) nameError = BAD_NAME;
      else if (Object.hasOwn(o.obs.exporters ?? {}, name)) nameError = `There is an exporter named ${name} already.`;
    }
    setErrors({ ...e, name: nameError });
    const spec = out.spec;
    if (!spec || nameError) return undefined;
    const key = editing ?? name;
    return (x: Obs['obs']) => ({ ...x, exporters: { ...x.exporters, [key]: spec } });
  }

  return (
    <FormSheet
      title={editing === undefined ? 'New exporter' : `Edit exporter ${editing}`}
      o={o}
      onClose={onClose}
      onSubmit={submit}
      section="Exporter"
      hint="Where each call goes as OpenTelemetry spans."
      save={editing === undefined ? 'Create exporter' : 'Save exporter'}
      done={editing === undefined ? `Created the exporter ${name}.` : `Saved the exporter ${editing}.`}
      // A new exporter needs its name and its endpoint.
      ready={editing !== undefined || (name.trim() !== '' && f.endpoint.trim() !== '')}
    >
      {editing === undefined && (
        <Field label="Name" error={errors.name}>
          <input className="input mono" value={name} autoComplete="off" spellCheck={false} onChange={(e) => setName(e.target.value)} />
        </Field>
      )}
      <Field label="Endpoint" error={errors.endpoint} hint="The traces URL">
        <input
          className="input mono" value={f.endpoint} placeholder="https://otel.example.com/v1/traces" autoComplete="off" spellCheck={false}
          onChange={(e) => up('endpoint', e.target.value)}
        />
      </Field>
      <Field label="Protocol">
        <select className="input sel-in" value={f.protocol} onChange={(e) => up('protocol', e.target.value)}>
          <option value="http/protobuf">http/protobuf</option>
          <option value="http/json">http/json</option>
        </select>
      </Field>
      <fieldset className="obs-choice">
        <legend>Content</legend>
        {CONTENT.map(([v, line]) => (
          <label key={v} className="check">
            <input type="radio" name="content" value={v} checked={f.content === v} onChange={() => up('content', v)} />
            <span className="mono">{v}</span>
            <span className="muted">{line}</span>
          </label>
        ))}
        {f.content === 'full' && (
          <p className="obs-warn">
            With full, call text leaves bobr: each span carries the prompt and the answer. A sensitive operation's text is never sent.
          </p>
        )}
      </fieldset>
      <Field label="Sample" error={errors.sample} hint="The share of clean calls kept, more than 0 and at most 1. Empty keeps every call.">
        <input className="input mono" value={f.sample} inputMode="decimal" placeholder="1" autoComplete="off" onChange={(e) => up('sample', e.target.value)} />
      </Field>
      <Field label="Groups" hint="Only these groups, comma separated. Empty means all.">
        <input className="input mono" value={f.groups} autoComplete="off" spellCheck={false} onChange={(e) => up('groups', e.target.value)} />
      </Field>
      <Field label="Operations" hint="Only these operations, comma separated. Empty means all.">
        <input className="input mono" value={f.operations} autoComplete="off" spellCheck={false} onChange={(e) => up('operations', e.target.value)} />
      </Field>
      <Field label="Headers secret" hint="The secret that holds the headers, as k=v,k=v. Pick a stored one, or store a new one.">
        <SecretField value={f.headers_ref || null} suggestedName={`${editing ?? (name || 'exporter')}-headers`} onChange={(v) => up('headers_ref', v ?? '')} />
      </Field>
      <Field label="Service name">
        <input className="input mono" value={f.service_name} placeholder="bobr" autoComplete="off" spellCheck={false} onChange={(e) => up('service_name', e.target.value)} />
      </Field>
      <label className="check">
        <input type="checkbox" checked={f.legacy} onChange={(e) => up('legacy', e.target.checked)} />
        Legacy attributes: also write gen_ai.system and the older usage names
      </label>
      <label className="check">
        <input type="checkbox" checked={f.disabled} onChange={(e) => up('disabled', e.target.checked)} />
        Disabled
      </label>
    </FormSheet>
  );
}

// TraceLink is the call detail's Open trace link: a field for admin, the value for everyone else.
function TraceLink({ o, admin }: { o: Obs; admin: boolean }) {
  const current = o.obs.trace_url ?? '';
  const [url, setUrl] = useState(current);
  const [reason, setReason] = useState('');
  const [errors, setErrors] = useState<{ url?: string; reason?: string }>({});
  const w = useWrite(o, () => {
    setReason('');
    toast('Saved the trace link.');
  });
  useEffect(() => setUrl(current), [current]);
  const hint = "Used by the call detail's Open trace, e.g. http://localhost:16686/trace/{trace_id}";

  function submit(e: FormEvent) {
    e.preventDefault();
    const value = url.trim();
    const next = { url: traceUrlProblem(value), reason: reasonProblem(reason) };
    setErrors(next);
    if (next.url || next.reason) return;
    void w.run((x) => ({ ...x, trace_url: value }), reason);
  }

  return (
    <Card>
      {admin ? (
        <form className="obs-cb obs-top obs-fields" onSubmit={submit} noValidate>
          <Field label="Trace link" hint={hint} error={errors.url}>
            <input className="input mono" value={url} autoComplete="off" spellCheck={false} onChange={(e) => setUrl(e.target.value)} />
          </Field>
          <NoteField value={reason} error={errors.reason} onChange={setReason} />
          <div className="obs-acts">
            <Button type="submit" disabled={w.busy}>Save link</Button>
          </div>
          {w.error && <p className="obs-err" role="alert">{w.error}</p>}
        </form>
      ) : (
        <div className="obs-cb obs-top">
          <div className="obs-label">Trace link</div>
          {current ? <div className="mono obs-wrap">{current}</div> : <div className="muted">Not set</div>}
          <p className="obs-hint">{hint}</p>
        </div>
      )}
    </Card>
  );
}
