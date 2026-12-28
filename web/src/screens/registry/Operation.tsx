// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One operation: its last 24 hours in numbers and what it runs (Overview), the route its calls run on (Route), and
// its history (Changes). Its status, the list row's, is in the header.
import { type CSSProperties, Fragment, type ReactNode, useEffect, useState } from 'react';
import type { components } from '../../api/schema';
import type { ApiObject, ModelSpec, Settings, ThinkingLevel } from '../../api/types';
import { can, useSession } from '../../session/session';
import { href, navigate, replaceHash } from '../../shell/route';
import { howMany } from '../../lib/changeSets';
import { ago, count, duration, money, NONE, percent } from '../../lib/format';
import { forVendors, LADDER, levelLabels, nearestLevel, sentLine, useModelThinking } from '../../lib/thinking';
import { useApi } from '../../lib/useApi';
import { ChangeLine } from '../../ui/ChangeLine';
import { Chip } from '../../ui/Chip';
import { callsHref, type EntityKind, EntityLink } from '../../ui/EntityLink';
import { NOT_SET } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState, Icon, PageHeader, Tabs } from '../../ui/kit';
import { MoreMenu } from '../../ui/MoreMenu';
import { RenameDrawer } from '../../ui/RenameDrawer';
import { RouteTags, RouteView } from '../../ui/RouteView';
import { LEVEL_WORDS } from '../../ui/ThinkingSelect';
import { StatTile } from '../../ui/StatTile';
import { StatusMark } from '../../ui/StatusIcon';
import { WhereUsed } from '../../ui/WhereUsed';
import { useFailedAttempts } from '../analytics/analytics';
import { Changes } from './Changes';
import { DeleteObjectDialog } from './DeleteObject';
import { OperationEditor, ownParts, PrivacyEditor, TYPE_LABEL } from './OperationForm';
import { ModelTag } from './Operations';
import { OverridesCard } from './OverridesCard';
import { callsOf, failedOf, health, healthWord, type OpUse, RANGE, useOpUse } from './opsUse';
import { RenameSaid } from './RenameSaid';
import { USE_WORDS } from './PrivacyFields';
import {
  byName, editRole, type Effective, effectiveRoute, opView, type OpView, type Registry, type Served, served, SETTING_KEYS,
  type SettingKey, THINKING_LADDER,
} from './registry';
import {
  effectivePicks, effectivePrivacy, effectiveUse, isNotBuilt, needWords, type PickPolicy, type PrivacyCheck, privacyText, reasonWords,
  type Source, unmetHeadline,
} from './registry';
import { RouteEditorDrawer } from './RouteEditor';
import { breakable, FromNote, type PromptRef, SETTING_LABEL, settingWords } from './Settings';
import type { BulkResult } from '../../lib/changeSets';
import { aloneRename, formerOwner, formerWords, leaveNotice, NO_RESULT, renamedBack, renamedBackSaid, renamedSaid, usePageNotice } from '../../lib/renames';
import { SetApplied } from '../../ui/SetApplied';
import './operation-page.css';

export type OpTab = 'overview' | 'route' | 'changes';

const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
const cx = (...n: (string | false | undefined)[]) => n.filter(Boolean).join(' ');
const TAG = ['a', 'b', 'c'];
const tag = (i: number) => TAG[Math.min(i, 2)];
const letter = (i: number) => String.fromCharCode(65 + (i % 26));

// RunningExperiments links each running experiment on the operation to its page, each the experiment's tag after
// its label, in a card header or on a line of its own. With none, or when the request fails, nothing shows.
function RunningExperiments({ name, line }: { name: string; line?: boolean }) {
  const running = useApi<components['schemas']['ExperimentList']>('/admin/v1/experiments', { operation: name, state: 'running' });
  const list = running.data?.experiments ?? [];
  if (!list.length) return null;
  const links = list.map((e) => (
    <span key={e.name} className="rg-exp">
      <span className="rg-exp-l">Experiment</span>
      <EntityLink kind="experiment" name={e.name} variant="tag" aria-label={`Experiment ${e.name}`} />
    </span>
  ));
  return line ? <div className="rg-acts rg-gap">{links}</div> : <>{links}</>;
}

// OwnSettings is what a variant sets, in words, with what it names a link: "Thinking low, Model small-1".
function OwnSettings({ r, settings }: { r: Registry; settings: Settings | undefined }) {
  const parts = ownParts(settings);
  if (!parts.length) return <>Runs the operation's settings.</>;
  return (
    <>
      {parts.map((p, i) => (
        <Fragment key={p.label}>
          {i > 0 && ', '}{p.label}{' '}
          {p.own?.[0] === 'model' ? <ModelTag r={r} name={String(p.own[1])} text />
            : p.own?.[0] === 'vendors' || p.own?.[0] === 'prompt' ? settingValue(...p.own) : p.words}
        </Fragment>
      ))}
    </>
  );
}

// ABTest shows the operation's variants: the split of the calls, and what each variant sets, in words.
function ABTest({ r, v, onEdit }: { r: Registry; v: OpView; onEdit?: () => void }) {
  const variants = v.spec.variants ?? [];
  const total = variants.reduce((n, x) => n + x.weight, 0) || 1;
  return (
    <Card className="rg-ab rg-gap">
      <CardHeader title="A/B test">
        <RunningExperiments name={v.name} />
        <span className="muted rg-hint hide-phone">Weights {variants.map((x) => x.weight).join(' / ')}</span>
        {onEdit && <Button size="xs" onClick={onEdit}>Edit variants</Button>}
      </CardHeader>
      <div className="wbar" title={variants.map((x, i) => `${letter(i)} ${percent(x.weight / total)}`).join(', ')}>
        {variants.map((x, i) => <i key={x.name} className={tag(i)} style={{ flex: x.weight }} />)}
      </div>
      <div className="vars" style={{ '--n': Math.min(variants.length, 3) } as CSSProperties}>
        {variants.map((x, i) => (
          <div key={x.name} className="var">
            <div className="vh">
              <span className={cx('vtag', tag(i))}>{letter(i)}</span>
              <span className="vn">{x.name}</span>
              <span className="muted rg-hint">{percent(x.weight / total)}</span>
            </div>
            <div className="spec"><OwnSettings r={r} settings={x.settings} /></div>
          </div>
        ))}
      </div>
    </Card>
  );
}

// ModelCard is what the operation's calls run on, a labelled line each, every record its tag as the lists draw it:
// the model (the one its family runs now, when the operation names a family), the family, and the vendors of the
// route in force, tier by tier with the arrow before each next tier. Where the setting comes from follows the record
// the operation names. The lines fill the card beside Thinking, so it has no blank band under one sentence.
function ModelCard({ v, run, onChange }: { v: OpView; run: Served; onChange?: () => void }) {
  const m = v.settings.model;
  const name = run.model;
  const model = run.spec;
  const { tiers, missing } = effectiveRoute(model, v.settings.vendors?.value as string[] | undefined);
  const family = run.family ?? model?.family;
  const from = m && <FromNote source={m.source} group={v.spec.group} />;
  return (
    <Card>
      <CardHeader title="Model">
        {onChange && <Button size="xs" onClick={onChange}>Change model</Button>}
      </CardHeader>
      <div className="cb">
        {name ? (
          <dl className="kv rg-set op-model">
            <div className="rg-kvr">
              <dt>Model</dt>
              <dd><EntityLink kind="model" name={name} variant="tag" />{!run.family && from}</dd>
            </div>
            {family && (
              <div className="rg-kvr">
                <dt>Family</dt>
                <dd><EntityLink kind="family" name={family} variant="tag" />{run.family && from}</dd>
              </div>
            )}
            {model && !missing && tiers.length > 0 && (
              <div className="rg-kvr">
                <dt>Vendors</dt>
                <dd><RouteTags tiers={tiers} /></dd>
              </div>
            )}
          </dl>
        ) : (
          <p className="muted rg-plain">No model is set for this operation.</p>
        )}
        {name && !model && <div className="foot rg-warn">This model is not in the registry.</div>}
      </div>
    </Card>
  );
}

// ThinkingCard is the operation's thinking level among its model's levels: a row of segments, one a level, where the
// level in force alone is filled and named in bold, and the others are quiet. It is a pick of one, not a meter that
// fills up to it. Once the levels of the model the operation names are read (GET /admin/v1/thinking/levels), it draws only that model's levels, each in the word its route's
// first vendor is sent, with what each vendor gets, and says when the level set is one the model lacks and what
// calls send instead, or that no level is sent (a model with only none, asked another: core.MapThinking never
// turns thinking off). The words and the vendors follow the operation's vendor order in force. The scale's label,
// over it, names run, the model whose levels it draws. While they load, when they cannot be read, and with no model, it
// is LadderCard.
function ThinkingCard({ v, model, run, onChange }: { v: OpView; model?: ModelSpec; run?: string; onChange?: () => void }) {
  const t = v.settings.thinking;
  const level = t?.value as ThinkingLevel | undefined;
  const name = v.settings.model?.value as string | undefined;
  const { data } = useModelThinking(name);
  const m = data && forVendors(data, v.settings.vendors?.value as string[] | undefined);
  if (!m) return <LadderCard v={v} model={model} onChange={onChange} />;
  const levels = LADDER.filter((l) => m.levels.includes(l as ThinkingLevel));
  const labels = levelLabels(m);
  const sent = level ? nearestLevel(m.levels, level) : undefined;
  const at = sent ? levels.indexOf(sent) : -1;
  const n = { '--n': levels.length } as CSSProperties;
  return (
    <Card>
      <CardHeader title="Thinking">
        {t && <FromNote source={t.source} group={v.spec.group} />}
        <span className="rg-level">{sent ? labels[sent] : level ? (LEVEL_WORDS[level] ?? level) : NOT_SET}</span>
        {onChange && <Button size="xs" onClick={onChange}>Change thinking</Button>}
      </CardHeader>
      <div className="cb">
        {levels.length > 0 ? (
          <>
            {run && <div className="rg-takes">Levels of <EntityLink kind="model" name={run} preview={false} /></div>}
            <div className="ladder" style={n}>
              {levels.map((l, i) => <i key={l} className={cx(i === at && 'f')} title={labels[l]} />)}
            </div>
            <div className="lad-l" style={n}>
              {levels.map((l, i) => <span key={l} className={cx(i === at && 'on')}>{labels[l]}</span>)}
            </div>
            {level && sent !== level && (
              <div className="foot rg-warn">
                <EntityLink kind="model" name={name ?? ''} preview={false} /> does not have {LEVEL_WORDS[level] ?? level}.{' '}
                {sent ? <>Calls send {labels[sent]}.</> : 'No level is sent.'}
              </div>
            )}
            {sent && <div className="foot">{sentLine(m, sent)}</div>}
          </>
        ) : (
          <div className="foot">
            This model has no thinking control.
            {/* The operation's level, or its only variant's, is set here; the group's or the project's is inherited. None
                is what a model with no thinking control gets, so it is not called unsent (as levelShown). */}
            {level && level !== 'none' && (t?.source === 'group' || t?.source === 'project' ? ' The level it inherits is not sent.' : ' The level set here is not sent.')}
          </div>
        )}
      </div>
    </Card>
  );
}

// LadderCard is bobr's six levels in bobr's words, faint where the model's capabilities lack one.
function LadderCard({ v, model, onChange }: { v: OpView; model?: ModelSpec; onChange?: () => void }) {
  const t = v.settings.thinking;
  const level = t?.value as ThinkingLevel | undefined;
  const at = level ? THINKING_LADDER.indexOf(level) : -1;
  const accepted = model ? (model.capabilities?.thinking_levels ?? []) : undefined;
  const faint = (l: ThinkingLevel) => accepted !== undefined && !accepted.includes(l);
  return (
    <Card>
      <CardHeader title="Thinking">
        {t && <FromNote source={t.source} group={v.spec.group} />}
        <span className="rg-level">{level ? cap(level) : NOT_SET}</span>
        {onChange && <Button size="xs" onClick={onChange}>Change thinking</Button>}
      </CardHeader>
      <div className="cb">
        <div className="ladder">
          {THINKING_LADDER.map((l, i) => <i key={l} className={cx(i === at && 'f', faint(l) && 'x')} title={cap(l)} />)}
        </div>
        <div className="lad-l">
          {THINKING_LADDER.map((l, i) => <span key={l} className={cx(i === at && 'on', faint(l) && 'x')}>{cap(l)}</span>)}
        </div>
        {accepted !== undefined && accepted.length === 0 && <div className="foot">This model has no thinking control.</div>}
      </div>
    </Card>
  );
}

const TENANT_KEYS_TEXT: Record<string, string> = {
  use: "A tenant's own key first. When it fails, the operator's key serves unless that key is set to exclusive.",
  required: "Calls need the tenant's own key.",
  off: 'Tenant keys are ignored.',
};

// UNSET_KEYS says what calls do when no level sets tenant_keys, after NOT_SET and a colon, as the privacy form says it.
const UNSET_KEYS: Record<string, string> = { use: `${NOT_SET}: use a tenant's own key first` };

// PickNames is who may pick what: the operation's model, then each listed model, each a link to its page.
function PickNames({ model, policy }: { model: string | undefined; policy: PickPolicy | undefined }) {
  if (!policy?.models?.length) return <span className="rg-picks">No picks: calls run the operation's model</span>;
  const picks = [
    ...(model ? [{ model, words: " (the operation's model)" }] : []),
    ...policy.models.filter((m) => m.model !== model).map((m) => ({ model: m.model, words: m.own_key ? ' (own key only)' : '' })),
  ];
  return (
    <span className="rg-picks">
      {picks.map((p, i) => (
        <Fragment key={p.model}>{i > 0 && ', '}<EntityLink kind="model" name={p.model} preview={false} />{p.words}</Fragment>
      ))}
    </span>
  );
}

// ScopeName is a privacy requirement's scope, "operation support.private" or "variant support.private/b", with the
// operation a link to its page (a variant is on its operation's page).
function ScopeName({ scope }: { scope: string }) {
  const m = /^(operation|variant) (([^/\s]+)(\/\S+)?)$/.exec(scope);
  if (!m) return <>{scope}</>;
  return <>{m[1]} <EntityLink kind="operation" name={m[3]} preview={false}>{m[2]}</EntityLink></>;
}

// CheckLines is the server's privacy check for one operation, or why there is none, each requirement in words. A
// requirement no vendor meets is the kit's warning note: who asks and what, one line per vendor that falls short,
// and Edit override for an override when onEditOverride is given.
function CheckLines({ name, onEditOverride }: { name: string; onEditOverride?: (override: string) => void }) {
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
          <ScopeName scope={q.scope} />{': '}{needWords(q.need)}{', met by '}
          {q.met_by?.length
            ? q.met_by.map((v, j) => <Fragment key={v}>{j > 0 && ', '}<EntityLink kind="vendor" name={v} preview={false} /></Fragment>)
            : 'no vendor'}
        </div>
      ))}
      {unmet.map((u, i) => (
        <div key={`u${i}`} className="note warn op-unmet">
          <Icon name="info" size={14} />
          <div>
            <p className="op-unmet-h"><ChangeLine text={unmetHeadline(u)} /></p>
            {(u.reasons ?? []).length > 0 && (
              <ul>{(u.reasons ?? []).map((x, j) => (
                // A reason starts with its vendor, a name; the adapter it may name after is an id, in the code font.
                <li key={j}><ChangeLine text={reasonWords(x)} names={new Map<string, EntityKind>([[x.split(' ', 1)[0], 'vendor']])} links={false} /></li>
              ))}</ul>
            )}
            {u.override && onEditOverride && (
              <Button size="xs" className="op-unmet-a" onClick={() => onEditOverride(u.override)}>Edit override</Button>
            )}
          </div>
        </div>
      ))}
    </>
  );
}

// TenancyCard shows what the operation requires of a vendor, in words, with the level that sets each part, the models
// callers may pick, the tenant_keys setting, and the server's privacy check for this operation. onEditOverride opens
// an override's drawer from the check.
function TenancyCard({ v, onEdit, onEditOverride }: { v: OpView; onEdit?: () => void; onEditOverride?: (override: string) => void }) {
  const only = v.spec.variants?.length === 1 ? v.spec.variants[0] : undefined;
  const privacy = effectivePrivacy(v, only);
  const picks = effectivePicks(v, only);
  const use = effectiveUse(v, only);
  const keys = USE_WORDS[use.use || 'use']; // as the form's list names it; effectiveUse never returns "", which the type allows
  const model = typeof v.settings.model?.value === 'string' ? v.settings.model.value : undefined;
  const line = (text: ReactNode, key?: string) => <div key={key} className="muted rg-hint rg-zero">{text}</div>;
  const from = (s: Source) => <FromNote source={s} group={v.spec.group} operation />;
  return (
    <Card className="rg-gap">
      <CardHeader title="Privacy and picks">
        {onEdit && <Button size="xs" onClick={onEdit}>Change privacy and picks</Button>}
      </CardHeader>
      <div className="cb">
        <dl className="kv rg-set">
          <div className="rg-kvr">
            <dt>Requires</dt>
            <dd>
              {privacy.levels.length ? privacy.levels.map((l) => (
                <div key={l.source} className="rg-need">{cap(needWords(privacyText(l.need)))} {from(l.source)}</div>
              )) : <span className="faint rg-zero">Nothing</span>}
            </dd>
          </div>
          <div className="rg-kvr">
            <dt>Callers may pick</dt>
            <dd><PickNames model={model} policy={picks?.policy} />{picks && from(picks.source)}</dd>
          </div>
          <div className="rg-kvr">
            <dt>Tenant keys</dt>
            <dd>
              <span>{use.source ? keys : UNSET_KEYS[use.use] ?? `${NOT_SET}: ${keys.toLowerCase()}`}</span>
              {use.source && from(use.source)}
              {TENANT_KEYS_TEXT[use.use] && line(TENANT_KEYS_TEXT[use.use])}
              {line("Each key's mode is set on the Tenants screen.")}
            </dd>
          </div>
          <div className="rg-kvr">
            <dt>Vendors that qualify</dt>
            <dd><CheckLines name={v.name} onEditOverride={onEditOverride} /></dd>
          </div>
        </dl>
        <div className="foot">Tenant overrides can require more for their tenant.</div>
      </div>
    </Card>
  );
}

// UNSET says what a call runs with when no level sets the setting, after NOT_SET and a colon, as the forms say it.
// A setting not listed here says NOT_SET alone.
const UNSET: Partial<Record<SettingKey, string>> = { vendors: `${NOT_SET}: the model's route`, eval_gate: `${NOT_SET}: off` };

// settingValue is a setting in words as settingWords says it, with each vendor's and the prompt's name a link. tag
// draws the prompt as the kit's tag, the one chip every page names a prompt with: its icon, its name, then the
// version a call is pinned to ("v3") or the label it follows, where a version stands. In a sentence (what a variant
// sets) the prompt stays words.
function settingValue(k: SettingKey, v: unknown, tag?: boolean): ReactNode {
  if (k === 'vendors' && Array.isArray(v)) {
    return v.map((x, i) => <Fragment key={i}>{i > 0 && ', '}<EntityLink kind="vendor" name={String(x)} preview={false} /></Fragment>);
  }
  if (k === 'prompt' && v && typeof v === 'object' && typeof (v as PromptRef).name === 'string') {
    const p = v as PromptRef;
    if (tag) {
      return p.version
        ? <EntityLink kind="prompt" name={p.name} variant="tag" version={p.version} />
        : <EntityLink kind="prompt" name={p.name} variant="tag">{p.name}{' '}<span className="mono ent-ver">{p.label || 'production'}</span></EntityLink>;
    }
    // The name breaks only after a slash and before the @, as settingWords breaks it.
    return (
      <span>
        <EntityLink kind="prompt" name={p.name} preview={false}>{breakable(p.name)}</EntityLink><wbr /><span className="mono">@{p.version ? `v${p.version}` : p.label || 'production'}</span>
      </span>
    );
  }
  return settingWords(k, v);
}

// OperationSettings lists the settings the operation's calls run with, but the model and the thinking level,
// which the cards above show: each value in words, or what no value means, and the level it comes from.
function OperationSettings({ effective, group }: { effective: Partial<Record<SettingKey, Effective>>; group?: string }) {
  return (
    <dl className="kv rg-set">
      {SETTING_KEYS.filter((k) => k !== 'model' && k !== 'thinking').map((k) => {
        const e = effective[k];
        return (
          <div key={k} className="rg-kvr">
            <dt>{SETTING_LABEL[k]}</dt>
            <dd className={e ? undefined : 'faint'}>
              {e ? settingValue(k, e.value, true) : UNSET[k] ?? NOT_SET}
              {e && <FromNote source={e.source} group={group} />}
            </dd>
          </div>
        );
      })}
    </dl>
  );
}

// runOf is what the operation's model setting runs: a family name runs the family's current model.
const runOf = (r: Registry, v: OpView) => served(r, v.settings.model?.value as string | undefined);

// UseTiles is the operation's last 24 hours, the numbers of its row in the list, each a link to the calls behind it:
// all of them, the ones at or above the p95, the ones with an attempt that failed, the ones that cost anything. Each
// list is a filter the server applies to the whole 24 hours. An order would be the Calls page's own, of the calls it
// has loaded, and the slowest or the dearest call may be on a later page, so no tile orders its list. The p95 is cut
// to whole milliseconds, so the slowest call is never left out; its filter reads an attempt's time, so each call
// listed took the p95 or longer. With no call there is nothing to open.
// The error rate is the calls that ended failed or refused over all of them, and the line under it says so in
// counts ("58 of 1,204 calls failed"), so the rate is read with what it counts. Its list holds every call with an
// attempt that failed (failedOf), also one the next vendor then answered: when that is another number, a second
// line says it ("131 had a failed attempt"), beside the first where the tile has the room.
function UseTiles({ name, use, unread }: { name: string; use: OpUse; unread: boolean }) {
  const loading = !unread && use.calls === undefined;
  const hint = unread ? 'Could not be read' : `Last ${RANGE}`;
  const link = (o?: Parameters<typeof callsOf>[1]) => (use.calls ? callsOf(name, o) : undefined);
  const said = (n: number | undefined, words: (n: number) => string) => (n === undefined ? NONE : words(n));
  const failed = use.calls && use.errorRate ? failedOf(name) : null;
  const listed = useFailedAttempts(failed);
  // The calls the rate counts: the rate is their share of the calls, so its product with them is a whole number.
  const ended = use.calls && use.errorRate !== undefined ? Math.round(use.errorRate * use.calls) : undefined;
  const counted = ended === undefined ? hint : `${count(ended)} of ${howMany(use.calls ?? 0, 'call')} failed`;
  const attempts = listed.n !== undefined && listed.n !== ended ? `${count(listed.n)} had a failed attempt` : undefined;
  return (
    <div className="tiles op-tiles">
      <StatTile label="Calls" value={said(use.calls, count)} hint={hint} href={link()} loading={loading} />
      <StatTile label="p95" value={said(use.p95, duration)} hint={hint} href={link(use.p95 !== undefined && use.p95 >= 1 ? { slow: Math.floor(use.p95) } : {})} loading={loading} />
      <StatTile label="Error rate" value={said(use.errorRate, percent)} hint={counted} note={attempts} noteBeside={attempts !== undefined}
        href={failed ? link({ failed: true }) : undefined} loading={loading || listed.loading} />
      <StatTile label="Cost" value={said(use.cost, money)} hint={hint} href={link(use.cost ? { paid: true } : {})} loading={loading} />
    </div>
  );
}

function Overview({ r, v, day, onTenancy, onOperation }: {
  r: Registry;
  v: OpView;
  day: ReturnType<typeof useOpUse>;
  onTenancy?: () => void;
  onOperation?: (focus: 'model' | 'thinking' | 'variants') => void; // the operation's drawer, at that field
}) {
  const run = runOf(r, v);
  const mayOverride = can(useSession(), editRole('override'));
  // override is the open override drawer, for the Overrides card's rows and the privacy check's Edit override.
  const [override, setOverride] = useState<{ object?: ApiObject } | null>(null);
  const editOverride = (name: string) => {
    const o = byName(r.overrides, name);
    if (o) setOverride({ object: o });
  };
  return (
    <>
      <UseTiles name={v.name} {...day} />
      <div className="two">
        <ModelCard v={v} run={run} onChange={onOperation && (() => onOperation('model'))} />
        <ThinkingCard v={v} model={run.spec} run={run.model} onChange={onOperation && (() => onOperation('thinking'))} />
      </div>
      {(v.spec.variants?.length ?? 0) > 1
        ? <ABTest r={r} v={v} onEdit={onOperation && (() => onOperation('variants'))} />
        : <RunningExperiments name={v.name} line />}
      <Card className="rg-gap">
        <CardHeader title="Settings">
          {onOperation && <Button size="xs" onClick={() => onOperation('model')}>Change settings</Button>}
        </CardHeader>
        <div className="cb">
          <OperationSettings effective={v.settings} group={v.spec.group} />
          <div className="foot">Without tenant and entity overrides.</div>
        </div>
      </Card>
      <TenancyCard v={v} onEdit={onTenancy} onEditOverride={mayOverride ? editOverride : undefined} />
      <OverridesCard r={r} v={v} editing={override} onEditing={setOverride} />
      <div className="rg-gap">
        <WhereUsed kind="operation" name={v.name} />
      </div>
    </>
  );
}

// FROM says where an operation's vendor order comes from.
const FROM: Record<Source, string> = { variant: 'the variant', operation: 'the operation', group: 'group', project: 'project' };

// Route draws the route the operation's calls take: its model's route, or the route its vendor order makes.
// Someone who may write models edits that route on the model from here.
function Route({ r, v }: { r: Registry; v: OpView }) {
  const session = useSession();
  const [editing, setEditing] = useState(false);
  const run = runOf(r, v);
  const name = run.model;
  // The stored model, never run.spec: for a family, run.spec carries a family key the model does not store.
  const model = byName(r.models, name);
  const vendors = v.settings.vendors?.value as string[] | undefined;
  return (
    <Card>
      <CardHeader title="Route">
        {model && can(session, editRole('model')) && <Button size="xs" onClick={() => setEditing(true)}>Edit route</Button>}
      </CardHeader>
      {name && run.spec && (
        <p className="rg-order">
          Set on <EntityLink kind="model" name={name} preview={false} />
          {run.family && <>, the current model of family <EntityLink kind="family" name={run.family} preview={false} /></>}
        </p>
      )}
      {run.spec ? (
        <>
          {vendors?.length ? (
            <p className="rg-order">
              Vendor order from {FROM[v.settings.vendors?.source ?? 'operation']}:{' '}
              {vendors.map((x, i) => <Fragment key={x}>{i > 0 && ', '}<EntityLink kind="vendor" name={x} preview={false} /></Fragment>)}
            </p>
          ) : null}
          <RouteView route={run.spec.route ?? []} model={name} vendors={vendors} modelPrice={run.spec.price} />
        </>
      ) : (
        <p className="rg-note">
          {name ? <>No model named <span className="nm">{name}</span> is in the registry.</> : 'No model is set for this operation.'}
        </p>
      )}
      {editing && model && (
        <RouteEditorDrawer model={model} onClose={() => setEditing(false)}
          onSaved={() => {
            setEditing(false);
            r.reload();
          }} />
      )}
    </Card>
  );
}

// Fact is one fact of the header's line: a chip that says its label, then its value.
function Fact({ label, children }: { label: string; children: ReactNode }) {
  return <Chip className="op-fact"><span className="op-fl">{label}</span><span className="op-fv">{children}</span></Chip>;
}

export function OperationPage({ r, name, tab }: { r: Registry; name: string; tab: OpTab }) {
  const session = useSession();
  // editor is the operation's drawer, opened at the top, the model, the thinking level or the variants. A save from
  // it, or from the privacy drawer, is said once, by the editor's toast.
  const [editor, setEditor] = useState<{ focus?: 'model' | 'thinking' | 'variants' } | null>(null);
  const [tenancy, setTenancy] = useState(false);
  const canEdit = can(session, editRole('operation'));
  const openEditor = (focus?: 'model' | 'thinking' | 'variants') => setEditor({ focus });
  const o = byName(r.operations, name);
  const day = useOpUse(o && name, o?.former_names);
  const [deleting, setDeleting] = useState(false);
  const [renaming, setRenaming] = useState(false);
  // movedTo is the name a rename, or a revert or an undo of one, gave the operation. The page waits until the
  // list holds it, then opens it there, on this tab, in place of this address, which names nothing now. A failed
  // reload opens it too: that page offers Try again.
  const [movedTo, setMovedTo] = useState<string>();
  const arrived = movedTo !== undefined && (byName(r.operations, movedTo) !== undefined || r.error !== undefined);
  useEffect(() => {
    if (arrived && movedTo) replaceHash(tab === 'overview' ? href('operations', movedTo) : href('operations', movedTo, tab), { renamed: true });
  }, [arrived, movedTo, tab]);
  // notice is the line a page left for this one: what a rename did, with Undo all for its set.
  const [notice, setNotice] = usePageNotice('operation', name);
  // follow opens the operation under to once the list holds it, with message over it.
  const follow = (to: string, message: string, result: BulkResult = NO_RESULT) => {
    leaveNotice('operation', to, { message, result });
    setMovedTo(to);
    r.reload();
  };
  // undone follows the name an undo gave back, else reads the lists again.
  const undone = (res: BulkResult) => {
    const back = renamedBack(res, 'operation', name);
    if (back) follow(back, renamedBackSaid('operation', name, back), res);
    else r.reload();
  };
  // nowNamed is the operation's name now when this address names a former name of it: the page opens there.
  const nowNamed = !r.loading && r.error === undefined && !o && movedTo === undefined ? formerOwner(r.operations, name)?.name : undefined;
  useEffect(() => {
    if (!nowNamed) return;
    leaveNotice('operation', nowNamed, { message: formerWords('operation', name, nowNamed), result: NO_RESULT });
    replaceHash(tab === 'overview' ? href('operations', nowNamed) : href('operations', nowNamed, tab), { renamed: true });
  }, [nowNamed, name, tab]);
  const tabs = [
    { value: 'overview' as const, label: 'Overview', href: href('operations', name) },
    { value: 'route' as const, label: 'Route', href: href('operations', name, 'route') },
    { value: 'changes' as const, label: 'Changes', href: href('operations', name, 'changes') },
  ];
  // The header, in the kit's order: the crumb line (the shell's project, then Operations, then this name), the name,
  // its version as an outlined chip that opens the Changes tab, its status in a word (what the word says of the last
  // 24 hours is in its title), the tabs, then See its calls, and for an editor the More menu, which holds Rename and
  // Delete, and last the page's one filled button, Edit. Under the bar is the line of facts, a chip each: the version
  // is not one of them, the chip beside the name says it.
  const spec = o && opView(r, o).spec;
  const mark = health(day.use, day.unread);
  const state = healthWord(day.use, day.unread);
  const header = (
    <PageHeader
      icon="ops"
      crumbs={[{ label: 'Operations', href: href('operations') }]}
      title={name}
      label={name}
      status={o && (
        <>
          <Chip mono outline href={href('operations', name, 'changes')} aria-label={`Version ${o.version}, open its changes`}
            title={`Version ${o.version}, open its changes`}>
            v{o.version}
          </Chip>
          {state && <StatusMark value={mark.value} tone={mark.tone} word={state} title={mark.label} />}
        </>
      )}
      tabs={o && <Tabs value={tab} tabs={tabs} />}
      facts={o && spec && (
        <>
          <Fact label="Group"><EntityLink kind="group" name={spec.group} preview={false} /></Fact>
          <Fact label="Type">{TYPE_LABEL[spec.type] ?? spec.type}</Fact>
          {o.former_names?.length ? <Fact label="Formerly"><span className="nm">{o.former_names.join(', ')}</span>, which calls can still use</Fact> : null}
          <Fact label="Sensitive">{spec.sensitive ? 'Yes, never stored' : 'No'}</Fact>
          <Fact label="Updated">{o.updated_by}, {ago(o.updated_at)}</Fact>
        </>
      )}
      actions={o && (
        <>
          <Button size="sm" icon="calls" href={callsHref({ operation: name })}>See its calls</Button>
          {canEdit && <MoreMenu label={`More for operation ${name}`} items={[
            { key: 'rename', label: 'Rename', run: () => setRenaming(true) },
            { key: 'delete', label: 'Delete', danger: true, run: () => setDeleting(true) },
          ]} />}
          {canEdit && <Button size="sm" variant="primary" onClick={() => openEditor()}>Edit</Button>}
        </>
      )}
    />
  );
  if (r.error) return <>{header}<ErrorState error={r.error} onRetry={r.reload} /></>;
  if (r.loading || movedTo !== undefined || nowNamed !== undefined) return header;
  if (!o) {
    return (
      <>
        {header}
        {/* As every page says an object that is not there: a title with no period, one sentence, and the way back. */}
        <EmptyState gone icon="ops" title={`No operation named ${name}`} action={<Button href={href('operations')}>All operations</Button>}>
          It may have been renamed or deleted.
        </EmptyState>
      </>
    );
  }
  const v = opView(r, o);
  return (
    <>
      {header}
      <div className="scroll">
        <div className="content">
          {/* What a rename did: one made in a set is said with Undo all for the set, one made alone with its own Undo. */}
          {notice && (aloneRename(notice.result)
            ? <RenameSaid message={notice.message} change={aloneRename(notice.result)!} where="on the Changes tab" onUndone={(back) => follow(back, renamedBackSaid('operation', name, back))} />
            : <SetApplied message={notice.message} result={notice.result} onClose={() => setNotice(undefined)} onUndone={undone} />)}
          {tab === 'overview' && (
            <Overview
              r={r}
              v={v}
              day={day}
              onOperation={canEdit ? openEditor : undefined}
              onTenancy={canEdit ? () => setTenancy(true) : undefined}
            />
          )}
          {tab === 'route' && <Route r={r} v={v} />}
          {tab === 'changes' && (
            <Changes kind="operation" name={name} version={o.version}
              onReverted={(renamedTo) => (renamedTo ? follow(renamedTo, renamedBackSaid('operation', name, renamedTo)) : r.reload())} />
          )}
        </div>
      </div>
      {tenancy && (
        <PrivacyEditor r={r} object={o} onClose={() => setTenancy(false)}
          onSaved={() => r.reload()} />
      )}
      {editor && (
        <OperationEditor r={r} object={o} focus={editor.focus} onClose={() => setEditor(null)}
          onSaved={() => r.reload()}
          onDeleted={() => {
            r.reload();
            navigate(href('operations'));
          }} />
      )}
      {/* Delete from the More menu: the list opens after it, as after the editor's own Delete. */}
      {deleting && (
        <DeleteObjectDialog kind="operation" noun="operation" object={o} onClose={() => setDeleting(false)} onChanged={r.reload}
          onDeleted={() => {
            r.reload();
            navigate(href('operations'));
          }} />
      )}
      {renaming && (
        <RenameDrawer target={{ kind: 'operation', name }} onClose={() => setRenaming(false)}
          onRenamed={(to, res) => {
            setRenaming(false);
            follow(to, renamedSaid('operation', name, to), res);
          }} />
      )}
    </>
  );
}
