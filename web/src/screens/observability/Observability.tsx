// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Integrations > Observability: #/observability, Exporters (also #/observability/exporters) and
// Ingest, as the header's two tabs. Channels are Settings > Notifications > Channels (#/channels). Everything
// it shows and writes lives in the settings object's observability field, plus the export status. An open sheet is in
// the address: #/observability?new is a new exporter's, ?edit=<name> the one of that exporter, and
// #/observability/ingest?edit the ingest settings', so a reload keeps the sheet and Back closes it. The trace link
// is a field of the Exporters tab that the header's Save changes saves, as on Settings > General.
import type { ReactNode } from 'react';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button, ErrorState, Tabs } from '../../ui/kit';
import { Exporters, useTraceLink } from './Exporters';
import { Ingest } from './Ingest';
import { useObservability } from './observability';
import { goTo, openIn, sheetHref } from './parts';

type Tab = 'exporters' | 'ingest';

const TABS: { value: Tab; label: string; href: string }[] = [
  { value: 'exporters', label: 'Exporters', href: href('observability') },
  { value: 'ingest', label: 'Ingest', href: href('observability', 'ingest') },
];

export function Observability({ tab, query }: { tab?: string; query?: URLSearchParams }) {
  const value: Tab = tab === 'ingest' ? 'ingest' : 'exporters';
  const o = useObservability();
  const admin = can(useSession(), 'admin');
  // The exporter form that is open, read from the address: {} for a new one, { name } to edit one. The header's
  // button opens it.
  const edit = openIn(query, Object.keys(o.obs.exporters ?? {}), admin);
  // The address the Exporters tab is open at: #/observability, or #/observability/exporters, which names it too. A
  // sheet opens and closes on that one: goTo leaves an address alone that is not its page's, so a sheet opened at
  // the longer address would never close on the shorter one.
  const page = value === 'exporters' && tab ? `observability/${encodeURIComponent(tab)}` : 'observability';
  const setEdit = (open: { name?: string } | null) => goTo(page, query, open);
  // The trace link's draft is the page's: its field is a row of the Exporters tab, and the header saves it. It stays
  // while the other tab is open.
  const link = useTraceLink(o);
  let body: ReactNode = null;
  if (o.error) body = <ErrorState error={o.error} onRetry={o.reload} />;
  else if (o.loading) body = null;
  else if (value === 'ingest') body = <Ingest o={o} query={query} />;
  else body = <Exporters o={o} edit={edit} onEdit={setEdit} editHref={(name) => sheetHref(page, query, { name })} link={link} />;
  const loaded = !o.loading && !o.error;
  // With no exporter yet the empty state holds New exporter, filled: the header draws no second one.
  const none = Object.keys(o.obs.exporters ?? {}).length === 0;
  return (
    <div className="obs">
      <SectionHeader
        tab="observability"
        tabs={<Tabs className="sec-tabs" role="navigation" aria-label="Observability" value={value} tabs={TABS} />}
        // The page's one Save: Discard and Save changes stand here while the trace link is changed, as on Settings >
        // General. Neither is filled: New exporter is the page's filled button. When the two go, after a press on
        // either, the focus goes to the trace link's field (useTraceLink).
        actions={admin && loaded && value === 'exporters' && (link.dirty || !none) && (
          <>
            {link.dirty && <Button onClick={link.discard}>Discard</Button>}
            {link.dirty && <Button onClick={link.save}>Save changes</Button>}
            {!none && <Button variant="primary" icon="plus" onClick={() => setEdit({})}>New exporter</Button>}
          </>
        )}
      />
      {body}
      {link.dialog}
    </div>
  );
}
