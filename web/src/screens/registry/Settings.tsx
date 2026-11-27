// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The project's settings: defaults, capture, the change webhook and members. Also the rows that
// show a Settings object, which the operation page uses too.
import { useState } from 'react';
import type { Role4Key, Settings as SettingsT, SettingsSpec } from '../../api/types';
import { can, useSession } from '../../session/session';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader, Pill } from '../../ui/kit';
import { editRole, type Effective, type Registry, type SettingKey, SETTING_KEYS, specOf } from './registry';
import { SpecEditor } from './SpecEditor';

export const FROM_LABEL: Record<string, string> = { variant: 'from variant', group: 'from group', project: 'from project' };

// specValue writes a setting as the spec holds it, in JSON: "small-1" in quotes, 1024, true.
export function specValue(v: unknown): string {
  return JSON.stringify(v);
}

// SettingsRows lists every Settings field: its value as in the spec, or "Not set", and, when
// given effective values, the level each one comes from. An eval_gate no level sets is off.
export function SettingsRows({ settings, effective }: { settings?: SettingsT; effective?: Partial<Record<SettingKey, Effective>> }) {
  return (
    <dl className="kv rg-set">
      {SETTING_KEYS.map((k) => {
        const e = effective ? effective[k] : settings?.[k] !== undefined ? { value: settings[k], source: 'operation' as const } : undefined;
        return (
          <div key={k} className="rg-kvr">
            <dt className="mono">{k}</dt>
            <dd className={e ? 'mono' : 'faint'}>{e ? specValue(e.value) : k === 'eval_gate' ? 'Not set (off)' : 'Not set'}</dd>
            <dd className="d muted">{e && effective ? (FROM_LABEL[e.source] ?? '') : ''}</dd>
          </div>
        );
      })}
    </dl>
  );
}

const ROLE_TONE: Record<Role4Key, 'violet' | 'neutral' | 'outline'> = { admin: 'violet', change: 'neutral', read: 'outline', call: 'outline' };

export function SettingsPage({ r }: { r: Registry }) {
  const admin = can(useSession(), editRole('settings'));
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
            {members.length ? (
              <div className="rg-rows">
                {members.map(([who, role]) => (
                  <div key={who} className="rg-tr rg-member">
                    <span className="mono">{who}</span>
                    <Pill tone={ROLE_TONE[role]}>{role}</Pill>
                  </div>
                ))}
              </div>
            ) : (
              <EmptyState title="No one can sign in to this project yet." />
            )}
          </Card>
        </div>
      </div>
    );
  }
  return (
    <>
      <PageHeader
        icon="settings"
        title="Settings"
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
