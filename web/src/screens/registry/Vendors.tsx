// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The vendors: where each one is reached and which secret holds its key. Header values are
// never shown; the screen has no need for them.
import { useState } from 'react';
import type { VendorSpec } from '../../api/types';
import { count } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { Button, Card, EmptyState, ErrorState, PageHeader } from '../../ui/kit';
import { editRole, type Registry, specOf } from './registry';
import { type EditTarget, SpecEditor } from './SpecEditor';

const headersText = (n: number) => (n === 0 ? 'No extra headers' : n === 1 ? '1 extra header' : `${count(n)} extra headers`);

export function VendorList({ r }: { r: Registry }) {
  const admin = can(useSession(), editRole('vendor'));
  const [edit, setEdit] = useState<EditTarget | null>(null);
  let body;
  if (r.error) body = <ErrorState error={r.error} onRetry={r.reload} />;
  else if (r.loading) body = null;
  else if (!r.vendors.length) body = <EmptyState title="No vendors yet." />;
  else {
    body = (
      <div className="scroll">
        <div className="content">
          <Card className="rg-list">
            <div className={admin ? 'rg-tr rg-vendor ed th' : 'rg-tr rg-vendor th'}>
              <span>Vendor</span>
              <span>Adapter</span>
              <span>Base URL</span>
              <span>Key</span>
              <span>Headers</span>
              {admin && <span />}
            </div>
            {r.vendors.map((o) => {
              const v = specOf<VendorSpec>(o);
              return (
                <div key={o.name} className={admin ? 'rg-tr rg-vendor ed' : 'rg-tr rg-vendor'}>
                  <span className="mono rg-name">{o.name}</span>
                  <span className="muted">{v.adapter}</span>
                  <span className="mono rg-ell">{v.base_url}</span>
                  <span className="rg-ell">{v.key_ref ? <>Key from secret <span className="mono">{v.key_ref}</span></> : <span className="muted">No key</span>}</span>
                  <span className="muted">{headersText(Object.keys(v.headers ?? {}).length)}</span>
                  {admin && (
                    <span className="rg-flags">
                      <Button size="xs" aria-label={`Edit vendor ${o.name}`} onClick={() => setEdit({ kind: 'vendor', object: o })}>Edit</Button>
                    </span>
                  )}
                </div>
              );
            })}
          </Card>
        </div>
      </div>
    );
  }
  return (
    <>
      <PageHeader
        icon="vendor"
        title="Vendors"
        actions={admin && <Button size="sm" onClick={() => setEdit({ kind: 'vendor' })}>New vendor</Button>}
      />
      {body}
      {edit && <SpecEditor {...edit} onClose={() => setEdit(null)} onSaved={r.reload} />}
    </>
  );
}
