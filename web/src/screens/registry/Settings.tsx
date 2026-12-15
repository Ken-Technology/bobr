// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The project's settings: defaults, capture, the change webhook and members. Also the rows that
// show a Settings object, which the operation page uses too.
import { useState } from 'react';
import type { Role4Key, Settings as SettingsT, SettingsSpec } from '../../api/types';
import { count } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button, Card, CardHeader, EmptyState, ErrorState, Pill } from '../../ui/kit';
import { editRole, type Effective, type Registry, type SettingKey, SETTING_KEYS, specOf } from './registry';
import { SpecEditor } from './SpecEditor';

type PromptRef = NonNullable<SettingsT['prompt']>;

export const FROM_LABEL: Record<string, string> = { variant: 'from variant', group: 'from group', project: 'from project' };

// specValue writes a setting as the spec holds it, in JSON: "small-1" in quotes, 1024, true.
export function specValue(v: unknown): string {
  return JSON.stringify(v);
}

// SETTING_LABEL names each setting in words.
export const SETTING_LABEL: Record<SettingKey, string> = {
  model: 'Model', vendors: 'Vendors', thinking: 'Thinking', max_tokens: 'Max tokens', temperature: 'Temperature',
  prompt: 'Prompt', cache: 'Cache', capture: 'Capture', eval_gate: 'Eval gate',
};

// settingText writes a setting's value to read: a string as it is, a list of names joined, a max_tokens with
// commas ("1,024"), a prompt as the server names it ("support/reply-system@production", "support/tone@v2"; no
// label and no version is production), anything else (an object, a number, a boolean) as JSON.
export function settingText(key: SettingKey, v: unknown): string {
  if (typeof v === 'string') return v;
  if (key === 'prompt' && typeof v === 'object' && v !== null && typeof (v as PromptRef).name === 'string') {
    const p = v as PromptRef;
    return `${p.name}@${p.version ? `v${p.version}` : p.label || 'production'}`;
  }
  if (Array.isArray(v) && v.every((x) => typeof x === 'string')) return v.join(', ');
  if (key === 'max_tokens' && typeof v === 'number') return count(v);
  return JSON.stringify(v);
}

// SettingsRows lists every Settings field in words: its value, or "Not set", and, when given
// effective values, the level each one comes from. An eval_gate no level sets is off.
export function SettingsRows({ settings, effective }: { settings?: SettingsT; effective?: Partial<Record<SettingKey, Effective>> }) {
  return (
    <dl className="kv rg-set">
      {SETTING_KEYS.map((k) => {
        const e = effective ? effective[k] : settings?.[k] !== undefined ? { value: settings[k], source: 'operation' as const } : undefined;
        return (
          <div key={k} className="rg-kvr">
            <dt>{SETTING_LABEL[k]}</dt>
            <dd className={e ? 'mono' : 'faint'}>{e ? settingText(k, e.value) : k === 'eval_gate' ? 'Not set (off)' : 'Not set'}</dd>
            <dd className="d muted">{e && effective ? (FROM_LABEL[e.source] ?? '') : ''}</dd>
          </div>
        );
      })}
    </dl>
  );
}

const ROLE_TONE: Record<Role4Key, 'violet' | 'neutral' | 'outline'> = { admin: 'violet', change: 'neutral', read: 'outline', call: 'outline' };

// Member is a members key in words: an email as it is; "@example.com", which matches every email at that
// domain, as "Anyone at example.com".
function Member({ who }: { who: string }) {
  if (!who.startsWith('@')) return <span className="mono">{who}</span>;
  return <span>Anyone at <span className="mono">{who.slice(1)}</span></span>;
}

// SSO_LATER is the Members card's note on a server that signs in with API keys only (no OpenID
// Connect): members sign in with their work account, which this server does not offer yet.
const SSO_LATER = 'This server signs in with API keys only. The members list applies once single sign-on is set up.';

export function SettingsPage({ r }: { r: Registry }) {
  const session = useSession();
  const admin = can(session, editRole('settings'));
  const keyOnly = session.mode === 'key';
  const [editing, setEditing] = useState(false);
  const s = specOf<SettingsSpec>(r.settings);
  const members = Object.entries(s.members ?? {}).sort(([a], [b]) => (a < b ? -1 : 1));
  let body;
  if (r.error) body = <ErrorState error={r.error} onRetry={r.reload} />;
  else if (r.loading) body = null;
  else {
    body = (
      <div className="scroll">
        <div className="content rg-stack">
          <Card>
            <CardHeader title="Defaults"><span className="muted rg-hint">Every operation starts from these</span></CardHeader>
            <div className="cb"><SettingsRows settings={s.defaults} /></div>
          </Card>
          <div className="two">
            <Card>
              <CardHeader title="Capture" />
              <div className="cb">Captured text is kept for {s.capture_days || 30} days</div>
            </Card>
            <Card>
              <CardHeader title="Change webhook" />
              <div className="cb">
                {s.change_webhook_url ? (
                  <>
                    <div className="mono rg-url">{s.change_webhook_url}</div>
                    <div className="foot">
                      {s.webhook_secret_ref ? <>Signed with secret <span className="mono">{s.webhook_secret_ref}</span></> : 'Not signed'}
                    </div>
                  </>
                ) : (
                  <span className="faint">Not set</span>
                )}
              </div>
            </Card>
          </div>
          <Card>
            <CardHeader title="Members" />
            {keyOnly && members.length > 0 && <p className="rg-note">{SSO_LATER}</p>}
            {members.length ? (
              <div className="rg-rows">
                {members.map(([who, role]) => (
                  <div key={who} className="rg-tr rg-member">
                    <Member who={who} />
                    <Pill tone={ROLE_TONE[role]}>{role}</Pill>
                  </div>
                ))}
              </div>
            ) : (
              keyOnly
                ? <EmptyState title="No members yet.">{SSO_LATER}</EmptyState>
                : <EmptyState title="No one can sign in to this project yet." />
            )}
          </Card>
        </div>
      </div>
    );
  }
  return (
    <>
      <SectionHeader
        tab="settings"
        actions={admin && !r.loading && !r.error && <Button size="sm" onClick={() => setEditing(true)}>Edit</Button>}
      />
      {body}
      {editing && (
        <SpecEditor
          kind="settings"
          object={r.settings}
          name={r.settings ? undefined : 'project'}
          onClose={() => setEditing(false)}
          onSaved={r.reload}
        />
      )}
    </>
  );
}
