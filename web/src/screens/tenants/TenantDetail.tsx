// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One tenant: its quota, its keys, its stored picks, the overrides that name it and its spend. Each card
// reads on its own, so one failing read never hides the others. Revoking a key, switching its mode
// and deleting a pick are final: the server audits them, and nothing reverts them.
import { type ReactNode, useState } from 'react';
import { api } from '../../api/client';
import type { ApiObject, SpendReport, SpendRow } from '../../api/types';
import type { BulkResult } from '../../lib/changeSets';
import { ago, count, money } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { Button, Card, CardHeader, ErrorState, PageHeader, Pill, Status } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { QuotaCell, useQuotas } from '../keys/quota';
import { QuotaDrawer, RemoveQuotaDrawer } from '../keys/QuotaDrawer';
import { headerProblem } from '../registry/registry';
import {
  failing, isNotBuilt, overridesFor, overrideSpec, type Pick, pickId, refusal, scopeText, send, since30,
  type TenantKeyItem, type TenantKeyList, useAll, useStale,
} from './tenants';

const MODE_TITLE = { fallback: "calls move to the operator's key when this key fails", exclusive: 'this key or an error' };
const LEVEL = { account: 'account', request: 'on request' } as const;

// ReasonForm takes an optional note, then sends; an empty note is sent as none. A refusal shows its
// message and keeps the form open.
function ReasonForm({ note, button, onSend, onDone, onCancel }: {
  note: string; button: string; onSend(reason: string | undefined): Promise<unknown>; onDone(): void; onCancel(): void;
}) {
  const [reason, setReason] = useState('');
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const go = async () => {
    const why = reason.trim() ? headerProblem(reason) : undefined;
    if (why) {
      setError(why);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      await onSend(reason.trim() || undefined);
      onDone();
    } catch (e) {
      setError(refusal(e));
      setBusy(false);
    }
  };
  return (
    <form
      className="tn-form"
      onSubmit={(e) => {
        e.preventDefault();
        void go();
      }}
    >
      <p className="tn-line">{note}</p>
      <NoteField value={reason} onChange={setReason} autoFocus />
      <div className="tn-acts">
        <Button type="submit" variant="primary" size="sm" disabled={busy}>{button}</Button>
        <Button size="sm" variant="ghost" onClick={onCancel}>Cancel</Button>
      </div>
      {error && <p className="tn-alert" role="alert">{error}</p>}
    </form>
  );
}

// Section is a card's body for one read: its loading, its "not built yet" note and its error.
function Section({ loading, error, stub, onRetry, children }: {
  loading: boolean; error: unknown; stub: string; onRetry(): void; children: () => ReactNode;
}) {
  if (error) return isNotBuilt(error) ? <p className="tn-note tn-in">{stub}</p> : <ErrorState error={error} onRetry={onRetry} />;
  if (loading) return null;
  return <>{children()}</>;
}

function Claims({ k }: { k: TenantKeyItem }) {
  const p = k.privacy ?? {};
  const title = p.evidence || undefined;
  const pills: string[] = [];
  if (p.zdr) pills.push(`ZDR ${LEVEL[p.zdr]}`);
  if (p.no_training) pills.push(`no training ${LEVEL[p.no_training]}`);
  for (const r of p.regions ?? []) pills.push(`region ${r}`);
  if (!pills.length) return <span className="muted">-</span>;
  return <>{pills.map((t) => <Pill key={t} title={title}>{t}</Pill>)}</>;
}

function KeysCard({ tenant }: { tenant: string }) {
  const session = useSession();
  const mayKeys = can(session, 'admin') || !!session.principal?.grants?.includes('tenant_keys');
  // A tenant named "." or ".." is a path segment: the browser drops it from the path, and the read
  // would reach another route (".." reaches the API keys). Its keys are not read.
  const dotted = tenant === '.' || tenant === '..';
  const path = '/admin/v1/tenants/' + encodeURIComponent(tenant) + '/keys';
  const keys = useApi<TenantKeyList>(dotted ? null : path, { limit: 500 });
  const [open, setOpen] = useState<{ vendor: string; act: 'revoke' | 'mode' } | null>(null);
  const list = keys.data?.keys;
  const live = (Array.isArray(list) ? list : []).filter((k) => !k.revoked_at);
  const cls = mayKeys ? 'tn-tr tn-keyrow ed' : 'tn-tr tn-keyrow';

  return (
    <Card className="tn-list">
      <CardHeader title="Keys" />
      {dotted ? <p className="tn-note tn-in">This tenant's keys cannot be read: its name is a path segment.</p> : (
        <Section loading={keys.loading && !keys.data} error={keys.error} stub="Tenant keys are not built yet." onRetry={keys.reload}>
          {() => (live.length ? (
            <>
              <div className={`${cls} th`}>
                <span>Vendor</span>
                <span>Hint</span>
                <span>Verified</span>
                <span>Mode</span>
                <span>Claims</span>
                <span>Created</span>
                <span>Last OK</span>
                <span>Last error</span>
                <span className="tn-r">Calls, 30 days</span>
                {mayKeys && <span />}
              </div>
              {live.map((k) => {
                const mode = k.mode === 'exclusive' ? 'exclusive' : 'fallback';
                const other = mode === 'fallback' ? 'exclusive' : 'fallback';
                const h = k.health;
                const isOpen = open?.vendor === k.vendor ? open.act : null;
                const vendorPath = path + '/' + encodeURIComponent(k.vendor);
                const done = () => {
                  setOpen(null);
                  keys.reload();
                };
                return (
                  <div key={k.id} className="tn-item">
                    <div className={cls}>
                      <span className="mono tn-name">{k.vendor}</span>
                      <span className="mono tn-hint">…{k.hint}</span>
                      <span className="tn-verified">{k.verified === 'ok' ? <Status tone="ok">ok</Status> : <Status tone="none">unverified</Status>}</span>
                      <span className="tn-mode"><span title={MODE_TITLE[mode]}>{mode}</span></span>
                      <span className="tn-claims"><Claims k={k} /></span>
                      <span className="tn-created" title={`${ago(k.created_at)} by ${k.created_by}`}>
                        <span>{ago(k.created_at)}</span>
                        <span className="tn-ell">by {k.created_by}</span>
                      </span>
                      <span className="tn-ok">{h?.last_ok_at ? ago(h.last_ok_at) : '-'}</span>
                      <span className="tn-err">{h?.last_error_at
                        ? <Status tone={failing(k) ? 'fail' : 'none'}>{h.last_error_kind ?? 'error'}, {ago(h.last_error_at)}</Status>
                        : '-'}</span>
                      <span className="tn-r tn-calls">{h ? count(h.calls_30d) : '-'}</span>
                      {mayKeys && (
                        <span className="tn-flags">
                          <Button size="xs" aria-label={`Set key ${k.vendor} to ${other}`} title={`Set key ${k.vendor} to ${other}`}
                            onClick={() => setOpen({ vendor: k.vendor, act: 'mode' })}>To {other}</Button>
                          <Button size="xs" aria-label={`Revoke key ${k.vendor}`} onClick={() => setOpen({ vendor: k.vendor, act: 'revoke' })}>Revoke</Button>
                        </span>
                      )}
                    </div>
                    {isOpen === 'mode' && (
                      <ReasonForm
                        key="mode"
                        note="With fallback, this tenant's calls move to the operator's key when this key fails, and the operator pays for them. With exclusive, they fail instead."
                        button={`Set to ${other}`}
                        onSend={(reason) => send('PATCH', vendorPath, { mode: other }, { reason })}
                        onDone={done}
                        onCancel={() => setOpen(null)}
                      />
                    )}
                    {isOpen === 'revoke' && (
                      <ReasonForm
                        key="revoke"
                        note={`Revoking deletes the key. Calls for this tenant on ${k.vendor} go back to the operator's key or are refused, as the operation's tenant_keys setting says. This cannot be undone.`}
                        button="Revoke"
                        onSend={(reason) => send('DELETE', vendorPath, undefined, { reason })}
                        onDone={done}
                        onCancel={() => setOpen(null)}
                      />
                    )}
                  </div>
                );
              })}
            </>
          ) : (
            <p className="tn-note tn-in">
              No live keys. Set one with <code className="mono">bobr tenant-key set {tenant} &lt;vendor&gt; --value -</code>.
            </p>
          ))}
        </Section>
      )}
    </Card>
  );
}

function Scope({ p }: { p: Pick }) {
  const entity = p.entity ? `, entity ${p.entity}` : '';
  if (p.operation) return <span>operation <a className="mono tn-link" href={href('operations', p.operation)}>{p.operation}</a>{entity}</span>;
  return <span>{scopeText(p)}</span>;
}

// deletePickPath is DELETE /admin/v1/picks with the pick's own scope as its query. api.send takes
// no query, so it goes in the path, as fetch sends it.
function deletePickPath(p: Pick): string {
  const q = new URLSearchParams();
  if (p.operation) q.set('operation', p.operation);
  if (p.group) q.set('group', p.group);
  if (p.tenant) q.set('tenant', p.tenant);
  if (p.entity) q.set('entity', p.entity);
  return '/admin/v1/picks?' + q.toString();
}

function PicksCard({ tenant }: { tenant: string }) {
  const mayDelete = can(useSession(), 'change');
  const picks = useAll<Pick>('/admin/v1/picks', 'picks', { tenant });
  const stale = useStale(picks.items);
  const [open, setOpen] = useState<string | null>(null);
  const cls = mayDelete ? 'tn-tr tn-pickrow ed' : 'tn-tr tn-pickrow';

  return (
    <Card className="tn-list">
      <CardHeader title="Stored picks" />
      <Section loading={picks.loading && !picks.items.length} error={picks.error} stub="Stored picks are not built yet." onRetry={picks.reload}>
        {() => (picks.items.length ? (
          <>
            {picks.more && <p className="tn-note tn-in">Showing the first 10,000 picks.</p>}
            <div className={`${cls} th`}>
              <span>Scope</span>
              <span>Model</span>
              <span>Set</span>
              <span>Stale</span>
              {mayDelete && <span />}
            </div>
            {picks.items.map((p) => {
              const id = pickId(p);
              const s = stale.get(id);
              return (
                <div key={id} className="tn-item">
                  <div className={cls}>
                    <span className="tn-scope"><Scope p={p} /></span>
                    <span className="mono tn-model">{p.model}</span>
                    <span className="tn-set">by {p.set_by}, {ago(p.set_at)}</span>
                    <span className="tn-stale">
                      {s === true ? <Pill tone="amber" title="The operation no longer allows this model: calls run on the operation's model">stale</Pill>
                        : s === false ? '-' : <span className="muted">not checked</span>}
                    </span>
                    {mayDelete && (
                      <span className="tn-flags">
                        <Button size="xs" aria-label={`Delete pick ${scopeText(p)}`} onClick={() => setOpen(id)}>Delete</Button>
                      </span>
                    )}
                  </div>
                  {open === id && (
                    <ReasonForm
                      note="Deleting the pick sends this tenant's calls to the operation's model, or to a narrower pick. This cannot be undone."
                      button="Delete"
                      onSend={(reason) => api.send('DELETE', deletePickPath(p), undefined, { reason })}
                      onDone={() => {
                        setOpen(null);
                        picks.reload();
                      }}
                      onCancel={() => setOpen(null)}
                    />
                  )}
                </div>
              );
            })}
          </>
        ) : <p className="tn-note tn-in">No stored picks.</p>)}
      </Section>
    </Card>
  );
}

function OverridesCard({ tenant }: { tenant: string }) {
  const objects = useApi<ApiObject[]>('/admin/v1/objects/override');
  return (
    <Card className="tn-list">
      <CardHeader title="Overrides that apply" />
      <Section loading={objects.loading && !objects.data} error={objects.error} stub="Overrides are not built yet." onRetry={objects.reload}>
        {() => {
          const mine = overridesFor(tenant, objects.data ?? []);
          if (!mine.length) return <p className="tn-note tn-in">No overrides name this tenant.</p>;
          const rows = mine.map((o) => {
            const s = overrideSpec(o);
            const names = Object.keys(s.settings ?? {});
            return (
              <div key={o.name} className="tn-tr tn-ovrow">
                <span className="mono tn-name">{o.name}</span>
                <span className="tn-target">
                  {s.operation ? <>operation <a className="mono tn-link" href={href('operations', s.operation)}>{s.operation}</a></>
                    : s.group ? <>group <span className="mono">{s.group}</span></> : 'every operation'}
                  {s.entity && <>, entity <span className="mono">{s.entity}</span></>}
                </span>
                <span className="tn-settings">{names.length ? names.join(', ') : <span className="muted">no settings</span>}</span>
                <span className="tn-flags">{s.settings?.privacy && <Pill tone="violet">privacy</Pill>}</span>
              </div>
            );
          });
          return (
            <>
              <div className="tn-tr tn-ovrow th">
                <span>Name</span>
                <span>Scope</span>
                <span>Settings</span>
                <span />
              </div>
              {rows}
            </>
          );
        }}
      </Section>
    </Card>
  );
}

const PAYER: Record<string, string> = { operator: 'Operator', tenant: "Tenant's keys" };

function SpendTable({ title, label, report, error, onRetry, keyText }: {
  title: string; label: string; report?: SpendReport; error: unknown; onRetry(): void; keyText(r: SpendRow): ReactNode;
}) {
  if (error) return <div className="tn-half"><ErrorState error={error} onRetry={onRetry} /></div>;
  if (!report) return <div className="tn-half" />;
  return (
    <div className="tn-half" aria-label={title} role="group">
      <div className="tn-tr tn-spendrow th">
        <span>{label}</span>
        <span className="tn-r">Calls</span>
        <span className="tn-r">Cost</span>
      </div>
      {report.rows.map((r) => (
        <div key={r.others ? '\u0000others' : r.key} className="tn-tr tn-spendrow">
          <span className="tn-name">{r.others ? <span className="muted">Others</span> : keyText(r)}</span>
          <span className="tn-r">{count(r.calls)}</span>
          <span className="tn-r">{money(r.cost_usd)}</span>
        </div>
      ))}
      <div className="tn-tr tn-spendrow tn-total">
        <span>Total</span>
        <span className="tn-r">{count(report.total.calls)}</span>
        <span className="tn-r">{money(report.total.cost_usd)}</span>
      </div>
    </div>
  );
}

function SpendCard({ tenant }: { tenant: string }) {
  const [since] = useState(() => since30());
  const payer = useApi<SpendReport>('/admin/v1/spend', { by: 'payer', tenant, since });
  const model = useApi<SpendReport>('/admin/v1/spend', { by: 'model', tenant, since });
  const none = payer.data && model.data && !payer.data.rows.length && !model.data.rows.length;
  return (
    <Card className="tn-list">
      <CardHeader title="Spend, 30 days" />
      {none ? <p className="tn-note tn-in">No calls in the last 30 days.</p> : (
        <div className="tn-two">
          <SpendTable title="By payer" label="Payer" report={payer.data} error={payer.error} onRetry={payer.reload}
            keyText={(r) => PAYER[r.key] ?? (r.key || '-')} />
          <SpendTable title="By model" label="Model" report={model.data} error={model.error} onRetry={model.reload}
            keyText={(r) => (r.key ? <span className="mono">{r.key}</span> : '-')} />
        </div>
      )}
    </Card>
  );
}

// QuotaCard is the tenant's quota and what it has spent of it; for an admin, Set quota and Remove quota, the drawers
// of the Tenants list's bulk bar.
function QuotaCard({ tenant }: { tenant: string }) {
  const admin = can(useSession(), 'admin');
  const quotas = useQuotas();
  const [open, setOpen] = useState<'set' | 'remove' | null>(null);
  const [said, setSaid] = useState<string>();
  const q = quotas.of('tenant', tenant);
  const applied = (_: BulkResult, message: string) => {
    setOpen(null);
    setSaid(message);
    quotas.reload();
  };
  return (
    <Card className="tn-list">
      <CardHeader title="Quota" className="tn-qh">
        {admin && <Button size="sm" onClick={() => setOpen('set')}>Set quota</Button>}
        {admin && q && <Button size="sm" className="danger" onClick={() => setOpen('remove')}>Remove quota</Button>}
      </CardHeader>
      <Section loading={quotas.loading && !quotas.data} error={quotas.error} stub="Quotas are not built yet." onRetry={quotas.reload}>
        {() => <div className="tn-qt"><QuotaCell q={q} /></div>}
      </Section>
      {said && <p className="tn-note tn-in" role="status">{said}</p>}
      {open === 'set' && <QuotaDrawer tenants={[tenant]} quotas={quotas.data ?? []} onClose={() => setOpen(null)} onApplied={applied} />}
      {open === 'remove' && q && <RemoveQuotaDrawer quotas={[q]} onClose={() => setOpen(null)} onApplied={applied} />}
    </Card>
  );
}

export function TenantDetail({ tenant }: { tenant: string }) {
  return (
    <>
      <PageHeader icon="users" crumbs={[{ label: 'Tenants', href: href('tenants') }]} title={tenant} />
      <div className="scroll">
        <div className="content tn-stack">
          <QuotaCard tenant={tenant} />
          <KeysCard tenant={tenant} />
          <PicksCard tenant={tenant} />
          <OverridesCard tenant={tenant} />
          <SpendCard tenant={tenant} />
        </div>
      </div>
    </>
  );
}
