// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Spend > Keys and agents: the table of everything that can spend (KeysTable.tsx, and its bulk actions,
// KeysBulk.tsx), and the header's two ways to add a caller: Connect an agent, a panel over the table at
// #/keys/connect, and New key, a dialog for an admin (NewKey.tsx).
import { useState } from 'react';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button } from '../../ui/kit';
import { ConnectPanel } from '../agents/Agents';
import { KeysTable } from './KeysTable';
import { NewKeyDialog } from './NewKey';

export function Keys({ connect }: { connect: boolean }) {
  const admin = can(useSession(), 'admin');
  const [newKey, setNewKey] = useState(false);
  // round counts the keys made here; each one reads the table again.
  const [round, setRound] = useState(0);
  const made = () => setRound((n) => n + 1);
  return (
    <div className="ky">
      <SectionHeader
        tab="keys"
        actions={(
          <>
            <a className="btn out sm" href={href('keys', 'connect')}>Connect an agent</a>
            {admin && <Button size="sm" variant="primary" onClick={() => setNewKey(true)}>New key</Button>}
          </>
        )}
      />
      <KeysTable round={round} />
      {newKey && <NewKeyDialog onClose={() => setNewKey(false)} onCreated={made} />}
      {connect && <ConnectPanel onClose={() => navigate(href('keys'))} onCreated={made} />}
    </div>
  );
}
