// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A vendor's page, #/vendors/<name>: how bobr connects to it, its limits and load across the models that route
// to it, the models it lists, how its prices are set and what bobr does when it changes one, and its history.
// Limits are set on each model's route; this page only shows them, with a note on what each column is. An admin
// releases a billing hold here. A key's value is never shown, only the secret it comes from.
import { type ReactNode, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { ApiObject, ModelSpec, RouteVendor, VendorSpec } from '../../api/types';
import { circuitOf, type OpenCircuit } from '../../lib/breaker';
import { type BulkResult, howMany } from '../../lib/changeSets';
import { ago, count, money } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { href, navigate, replaceHash } from '../../shell/route';
import { type Column, DataTable } from '../../ui/DataTable';
import { Chip } from '../../ui/Chip';
import { callsHref, EntityLink } from '../../ui/EntityLink';
import { ConfirmDialog } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader } from '../../ui/kit';
import { MoreMenu } from '../../ui/MoreMenu';
import { RenameDrawer } from '../../ui/RenameDrawer';
import { dismissApplied, SetApplied } from '../../ui/SetApplied';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { WhereUsed } from '../../ui/WhereUsed';
import { type CapacityMember, isNotBuilt, type VendorHold } from '../capacity/capacity';
import { Changes } from './Changes';
import { DeleteObjectDialog } from './DeleteObject';
import { CircuitText, HoldList, last429Text, loadNote, LoadMeter, RateLimit, tierName, useCapacity, Whole } from './Load';
import { useUpstreamVendors, waitingKind } from './vendorSeen';
import { byName, editRole, headerProblem, type Registry, specOf, syncRoute } from './registry';
import { dismissRenameSaid, RenameSaid } from './RenameSaid';
import { limitsText } from '../../ui/RouteView';
import { RANGE, useDayUse } from './opsUse';
import { VendorListFailing } from './VendorListFailing';
import { VendorListings } from './VendorListings';
import { VendorEditor } from './VendorForm';
import { MappingEditor } from './VendorMapping';
import { VendorPriceRule } from './VendorPriceRule';
import { headersText, PrivacyBadges, whereOf } from './Vendors';
import { noKeyWhy, RotateKeyDrawer } from './VendorsBulk';
import { useVendorChecks, vendorStatus } from './vendorStatus';
import { aloneRename, FORMER_TITLE, formerOwner, formerWords, leaveNotice, NO_RESULT, renamedBack, renamedBackSaid, renamedSaid, usePageNotice } from '../../lib/renames';

// Entry is one route entry of a project model on this vendor: the model, the entry's place in the model's live
// route, and the entry.
interface Entry { model: string; tier: number; v: RouteVendor }

// entriesOf is every live (sync) route entry of the project's models that names vendor, by model name, then in
// route order.
function entriesOf(r: Registry, vendor: string): Entry[] {
  return [...r.models].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0)).flatMap((o) =>
    syncRoute(specOf<ModelSpec>(o).route ?? []).flatMap((t, tier) =>
      (t.vendors ?? []).filter((v) => v.vendor === vendor).map((v) => ({ model: o.name, tier, v }))));
}

// modelLink is a model in a row: the kit's tag for a model, as every list names one.
const modelLink = (m: string) => <EntityLink kind="model" name={m} variant="tag" />;

// fact is one chip of the header's line of facts: what it is in grey, then its value.
const fact = (label: string, value: ReactNode, title?: string) => <Chip title={title}><span className="faint">{label}</span>{value}</Chip>;

// VendorFacts is the header's line of facts, a chip each, as the operation's and the model's pages have theirs:
// the vendor's calls and spend of the last 24 hours, the range the lists' numbers are of (a fact, so the tinted
// chip the model's page draws for its own, which here also opens those calls: a fact that leads somewhere stays
// filled), the project models that route to it, its former names and who changed it last. Its version is the chip
// after its name.
function VendorFacts({ o, name, models }: { o: ApiObject; name: string; models: number }) {
  const day = useDayUse('vendor', name, o.former_names);
  return (
    <>
      {day.error ? fact(`Calls and spend, ${RANGE}`, 'Could not be read') : day.use && (
        <Chip href={callsHref({ vendor: name, since: day.since })} title="Open these calls">
          <span className="faint">{`Last ${RANGE}`}</span>{howMany(day.use.calls, 'call')}, {money(day.use.cost)}
        </Chip>
      )}
      {fact('Models', models ? `${count(models)} in this project` : 'None in this project')}
      {o.former_names?.length ? fact('Formerly', <span className="mono">{o.former_names.join(', ')}</span>, FORMER_TITLE) : null}
      {fact('Updated', `${o.updated_by}, ${ago(o.updated_at)}`)}
    </>
  );
}

// Connection is where bobr reaches the vendor and with what: never a key's or a header's value.
function Connection({ v }: { v: VendorSpec }) {
  const headers = Object.keys(v.headers ?? {}).length;
  const where = whereOf(v);
  const row = (label: string, value: ReactNode, className?: string) => (
    <div className="rg-kvr"><dt>{label}</dt><dd className={className}>{value}</dd></div>
  );
  return (
    <Card>
      <CardHeader title="Connection" />
      <div className="cb">
        <dl className="kv rg-conn">
          {row('Adapter', <><span>{v.adapter}</span>{where && <span className="vf-sub muted">{where}</span>}</>)}
          {row('Base URL', v.base_url, 'mono rg-url')}
          {row('Key', v.key_ref ? <>From secret <span className="mono">{v.key_ref}</span></> : <span className="muted">No key</span>)}
          {row('Headers', `${headersText(headers)}${headers === 0 ? '' : headers === 1 ? ', value hidden' : ', values hidden'}`)}
          {row('Privacy', <PrivacyBadges p={v.privacy} none="None declared" />)}
        </dl>
      </div>
    </Card>
  );
}

// Prices says how the catalog may set the vendor's prices, in words. A catalog block with no prices setting lets
// prices come from the catalog, as "catalog" does, and the price_change rule (the vendor's own, else the
// project's, ask unless set) says whether a change is written or waits in the inbox, so the card says "may" and
// ends with that rule; "manual" is never written; a vendor with no block gets none from it, which the rule's own
// line says ("it has no catalog settings"), so the card says it once.
function Prices({ r, o }: { r: Registry; o: ApiObject }) {
  const c = specOf<VendorSpec>(o).catalog;
  let lines: ReactNode[] = [];
  if (c) {
    lines = [
      c.prices === 'manual' ? 'Prices are set by hand' : 'Prices may come from the catalog',
      c.provider && <>Catalog provider <span className="mono">{c.provider}</span></>,
      c.list === 'off' ? 'No model list' : c.list && <>Model list from <span className="mono">{c.list}</span></>,
    ].filter(Boolean);
  }
  return (
    <Card>
      <CardHeader title="Prices" />
      <div className="cb">
        {lines.length > 0 && <ul className="rg-lines">{lines.map((l, i) => <li key={i}>{l}</li>)}</ul>}
        <VendorPriceRule r={r} vendor={o} />
      </div>
    </Card>
  );
}

interface LoadRow extends Entry { m?: CapacityMember; c?: OpenCircuit }

// NOTE_PROBLEM is what a note a header cannot carry (over 1,000 bytes, or a control character) is refused with.
const NOTE_PROBLEM = 'Keep the note under 1000 bytes, on one line.';

// ReleaseDialog asks an admin before ending a hold (POST /admin/v1/capacity/release), with an optional note:
// the operator key's hold is released with the vendor alone, a tenant key's with its key_id. A refusal shows
// in the dialog, which stays open; done reads the holds again.
function ReleaseDialog({ hold, onClose, onDone }: { hold: VendorHold; onClose(): void; onDone(): void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const vendor = hold.vendor;
  const release = async (note: string) => {
    if (note && headerProblem(note)) return setError(NOTE_PROBLEM);
    setBusy(true);
    setError(undefined);
    try {
      await api.send('POST', '/admin/v1/capacity/release', hold.key_id ? { vendor: hold.vendor, key_id: hold.key_id } : { vendor: hold.vendor },
        { reason: note || undefined });
    } catch (e) {
      setError(e instanceof ApiError ? e.message : 'Something went wrong. The hold stays.');
      return;
    } finally {
      setBusy(false);
    }
    onDone();
    onClose();
    toast(hold.key_id ? `Released the hold on ${hold.vendor} for the tenant key ${hold.key_id}.` : `Released the hold on ${hold.vendor}.`);
  };
  return (
    <ConfirmDialog title={`Release the hold on ${hold.vendor}?`} confirmLabel="Release" note busy={busy} error={error}
      onConfirm={(note) => void release(note)} onClose={onClose}>
      <p>
        {hold.key_id ? <>Tenant key <span className="mono">{hold.key_id}</span></> : 'The operator key'} is held because {vendor} answered that
        its account has no money. Once released, bobr tries {vendor} again on the next call.
      </p>
    </ConfirmDialog>
  );
}

// LimitsAndLoad is one row per route entry of every project model on this vendor: the limits the entry sets next
// to the load the gateway sees now, with the entry's open circuit after it, read again every 30 seconds, then the
// vendor's holds. cap is the page's one read of the vendor's load, which its header's status reads too.
function LimitsAndLoad({ r, name, cap }: { r: Registry; name: string; cap: ReturnType<typeof useCapacity> }) {
  const admin = can(useSession(), 'admin');
  const [releasing, setReleasing] = useState<VendorHold | null>(null);
  const now = new Date();
  const off = cap.error !== undefined && isNotBuilt(cap.error);
  const members = cap.data?.members ?? [];
  const rows: LoadRow[] = entriesOf(r, name).map((e) => ({
    ...e, m: members.find((x) => x.model === e.model && x.vendor === name && x.vendor_model === e.v.vendor_model),
    c: circuitOf(cap.data?.circuits, e.model, name),
  }));
  // With an earlier answer the table keeps its load, under a line that says the refresh failed.
  const failed = cap.error !== undefined && !off && (
    <p className="ld-note" role="alert">
      Could not {cap.data ? 'refresh' : 'read'} live load{cap.error instanceof ApiError ? `: ${cap.error.message}` : '.'}
      <Button size="xs" onClick={cap.reload}>Try again</Button>
    </p>
  );
  const columns: Column<LoadRow>[] = [
    { key: 'model', header: 'Model', cell: (e) => modelLink(e.model) },
    // A vendor id is a name: it keeps to one line (ld-nw) while the limits, rates and times wrap.
    { key: 'id', header: 'Vendor id', mono: true, cell: (e) => <span className="ld-nw">{e.v.vendor_model}</span> },
    // The place in words, on one line: "Tier 0, first choice" is short, and a row that wraps for it is twice as high.
    { key: 'place', header: 'Place', cell: (e) => <span className="ld-nw">{tierName(e.tier)}</span> },
    { key: 'limits', header: 'Route limits', cell: (e) => <Whole text={limitsText(e.v.limits)} /> },
    {
      key: 'load', header: 'Load now',
      cell: (e) => {
        const load = e.m ? <LoadMeter m={e.m} /> : cap.data || cap.error !== undefined ? <span className="muted">Not measured</span> : '';
        return e.c ? <span className="ld-load">{load}<CircuitText c={e.c} now={now} /></span> : load;
      },
    },
    { key: 'rates', header: 'Limit a minute', cell: (e) => (e.m ? <RateLimit m={e.m} /> : '') },
    { key: '429', header: 'Last rate limit', cell: (e) => (e.m ? <Whole text={last429Text(e.m, now)} /> : '') },
  ];
  const holds = cap.data?.holds ?? [];
  return (
    <Card className="rg-gap">
      <CardHeader title="Limits and load" />
      <div className="ld">
        {off && <p className="ld-note">This server does not report live load.</p>}
        {failed}
        <DataTable label="Limits and load" rows={rows} columns={columns} rowKey={(e) => `${e.model}/${e.tier}/${e.v.vendor_model}`}
          empty={(
            <EmptyState className="sm" icon="model" title={`No model in this project routes to ${name}`}
              action={<Button size="sm" href={href('models')}>Open Models</Button>}>
              Add this vendor to a model's route, and its limits and load show here.
            </EmptyState>
          )} />
      </div>
      {holds.length > 0 && (
        <div className="rg-holds">
          <HoldList holds={holds} now={now} action={admin ? (h) => <Button size="xs" onClick={() => setReleasing(h)}>Release hold</Button> : undefined} />
        </div>
      )}
      {/* No Held: the vendor page says its holds in sentences above the note. */}
      <p className="ld-note">{loadNote({
        stopped: rows.some((e) => e.c && !e.c.trial), trying: rows.some((e) => e.c?.trial),
        unmeasured: (cap.data !== undefined || cap.error !== undefined) && rows.some((e) => !e.m),
      })}</p>
      {releasing && <ReleaseDialog hold={releasing} onClose={() => setReleasing(null)} onDone={cap.reload} />}
    </Card>
  );
}

// VendorPage is one vendor. Edit is the page's filled button, named as on the operation's and the model's pages;
// Privacy, Mapping, Rotate key, Rename and Delete are in the More menu before it. A person who may edit vendors
// gets them: Edit and Privacy open the vendor form (VendorForm.tsx), Privacy on its Privacy section. A vendor
// deleted from the form or from the menu leaves the page for the list. Rotate key and Rename are the list's bulk actions for this one vendor (VendorsBulk.tsx); a
// renamed vendor's page opens under its new name, and so does an address that names one of its former names.
export function VendorPage({ r, name }: { r: Registry; name: string }) {
  const session = useSession();
  const [edit, setEdit] = useState<{ object: ApiObject; focus?: 'privacy' } | null>(null);
  const [mappingOf, setMappingOf] = useState<ApiObject | null>(null);
  const [rotating, setRotating] = useState(false);
  const [renaming, setRenaming] = useState(false);
  const [deleting, setDeleting] = useState(false);
  // done is the line over the page: after a key was stored, a rename, or an undo that gave the vendor its name back.
  const [done, setDone] = usePageNotice('vendor', name);
  const o = byName(r.vendors, name);
  const v = specOf<VendorSpec>(o);
  // movedTo is the name a rename, or a revert or an undo of one, gave the vendor. The page waits until the list holds
  // it, then opens it there, in place of this address, which names nothing now. A failed reload opens it too: that
  // page offers Try again.
  const [movedTo, setMovedTo] = useState<string>();
  const arrived = movedTo !== undefined && (byName(r.vendors, movedTo) !== undefined || r.error !== undefined);
  useEffect(() => {
    if (arrived && movedTo) replaceHash(href('vendors', movedTo), { renamed: true });
  }, [arrived, movedTo]);
  // follow opens the vendor under to once the list holds it, with message over it.
  const follow = (to: string, message: string, result: BulkResult = NO_RESULT) => {
    leaveNotice('vendor', to, { message, result });
    setMovedTo(to);
    r.reload();
  };
  // undone follows the name an undo gave back, else reads the lists again.
  const undone = (res: BulkResult) => {
    const back = renamedBack(res, 'vendor', name);
    if (back) follow(back, renamedBackSaid('vendor', name, back), res);
    else r.reload();
  };
  // nowNamed is the vendor's name now when this address names a former name of it: the page opens there.
  const nowNamed = !r.loading && r.error === undefined && !o && movedTo === undefined ? formerOwner(r.vendors, name)?.name : undefined;
  useEffect(() => {
    if (!nowNamed) return;
    leaveNotice('vendor', nowNamed, { message: formerWords('vendor', name, nowNamed), result: NO_RESULT });
    replaceHash(href('vendors', nowNamed), { renamed: true });
  }, [nowNamed, name]);
  // The vendor's status in the header, the same read as its row on the list (vendorStatus.ts): a key the vendor
  // refuses, its failing list check, a change that waits for a person, else how the last check went. So the header
  // never says a green "Checked" over a refused account, and it says why in words. A vendor bobr checks no list of,
  // with nothing held and nothing waiting, says nothing there. The load is read once for the page: the Limits and
  // load card draws the same answer.
  const checks = useVendorChecks();
  const cap = useCapacity({ vendor: name });
  const seen = useUpstreamVendors().data?.vendors.find((s) => s.vendor === name);
  const st = o
    ? vendorStatus(checks.of(name), checks.loaded, new Date(), { vendor: name, holds: cap.data?.holds, waiting: waitingKind(seen) })
    : vendorStatus(undefined, checks.loaded);
  // A new action takes the last answer's toast away, so it does not lie over the drawer that opens.
  const renamedAlone = done && aloneRename(done.result);
  const start = (open: () => void) => {
    if (renamedAlone) dismissRenameSaid(renamedAlone);
    else if (done) dismissApplied(done.result);
    setDone(undefined);
    open();
  };
  // The header's actions, for a person who may edit vendors: the rarer ones in one menu (Rotate key is off there,
  // with its reason, for a vendor with no key secret), and the page's one filled button, Edit, last. A screen
  // reader hears which vendor it edits.
  const actions = o && can(session, editRole('vendor')) ? (
    <>
      <span className="vb-more">
        <MoreMenu label={`More for vendor ${name}`} items={[
          { key: 'privacy', label: 'Privacy', run: () => setEdit({ object: o, focus: 'privacy' }) },
          ...(v.adapter === 'mapped' ? [{ key: 'mapping', label: 'Mapping', run: () => setMappingOf(o) }] : []),
          { key: 'rotate', label: 'Rotate key', disabled: noKeyWhy(o) !== undefined, reason: noKeyWhy(o), run: () => start(() => setRotating(true)) },
          { key: 'rename', label: 'Rename', run: () => start(() => setRenaming(true)) },
          { key: 'delete', label: 'Delete', danger: true, run: () => start(() => setDeleting(true)) },
        ]} />
      </span>
      <Button size="sm" variant="primary" aria-label={`Edit vendor ${name}`} onClick={() => setEdit({ object: o })}>Edit</Button>
    </>
  ) : undefined;
  const models = new Set(entriesOf(r, name).map((e) => e.model)).size;
  // The crumb line is the shell's project and section, then Vendors, then this name, which is plain text.
  const header = (
    <PageHeader icon="vendor" crumbs={[{ label: 'Vendors', href: href('vendors') }]} title={name} label={name}
      status={(o || st.word) && (
        <>
          {o && <Chip outline mono aria-label={`Version ${o.version}`} title={`Version ${o.version}`}>v{o.version}</Chip>}
          {st.word && (st.tone ? <StatusMark tone={st.tone} word={st.word} title={st.label} /> : <StatusMark value={st.value} word label={st.word} />)}
        </>
      )}
      facts={o && <VendorFacts o={o} name={name} models={models} />} actions={actions} />
  );
  if (r.error) return <>{header}<ErrorState error={r.error} onRetry={r.reload} /></>;
  if (r.loading || movedTo !== undefined || nowNamed !== undefined) return header;
  if (!o) {
    return (
      <>
        {header}
        {/* As every page says an object that is not there: a title with no period, one sentence, and the way back. */}
        <EmptyState gone icon="vendor" title={`No vendor named ${name}`} action={<Button href={href('vendors')}>All vendors</Button>}>
          It may have been renamed or deleted.
        </EmptyState>
      </>
    );
  }
  return (
    <>
      {header}
      <div className="scroll">
        <div className="content">
          {/* What the last action did. A rename made alone is said as the operation's page says its own: one
              sentence with Undo. A rename made in a set, a stored key and an undo are SetApplied's. */}
          {done && (renamedAlone
            ? <RenameSaid message={done.message} change={renamedAlone} where="under History" onUndone={(back) => follow(back, renamedBackSaid('vendor', name, back))} />
            : <SetApplied message={done.message} result={done.result} onClose={() => setDone(undefined)} onUndone={undone} />)}
          <div className="two rg-first">
            <Connection v={v} />
            <Prices r={r} o={o} />
          </div>
          <LimitsAndLoad r={r} name={name} cap={cap} />
          <VendorListFailing vendor={name} />
          <VendorListings vendor={name} r={r} />
          <div className="rg-gap">
            <WhereUsed kind="vendor" name={name} />
          </div>
          <div className="rg-gap">
            <Changes kind="vendor" name={name} title="History" version={o.version} onReverted={(to) => (to ? follow(to, renamedBackSaid('vendor', name, to)) : r.reload())} />
          </div>
        </div>
      </div>
      {edit && (
        <VendorEditor key={edit.object.name} object={edit.object} focus={edit.focus} onClose={() => setEdit(null)} onSaved={() => r.reload()}
          onDeleted={() => {
            r.reload();
            navigate(href('vendors'));
          }} />
      )}
      {mappingOf && <MappingEditor key={mappingOf.name} object={mappingOf} onClose={() => setMappingOf(null)} onSaved={() => r.reload()} />}
      {rotating && (
        <RotateKeyDrawer vendor={o.name} secret={v.key_ref ?? ''} onClose={() => setRotating(false)}
          onDone={(result, message) => {
            setRotating(false);
            setDone({ result, message });
          }} />
      )}
      {/* Delete from the More menu: the list opens after it, as after the form's own Delete. A vendor a model
          still routes to is refused, and the dialog says by which. */}
      {deleting && (
        <DeleteObjectDialog kind="vendor" noun="vendor" object={o} onClose={() => setDeleting(false)} onChanged={r.reload}
          onDeleted={() => {
            r.reload();
            navigate(href('vendors'));
          }} />
      )}
      {renaming && (
        <RenameDrawer target={{ kind: 'vendor', name }} onClose={() => setRenaming(false)}
          onRenamed={(to, res) => {
            setRenaming(false);
            follow(to, renamedSaid('vendor', name, to), res);
          }} />
      )}
    </>
  );
}
