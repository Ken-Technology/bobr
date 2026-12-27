// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Integrations > Observability: #/observability, Exporters (also #/observability/exporters) and
// Ingest, as the header's two tabs. Channels are Settings > Notifications > Channels (#/channels). Everything
// it shows and writes lives in the settings object's observability field, plus the export status.
import { type ReactNode, useState } from 'react';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button, ErrorState, Tabs } from '../../ui/kit';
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
  const admin = can(useSession(), 'admin');
  // The exporter form that is open: {} for a new one, { name } to edit one. The header's button opens it.
  const [edit, setEdit] = useState<{ name?: string } | null>(null);
  let body: ReactNode = null;
  if (o.error) body = <ErrorState error={o.error} onRetry={o.reload} />;
  else if (o.loading) body = null;
  else if (value === 'ingest') body = <Ingest o={o} />;
  else body = <Exporters o={o} edit={edit} onEdit={setEdit} />;
  const loaded = !o.loading && !o.error;
  // With no exporter yet the empty state holds New exporter, filled: the header draws no second one.
  const none = Object.keys(o.obs.exporters ?? {}).length === 0;
  return (
    <div className="obs">
      <SectionHeader
        tab="observability"
        tabs={<Tabs className="sec-tabs" role="navigation" aria-label="Observability" value={value} tabs={TABS} />}
        actions={admin && loaded && value === 'exporters' && !none && <Button variant="primary" onClick={() => setEdit({})}>New exporter</Button>}
      />
      {body}
    </div>
  );
}
