// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The vendors: where each one is reached and which secret holds its key. Header values are
// never shown; the screen has no need for them.
import type { VendorSpec } from '../../api/types';
import { count } from '../../lib/format';
import { Card, EmptyState, ErrorState, PageHeader } from '../../ui/kit';
import { type Registry, specOf } from './registry';

const headersText = (n: number) => (n === 0 ? 'No extra headers' : n === 1 ? '1 extra header' : `${count(n)} extra headers`);

export function VendorList({ r }: { r: Registry }) {
  let body;
  if (r.error) body = <ErrorState error={r.error} onRetry={r.reload} />;
  else if (r.loading) body = null;
  else if (!r.vendors.length) body = <EmptyState title="No vendors yet." />;
  else {
    body = (
      <div className="scroll">
        <div className="content">
          <Card className="rg-list">
            <div className="rg-tr rg-vendor th">
              <span>Vendor</span>
              <span>Adapter</span>
              <span>Base URL</span>
              <span>Key</span>
              <span>Headers</span>
            </div>
            {r.vendors.map((o) => {
              const v = specOf<VendorSpec>(o);
              return (
                <div key={o.name} className="rg-tr rg-vendor">
                  <span className="mono rg-name">{o.name}</span>
                  <span className="muted">{v.adapter}</span>
                  <span className="mono rg-ell">{v.base_url}</span>
                  <span className="rg-ell">{v.key_ref ? <>Key from secret <span className="mono">{v.key_ref}</span></> : <span className="muted">No key</span>}</span>
                  <span className="muted">{headersText(Object.keys(v.headers ?? {}).length)}</span>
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
      <PageHeader icon="vendor" title="Vendors" />
      {body}
    </>
  );
}
