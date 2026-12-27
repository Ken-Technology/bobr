// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Agents, API keys and People, the three tabs of the Agents section: each is one list of what can spend
// (KeysTable.tsx, and its bulk actions, KeysBulk.tsx). The header holds the two ways to add a caller: Connect an
// agent, a flow of its own at #/agents?connect= (screens/agents/Connect.tsx), and New key, a sheet for an admin
// (NewKey.tsx) that the address holds as ?new=, over the list as it was. The outline button comes first and the
// tab's filled one last, with its plus: Connect an agent on Agents, New key on API keys, none on People, where
// nobody is made. A tab with no rows at all fills that action in its empty state, and the header's is an outline one.
import { type ReactElement, useEffect, useState } from 'react';
import { can, useSession } from '../../session/session';
import { href, navigate, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button } from '../../ui/kit';
import { KeysTable, type TabCounts } from './KeysTable';
import { NewKeyDialog } from './NewKey';

export type KeysTab = 'agents' | 'keys' | 'people';

// keysHref is a tab's address, live or under Revoked: "#/agents", "#/agents?show=revoked". The filter is the
// toolbar's to write (useListTools).
export function keysHref(tab: KeysTab, f: { revoked?: boolean } = {}): string {
  return href(tab) + (f.revoked ? '?show=revoked' : '');
}

// connectHref is Connect an agent's address: the grid of clients, or with a client its sheet over the grid.
// Every link to the flow calls it.
export function connectHref(client = ''): string {
  return `${href('agents')}?connect=${encodeURIComponent(client)}`;
}

// heard are the open lists that read their keys again when a key is made away from them.
const heard = new Set<() => void>();

// keyMade says a key exists that no open list was told of: one whose create was still running when Connect an
// agent closed, so the list behind it read its keys before the server made this one. Every open list reads again.
export function keyMade(): void {
  heard.forEach((read) => read());
}

// newKeyHref is a tab's address with the New key sheet open over it, the list's scope, filter and sort kept:
// "#/keys?new=", "#/agents?sort=name&new=".
export function newKeyHref(tab: KeysTab, query?: URLSearchParams): string {
  const next = new URLSearchParams(query);
  next.set('new', '');
  return `${href(tab)}?${next.toString()}`;
}

export function Keys({ tab, query }: { tab: KeysTab; query: URLSearchParams }): ReactElement {
  const admin = can(useSession(), 'admin');
  // The sheet is open while the address says so, for the one who can make a key. Closing it replaces its entry
  // in the history with the list's, so Back never reopens it.
  const newKey = admin && query.has('new');
  const openNewKey = () => navigate(newKeyHref(tab, query));
  const closeNewKey = () => {
    const next = new URLSearchParams(query);
    next.delete('new');
    const rest = next.toString();
    replaceHash(href(tab) + (rest ? `?${rest}` : ''));
  };
  // round counts the keys made here; each one reads the table again.
  const [round, setRound] = useState(0);
  const made = () => setRound((n) => n + 1);
  useEffect(() => {
    heard.add(made);
    return () => {
      heard.delete(made);
    };
    // made only sets state: the one of the first draw serves every later one.
  }, []);
  // How many rows each tab lists, told by the list once it has read them.
  const [counts, setCounts] = useState<TabCounts>();
  // Whether the tab has no rows at all: its empty state then holds the page's one filled button.
  const [empty, setEmpty] = useState(false);
  const fill = (own: KeysTab) => (tab === own && !empty ? { variant: 'primary', icon: 'plus' } as const : { variant: 'outline' } as const);
  const connectLink = <Button size="sm" {...fill('agents')} href={connectHref()}>Connect an agent</Button>;
  const newKeyButton = admin && <Button size="sm" {...fill('keys')} onClick={openNewKey}>New key</Button>;
  return (
    <div className="ky">
      <SectionHeader tab={tab} counts={counts} actions={tab === 'agents' ? <>{newKeyButton}{connectLink}</> : <>{connectLink}{newKeyButton}</>} />
      <KeysTable tab={tab} query={query} round={round} onNewKey={admin ? openNewKey : undefined} onCounts={setCounts} onEmpty={setEmpty} />
      {newKey && <NewKeyDialog onClose={closeNewKey} onCreated={made} />}
    </div>
  );
}
