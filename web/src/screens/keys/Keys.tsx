// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Agents, API keys and People, the three tabs of the Agents section: each is one list of what can spend
// (KeysTable.tsx, and its bulk actions, KeysBulk.tsx). The header holds the two ways to add a caller: Connect an
// agent, a panel over the API keys at #/keys/connect, and New key, a sheet for an admin (NewKey.tsx).
import { type ReactElement, useState } from 'react';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button } from '../../ui/kit';
import { ConnectPanel } from '../agents/Agents';
import { KeysTable, type TabCounts } from './KeysTable';
import { NewKeyDialog } from './NewKey';

export type KeysTab = 'agents' | 'keys' | 'people';

// keysHref is a tab's address, live or under Revoked: "#/agents", "#/agents?show=revoked". The filter is the
// toolbar's to write (useListTools).
export function keysHref(tab: KeysTab, f: { revoked?: boolean } = {}): string {
  return href(tab) + (f.revoked ? '?show=revoked' : '');
}

// connectHref is Connect an agent's address. Every link to the flow calls it, so the task that moves the flow
// changes one line.
export const connectHref = (): string => href('keys', 'connect');

export function Keys({ tab, query, connect = false }: { tab: KeysTab; query: URLSearchParams; connect?: boolean }): ReactElement {
  const admin = can(useSession(), 'admin');
  const [newKey, setNewKey] = useState(false);
  // round counts the keys made here; each one reads the table again.
  const [round, setRound] = useState(0);
  const made = () => setRound((n) => n + 1);
  // How many rows each tab lists, told by the list once it has read them.
  const [counts, setCounts] = useState<TabCounts>();
  // One filled button a page, last: Connect an agent on Agents (with the mock's plus), New key on API keys.
  const connectLink = tab === 'agents'
    ? <Button size="sm" variant="primary" icon="plus" href={connectHref()}>Connect an agent</Button>
    : <Button size="sm" href={connectHref()}>Connect an agent</Button>;
  const newKeyButton = admin && <Button size="sm" variant={tab === 'keys' ? 'primary' : 'outline'} onClick={() => setNewKey(true)}>New key</Button>;
  return (
    <div className="ky">
      <SectionHeader tab={tab} counts={counts} actions={tab === 'agents' ? <>{newKeyButton}{connectLink}</> : <>{connectLink}{newKeyButton}</>} />
      <KeysTable tab={tab} query={query} round={round} onNewKey={admin ? () => setNewKey(true) : undefined} onCounts={setCounts} />
      {newKey && <NewKeyDialog onClose={() => setNewKey(false)} onCreated={made} />}
      {connect && <ConnectPanel onClose={() => navigate(href('keys'))} onCreated={made} />}
    </div>
  );
}
