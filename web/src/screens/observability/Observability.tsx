// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The observability screen: #/observability with three tabs, Exporters (also
// #/observability/exporters), Channels and Ingest. Everything it shows and writes lives in the
// settings object's observability field, plus the export status.
import type { ReactNode } from 'react';
import { href } from '../../shell/route';
import { ErrorState, PageHeader, Tabs } from '../../ui/kit';
import { Channels } from './Channels';
import { Exporters } from './Exporters';
import { Ingest } from './Ingest';
import { useObservability } from './observability';

type Tab = 'exporters' | 'channels' | 'ingest';

const TABS: { value: Tab; label: string; href: string }[] = [
  { value: 'exporters', label: 'Exporters', href: href('observability') },
  { value: 'channels', label: 'Channels', href: href('observability', 'channels') },
  { value: 'ingest', label: 'Ingest', href: href('observability', 'ingest') },
];

export function Observability({ tab }: { tab?: string }) {
  const value: Tab = tab === 'channels' || tab === 'ingest' ? tab : 'exporters';
  const o = useObservability();
  let body: ReactNode = null;
  if (o.error) body = <ErrorState error={o.error} onRetry={o.reload} />;
  else if (o.loading) body = null;
  else if (value === 'channels') body = <Channels o={o} />;
  else if (value === 'ingest') body = <Ingest o={o} />;
  else body = <Exporters o={o} />;
  return (
    <div className="obs">
      <PageHeader icon="pulse" title="Observability" tabs={<Tabs className="hide-phone" value={value} tabs={TABS} />} />
      <Tabs className="obs-subtabs" value={value} tabs={TABS} />
      {body}
    </div>
  );
}
