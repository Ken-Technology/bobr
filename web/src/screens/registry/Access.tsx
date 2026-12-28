// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Access > Members and roles, #/access: who signs in to the project and with which role. Keys and
// agents are under Agents. Edit opens the project settings sheet (ProjectForm.tsx): the members and what only
// admins may change. With no member yet, the empty list's Add members is that button, filled, and the header draws
// no Edit beside it.
import { useState } from 'react';
import type { SettingsSpec } from '../../api/types';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip } from '../../ui/Chip';
import { Button, Card, CardHeader, EmptyState, ErrorState } from '../../ui/kit';
import { ProjectEditor, ROLE_LABEL } from './ProjectForm';
import { editRole, type Registry, specOf } from './registry';
import './access.css';

// Member is a members key in words: an email as it is; "@example.com", which matches every email at that
// domain, as "Anyone at example.com".
function Member({ who }: { who: string }) {
  return <span>{who.startsWith('@') ? `Anyone at ${who.slice(1)}` : who}</span>;
}

// SSO_LATER is the Members card's note on a server that signs in with API keys only (no OpenID
// Connect): members sign in with their work account, which this server does not offer yet.
const SSO_LATER = 'This server signs in with API keys only. The members list applies once single sign-on is set up.';

// ROLES is what each role may do, a sentence each, in the words of docs/surfaces/app.md ("Roles"): each includes the
// one before it.
const ROLES: [role: string, may: string][] = [
  ['read', 'sees every screen except API keys, People and an agent\'s page, captured text included, and changes nothing.'],
  ['change', 'also edits operations, groups, overrides, models, families, prompts, experiments, evals and alerts, and reverts their changes.'],
  ['admin', 'also edits vendors, budgets, quotas, project settings, members, upstream rules, exporters, channels, tenant keys and API keys.'],
];

const ROLE_DOCS = {
  label: 'How roles work', href: 'https://github.com/Ken-Technology/bobr/blob/main/docs/concepts/roles-and-the-audit-trail.md', newTab: true,
};

export function AccessPage({ r }: { r: Registry }) {
  const session = useSession();
  const admin = can(session, editRole('settings'));
  const keyOnly = session.mode === 'key';
  const [editing, setEditing] = useState(false);
  const s = specOf<SettingsSpec>(r.settings);
  const members = Object.entries(s.members ?? {}).sort(([a], [b]) => (a < b ? -1 : 1));
  // adds: the empty list draws Add members, which opens the editor Edit opens.
  const adds = admin && !keyOnly && members.length === 0;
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
                    {/* One look for every role: its word says its weight, as the account menu and the members form
                        name it: "Admin", "Read". */}
                    <Chip outline>{ROLE_LABEL[role] ?? role}</Chip>
                  </div>
                ))}
              </div>
            ) : (
              keyOnly
                ? <EmptyState icon="users" title="No members yet" link={ROLE_DOCS}>{SSO_LATER}</EmptyState>
                : (
                  <EmptyState icon="users" title="No one can sign in to this project yet"
                    action={admin && <Button variant="primary" onClick={() => setEditing(true)}>Add members</Button>}>
                    Add an email, or a whole domain, with a role.
                  </EmptyState>
                )
            )}
          </Card>
          {/* The lines under the card start at its edge: they are the page's, in no card. */}
          <div className="rg-foot">
            {ROLES.map(([role, may]) => <p key={role}><b>{ROLE_LABEL[role]}</b> {may}</p>)}
            <p>To add a person, an admin presses {members.length || keyOnly ? 'Edit' : 'Add members'} and enters an email, or @ and a domain for everyone there, with a role.</p>
            <p>API keys and connected agents are under <a className="link" href={href('keys')}>Agents &gt; API keys</a>.</p>
          </div>
        </div>
      </div>
    );
  }
  return (
    <>
      <SectionHeader
        tab="access"
        actions={admin && !r.loading && !r.error && !adds && <Button size="sm" onClick={() => setEditing(true)}>Edit</Button>}
      />
      {body}
      {editing && <ProjectEditor object={r.settings} onClose={() => setEditing(false)} onSaved={() => r.reload()} />}
    </>
  );
}
