// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Ingest tab: where apps that skip the gateway send their spans, today's funnel, and the
// operations ingest took in that the registry does not know. Its two sheets are in the address, so a reload keeps
// them: #/observability/ingest?edit is the ingest settings', ?register=<name> the operation form on a name ingest saw.
import { useRef, useState } from 'react';
import type { CallList } from '../../api/types';
import { ago, count } from '../../lib/format';
import { editRole, NAME, useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { closeSheet, href, navigate, parseHash } from '../../shell/route';
import { MultiSelect } from '../../ui/Combobox';
import { NumberField } from '../../ui/form';
import { Button, Card, CardHeader, ErrorState, Field, Icon } from '../../ui/kit';
import { Snippet } from '../../ui/Snippet';
import { OperationEditor } from '../registry/OperationForm';
import { useRegistry } from '../registry/registry';
import { funnel, messageOf, type Obs, type ObservabilitySettings, unknownOperations, utcDay } from './observability';
import { FormSheet, onPage } from './parts';

// The two variables an app's environment takes, as the kit's snippet draws them: {{endpoint}} is this server's
// address, which the snippet fills in and marks. The key is always this placeholder: the app never shows or copies
// a real key. The OTel spec wants the header's value percent-encoded, so the space after Bearer is %20.
const VARIABLES = 'OTEL_EXPORTER_OTLP_TRACES_ENDPOINT={{endpoint}}\nOTEL_EXPORTER_OTLP_HEADERS=Authorization=Bearer%20bobr_...';

// PAGE is the tab's own path, HERE its address, and SHEETS the parameters that open a sheet on it.
const PAGE = 'observability/ingest';
const HERE = `#/${PAGE}`;
const SHEETS = ['edit', 'register'];

// RegisterDrawer opens the operation form on a name ingest saw, so a person registers it with a group, a dry run
// first, as on the Operations page. It reads the registry lists the form needs only while it is open. A save reloads
// the shared operation list, which turns the row's Register into Registered.
function RegisterDrawer({ name, onClose }: { name: string; onClose(): void }) {
  const r = useRegistry();
  if (r.loading) return null;
  return <OperationEditor r={r} name={name} onClose={onClose} onSaved={() => r.reload()} />;
}

const BAD_HOST = 'A gateway host is a host name only, like bobr.example.com: no scheme, port or path.';
const BAD_ATTRIBUTE = 'An attribute name has no spaces.';
// bytes is the length the server counts: UTF-8 bytes.
const bytes = (s: string) => new TextEncoder().encode(s).length;

// IngestPanel edits observability.ingest as fields: the server's checks run here first, so a refusal names the
// field. Empty fields are left out, and an ingest with none is removed. A host or attribute typed but not added
// with Enter holds the save back, with the field's own line as its error, as ObjectEditor does: saving would
// drop it without a word.
function IngestPanel({ o, onClose }: { o: Obs; onClose(): void }) {
  const now = o.obs.ingest ?? {};
  const box = useRef<HTMLDivElement>(null);
  const typed = (field: string) => box.current?.querySelector<HTMLElement>(`[data-field="${field}"] [data-pending]`)?.dataset.pending;
  const [hosts, setHosts] = useState<string[]>(now.gateway_hosts ?? []);
  const [attrs, setAttrs] = useState<string[]>(now.operation_attributes ?? []);
  const [max, setMax] = useState<number | null>(now.max_spans_per_minute || null);
  const [errors, setErrors] = useState<{ hosts?: string; attrs?: string }>({});
  function submit() {
    const found = {
      hosts: typed('gateway_hosts') ?? (hosts.some((h) => !h || bytes(h) > 253 || /[/:@ ]/.test(h)) ? BAD_HOST : undefined),
      attrs: typed('operation_attributes') ?? (attrs.some((a) => !a || bytes(a) > 256 || /[\s\p{Cc}]/u.test(a)) ? BAD_ATTRIBUTE : undefined),
    };
    setErrors(found);
    if (found.hosts || found.attrs) return undefined;
    return (x: ObservabilitySettings) => {
      const { ingest: _was, ...rest } = x;
      const ingest = {
        ...(hosts.length ? { gateway_hosts: hosts } : {}),
        ...(attrs.length ? { operation_attributes: attrs } : {}),
        ...(max ? { max_spans_per_minute: max } : {}),
      };
      return Object.keys(ingest).length ? { ...rest, ingest } : rest;
    };
  }
  return (
    <FormSheet title="Ingest settings" o={o} onClose={onClose} onSubmit={submit} section="Ingest" save="Save ingest settings" done="Saved the ingest settings.">
      <div ref={box} className="obs-fields">
        <Field label="Gateway hosts" data-field="gateway_hosts" error={errors.hosts} hint="Hosts whose spans are bobr's own calls, beside the host of BOBR_PUBLIC_URL. Ingest skips them, so a call is never counted twice.">
          <MultiSelect value={hosts} options={[]} allowCustom placeholder="Type a host and press Enter" emptyText="Type a host name." onChange={setHosts} />
        </Field>
        <Field label="Operation attributes" data-field="operation_attributes" error={errors.attrs} hint="The span attributes that name the operation, tried in this order. Empty uses the built-in list.">
          <MultiSelect value={attrs} options={[]} allowCustom placeholder="Type an attribute and press Enter" emptyText="Type an attribute name." onChange={setAttrs} />
        </Field>
        <Field label="Spans per minute, per process" hint="Past this, ingest answers 429. Empty means 60,000.">
          <NumberField value={max} integer min={0} placeholder="60000" onChange={setMax} />
        </Field>
      </div>
    </FormSheet>
  );
}

export function Ingest({ o, query }: { o: Obs; query?: URLSearchParams }) {
  const endpoint = `${location.origin}/otlp/v1/traces`;
  const calls = useApi<CallList>('/admin/v1/calls', { source: 'otel', group: 'unsorted', limit: 100 });
  const outcomes = funnel(o.status?.ingest?.counts);
  const ops = unknownOperations(calls.data?.calls ?? []);
  const ingest = o.obs.ingest ?? {};
  const session = useSession();
  const mayRegister = can(session, editRole('operation'));
  const admin = can(session, 'admin');
  // The operations the registry holds now: one registered here leaves the list of what to register. A name ingest
  // keeps as the span gave it, ShopApi.Chat say, is not an object name, so it has no Register.
  const stored = useObjects('operation');
  const known = new Set((stored.data ?? []).map((x) => x.name));
  // Until that list has answered, no row says Register or Registered: which of the two is not known, and a
  // press on Register would open nothing. A list that did not load is said under the rows, with a retry.
  const listed = stored.data !== undefined;
  // The sheet the address opens. Register is for a name ingest saw that the registry can hold and does not hold
  // yet, once the registry's list has answered; the settings are an admin's.
  const asked = query?.get('register') ?? null;
  const registering = asked !== null && mayRegister && NAME.test(asked) && listed && !known.has(asked) ? asked : null;
  const editing = admin && !!query?.has('edit');
  // close goes back to the page when the page opened the sheet, and puts the page's address in the place of the
  // sheet's entry when the address alone did (the router's closeSheet), so Back never opens the sheet again. It
  // leaves the address alone when it holds no sheet of this tab any more: none at all, or another page's (a save
  // that was answered after the person went to #/channels?edit=ops-hook).
  const close = () => {
    const now = parseHash(window.location.hash).query;
    if (onPage(PAGE) && SHEETS.some((k) => now.has(k))) closeSheet(HERE);
  };
  return (
    <>
      <div className="scroll">
        <div className="content obs-stack">
          <Card>
            <CardHeader title="Send spans here" />
            <div className="obs-cb obs-fields">
              <Snippet label="Endpoint" tabs={[{ value: 'endpoint', label: 'OTLP over HTTP', code: '{{endpoint}}' }]} values={{ endpoint }} />
              <p className="obs-plain muted">Or set these two variables where the app runs:</p>
              <Snippet label="Environment variables" tabs={[{ value: 'env', label: 'Environment', code: VARIABLES }]} values={{ endpoint }} />
              <p className="obs-plain muted">Any key of this project works, a call key is enough.</p>
            </div>
          </Card>
          <div className="obs-two">
            <Card>
              <CardHeader title="Today">{o.status?.ingest?.day && <span className="muted obs-small">{utcDay(o.status.ingest.day)}, UTC</span>}</CardHeader>
              {o.statusError !== undefined ? (
                <div className="obs-in">
                  <p className="note warn"><Icon name="warn" size={14} /><span>The funnel did not load: {messageOf(o.statusError)}</span></p>
                </div>
              ) : !o.status ? null : outcomes.length ? (
                <ol className="obs-funnel">
                  {outcomes.map((f) => (
                    <li key={f.key} className={f.count ? undefined : 'zero'}>
                      <span className={f.key === f.label ? 'mono' : undefined}>{f.label}</span>
                      <span className="mono">{count(f.count)}</span>
                    </li>
                  ))}
                </ol>
              ) : (
                <p className="obs-note">No spans today.</p>
              )}
            </Card>
            <Card>
              <CardHeader title="Unknown operations" />
              {calls.error !== undefined ? (
                <ErrorState error={calls.error} onRetry={calls.reload} />
              ) : calls.loading ? null : ops.length ? (
                <>
                  <ul className="obs-ops">
                    {ops.map((op) => (
                      <li key={op.name}>
                        <a className="ent mono" href={`#/calls?q=${encodeURIComponent(`operation:${op.name} source:otel`)}&range=all`}>{op.name}</a>
                        <span className="muted">{ago(op.last)}</span>
                        {!listed ? null : known.has(op.name) ? (
                          <a className="link obs-reg" href={href('operations', op.name)}>Registered</a>
                        ) : mayRegister && NAME.test(op.name) && (
                          <Button size="xs" className="obs-reg" aria-label={`Register ${op.name}`} onClick={() => navigate(`${HERE}?register=${encodeURIComponent(op.name)}`)}>Register</Button>
                        )}
                      </li>
                    ))}
                  </ul>
                  {!listed && stored.error !== undefined ? (
                    <div className="obs-in">
                      <p className="note warn">
                        <Icon name="warn" size={14} />
                        <span>The registered operations did not load, so none can be registered here: {messageOf(stored.error)}</span>
                        <Button size="xs" onClick={stored.reload}>Try again</Button>
                      </p>
                    </div>
                  ) : (
                    <p className="obs-note">
                      {mayRegister ? 'Register one to give it a group: its next ingested calls are filed under it.' : 'A person with the change role registers one here to give it a group.'}
                    </p>
                  )}
                </>
              ) : (
                <p className="obs-note">No unknown operation in the newest ingested calls.</p>
              )}
            </Card>
          </div>
          <Card>
            <CardHeader title="Ingest settings">{admin && <Button size="sm" onClick={() => navigate(`${HERE}?edit`)}>Edit</Button>}</CardHeader>
            <div className="obs-cb">
              <dl className="kv plain">
                <dt>Gateway hosts</dt>
                <dd className={ingest.gateway_hosts?.length ? 'mono' : 'muted'}>{ingest.gateway_hosts?.join(', ') || 'Only the host of BOBR_PUBLIC_URL'}</dd>
                <dt>Operation attributes</dt>
                <dd className={ingest.operation_attributes?.length ? 'mono' : 'muted'}>{ingest.operation_attributes?.join(', ') || 'The built-in list'}</dd>
                <dt>Spans per minute, per process</dt>
                <dd>{count(ingest.max_spans_per_minute || 60000)}</dd>
              </dl>
            </div>
            {!admin && <p className="obs-note">An admin changes these here.</p>}
          </Card>
        </div>
      </div>
      {registering && <RegisterDrawer key={registering} name={registering} onClose={close} />}
      {editing && <IngestPanel o={o} onClose={close} />}
    </>
  );
}
