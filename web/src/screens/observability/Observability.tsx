// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Integrations: #/observability, Exporters (also #/observability/exporters) and
// Ingest. Channels moved to Settings > Notifications (#/channels). Everything it shows and writes
// lives in the settings object's observability field, plus the export status.
import type { ReactNode } from 'react';
import { href } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { ErrorState } from '../../ui/kit';
import { Exporters } from './Exporters';
import { Ingest } from './Ingest';
import { useObservability } from './observability';

type Tab = 'exporters' | 'ingest';

const TABS: { value: Tab; label: string; href: string }[] = [
  { value: 'exporters', label: 'Exporters', href: href('observability') },
  { value: 'ingest', label: 'Ingest', href: href('observability', 'ingest') },
];

export function Observability({ tab }: { tab?: string }) {
  const value: Tab = tab === 'ingest' ? 'ingest' : 'exporters';
  const o = useObservability();
  let body: ReactNode = null;
  if (o.error) body = <ErrorState error={o.error} onRetry={o.reload} />;
  else if (o.loading) body = null;
  else if (value === 'ingest') body = <Ingest o={o} />;
  else body = <Exporters o={o} />;
  return (
    <div className="obs">
      <SectionHeader tab="observability" />
      <SubTabs label="Integrations" value={value} tabs={TABS} />
      {body}
    </div>
  );
}
