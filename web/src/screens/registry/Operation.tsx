// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One operation: what it runs (Overview), the route its calls run on (Route), and its history
// (Changes).
import { type CSSProperties, type ReactNode, useState } from 'react';
import type { components } from '../../api/schema';
import type { ApiObject, ModelSpec, OverrideSpec, Settings, ThinkingLevel } from '../../api/types';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { ago, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { Button, Card, CardHeader, EmptyState, ErrorState, Field, PageHeader, Panel, Tabs } from '../../ui/kit';
import { RouteView } from '../../ui/RouteView';
import { WhereUsed } from '../../ui/WhereUsed';
import { Changes } from './Changes';
import { Sensitive } from './Operations';
import {
  byName, editRole, effectiveRoute, opView, type OpView, ownSettings, type Registry, type Served, served, specOf, THINKING_LADDER, valueText,
} from './registry';
import {
  effectivePicks, effectivePrivacy, effectiveUse, isNotBuilt, NAME, type PickPolicy, type PrivacyCheck, type PrivacyNeed, privacyText,
  type Source, type TenantKeyUse,
} from './registry';
import { FROM_LABEL, SettingsRows, specValue } from './Settings';
import { type EditTarget, SpecEditor } from './SpecEditor';

export type OpTab = 'overview' | 'route' | 'changes';

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
const cx = (...n: (string | false | undefined)[]) => n.filter(Boolean).join(' ');
const TAG = ['a', 'b', 'c'];
const tag = (i: number) => TAG[Math.min(i, 2)];
const letter = (i: number) => String.fromCharCode(65 + (i % 26));

// RunningExperiments links each running experiment on the operation to its page, as links in a
// card header, or on a line of its own. With none, or when the request fails, nothing shows.
function RunningExperiments({ name, line }: { name: string; line?: boolean }) {
  const running = useApi<components['schemas']['ExperimentList']>('/admin/v1/experiments', { operation: name, state: 'running' });
  const list = running.data?.experiments ?? [];
  if (!list.length) return null;
  const links = list.map((e) => <a key={e.name} className="link" href={href('experiments', e.name)}>{`Experiment ${e.name}`}</a>);
  return line ? <div className="rg-acts">{links}</div> : <>{links}</>;
}

function ABTest({ v }: { v: OpView }) {
  const variants = v.spec.variants ?? [];
  const total = variants.reduce((n, x) => n + x.weight, 0) || 1;
  return (
    <Card className="rg-ab">
      <CardHeader title="A/B test">
        <RunningExperiments name={v.name} />
        <span className="muted rg-hint hide-phone">Weights {variants.map((x) => x.weight).join(' / ')}</span>
      </CardHeader>
      <div className="wbar" title={variants.map((x, i) => `${letter(i)} ${percent(x.weight / total)}`).join(', ')}>
        {variants.map((x, i) => <i key={x.name} className={tag(i)} style={{ flex: x.weight }} />)}
      </div>
      <div className="vars" style={{ '--n': Math.min(variants.length, 3) } as CSSProperties}>
        {variants.map((x, i) => {
          const own = ownSettings(x.settings);
          return (
            <div key={x.name} className="var">
              <div className="vh">
                <span className={cx('vtag', tag(i))}>{letter(i)}</span>
                <span className="vn mono">{x.name}</span>
                <span className="muted rg-hint">{percent(x.weight / total)}</span>
              </div>
              <div className="spec">
                {own.length
                  ? own.map(([k, val], j) => (
                    <span key={k}>
                      {j > 0 && ', '}
                      {k} <span className="mono">{valueText(val)}</span>
                    </span>
                  ))
                  : "Runs the operation's settings."}
              </div>
            </div>
          );
        })}
      </div>
    </Card>
  );
}

// ModelCard shows the model the operation names, or the family it names and the model that family
// runs now, and the vendors that serve it.
function ModelCard({ v, run }: { v: OpView; run: Served }) {
  const m = v.settings.model;
  const name = run.model;
  const model = run.spec;
  const { tiers, missing } = effectiveRoute(model, v.settings.vendors?.value as string[] | undefined);
  const by = tiers.map((t) => (t.vendors ?? []).map((x) => x.vendor).join(' and ')).join(', then ');
  return (
    <Card>
      <CardHeader title="Model" />
      <div className="cb">
        {name ? (
          <div className="model">
            {run.family ? (
              <span>
                Family <a className="mono rg-mlink" href={href('families', run.family)}>{run.family}</a>, on{' '}
                <a className="mono rg-mlink" href={href('models', name)}>{name}</a>
              </span>
            ) : (
              <a className="mono rg-mlink" href={href('models', name)}>{name}</a>
            )}
            {m && m.source !== 'operation' && <span className="muted">{FROM_LABEL[m.source]}</span>}
          </div>
        ) : (
          <p className="muted rg-plain">No model is set for this operation.</p>
        )}
        {name && !model && <div className="foot rg-warn">This model is not in the registry.</div>}
        {model && !missing && by && <div className="foot">{model.family && !run.family ? `Family ${model.family}, served` : 'Served'} by {by}</div>}
      </div>
    </Card>
  );
}

function ThinkingCard({ v, model }: { v: OpView; model?: ModelSpec }) {
  const t = v.settings.thinking;
  const level = t?.value as ThinkingLevel | undefined;
  const at = level ? THINKING_LADDER.indexOf(level) : -1;
  const accepted = model ? (model.capabilities?.thinking_levels ?? []) : undefined;
  const faint = (l: ThinkingLevel) => accepted !== undefined && !accepted.includes(l);
  return (
    <Card>
      <CardHeader title="Thinking">
        {t && t.source !== 'operation' && <span className="muted rg-hint">{FROM_LABEL[t.source]}</span>}
        <span className="rg-level">{level ? cap(level) : 'Not set'}</span>
      </CardHeader>
      <div className="cb">
        <div className="ladder">
          {THINKING_LADDER.map((l, i) => <i key={l} className={cx(i <= at && 'f', faint(l) && 'x')} title={cap(l)} />)}
        </div>
        <div className="lad-l">
          {THINKING_LADDER.map((l, i) => <span key={l} className={cx(i === at && 'on', faint(l) && 'x')}>{cap(l)}</span>)}
        </div>
        {accepted !== undefined && accepted.length === 0 && <div className="foot">This model has no thinking control.</div>}
      </div>
    </Card>
  );
}

// TENANCY_KEYS are the settings an override row also lists, after ownSettings.
const TENANCY_KEYS = ['privacy', 'picks', 'tenant_keys'] as const;

function Overrides({ r, v, onEdit }: { r: Registry; v: OpView; onEdit?: (t: EditTarget) => void }) {
  const list = r.overrides.filter((o) => {
    const s = specOf<OverrideSpec>(o);
    return s.operation === v.name || (!!s.group && s.group === v.spec.group) || (!s.operation && !s.group);
  });
  return (
    <Card className="rg-gap">
      <CardHeader title="Overrides" />
      {list.length ? (
        list.map((o) => {
          const s = specOf<OverrideSpec>(o);
          const own = ownSettings(s.settings);
          const tenancy = TENANCY_KEYS.filter((k) => s.settings?.[k] !== undefined && s.settings?.[k] !== '');
          const parts = [...own.map(([k, val]) => `${k}: ${specValue(val)}`), ...tenancy.map((k) => `${k}: ${specValue(s.settings![k])}`)];
          return (
            <div key={o.name} className="rg-tr rg-ov">
              <span>
                {s.tenant && <>Tenant <span className="mono">{s.tenant}</span></>}
                {s.tenant && s.entity && ', '}
                {s.entity && <>entity <span className="mono">{s.entity}</span></>}
                {s.group && <span className="muted">{` for group ${s.group}`}</span>}
                {!s.operation && !s.group && <span className="muted">{' for every operation'}</span>}
              </span>
              <span className="mono rg-ell">{parts.length ? parts.join(', ') : 'Sets nothing'}</span>
              <span>
                {onEdit && (
                  <Button size="xs" aria-label={`Edit override ${o.name}`} onClick={() => onEdit({ kind: 'override', object: o })}>Edit</Button>
                )}
              </span>
            </div>
          );
        })
      ) : (
        <p className="rg-note">No overrides.</p>
      )}
    </Card>
  );
}

const TENANT_KEYS_TEXT: Record<string, string> = {
  use: "A tenant's own key first. When it fails, the operator's key serves unless that key is set to exclusive.",
  required: "Calls need the tenant's own key.",
  off: 'Tenant keys are ignored.',
};

// fromText names the level a value comes from: "from group", "from the operation".
const fromText = (s: Source) => (s === 'operation' ? 'from the operation' : FROM_LABEL[s]);

// pickText is who may pick what: the operation's model, then each listed model.
function pickText(model: string | undefined, policy: PickPolicy | undefined): string {
  if (!policy?.models?.length) return "No picks: calls run the operation's model";
  const names = policy.models.filter((m) => m.model !== model).map((m) => (m.own_key ? `${m.model} (own key only)` : m.model));
  return [...(model ? [`${model} (the operation's model)`] : []), ...names].join(', ');
}

// CheckLines is the server's privacy check for one operation, or why there is none.
function CheckLines({ name }: { name: string }) {
  const check = useApi<PrivacyCheck>('/admin/v1/privacy/check', { operation: name });
  if (check.error) {
    if (isNotBuilt(check.error)) return <span className="muted rg-zero">The privacy check is not built yet.</span>;
    return <ErrorState error={check.error} onRetry={check.reload} />;
  }
  if (!check.data) return null;
  const reqs = check.data.requirements ?? [];
  const unmet = check.data.unmet ?? [];
  if (!reqs.length && !unmet.length) return <span className="muted rg-zero">No requirement to check.</span>;
  return (
    <>
      {reqs.map((q, i) => (
        <div key={`r${i}`} className={q.met_by?.length ? undefined : 'rg-warn'}>
          {`${q.scope}: ${q.need}, met by ${q.met_by?.length ? q.met_by.join(', ') : 'no vendor'}`}
        </div>
      ))}
      {unmet.map((u, i) => (
        <div key={`u${i}`} className="rg-warn">
          {`${u.override ? `Override ${u.override}` : `Operation ${u.operation}`}: ${u.need} - no vendor meets it (${(u.reasons ?? []).join('; ')})`}
        </div>
      ))}
    </>
  );
}

// TenancyCard shows what the operation requires of a vendor, the models callers may pick, the
// tenant_keys setting, and the server's privacy check for this operation.
function TenancyCard({ v, onEdit }: { v: OpView; onEdit?: () => void }) {
  const only = v.spec.variants?.length === 1 ? v.spec.variants[0] : undefined;
  const privacy = effectivePrivacy(v, only);
  const picks = effectivePicks(v, only);
  const use = effectiveUse(v, only);
  const need = privacyText(privacy.need);
  const model = typeof v.settings.model?.value === 'string' ? v.settings.model.value : undefined;
  const line = (text: ReactNode, key?: string) => <div key={key} className="muted rg-hint rg-zero">{text}</div>;
  return (
    <Card className="rg-gap">
      <CardHeader title="Privacy and picks">
        {onEdit && <Button size="xs" aria-label={`Edit privacy and picks of ${v.name}`} onClick={onEdit}>Edit</Button>}
      </CardHeader>
      <div className="cb">
        <dl className="kv rg-set">
          <div className="rg-kvr">
            <dt>Requires</dt>
            <dd>
              {need ? <span className="mono">{need}</span> : <span className="faint rg-zero">Nothing</span>}
              {privacy.levels.map((l) => line(`${privacyText(l.need)} ${fromText(l.source)}`, l.source))}
            </dd>
            <dd className="d muted" />
          </div>
          <div className="rg-kvr">
            <dt>Callers may pick</dt>
            <dd>{pickText(model, picks?.policy)}</dd>
            <dd className="d muted">{picks ? fromText(picks.source) : ''}</dd>
          </div>
          <div className="rg-kvr">
            <dt>Tenant keys</dt>
            <dd>
              <span className="mono">{use.source ? use.use : `${use.use} (the default)`}</span>
              {TENANT_KEYS_TEXT[use.use] && line(TENANT_KEYS_TEXT[use.use])}
              {line("Each key's mode is set on the Tenants screen.")}
            </dd>
            <dd className="d muted">{use.source ? fromText(use.source) : ''}</dd>
          </div>
          <div className="rg-kvr">
            <dt>Check</dt>
            <dd><CheckLines name={v.name} /></dd>
            <dd className="d muted" />
          </div>
        </dl>
        <div className="foot">Tenant overrides can require more for their tenant.</div>
      </div>
    </Card>
  );
}

const LOCKED = 'Removing a requirement needs the admin role';
const BAD_PICK = 'One model per line, like alt-1, or own-1 own-key';

// listText is an allow-list as its textarea shows it: one model per line, own-key after an own-key model.
const listText = (p: PickPolicy | undefined) => (p?.models ?? []).map((m) => (m.own_key ? `${m.model} own-key` : m.model)).join('\n');

// listOf reads the allow-list textarea, or undefined when a line is not a model name with an optional own-key.
function listOf(text: string): PickPolicy | undefined {
  const models: PickPolicy['models'] = [];
  for (const line of text.split('\n').map((l) => l.trim()).filter(Boolean)) {
    const [model, flag, ...rest] = line.split(/\s+/);
    if (!NAME.test(model) || rest.length || (flag !== undefined && flag !== 'own-key')) return undefined;
    models.push(flag ? { model, own_key: true } : { model });
  }
  return { models };
}

// TenancyForm edits the operation's own privacy, allow-list and tenant_keys setting, and hands the
// next spec to SpecEditor.
function TenancyForm({ v, admin, onClose, onNext }: { v: OpView; admin: boolean; onClose(): void; onNext(t: EditTarget): void }) {
  const own: Settings = v.spec.settings ?? {};
  const was: PrivacyNeed = own.privacy ?? {};
  const [zdr, setZdr] = useState(!!was.zdr);
  const [noTraining, setNoTraining] = useState(!!was.no_training);
  const [regions, setRegions] = useState((was.regions ?? []).join(', '));
  const [listed, setListed] = useState(own.picks !== undefined && own.picks !== null);
  const [list, setList] = useState(listText(own.picks));
  const [use, setUse] = useState<TenantKeyUse>(own.tenant_keys ?? '');
  const [error, setError] = useState<string>();
  const locked = (k: 'zdr' | 'no_training') => !admin && !!was[k];

  function next() {
    const picks = listed ? listOf(list) : undefined;
    if (listed && !picks) {
      setError(BAD_PICK);
      return;
    }
    setError(undefined);
    const privacy: PrivacyNeed = {};
    if (zdr) privacy.zdr = true;
    if (noTraining) privacy.no_training = true;
    const labels = regions.split(/[\s,]+/).filter(Boolean);
    if (labels.length) privacy.regions = labels;
    const settings: Settings = { ...own };
    if (Object.keys(privacy).length) settings.privacy = privacy;
    else delete settings.privacy;
    if (picks) settings.picks = picks;
    else delete settings.picks;
    if (use) settings.tenant_keys = use;
    else delete settings.tenant_keys;
    const spec = { ...v.spec };
    if (Object.keys(settings).length || v.spec.settings !== undefined) spec.settings = settings;
    else delete spec.settings;
    onNext({ kind: 'operation', object: { ...v.object, spec: spec as unknown as ApiObject['spec'] } });
    onClose();
  }

  const check = (label: string, k: 'zdr' | 'no_training', on: boolean, set: (b: boolean) => void) => (
    <label className="check" title={locked(k) ? LOCKED : undefined}>
      <input type="checkbox" checked={on} disabled={locked(k)} onChange={(e) => set(e.target.checked)} />
      {label}
    </label>
  );

  return (
    <Panel title={`Privacy and picks of ${v.name}`} onClose={onClose} className="rg-editor">
      <form
        className="rg-form"
        onSubmit={(e) => {
          e.preventDefault();
          next();
        }}
      >
        {check('Require zero data retention', 'zdr', zdr, setZdr)}
        {check('Require no training', 'no_training', noTraining, setNoTraining)}
        <Field label="Allowed regions" hint="Where calls may be processed, like eu or eu-west-1. Empty means any">
          <input className="input mono" value={regions} autoComplete="off" spellCheck={false} onChange={(e) => setRegions(e.target.value)} />
        </Field>
        {!admin && <p className="muted rg-hint rg-plain">You can add or narrow requirements. Removing or widening one needs the admin role.</p>}
        <div className="rg-acts" role="radiogroup" aria-label="Where the allowed models come from">
          <label className="check">
            <input type="radio" name="picks" checked={!listed} onChange={() => setListed(false)} />
            Inherit
          </label>
          <label className="check">
            <input type="radio" name="picks" checked={listed} onChange={() => setListed(true)} />
            This list
          </label>
        </div>
        <Field
          label="Models callers may pick"
          error={error}
          hint="One model per line; write own-key after a model only a tenant's own key may run. An empty list turns picks off"
        >
          <textarea className="input mono" rows={4} spellCheck={false} disabled={!listed} value={list} onChange={(e) => setList(e.target.value)} />
        </Field>
        <Field label="Tenant keys" hint="Each key's mode is set on the Tenants screen">
          <select className="input" value={use} onChange={(e) => setUse(e.target.value as TenantKeyUse)}>
            <option value="">Inherit (use by default)</option>
            <option value="use">use</option>
            <option value="required">required</option>
            <option value="off">off</option>
          </select>
        </Field>
        <div className="rg-acts">
          <Button type="submit" variant="primary">Continue</Button>
        </div>
      </form>
    </Panel>
  );
}

// runOf is what the operation's model setting runs: a family name runs the family's current model.
const runOf = (r: Registry, v: OpView) => served(r, v.settings.model?.value as string | undefined);

function Overview({ r, v, onEdit, onTenancy }: { r: Registry; v: OpView; onEdit?: (t: EditTarget) => void; onTenancy?: () => void }) {
  const run = runOf(r, v);
  return (
    <>
      {(v.spec.variants?.length ?? 0) > 1 ? <ABTest v={v} /> : <RunningExperiments name={v.name} line />}
      <div className="two">
        <ModelCard v={v} run={run} />
        <ThinkingCard v={v} model={run.spec} />
      </div>
      <Card className="rg-gap">
        <CardHeader title="Settings" />
        <div className="cb">
          <SettingsRows effective={v.settings} />
          <div className="foot">Without tenant and entity overrides.</div>
        </div>
      </Card>
      <TenancyCard v={v} onEdit={onTenancy} />
      <Overrides r={r} v={v} onEdit={onEdit} />
      <div className="rg-gap">
        <WhereUsed kind="operation" name={v.name} />
      </div>
    </>
  );
}

// FROM says where an operation's vendor order comes from.
const FROM: Record<Source, string> = { variant: 'the variant', operation: 'the operation', group: 'group', project: 'project' };

// Route draws the route the operation's calls take: its model's route, or the route its vendor order makes.
function Route({ r, v }: { r: Registry; v: OpView }) {
  const run = runOf(r, v);
  const name = run.model;
  const vendors = v.settings.vendors?.value as string[] | undefined;
  return (
    <Card>
      <CardHeader title={name ? <>Route for <span className="mono rg-plain">{name}</span>{run.family && `, family ${run.family}`}</> : 'Route'} />
      {run.spec ? (
        <>
          {vendors?.length ? <p className="rg-order">Vendor order from {FROM[v.settings.vendors?.source ?? 'operation']}: {vendors.join(', ')}</p> : null}
          <RouteView route={run.spec.route ?? []} model={name} vendors={vendors} modelPrice={run.spec.price} />
        </>
      ) : (
        <p className="rg-note">
          {name ? <>No model named <span className="mono">{name}</span> is in the registry.</> : 'No model is set for this operation.'}
        </p>
      )}
    </Card>
  );
}

export function OperationPage({ r, name, tab }: { r: Registry; name: string; tab: OpTab }) {
  const session = useSession();
  const [edit, setEdit] = useState<EditTarget | null>(null);
  const [tenancy, setTenancy] = useState(false);
  const o = byName(r.operations, name);
  const tabs = [
    { value: 'overview' as const, label: 'Overview', href: href('operations', name) },
    { value: 'route' as const, label: 'Route', href: href('operations', name, 'route') },
    { value: 'changes' as const, label: 'Changes', href: href('operations', name, 'changes') },
  ];
  const header = (
    <PageHeader
      icon="ops"
      crumbs={[{ label: 'Operations', href: href('operations') }]}
      title={<span className="mono">{name}</span>}
      tabs={o && <Tabs className="hide-phone" value={tab} tabs={tabs} />}
      actions={o && can(session, editRole('operation')) && (
        <Button size="sm" onClick={() => setEdit({ kind: 'operation', object: o })}>Edit</Button>
      )}
    />
  );
  if (r.error) return <>{header}<ErrorState error={r.error} onRetry={r.reload} /></>;
  if (r.loading) return header;
  if (!o) {
    return (
      <>
        {header}
        <EmptyState title={`No operation named ${name}.`} action={<a className="link" href={href('operations')}>All operations</a>} />
      </>
    );
  }
  const v = opView(r, o);
  return (
    <>
      {header}
      <Tabs className="subtabs" value={tab} tabs={tabs} />
      <div className="scroll">
        <div className="content">
          <dl className="props">
            <div><dt>Group</dt><dd className="mono">{v.spec.group}</dd></div>
            <div><dt>Type</dt><dd>{cap(v.spec.type)}</dd></div>
            <div><dt>Sensitive</dt><dd className="rg-flags">{v.spec.sensitive ? <><Sensitive />Yes, never stored</> : 'No'}</dd></div>
            <div><dt>Version</dt><dd>v{o.version}</dd></div>
            <div><dt>Updated</dt><dd>{o.updated_by}, {ago(o.updated_at)}</dd></div>
          </dl>
          {tab === 'overview' && (
            <Overview
              r={r}
              v={v}
              onEdit={can(session, editRole('override')) ? setEdit : undefined}
              onTenancy={can(session, editRole('operation')) ? () => setTenancy(true) : undefined}
            />
          )}
          {tab === 'route' && <Route r={r} v={v} />}
          {tab === 'changes' && <Changes kind="operation" name={name} version={o.version} onReverted={r.reload} />}
        </div>
      </div>
      {tenancy && <TenancyForm v={v} admin={can(session, 'admin')} onClose={() => setTenancy(false)} onNext={setEdit} />}
      {edit && <SpecEditor {...edit} onClose={() => setEdit(null)} onSaved={r.reload} />}
    </>
  );
}
