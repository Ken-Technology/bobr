// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The drawer that creates, edits and deletes an override: settings for one tenant, or one entity inside it,
// on one operation, one group or every operation. The operation page opens it with the operation filled in.
// Every change goes through patch, so what the form does not show (a setting this app does not know yet) is
// written back as it was. Styled by override-form.css.
import './override-form.css';
import { type ReactElement, useId, useMemo } from 'react';
import type { ApiObject, OverrideSpec, Settings } from '../../api/types';
import { count } from '../../lib/format';
import { patch } from '../../lib/objects';
import { overrideRefusals } from '../../lib/thinking';
import { can, useSession } from '../../session/session';
import { Section, Select } from '../../ui/form';
import { Field, Icon } from '../../ui/kit';
import type { Problem } from '../../ui/formContext';
import { ObjectEditor } from '../../ui/ObjectEditor';
import { GroupPicker, OperationPicker, TenantPicker } from '../../ui/pickers';
import { levelSource, type PickPolicy, type PrivacyNeed, refusalProblem, type Registry, type TenantKeyUse } from './registry';
import { settingText } from './Settings';
import { inheritedFor, SettingsForm } from './SettingsForm';

const NAME_HINT = 'Like acme-support-reply: lowercase letters, digits, dots, dashes and underscores.';
const MAX_BYTES = 256;

// Scope is what the override applies to. The draft says it: an operation key (empty until one is picked)
// is one operation, a group key one group, neither every operation. So the form keeps no state of its own,
// and Load the latest version moves it too.
type Scope = 'every' | 'operation' | 'group';
const SCOPES: { value: Scope; label: string }[] = [
  { value: 'every', label: 'Every operation' }, { value: 'operation', label: 'One operation' }, { value: 'group', label: 'One group' },
];

function scopeOf(s: OverrideSpec): Scope {
  if (s.operation !== undefined) return 'operation';
  if (s.group !== undefined) return 'group';
  return 'every';
}

const bytes = (s: string) => new TextEncoder().encode(s).length;
const control = (s: string) => [...s].some((c) => c.codePointAt(0)! < 0x20 || c.codePointAt(0) === 0x7f);
// plain mirrors ValidTenant in internal/core/tenancy.go: at most 256 bytes, no control character, no space at
// either end.
const plain = (s: string) => bytes(s) <= MAX_BYTES && !control(s) && s === s.trim();

// overrideProblem is what the server would refuse, in the form's order.
function overrideProblem(d: OverrideSpec): Problem[] | undefined {
  const out: Problem[] = [];
  const [tenant, entity] = [d.tenant ?? '', d.entity ?? ''];
  if (!tenant && !entity) out.push({ field: 'tenant', message: 'Set a tenant, an entity or both.' });
  if (!plain(tenant)) out.push({ field: 'tenant', message: 'A tenant is at most 256 bytes, with no space at either end.' });
  if (!plain(entity)) out.push({ field: 'entity', message: 'An entity is at most 256 bytes, with no space at either end.' });
  if (d.operation && d.group) out.push({ field: 'scope', message: 'An override applies to one operation or one group, not both. Pick one.' });
  else if (d.operation === '') out.push({ field: 'operation', message: 'Pick the operation.' });
  else if (d.group === '') out.push({ field: 'group', message: 'Pick the group.' });
  return out.length ? out : undefined;
}

const USE_WORDS: Record<string, string> = { use: "the tenant's own keys first", required: "the tenant's own keys only", off: 'no tenant keys' };

// needWords is a privacy requirement in words: "zero data retention and region eu".
function needWords(n: PrivacyNeed): string {
  const items: string[] = [];
  if (n.zdr) items.push('zero data retention');
  if (n.no_training) items.push('no training');
  if (n.regions?.length) items.push(`region ${n.regions.join(' or ')}`);
  return items.join(' and ');
}

// settingsWords is what an override sets, in short words, in the settings form's order: "thinking low",
// "max tokens 512", "requires zero data retention". A setting this app does not know reads "<key> set".
export function settingsWords(s: Settings | undefined): string[] {
  const out: string[] = [];
  const v = (s ?? {}) as Record<string, unknown>;
  const has = (k: string) => v[k] !== undefined && v[k] !== null && v[k] !== '' && !(Array.isArray(v[k]) && (v[k] as unknown[]).length === 0);
  const known = new Set<string>();
  const say = (k: string, words: () => string | undefined) => {
    known.add(k);
    if (!has(k)) return;
    const w = words();
    if (w) out.push(w);
  };
  say('model', () => `model ${String(v.model)}`);
  say('vendors', () => `vendors ${(v.vendors as string[]).join(' then ')}`);
  say('thinking', () => `thinking ${String(v.thinking)}`);
  say('max_tokens', () => (v.max_tokens === 0 ? undefined : `max tokens ${typeof v.max_tokens === 'number' ? count(v.max_tokens) : String(v.max_tokens)}`));
  say('temperature', () => `temperature ${String(v.temperature)}`);
  say('prompt', () => `prompt ${settingText('prompt', v.prompt)}`);
  say('cache', () => 'its own cache settings');
  say('capture', () => `capture ${v.capture ? 'on' : 'off'}`);
  say('eval_gate', () => `eval gate ${String(v.eval_gate)}`);
  say('privacy', () => {
    const w = needWords(v.privacy as PrivacyNeed);
    return w ? `requires ${w}` : undefined;
  });
  say('picks', () => {
    const models = (v.picks as PickPolicy).models ?? [];
    return models.length ? `callers may pick ${models.map((m) => (m.own_key ? `${m.model} (own key only)` : m.model)).join(' or ')}` : 'picks off';
  });
  say('tenant_keys', () => USE_WORDS[v.tenant_keys as TenantKeyUse] ?? `tenant keys ${String(v.tenant_keys)}`);
  say('flex', () => 'the flex lane first');
  for (const k of Object.keys(v)) if (!known.has(k) && has(k)) out.push(`${k} set`);
  return out;
}

// whoWords is who an override is for: "tenant acme, entity user-42".
const whoWords = (s: OverrideSpec) => [s.tenant && `tenant ${s.tenant}`, s.entity && `entity ${s.entity}`].filter(Boolean) as string[];

// targetWords is what an override applies to: "operation support.reply", "group support", "every operation".
function targetWords(s: OverrideSpec): string {
  switch (scopeOf(s)) {
    case 'operation': return s.operation ? `operation ${s.operation}` : 'an operation not picked yet';
    case 'group': return s.group ? `group ${s.group}` : 'a group not picked yet';
    default: return 'every operation';
  }
}

// overrideWords is the In words line: "For tenant acme, entity user-42, on operation support.reply: thinking
// low, max tokens 512."
function overrideWords(s: OverrideSpec): string {
  const who = whoWords(s);
  const sets = settingsWords(s.settings);
  if (!who.length && !sets.length) return 'Name it and pick a tenant to start. This override changes nothing until you set a field.';
  return `For ${who.length ? who.join(', ') : 'no tenant or entity yet'}${who.length > 1 ? ',' : ''} on ${targetWords(s)}: `
    + `${sets.length ? sets.join(', ') : 'sets nothing yet'}.`;
}

// InWords is the override as drafted, in one line, at the top of the drawer.
function InWords({ spec }: { spec: OverrideSpec }): ReactElement | null {
  const id = useId();
  let text: string;
  try {
    text = overrideWords(spec);
  } catch {
    // A draft the line cannot read (a stored spec of an odd shape) shows no line rather than breaking the drawer.
    return null;
  }
  return (
    <section className="ovf-words" aria-labelledby={id}>
      <div className="ovf-words-h" id={id}><Icon name="info" size={12} />In words</div>
      <p>{text}</p>
    </section>
  );
}

// OverrideEditor is an ObjectEditor of kind override. preset fills a new override's spec (the operation page
// presets operation, a tenant page could preset tenant); it is ignored for a stored object. name fixes a new
// override's name. onSaved gets the saved object; with onDeleted, a stored override shows Delete.
export function OverrideEditor(p: {
  r: Registry;
  object?: ApiObject;
  name?: string;
  preset?: Partial<OverrideSpec>;
  onClose(): void;
  onSaved(saved: ApiObject): void;
  onDeleted?(): void;
}): ReactElement {
  const admin = can(useSession(), 'admin');
  // The editor reads initial once, when it opens. An empty tenant or scope is never stored: the server drops
  // an empty string.
  return (
    <ObjectEditor<OverrideSpec> kind="override" noun="override" object={p.object} name={p.name} nameHint={NAME_HINT} initial={{ tenant: '', ...p.preset }}
      problem={(d, name, base) => {
        const out = [...(overrideProblem(d) ?? []), ...overrideRefusals(levelSource(p.r), name, d, base).map(refusalProblem)];
        return out.length ? out : undefined;
      }}
      summary={(draft) => <InWords spec={draft} />} onClose={p.onClose}
      onSaved={(saved) => {
        p.onSaved(saved);
        p.onClose();
      }}
      onDeleted={p.onDeleted && (() => {
        p.onDeleted!();
        p.onClose();
      })}>
      {(draft, set, ctx) => (
        <OverrideFields r={p.r} draft={draft} set={set} admin={admin} readOnly={ctx.readOnly} errorFor={ctx.errorFor}
          stored={ctx.stored?.settings ?? {}} levelRefused={overrideRefusals(levelSource(p.r), ctx.name, draft, ctx.stored).length > 0} />
      )}
    </ObjectEditor>
  );
}

// OverrideFields is the form. stored is the saved override's settings ({} for a new one), which the settings
// form reads for the rules that let through what is already stored. levelRefused is the editor's answer, by the
// server's rule (overrideRefusals), to whether the override's own thinking level will not save: the stored run it
// compares with may take its model or level from the operation, which the settings form does not see.
function OverrideFields({ r, draft, set, admin, readOnly, errorFor, stored, levelRefused }: {
  r: Registry;
  draft: OverrideSpec;
  set(next: OverrideSpec): void;
  admin: boolean;
  readOnly: boolean;
  errorFor(field: string): string | undefined;
  stored: Settings;
  levelRefused: boolean;
}): ReactElement {
  const uid = useId();
  const scope = scopeOf(draft);
  const [operation, group] = [draft.operation || undefined, draft.group || undefined];
  const inherited = useMemo(() => inheritedFor(r, { level: 'override', operation, group }), [r, operation, group]);
  const pickScope = (s: Scope) => {
    if (s === 'every') set(patch(draft, { operation: undefined, group: undefined }));
    else if (s === 'operation') set(patch(draft, { operation: draft.operation ?? '', group: undefined }));
    else set(patch(draft, { group: draft.group ?? '', operation: undefined }));
  };
  return (
    <>
      <Section title="Who" hint="Set at least one. An entity is one end user or account inside a tenant.">
        <Field label="Tenant" hint="As your app names it in the X-Bobr-Tenant header." data-field="tenant" error={errorFor('tenant')}>
          <TenantPicker value={draft.tenant || null} clearable disabled={readOnly}
            onChange={(v) => set(patch(draft, { tenant: v ?? undefined }))} />
        </Field>
        <Field label="Entity" hint="As calls send it in X-Bobr-Entity. Empty means the whole tenant." data-field="entity" error={errorFor('entity')}>
          <input className="input mono" value={draft.entity ?? ''} autoComplete="off" spellCheck={false} readOnly={readOnly}
            onChange={(e) => set(patch(draft, { entity: e.target.value || undefined }))} />
        </Field>
      </Section>
      <Section title="Applies to" hint="An override on every operation applies to each call of its tenant or entity.">
        {/* The section's title says what the choice is; the select is named by it. */}
        <div className="field" data-field="scope">
          <Select<Scope> aria-label="Applies to" value={scope} options={SCOPES} disabled={readOnly} onChange={pickScope}
            aria-invalid={!!errorFor('scope') || undefined} aria-describedby={errorFor('scope') ? `${uid}-scope-e` : undefined} />
          {errorFor('scope') && <div id={`${uid}-scope-e`} className="field-err">{errorFor('scope')}</div>}
        </div>
        {scope === 'operation' && (
          <Field label="Operation" data-field="operation" error={errorFor('operation')}>
            <OperationPicker value={draft.operation || null} disabled={readOnly}
              onChange={(v) => set(patch(draft, { operation: v ?? '', group: undefined }))} />
          </Field>
        )}
        {scope === 'group' && (
          <Field label="Group" data-field="group" error={errorFor('group')}>
            <GroupPicker value={draft.group || null} disabled={readOnly}
              onChange={(v) => set(patch(draft, { group: v ?? '', operation: undefined }))} />
          </Field>
        )}
      </Section>
      <Section title="Settings" hint="Only what this tenant runs differently. Everything else comes from the operation.">
        <SettingsForm value={draft.settings} level="override" inherited={inherited} admin={admin} disabled={readOnly}
          path="settings" errorFor={errorFor} stored={stored} levelRefused={levelRefused} onChange={(s) => set(patch(draft, { settings: s }))} />
      </Section>
    </>
  );
}
