// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Notifications > Channels, #/channels: where alerts and other notices are sent. The alert
// rules that send to them are Monitoring > Alerts.
import type { ReactNode } from 'react';
import { SectionHeader } from '../../shell/SectionHeader';
import { ErrorState } from '../../ui/kit';
import { Channels } from './Channels';
import { useObservability } from './observability';

export function ChannelsPage() {
  const o = useObservability();
  let body: ReactNode = null;
  if (o.error) body = <ErrorState error={o.error} onRetry={o.reload} />;
  else if (!o.loading) body = <Channels o={o} />;
  return (
    <div className="obs">
      <SectionHeader tab="channels" />
      {body}
    </div>
  );
}
