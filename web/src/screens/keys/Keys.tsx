// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The project's API keys, live and revoked, and a way to revoke one. Listing and revoking keys need the
// admin role on the server (GET and DELETE /admin/v1/keys), so only an admin reads them here. The API
// answers a key's first 12 characters, never the key: a key is shown once, where it is made.
import { useState } from 'react';
import { api } from '../../api/client';
import type { components } from '../../api/schema';
import { ago, dateShort, timeOfDay } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { Button, Card, CardHeader, EmptyState, ErrorState, Field, Panel, Pill } from '../../ui/kit';
import { headerProblem } from '../registry/registry';
import { refusal, useAll } from '../tenants/tenants';

type APIKey = components['schemas']['APIKey'];
type Change = components['schemas']['Change'];
type Role4Key = components['schemas']['Role4Key'];

// KEYS_TABS are the parts of Spend > Keys and agents.
export const KEYS_TABS: { value: 'keys' | 'connect'; label: string; href: string }[] = [
  { value: 'keys', label: 'API keys', href: href('keys') },
  { value: 'connect', label: 'Connect an agent', href: href('keys', 'connect') },
];

// The role pills of the members list in Settings.
const ROLE_TONE: Record<Role4Key, 'violet' | 'neutral' | 'outline'> = { admin: 'violet', change: 'neutral', read: 'outline', call: 'outline' };

// Authors is who created a key and who revoked it, from the key's change rows.
export interface Authors { created?: string; revoked?: string }

// authors reads key changes and answers who created and who revoked each key, by name. A key name is
// never reused in a project, so a name stands for one key. A create has no before; a revoke has no after.
export function authors(changes: Change[]): Map<string, Authors> {
  const out = new Map<string, Authors>();
  for (const c of changes) {
    if (c.kind !== 'key') continue;
    const a = out.get(c.name) ?? {};
    if (c.before == null) a.created = c.actor;
    else if (c.after == null) a.revoked = c.actor;
    out.set(c.name, a);
  }
  return out;
}

// split answers the live keys, newest first, and the revoked ones, the last revoked first.
export function split(keys: APIKey[]): { live: APIKey[]; revoked: APIKey[] } {
  const by = (f: (k: APIKey) => string) => (a: APIKey, b: APIKey) => f(b).localeCompare(f(a));
  return {
    live: keys.filter((k) => !k.revoked_at).sort(by((k) => k.created_at)),
    revoked: keys.filter((k) => k.revoked_at).sort(by((k) => k.revoked_at!)),
  };
}

// boundText is what a key is bound to beyond its role: its tenant and its grants, or "".
export function boundText(k: APIKey): string {
  return [k.tenant ? `tenant ${k.tenant}` : '', ...(k.grants ?? [])].filter(Boolean).join(', ');
}

// stamp is when a key was made or revoked: "3 h ago" within a day, then the date, with the year when it
// isn't now's: "Nov 26", "Nov 26, 2025".
export function stamp(iso: string, now: Date = new Date()): string {
  const d = new Date(iso);
  if (now.getTime() - d.getTime() < 86_400_000 || d.getFullYear() === now.getFullYear()) return ago(iso, now);
  return `${dateShort(iso)}, ${d.getFullYear()}`;
}

// stampFull is the date and time in full, for the hover: "Nov 26, 2025, 14:03".
export function stampFull(iso: string): string {
  return `${dateShort(iso)}, ${new Date(iso).getFullYear()}, ${timeOfDay(iso).slice(0, 5)}`;
}

// when is a created or revoked cell: the date and who, and for the hover the full date and time and who.
function when(iso: string, by?: string): { text: string; title: string } {
  const who = by ? ` by ${by}` : '';
  return { text: stamp(iso) + who, title: stampFull(iso) + who };
}

function Bound({ k }: { k: APIKey }) {
  if (!k.tenant && !k.grants?.length) return <span className="faint">-</span>;
  return (
    <>
      {k.tenant && <Pill title="The tenant the key acts for">tenant {k.tenant}</Pill>}
      {k.grants?.map((g) => <Pill key={g} tone="neutral" title="A grant beyond the key's role">{g}</Pill>)}
    </>
  );
}

function Header({ revoked }: { revoked?: boolean }) {
  return (
    <div className={revoked ? 'ky-tr ky-row rv th' : 'ky-tr ky-row th'}>
      <span>Name</span>
      <span>Prefix</span>
      <span>Role</span>
      <span>Bound to</span>
      <span>Created</span>
      {revoked ? <span>Revoked</span> : <span />}
    </div>
  );
}

function Row({ k, who, mine, onRevoke }: { k: APIKey; who?: Authors; mine: boolean; onRevoke?(): void }) {
  const created = when(k.created_at, who?.created);
  const revoked = k.revoked_at ? when(k.revoked_at, who?.revoked) : undefined;
  const bound = boundText(k);
  // The phone's line under the name: what the desktop columns show.
  const sub = [k.role, `${k.prefix}…`, bound, `created ${created.text}`, revoked && `revoked ${revoked.text}`].filter(Boolean).join(' · ');
  return (
    <div className={k.revoked_at ? 'ky-tr ky-row rv' : 'ky-tr ky-row'}>
      <span className="ky-name">
        <span className="mono ky-ell" title={k.name}>{k.name}</span>
        {mine && <Pill tone="amber" title="You are signed in with this key">you</Pill>}
      </span>
      <span className="mono muted ky-ell" title="The key's first 12 characters">{k.prefix}…</span>
      <span><Pill tone={ROLE_TONE[k.role]}>{k.role}</Pill></span>
      <span className="ky-bound">
        <Bound k={k} />
      </span>
      <span className="ky-ell" title={created.title}>{created.text}</span>
      {revoked ? (
        <span className="ky-ell" title={revoked.title}>{revoked.text}</span>
      ) : (
        <span className="ky-act">
          <Button size="xs" aria-label={`Revoke key ${k.name}`} onClick={onRevoke}>Revoke</Button>
        </span>
      )}
      <span className="muted ky-sub">{sub}</span>
    </div>
  );
}

// Revoke names the key, says what revoking does, and asks why: the server stores the reason on the
// change. A refusal, such as for the project's last admin key, shows its message and keeps the panel open.
function Revoke({ k, mine, onClose, onDone }: { k: APIKey; mine: boolean; onClose(): void; onDone(): void }) {
  const [reason, setReason] = useState('');
  const [problem, setProblem] = useState<string>();
  const [busy, setBusy] = useState(false);
  const go = async () => {
    const p = reason.trim() ? headerProblem(reason) : 'Say why you revoke this key.';
    setProblem(p);
    if (p) return;
    setBusy(true);
    try {
      await api.send<APIKey>('DELETE', `/admin/v1/keys/${encodeURIComponent(k.id)}`, undefined, { reason: reason.trim() });
      onDone();
    } catch (e) {
      setProblem(refusal(e));
      setBusy(false);
    }
  };
  return (
    <Panel title={`Revoke key ${k.name}`} onClose={onClose} className="ky-dialog">
      <form className="ky-form" onSubmit={(e) => { e.preventDefault(); void go(); }} noValidate>
        <p className="ky-plain">
          Revoking <span className="mono">{k.name}</span> (<span className="mono">{k.prefix}…</span>, role{' '}
          <span className="mono">{k.role}</span>) stops it at once: its next request gets 401. This cannot be undone, and the
          name is never used again.
        </p>
        {mine && <p className="ky-warn">You are signed in with this key. Revoking it signs you out.</p>}
        <Field label="Reason" error={problem}>
          <input className="input" value={reason} autoComplete="off" autoFocus onChange={(e) => setReason(e.target.value)} />
        </Field>
        <div className="ky-acts">
          <Button variant="primary" type="submit" disabled={busy}>{busy ? 'Revoking...' : 'Revoke key'}</Button>
          <Button onClick={onClose}>Cancel</Button>
        </div>
      </form>
    </Panel>
  );
}

function KeyList() {
  const session = useSession();
  const me = session.principal;
  const keys = useApi<APIKey[]>('/admin/v1/keys');
  // Who created and revoked each key comes from the change log; without it the rows only lose their "by".
  const changes = useAll<Change>('/admin/v1/changes', 'changes', { kind: 'key' });
  const [open, setOpen] = useState<APIKey | null>(null);
  const who = authors(changes.items);
  const mine = (k: APIKey) => me?.kind === 'key' && me.name === k.name;

  let body;
  if (keys.error !== undefined) body = <ErrorState error={keys.error} onRetry={keys.reload} />;
  else if (!keys.data) {
    body = (
      <div className="scroll">
        <div className="content">
          <p className="ky-hint">Loading the keys...</p>
        </div>
      </div>
    );
  }
  else {
    const { live, revoked } = split(Array.isArray(keys.data) ? keys.data : []);
    body = (
      <div className="scroll">
        <div className="content ky-stack">
          <Card className="ky-list">
            <CardHeader title="Live keys" />
            {live.length ? (
              <>
                <Header />
                {live.map((k) => <Row key={k.id} k={k} who={who.get(k.name)} mine={mine(k)} onRevoke={() => setOpen(k)} />)}
              </>
            ) : (
              <p className="ky-note">No live keys.</p>
            )}
          </Card>
          {revoked.length > 0 && (
            <Card className="ky-list">
              <CardHeader title="Revoked keys" />
              <Header revoked />
              {revoked.map((k) => <Row key={k.id} k={k} who={who.get(k.name)} mine={false} />)}
            </Card>
          )}
          <p className="ky-hint">
            Create a <span className="mono">change</span> key for an agent under <a className="link" href={href('keys', 'connect')}>Connect an agent</a>,
            and any other key with <span className="mono">bobr key create</span>.
          </p>
        </div>
      </div>
    );
  }

  return (
    <>
      {body}
      {open && (
        <Revoke
          key={open.id}
          k={open}
          mine={mine(open)}
          onClose={() => setOpen(null)}
          onDone={() => {
            setOpen(null);
            keys.reload();
            changes.reload();
          }}
        />
      )}
    </>
  );
}

export function Keys() {
  const admin = can(useSession(), 'admin');
  return (
    <div className="ky">
      <SectionHeader tab="keys" />
      <SubTabs label="Keys and agents" value="keys" tabs={KEYS_TABS} />
      {admin ? <KeyList /> : <EmptyState title="Only an admin can see the project's API keys." />}
    </div>
  );
}
