// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Access, #/access: who signs in to the project and with which role. Keys and agents are
// under Spend. Edit opens the project settings form (ProjectForm.tsx) on the members and on what only
// admins may change.
import { useState } from 'react';
import type { Role4Key, SettingsSpec } from '../../api/types';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button, Card, CardHeader, EmptyState, ErrorState, Pill } from '../../ui/kit';
import { ProjectEditor, type ProjectSection } from './ProjectForm';
import { editRole, type Registry, specOf } from './registry';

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

// ACCESS_SECTIONS are the parts of the project settings Edit opens here.
const ACCESS_SECTIONS: ProjectSection[] = ['members', 'access'];

export function AccessPage({ r }: { r: Registry }) {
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
          <p className="rg-note">
            API keys and connected agents are under <a className="link" href={href('keys')}>Spend &gt; Keys and agents</a>.
          </p>
        </div>
      </div>
    );
  }
  return (
    <>
      <SectionHeader
        tab="access"
        actions={admin && !r.loading && !r.error && <Button size="sm" onClick={() => setEditing(true)}>Edit</Button>}
      />
      {body}
      {editing && <ProjectEditor object={r.settings} sections={ACCESS_SECTIONS} onClose={() => setEditing(false)} onSaved={() => r.reload()} />}
    </>
  );
}
