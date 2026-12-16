// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The vendors: where each one is reached and which secret holds its key. Header values are
// never shown; the screen has no need for them. A vendor's name opens its page (VendorPage.tsx).
// New vendor, Edit and Privacy open the vendor form (VendorForm.tsx); Add from preset fills it; Mapping opens
// the Mapping drawer (VendorMapping.tsx).
import { useState } from 'react';
import type { ApiObject, VendorSpec } from '../../api/types';
import { count } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button, Card, EmptyState, ErrorState, Pill } from '../../ui/kit';
import { claimBadges, editRole, type Registry, specOf, type VendorPrivacy } from './registry';
import { VendorEditor } from './VendorForm';
import { MappingEditor } from './VendorMapping';
import { VendorPresetPanel } from './VendorPreset';

// whereOf is a vendor's platform, auth and region, the ones set: "vertex · us-central1", "aws_sigv4 · us-east-1".
export function whereOf(v: VendorSpec): string {
  return [v.platform, v.auth === 'header' ? '' : v.auth, v.region].filter(Boolean).join(' · ');
}

// headersText is how many extra headers a vendor sends: "No extra headers", "1 extra header", "2 extra headers".
export function headersText(n: number): string {
  return n === 0 ? 'No extra headers' : n === 1 ? '1 extra header' : `${count(n)} extra headers`;
}

export function VendorList({ r }: { r: Registry }) {
  const admin = can(useSession(), editRole('vendor'));
  // A row is its own grid: with a mapped vendor in the list, every row's actions column has room for Mapping.
  const rowClass = !admin ? 'rg-tr rg-vendor' : r.vendors.some((o) => specOf<VendorSpec>(o).adapter === 'mapped') ? 'rg-tr rg-vendor ed ed3' : 'rg-tr rg-vendor ed';
  // edit is the vendor the form is open on ({} for a new one, a name and a starting spec from a preset), and
  // the section it opens on.
  const [edit, setEdit] = useState<{ object?: ApiObject; name?: string; initial?: VendorSpec; focus?: 'privacy' } | null>(null);
  const [fromPreset, setFromPreset] = useState(false);
  const [mappingOf, setMappingOf] = useState<ApiObject | null>(null);
  let body;
  if (r.error) body = <ErrorState error={r.error} onRetry={r.reload} />;
  else if (r.loading) body = null;
  else if (!r.vendors.length) body = <EmptyState title="No vendors yet." />;
  else {
    body = (
      <div className="scroll">
        <div className="content">
          <Card className="rg-list">
            <div className={`${rowClass} th`}>
              <span>Vendor</span>
              <span>Adapter</span>
              <span>Base URL</span>
              <span>Key</span>
              <span>Headers</span>
              <span className="rg-priv">Privacy</span>
              {admin && <span />}
            </div>
            {r.vendors.map((o) => {
              const v = specOf<VendorSpec>(o);
              return (
                <div key={o.name} className={rowClass}>
                  <a className="mono rg-name" href={href('vendors', o.name)}>{o.name}</a>
                  <span className="muted">{v.adapter}{whereOf(v) && <span className="vf-sub">{whereOf(v)}</span>}</span>
                  <span className="mono rg-ell" title={v.base_url}>{v.base_url}</span>
                  <span className="rg-ell" title={v.key_ref ? `Key from secret ${v.key_ref}` : undefined}>
                    {v.key_ref ? <>secret <span className="mono">{v.key_ref}</span></> : <span className="muted">No key</span>}
                  </span>
                  <span className="muted">{headersText(Object.keys(v.headers ?? {}).length)}</span>
                  {/* A phone shows privacy on its own line under the vendor, with no column head over it, so it says what it is. */}
                  <span className="rg-priv"><span className="rg-priv-l">Privacy:</span><PrivacyBadges p={v.privacy} none="None declared" /></span>
                  {admin && (
                    <span className="rg-flags">
                      <Button size="xs" aria-label={`Edit privacy of vendor ${o.name}`} onClick={() => setEdit({ object: o, focus: 'privacy' })}>Privacy</Button>
                      <Button size="xs" aria-label={`Edit vendor ${o.name}`} onClick={() => setEdit({ object: o })}>Edit</Button>
                      {v.adapter === 'mapped' && <Button size="xs" aria-label={`Mapping of vendor ${o.name}`} onClick={() => setMappingOf(o)}>Mapping</Button>}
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
      <SectionHeader
        tab="vendors"
        actions={
          <>
            {/* The drift report is a read: every role sees the link. */}
            <a className="btn out sm" href="#/drift">Verdict drift</a>
            {admin && (
              <>
                <Button size="sm" onClick={() => setFromPreset(true)}>Add from preset</Button>
                <Button size="sm" onClick={() => setEdit({})}>New vendor</Button>
              </>
            )}
          </>
        }
      />
      {body}
      {edit && (
        <VendorEditor key={edit.object?.name ?? edit.name ?? ''} object={edit.object} name={edit.name} initial={edit.initial} focus={edit.focus}
          onClose={() => setEdit(null)} onSaved={() => r.reload()} onDeleted={() => r.reload()} />
      )}
      {fromPreset && (
        <VendorPresetPanel onClose={() => setFromPreset(false)} onContinue={(name, spec) => {
          setFromPreset(false);
          setEdit({ name, initial: spec });
        }} />
      )}
      {mappingOf && <MappingEditor key={mappingOf.name} object={mappingOf} onClose={() => setMappingOf(null)} onSaved={() => r.reload()} />}
    </>
  );
}

// PrivacyBadges shows what a vendor, route entry or key declares, as declared.
export function PrivacyBadges({ p, none }: { p?: VendorPrivacy; none?: string }) {
  const badges = claimBadges(p);
  if (!badges.length) return none ? <span className="muted">{none}</span> : null;
  return <span className="rg-badges">{badges.map((b, i) => <Pill key={`${i}-${b.text}`} tone="neutral" title={b.title}>{b.text}</Pill>)}</span>;
}
