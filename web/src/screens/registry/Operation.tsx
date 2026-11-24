// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One operation: what it runs (Overview), the route its calls run on (Route), and its history
// (Changes).
import { type CSSProperties, useState } from 'react';
import type { ModelSpec, OverrideSpec, ThinkingLevel } from '../../api/types';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { ago, percent } from '../../lib/format';
import { Button, Card, CardHeader, EmptyState, ErrorState, Icon, PageHeader, Pill, Tabs } from '../../ui/kit';
import { Changes } from './Changes';
import { Sensitive } from './Operations';
import {
  byName, editRole, effectiveRoute, opView, type OpView, ownSettings, type Registry, specOf, THINKING_LADDER, valueText,
} from './registry';
import { RouteTiers } from './RouteTiers';
import { FROM_LABEL, SettingsRows, specValue } from './Settings';
import { type EditTarget, SpecEditor } from './SpecEditor';

export type OpTab = 'overview' | 'route' | 'changes';

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
const cx = (...n: (string | false | undefined)[]) => n.filter(Boolean).join(' ');
const TAG = ['a', 'b', 'c'];
const tag = (i: number) => TAG[Math.min(i, 2)];
const letter = (i: number) => String.fromCharCode(65 + (i % 26));

function ABTest({ v }: { v: OpView }) {
  const variants = v.spec.variants ?? [];
  const total = variants.reduce((n, x) => n + x.weight, 0) || 1;
  return (
    <Card className="rg-ab">
      <CardHeader title="A/B test">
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

function ModelCard({ v, model }: { v: OpView; model?: ModelSpec }) {
  const m = v.settings.model;
  const name = typeof m?.value === 'string' ? m.value : undefined;
  const { tiers, missing } = effectiveRoute(model, v.settings.vendors?.value as string[] | undefined);
  const served = tiers.map((t) => (t.vendors ?? []).map((x) => x.vendor).join(' and ')).join(', then ');
  return (
    <Card>
      <CardHeader title="Model" />
      <div className="cb">
        {name ? (
          <div className="model">
            <a className="mono rg-mlink" href={href('models', name)}>{name}</a>
            {m && m.source !== 'operation' && <span className="muted">{FROM_LABEL[m.source]}</span>}
            {model?.follow === 'latest' && <Pill tone="violet"><Icon name="follow" size={12} />Follows the newest version</Pill>}
          </div>
        ) : (
          <p className="muted rg-plain">No model is set for this operation.</p>
        )}
        {name && !model && <div className="foot rg-warn">This model is not in the registry.</div>}
        {model && !missing && served && <div className="foot">{model.family ? `Family ${model.family}, served` : 'Served'} by {served}</div>}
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

function Overrides({ r, v, onEdit }: { r: Registry; v: OpView; onEdit?: (t: EditTarget) => void }) {
  const list = r.overrides.filter((o) => {
    const s = specOf<OverrideSpec>(o);
    return s.operation === v.name || (!!s.group && s.group === v.spec.group);
  });
  return (
    <Card className="rg-gap">
      <CardHeader title="Overrides" />
      {list.length ? (
        list.map((o) => {
          const s = specOf<OverrideSpec>(o);
          const own = ownSettings(s.settings);
          return (
            <div key={o.name} className="rg-tr rg-ov">
              <span>
                {s.tenant && <>Tenant <span className="mono">{s.tenant}</span></>}
                {s.tenant && s.entity && ', '}
                {s.entity && <>entity <span className="mono">{s.entity}</span></>}
                {s.group && <span className="muted">{` for group ${s.group}`}</span>}
              </span>
              <span className="mono rg-ell">{own.length ? own.map(([k, val]) => `${k}: ${specValue(val)}`).join(', ') : 'Sets nothing'}</span>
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

function Overview({ r, v, onEdit }: { r: Registry; v: OpView; onEdit?: (t: EditTarget) => void }) {
  const name = v.settings.model?.value as string | undefined;
  const model = byName(r.models, name) ? specOf<ModelSpec>(byName(r.models, name)) : undefined;
  return (
    <>
      {(v.spec.variants?.length ?? 0) > 1 && <ABTest v={v} />}
      <div className="two">
        <ModelCard v={v} model={model} />
        <ThinkingCard v={v} model={model} />
      </div>
      <Card className="rg-gap">
        <CardHeader title="Settings" />
        <div className="cb">
          <SettingsRows effective={v.settings} />
          <div className="foot">Without tenant and entity overrides.</div>
        </div>
      </Card>
      <Overrides r={r} v={v} onEdit={onEdit} />
    </>
  );
}

function Route({ r, v }: { r: Registry; v: OpView }) {
  const name = v.settings.model?.value as string | undefined;
  const o = byName(r.models, name);
  return (
    <Card>
      <CardHeader title={name ? <>Route for <span className="mono rg-plain">{name}</span></> : 'Route'} />
      <RouteTiers
        model={o ? specOf<ModelSpec>(o) : undefined}
        name={name}
        vendors={v.settings.vendors?.value as string[] | undefined}
        from={v.settings.vendors?.source}
      />
    </Card>
  );
}

export function OperationPage({ r, name, tab }: { r: Registry; name: string; tab: OpTab }) {
  const session = useSession();
  const [edit, setEdit] = useState<EditTarget | null>(null);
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
          {tab === 'overview' && <Overview r={r} v={v} onEdit={can(session, editRole('override')) ? setEdit : undefined} />}
          {tab === 'route' && <Route r={r} v={v} />}
          {tab === 'changes' && <Changes kind="operation" name={name} version={o.version} onReverted={r.reload} />}
        </div>
      </div>
      {edit && <SpecEditor {...edit} onClose={() => setEdit(null)} onSaved={r.reload} />}
    </>
  );
}
