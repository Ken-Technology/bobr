// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Notifications > Channels, #/channels: where alerts and other notices are sent.
import type { ReactNode } from 'react';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { ErrorState } from '../../ui/kit';
import { NOTIFICATION_TABS } from '../alerts/Alerts';
import { Channels } from './Channels';
import { useObservability } from './observability';

export function ChannelsPage() {
  const o = useObservability();
  let body: ReactNode = null;
  if (o.error) body = <ErrorState error={o.error} onRetry={o.reload} />;
  else if (!o.loading) body = <Channels o={o} />;
  return (
    <div className="obs">
      <SectionHeader tab="alerts" />
      <SubTabs label="Notifications" value="channels" tabs={NOTIFICATION_TABS} />
      {body}
    </div>
  );
}
