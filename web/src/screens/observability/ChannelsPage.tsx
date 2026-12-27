// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Notifications > Channels, #/channels: where alerts and other notices are sent. The alert
// rules that send to them are Monitoring > Alerts.
import { type ReactNode, useState } from 'react';
import { can, useSession } from '../../session/session';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button, ErrorState } from '../../ui/kit';
import { Channels } from './Channels';
import { useObservability } from './observability';

export function ChannelsPage() {
  const o = useObservability();
  const admin = can(useSession(), 'admin');
  // The channel form that is open: {} for a new one, { name } to edit one. The header's button opens it.
  const [edit, setEdit] = useState<{ name?: string } | null>(null);
  let body: ReactNode = null;
  if (o.error) body = <ErrorState error={o.error} onRetry={o.reload} />;
  else if (!o.loading) body = <Channels o={o} edit={edit} onEdit={setEdit} />;
  // With no channel yet the empty state holds New channel, filled: the header draws no second one.
  const none = Object.keys(o.obs.channels ?? {}).length === 0;
  return (
    <div className="obs">
      <SectionHeader
        tab="channels"
        actions={admin && !o.loading && !o.error && !none && <Button variant="primary" onClick={() => setEdit({})}>New channel</Button>}
      />
      {body}
    </div>
  );
}
