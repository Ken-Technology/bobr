// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The vendors: where each one is reached and which secret holds its key. Header values are
// never shown; the screen has no need for them. A vendor's name opens its page (VendorPage.tsx).
import { useState } from 'react';
import type { ApiObject, VendorSpec } from '../../api/types';
import { count } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button, Card, EmptyState, ErrorState, Field, Panel, Pill } from '../../ui/kit';
import { claimBadges, editRole, type Registry, specOf, type VendorPrivacy } from './registry';
import { type EditTarget, SpecEditor } from './SpecEditor';
import { VendorMappingPanel } from './VendorMapping';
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
  const [edit, setEdit] = useState<EditTarget | null>(null);
  const [privacyOf, setPrivacyOf] = useState<ApiObject | null>(null);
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
                      <Button size="xs" aria-label={`Edit privacy of vendor ${o.name}`} onClick={() => setPrivacyOf(o)}>Privacy</Button>
                      <Button size="xs" aria-label={`Edit vendor ${o.name}`} onClick={() => setEdit({ kind: 'vendor', object: o })}>Edit</Button>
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
                <Button size="sm" onClick={() => setEdit({ kind: 'vendor' })}>New vendor</Button>
              </>
            )}
          </>
        }
      />
      {body}
      {privacyOf && <VendorPrivacyForm object={privacyOf} onClose={() => setPrivacyOf(null)} onNext={setEdit} />}
      {edit && <SpecEditor {...edit} onClose={() => setEdit(null)} onSaved={r.reload} />}
      {fromPreset && <VendorPresetPanel onClose={() => setFromPreset(false)} onSaved={r.reload} />}
      {mappingOf && <VendorMappingPanel key={mappingOf.name} object={mappingOf} onClose={() => setMappingOf(null)} onSaved={r.reload} />}
    </>
  );
}

// PrivacyBadges shows what a vendor, route entry or key declares, as declared.
export function PrivacyBadges({ p, none }: { p?: VendorPrivacy; none?: string }) {
  const badges = claimBadges(p);
  if (!badges.length) return none ? <span className="muted">{none}</span> : null;
  return <span className="rg-badges">{badges.map((b, i) => <Pill key={`${i}-${b.text}`} tone="neutral" title={b.title}>{b.text}</Pill>)}</span>;
}

type Level = '' | 'account' | 'request';

const LEVELS: [Level, string][] = [
  ['', 'Not declared'],
  ['account', "Account: every call on the operator's account"],
  ['request', 'On request: asked for on each call that needs it'],
];
const NOT_OBJECT = 'Write a JSON object, like {"zdr": true}';
const REQUEST_HINT = 'Sent to the vendor on a call that needs an on-request claim';

// labelsOf splits typed region labels on commas and spaces.
const labelsOf = (text: string) => text.split(/[\s,]+/).filter(Boolean);

// jsonText is a request object as its textarea shows it; "" for none.
const jsonText = (v: object | undefined) => (v && Object.keys(v).length ? JSON.stringify(v, null, 2) : '');

// objectOf reads a textarea that holds a JSON object: {} for empty, undefined when it is not one.
function objectOf(text: string): Record<string, unknown> | undefined {
  if (!text.trim()) return {};
  try {
    const v: unknown = JSON.parse(text);
    return typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : undefined;
  } catch {
    return undefined;
  }
}

// VendorPrivacyForm builds the vendor's next spec from its privacy fields and hands it to SpecEditor. The vendor
// list and a vendor's page open it.
export function VendorPrivacyForm({ object, onClose, onNext }: { object: ApiObject; onClose(): void; onNext(t: EditTarget): void }) {
  const now = specOf<VendorSpec>(object).privacy ?? {};
  const [zdr, setZdr] = useState<Level>(now.zdr ?? '');
  const [noTraining, setNoTraining] = useState<Level>(now.no_training ?? '');
  const [regions, setRegions] = useState((now.regions ?? []).join(', '));
  const [evidence, setEvidence] = useState(now.evidence ?? '');
  const [headers, setHeaders] = useState(jsonText(now.request?.headers));
  const [bodyText, setBodyText] = useState(jsonText(now.request?.body));
  const [errors, setErrors] = useState<{ headers?: string; body?: string }>({});
  const onRequest = zdr === 'request' || noTraining === 'request';

  function next() {
    const h = onRequest ? objectOf(headers) : {};
    const b = onRequest ? objectOf(bodyText) : {};
    const e = { headers: h ? undefined : NOT_OBJECT, body: b ? undefined : NOT_OBJECT };
    setErrors(e);
    if (!h || !b) return;
    const p: VendorPrivacy = {};
    if (zdr) p.zdr = zdr;
    if (noTraining) p.no_training = noTraining;
    const labels = labelsOf(regions);
    if (labels.length) p.regions = labels;
    if (evidence.trim()) p.evidence = evidence.trim();
    if (Object.keys(h).length || Object.keys(b).length) {
      p.request = {};
      if (Object.keys(h).length) p.request.headers = h as Record<string, string>;
      if (Object.keys(b).length) p.request.body = b;
    }
    const spec = { ...(object.spec as Record<string, unknown>) };
    if (Object.keys(p).length) spec.privacy = p;
    else delete spec.privacy;
    onNext({ kind: 'vendor', object: { ...object, spec: spec as ApiObject['spec'] } });
    onClose();
  }

  const level = (label: string, value: Level, set: (l: Level) => void) => (
    <Field label={label}>
      <select className="input" value={value} onChange={(e) => set(e.target.value as Level)}>
        {LEVELS.map(([v, words]) => <option key={v} value={v}>{words}</option>)}
      </select>
    </Field>
  );

  return (
    <Panel title={`Privacy of ${object.name}`} onClose={onClose} className="rg-editor">
      <form
        className="rg-form"
        onSubmit={(e) => {
          e.preventDefault();
          next();
        }}
      >
        {level('Zero data retention', zdr, setZdr)}
        {level('No training', noTraining, setNoTraining)}
        <Field label="Regions" hint="Where the vendor processes data, like eu-west-1. None declared means unknown">
          <input className="input mono" value={regions} autoComplete="off" spellCheck={false} onChange={(e) => setRegions(e.target.value)} />
        </Field>
        <Field
          label="Evidence"
          hint="Name the source and the date you checked it (a contract and its section, a settings page), or say the claim is assumed and not proven. Needed for an account claim"
        >
          <textarea className="input" rows={3} value={evidence} onChange={(e) => setEvidence(e.target.value)} />
        </Field>
        {onRequest && (
          <>
            <Field label="Request headers" hint={REQUEST_HINT} error={errors.headers}>
              <textarea className="input mono" rows={3} spellCheck={false} value={headers} onChange={(e) => setHeaders(e.target.value)} />
            </Field>
            <Field label="Request body" hint={REQUEST_HINT} error={errors.body}>
              <textarea className="input mono" rows={3} spellCheck={false} value={bodyText} onChange={(e) => setBodyText(e.target.value)} />
            </Field>
          </>
        )}
        <div className="rg-acts">
          <Button type="submit" variant="primary">Continue</Button>
        </div>
      </form>
    </Panel>
  );
}
