// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One tenant, #/tenants/<tenant>: a header with its state, what it has and its actions; its spend of the last 30
// days in tiles, and its quota as the last of them; then its keys, its stored picks, the overrides that name it and its spend by payer and
// by model, each a section that folds. Each part reads on its own, so one failing read never hides the others.
// Revoking a key, switching its mode and deleting a pick are final: each asks first, the server audits them, and
// nothing reverts them.
import { type ReactNode, useMemo, useState } from 'react';
import { api } from '../../api/client';
import type { ApiObject, SpendReport, SpendRow } from '../../api/types';
import type { BulkResult } from '../../lib/changeSets';
import { ago, count, money, NONE, percent } from '../../lib/format';
import { editRole } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { callsHref, EntityLink } from '../../ui/EntityLink';
import { ConfirmDialog, Section } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState, Icon, PageHeader } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { MoreMenu } from '../../ui/MoreMenu';
import { dismissApplied, SetApplied } from '../../ui/SetApplied';
import { Snippet } from '../../ui/Snippet';
import { StatTile } from '../../ui/StatTile';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import type { BudgetStatus } from '../budgets/budgets';
import { windowLines } from '../budgets/budgets';
import { atLimitWords, overWords, type Quota, QuotaBar, quotaText, useQuotas } from '../keys/quota';
import { QuotaDrawer, RemoveQuotaDrawer } from '../keys/QuotaDrawer';
import { headerProblem } from '../registry/registry';
import { useMedia } from '../registry/useMedia';
import {
  failing, isNotBuilt, overridesFor, overrideSpec, type Pick, pickId, refusal, scopeText, send, since30, SPEND_WORD,
  type TenantKeyItem, type TenantKeyList, tenantState, useAll, useStale,
} from './tenants';

const CRUMBS = [{ label: 'Tenants', href: href('tenants') }];
const MODE_TITLE = { fallback: "calls move to the operator's key when this key fails", exclusive: 'this key or an error' };
const LEVEL = { account: 'account', request: 'on request' } as const;
// How a pick is stored: the empty list's next step, as no page of the app writes one.
const PICK_DOCS = { label: 'How stored picks work', href: 'https://github.com/Ken-Technology/bobr/blob/main/docs/tenancy.md#stored-picks', newTab: true };
const PRIVACY = 'An override for this tenant sets a privacy requirement';
// Who paid, as the Spend by payer table names it: the words of the tiles and of the list's columns, without "Spend".
const PAYER: Record<string, string> = { operator: 'Operator', tenant: 'Tenant keys' };

// Ask is a final change waiting for its yes: what the dialog says, the write, and the toast after it.
interface Ask { title: string; text: string; label: string; danger?: boolean; said: string; send(reason?: string): Promise<unknown>; done(): void }

// Confirm asks with the kit's dialog and its optional note; an empty note is sent as none. A refusal shows its
// message and keeps the dialog open.
function Confirm({ ask, onClose }: { ask: Ask; onClose(): void }) {
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const go = async (note: string) => {
    const why = note ? headerProblem(note) : undefined;
    if (why) {
      setError(why);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      await ask.send(note || undefined);
      onClose();
      ask.done();
      toast(ask.said);
    } catch (e) {
      setError(refusal(e));
      setBusy(false);
    }
  };
  return (
    <ConfirmDialog title={ask.title} confirmLabel={ask.label} danger={ask.danger} note busy={busy} error={error} onConfirm={(note) => void go(note)} onClose={onClose}>
      {ask.text}
    </ConfirmDialog>
  );
}

// Guard is a card's body for one read: its skeleton, its "not built yet" note and its error.
function Guard({ label, loading, error, stub, onRetry, children }: {
  label: string; loading: boolean; error: unknown; stub?: string; onRetry(): void; children: () => ReactNode;
}) {
  if (error) return stub && isNotBuilt(error) ? <p className="tn-note">{stub}</p> : <ErrorState className="sm" error={error} onRetry={onRetry} />;
  if (loading) return <ListBody label={label} loading rows={2} />;
  return <>{children()}</>;
}

// Block is one section of the page, which folds: its title, how many rows it holds, and its card.
function Block({ title, n, children }: { title: string; n?: number; children: ReactNode }) {
  return (
    <Section fold title={title} aside={n !== undefined && <span className="tn-n">{count(n)}</span>}>
      <Card>{children}</Card>
    </Section>
  );
}

// claimsOf are a key's privacy claims in words, and claims the same as chips, each with the evidence as its tooltip;
// nothing for a key with none.
function claimsOf(k: TenantKeyItem): string[] {
  const p = k.privacy ?? {};
  return [
    ...(p.zdr ? [`ZDR ${LEVEL[p.zdr]}`] : []), ...(p.no_training ? [`no training ${LEVEL[p.no_training]}`] : []),
    ...(p.regions ?? []).map((r) => `region ${r}`),
  ];
}
function claims(k: TenantKeyItem): ReactNode {
  const words = claimsOf(k);
  if (!words.length) return undefined;
  return <span className="tn-claims">{words.map((t) => <Chip key={t} size="sm" outline title={k.privacy?.evidence || undefined}>{t}</Chip>)}</span>;
}
const createdOf = (k: TenantKeyItem) => `${ago(k.created_at)} by ${k.created_by}`;

// The widths under which the keys leave columns out, so the table is never wider than its card: the claims and who
// made the key under 1236px, its last good call and its last error under 900px. A key has no page of its own, so
// its row then says them in a line under itself.
const NO_SETUP = '(max-width: 1235px)';
const NO_LAST = '(max-width: 899px)';

// lastError is a key's last error in words: "auth, 6 min ago"; nothing for a key with none.
function lastError(k: TenantKeyItem): string | undefined {
  const h = k.health;
  return h?.last_error_at ? `${h.last_error_kind ?? 'error'}, ${ago(h.last_error_at)}` : undefined;
}

// keyColumns are a key's cells. The keys and the picks are the kit's short table in a card (brief), as the
// overrides and the spend tables are. On a phone a brief row is one line, which has no room for what a key has to
// say, and a key has no page of its own to say it on: these two tables ask the kit for the second line
// (twoLine). So on a phone a key is two lines: its vendor, hint and calls, then whether it is verified, its mode,
// its last good call, its last error and its buttons.
// A key's state is its row's leading mark: red while it fails, green once verified, an empty ring before that. The
// cells after it are plain words.
function keyColumns(act: ((k: TenantKeyItem, act: 'mode' | 'revoke') => void) | undefined): Column<TenantKeyItem>[] {
  const other = (k: TenantKeyItem) => (k.mode === 'exclusive' ? 'fallback' : 'exclusive');
  return [
    { key: 'state', header: <span className="sr">Status</span>, label: 'Status', icon: true, cell: (k) => (
      failing(k) ? <StatusMark tone="fail" label={`Failing: ${lastError(k)}`} /> : <StatusMark value={k.verified === 'ok' ? 'verified' : 'unverified'} />
    ) },
    { key: 'vendor', header: 'Vendor', phone: 'title', cell: (k) => <EntityLink kind="vendor" name={k.vendor} />,
      after: (k) => <Chip size="sm" mono title="The end of the key">…{k.hint}</Chip> },
    { key: 'verified', header: 'Verified', phone: 'line', phoneLabel: false, cell: (k) => (k.verified === 'ok' ? 'Verified' : 'Unverified') },
    { key: 'mode', header: 'Mode', phone: 'line', cell: (k) => {
      const mode = k.mode === 'exclusive' ? 'exclusive' : 'fallback';
      return <span className="tn-kind" title={MODE_TITLE[mode]}>{mode}</span>;
    } },
    { key: 'claims', header: 'Claims', phone: 'hide', cell: claims },
    { key: 'created', header: 'Created', phone: 'hide', maxWidth: '210px', cell: createdOf },
    { key: 'ok', header: 'Last OK', phone: 'line', cut: true, cell: (k) => (k.health?.last_ok_at ? ago(k.health.last_ok_at) : undefined) },
    // An error the key recovered from is quieter than one it still has.
    { key: 'err', header: 'Last error', phone: 'line', cell: (k) => {
      const text = lastError(k);
      return text && !failing(k) ? <span className="tn-quiet">{text}</span> : text;
    } },
    { key: 'calls', header: 'Calls, 30 days', align: 'right', phone: 'end', phoneLabel: true, cell: (k) => (k.health ? count(k.health.calls_30d) : undefined) },
    ...(act ? [{
      key: 'acts', header: '', label: 'Actions', align: 'right' as const, phone: 'line' as const,
      cell: (k: TenantKeyItem) => (
        <span className="tn-acts">
          <Button size="xs" aria-label={`Set key ${k.vendor} to ${other(k)}`} title={`Set key ${k.vendor} to ${other(k)}`} onClick={() => act(k, 'mode')}>To {other(k)}</Button>
          <Button size="xs" aria-label={`Revoke key ${k.vendor}`} onClick={() => act(k, 'revoke')}>Revoke</Button>
        </span>
      ),
    }] : []),
  ];
}

// SET_KEY is the command that stores a tenant's key, which reads the key's value from standard input.
const SET_KEY = 'bobr tenant-key set {{tenant}} <vendor> --value -';

// Target is what a pick or an override applies to: an operation or a group, each a link, or every operation. The
// kind is in grey words and the name in the color of the text, as a scope of the Budgets list is written.
function Target({ operation, group, entity }: { operation?: string; group?: string; entity?: string }) {
  return (
    <span>
      {operation ? <><span className="tn-k">operation</span> <EntityLink kind="operation" name={operation} /></>
        : group ? <><span className="tn-k">group</span> <EntityLink kind="group" name={group} /></> : 'every operation'}
      {entity && <>, <span className="tn-k">entity</span> {entity}</>}
    </span>
  );
}

// deletePickPath is DELETE /admin/v1/picks with the pick's own scope as its query. api.send takes
// no query, so it goes in the path, as fetch sends it.
function deletePickPath(p: Pick): string {
  const q = new URLSearchParams();
  if (p.operation) q.set('operation', p.operation);
  if (p.group) q.set('group', p.group);
  if (p.tenant) q.set('tenant', p.tenant);
  if (p.entity) q.set('entity', p.entity);
  return '/admin/v1/picks?' + q.toString();
}

// STALE_WHY is what a stale pick means, as its mark says on hover, and STALE_ROW the same beside the pick's model,
// where a person reads it without a pointer.
const STALE_WHY = "The operation no longer allows this model: calls run on the operation's model";
const STALE_ROW = "No longer allowed, so calls run on the operation's model";

// pickColumns are a stored pick's cells, its state first: amber when stale, an empty ring when nothing checked it.
// The mark says the state, once: no column repeats "Stale" in words, and beside a stale pick's model the row says
// why it is not used. A row's one action is in its menu.
function pickColumns(stale: Map<string, boolean | undefined>, del: ((p: Pick) => void) | undefined): Column<Pick>[] {
  return [
    { key: 'state', header: <span className="sr">Status</span>, label: 'Status', icon: true, cell: (p) => {
      const s = stale.get(pickId(p));
      return s ? <StatusMark value="stale" title={STALE_WHY} /> : s === false ? <StatusMark tone="ok" label="In use" /> : <StatusMark tone="none" label="Not checked" />;
    } },
    { key: 'scope', header: 'Scope', phone: 'title', cell: (p) => <Target operation={p.operation} group={p.group} entity={p.entity} /> },
    { key: 'model', header: 'Model', phone: 'line', cell: (p) => (
      <span className="tn-pick">
        <EntityLink kind="model" name={p.model} variant="tag" />
        {stale.get(pickId(p)) && <span className="tn-stale">{STALE_ROW}</span>}
      </span>
    ) },
    { key: 'set', header: 'Set', phone: 'line', cell: (p) => `by ${p.set_by}, ${ago(p.set_at)}` },
    ...(del ? [{
      key: 'acts', header: '', label: 'Actions', width: '56px', align: 'right' as const, phone: 'end' as const,
      cell: (p: Pick) => <MoreMenu label={`More for pick ${scopeText(p)}`} items={[{ key: 'delete', label: 'Delete', danger: true, run: () => del(p) }]} />,
    }] : []),
  ];
}

const OVERRIDE_COLUMNS: Column<ApiObject>[] = [
  { key: 'name', header: 'Name', phone: 'title', cell: (o) => o.name, after: (o) => overrideSpec(o).settings?.privacy && <Chip size="sm">privacy</Chip> },
  { key: 'scope', header: 'Scope', phone: 'line', cell: (o) => {
    const s = overrideSpec(o);
    return <Target operation={s.operation} group={s.group} entity={s.entity} />;
  } },
  { key: 'settings', header: 'Settings', phone: 'hide', cell: (o) => Object.keys(overrideSpec(o).settings ?? {}).join(', ') || <span className="tn-quiet">No settings</span> },
];

// spendColumns are a spend table's: who paid or which model, its calls and its cost. The totals are the page's tiles.
function spendColumns(label: string, name: (r: SpendRow) => ReactNode): Column<SpendRow>[] {
  return [
    { key: 'key', header: label, phone: 'title', cell: (r) => (r.others ? <span className="tn-quiet">Others</span> : name(r)) },
    { key: 'calls', header: 'Calls', align: 'right', phone: 'line', cell: (r) => count(r.calls) },
    { key: 'cost', header: 'Cost', align: 'right', phone: 'end', cell: (r) => money(r.cost_usd) },
  ];
}
const PAYER_COLUMNS = spendColumns('Payer', (r) => PAYER[r.key] ?? (r.key || undefined));
const MODEL_COLUMNS = spendColumns('Model', (r) => (r.key ? <EntityLink kind="model" name={r.key} /> : undefined));
const spendKey = (r: SpendRow) => (r.others ? '\u0000others' : r.key);

type Read<T> = { data?: T; error?: unknown; loading: boolean; reload(): void };

// QuotaTile is the tenant's quota as the last tile of the row of tiles, as wide as what it says and no wider: its
// bar over one line, the amounts and when the window starts again ("$17.88 of $2,000.00 a month · Resets Jan 1"),
// and under it what a spent quota does to the calls. The whole tile opens the quota's budget, as the first tiles
// open the tenant's calls. when comes from the budget's own read and is left out until that answers. A tenant with
// no quota has a plain tile that says so.
function QuotaTile({ q, read, when }: { q?: Quota; read: { data?: unknown; error?: unknown; reload(): void }; when?: string }) {
  if (read.error) {
    return (
      <div className="tile tn-quota" role="group" aria-label="Quota">
        <span className="tile-l">Quota</span>
        <span className="tn-q-err">
          {isNotBuilt(read.error) ? 'Quotas are not built yet.' : <>{refusal(read.error)} <Button size="xs" onClick={read.reload}>Try again</Button></>}
        </span>
      </div>
    );
  }
  if (!read.data) return <StatTile label="Quota" value={NONE} loading />;
  if (!q) return <StatTile label="Quota" value="None" />;
  const text = quotaText(q);
  const name = `Quota, ${text}${when ? `, ${when.charAt(0).toLowerCase()}${when.slice(1)}` : ''}. Opens its budget, ${q.budget}`;
  return (
    <a className="tile tn-quota" href={href('budget', q.budget)} aria-label={name} title={`${percent(q.share)} used. At the limit: ${atLimitWords(q)}. Opens the budget ${q.budget}.`}>
      <span className="tile-l">Quota<Icon name="chevr" size={14} className="go" /></span>
      <span className="qt tn-q">
        <QuotaBar q={q} />
        <span className="qt-t">{text}{when && <span className="tn-q-when">{when}</span>}</span>
        {q.share >= 1 && <span className="qt-over">{overWords(q)}</span>}
      </span>
    </a>
  );
}

function SpendTable({ title, read, columns }: { title: string; read: Read<SpendReport>; columns: Column<SpendRow>[] }) {
  return (
    <Card>
      <CardHeader title={title} />
      <Guard label={title} loading={!read.data} error={read.error} onRetry={read.reload}>
        {() => (read.data!.rows.length ? <DataTable brief label={title} rows={read.data!.rows} columns={columns} rowKey={spendKey} /> : (
          <EmptyState className="sm" icon="calls" title="No calls">{`This tenant's spend ${title.toLowerCase()} shows here once a call names it.`}</EmptyState>
        ))}
      </Guard>
    </Card>
  );
}

export function TenantDetail({ tenant }: { tenant: string }) {
  const session = useSession();
  const admin = can(session, 'admin');
  const mayKeys = admin || !!session.principal?.grants?.includes('tenant_keys');
  const mayDelete = can(session, 'change');
  // Who may write an override, which an operation's page does: the empty list offers the way there to no one else.
  const mayOverride = can(session, editRole('override'));
  const [since] = useState(() => since30());
  // A tenant named "." or ".." is a path segment: the browser drops it from the path, and the read
  // would reach another route (".." reaches the API keys). Its keys are not read.
  const dotted = tenant === '.' || tenant === '..';
  const path = '/admin/v1/tenants/' + encodeURIComponent(tenant) + '/keys';
  const keys = useApi<TenantKeyList>(dotted ? null : path, { limit: 500 });
  const picks = useAll<Pick>('/admin/v1/picks', 'picks', { tenant });
  const stale = useStale(picks.items);
  const objects = useApi<ApiObject[]>('/admin/v1/objects/override');
  const payer = useApi<SpendReport>('/admin/v1/spend', { by: 'payer', tenant, since });
  const model = useApi<SpendReport>('/admin/v1/spend', { by: 'model', tenant, since });
  const quotas = useQuotas();
  const [ask, setAsk] = useState<Ask | null>(null);
  const [drawer, setDrawer] = useState<'set' | 'remove' | null>(null);
  const [done, setDone] = useState<{ message: string; result: BulkResult }>();

  const list = keys.data?.keys;
  const live = useMemo(() => (Array.isArray(list) ? list : []).filter((k) => !k.revoked_at), [list]);
  const mine = useMemo(() => overridesFor(tenant, objects.data ?? []), [tenant, objects.data]);
  const privacy = mine.some((o) => !!overrideSpec(o).settings?.privacy);
  const q = quotas.of('tenant', tenant);
  // The quota's budget says when its window starts again; the quota itself does not.
  const budget = useApi<BudgetStatus>(q ? '/admin/v1/budgets/' + encodeURIComponent(q.budget) : null);
  const resets = budget.data ? windowLines(budget.data).when : undefined;
  const total = payer.data?.total;
  const paidBy = (who: string) => payer.data?.rows.find((r) => r.key === who)?.cost_usd ?? 0;
  const calls = callsHref({ tenant, since });
  // The state is the list's (tenantState), worked out once the reads behind it have answered.
  const answered = (r: { data?: unknown; error?: unknown }) => r.data !== undefined || r.error !== undefined;
  const picksIn = !picks.loading || picks.items.length > 0;
  const settled = (dotted || answered(keys)) && picksIn && answered(payer) && answered(quotas);
  const state = tenantState({
    tenant, calls: total?.calls, costUSD: total?.cost_usd, keys: live.length, failingKeys: live.filter(failing).length,
    picks: picks.items.length, stalePicks: picks.items.filter((p) => stale.get(pickId(p)) === true).length, privacy,
  }, q);

  const keyColumnsNow = useMemo(() => keyColumns(mayKeys ? (k, act) => {
    const to = k.mode === 'exclusive' ? 'fallback' : 'exclusive';
    const vendorPath = path + '/' + encodeURIComponent(k.vendor);
    setAsk(act === 'mode' ? {
      title: `Set the key ${k.vendor} to ${to}?`, label: `Set to ${to}`, said: `Set the key ${k.vendor} to ${to}.`, done: keys.reload,
      text: "With fallback, this tenant's calls move to the operator's key when this key fails, and the operator pays for them. With exclusive, they fail instead.",
      send: (reason) => send('PATCH', vendorPath, { mode: to }, { reason }),
    } : {
      title: `Revoke the key ${k.vendor}?`, label: 'Revoke', danger: true, said: `Revoked the key ${k.vendor}.`, done: keys.reload,
      text: `Revoking deletes the key. Calls for this tenant on ${k.vendor} go back to the operator's key or are refused, as the operation's tenant_keys setting says. This cannot be undone.`,
      send: (reason) => send('DELETE', vendorPath, undefined, { reason }),
    });
  } : undefined), [mayKeys, path, keys.reload]);
  // A phone draws a key's row from its own columns, so nothing is left out by width for it.
  const phone = usePhone();
  const noSetup = useMedia(NO_SETUP) && !phone;
  const noLast = useMedia(NO_LAST) && !phone;
  const keysOut = [noSetup && 'claims', noSetup && 'created', noLast && 'ok', noLast && 'err'];
  const keyUnder = (k: TenantKeyItem) => {
    const words = [
      noLast && k.health?.last_ok_at && `Last OK ${ago(k.health.last_ok_at)}`, noLast && lastError(k) && `Last error: ${lastError(k)}`,
      noSetup && `Created ${createdOf(k)}`, noSetup && claimsOf(k).length > 0 && `Claims: ${claimsOf(k).join(', ')}`,
    ].filter(Boolean).join(' \u00b7 ');
    return words ? <p className="tn-under">{words}</p> : undefined;
  };
  const pickColumnsNow = useMemo(() => pickColumns(stale, mayDelete ? (p) => setAsk({
    title: 'Delete the pick?', label: 'Delete', danger: true, said: `Deleted the pick for ${scopeText(p)}.`, done: picks.reload,
    text: "Deleting the pick sends this tenant's calls to the operation's model, or to a narrower pick. This cannot be undone.",
    send: (reason) => api.send('DELETE', deletePickPath(p), undefined, { reason }),
  }) : undefined), [stale, mayDelete, picks.reload]);

  // A new quota action takes the last toast away as its drawer opens, as the list does.
  const open = (which: 'set' | 'remove') => {
    if (done) dismissApplied(done.result);
    setDone(undefined);
    setDrawer(which);
  };
  // A changed quota keeps its budget's name, so the budget is asked for again too: its window may be another now,
  // and the tile says when that one starts again.
  const reread = () => {
    quotas.reload();
    budget.reload();
  };
  const applied = (result: BulkResult, message: string) => {
    setDrawer(null);
    setDone({ result, message });
    reread();
  };
  const noSpend = payer.data && model.data && !payer.data.rows.length && !model.data.rows.length;

  return (
    <>
      <PageHeader
        // A tenant has no id beyond its name, which the title says: an id chip would say it a second time.
        icon="users" title={tenant} crumbs={CRUMBS}
        // The mark's words are on the page, so its icon is decoration and a screen reader hears the state once.
        status={settled && <StatusMark tone={state.tone} word={state.label} />}
        // How many keys, picks and overrides it has is each section's own count, so the header says none of them
        // again: its facts are what no section says, a privacy requirement and the quota's budget.
        facts={settled && answered(objects) && (privacy || q) && (
          <>
            {privacy && <Chip icon="lock" title={PRIVACY}>privacy</Chip>}
            {q && <EntityLink kind="budget" name={q.budget} variant="tag" />}
          </>
        )}
        // More comes before the page's one filled button, which says what it does to the tenant as it is: it
        // sets a quota, or changes the one that is set.
        actions={(
          <>
            <MoreMenu items={[
              { key: 'calls', label: 'Open its calls', icon: 'calls', run: () => navigate(calls) },
              ...(admin && q ? [{ key: 'unquota', label: 'Remove quota', icon: 'trash' as const, danger: true, run: () => open('remove') }] : []),
            ]} />
            {admin && <Button variant="primary" onClick={() => open('set')}>{q ? 'Change the quota' : 'Set quota'}</Button>}
          </>
        )}
      />
      <div className="scroll">
        <div className="content tn-page">
          <div className="tiles tn-tiles">
            <StatTile label={SPEND_WORD.all} value={total ? money(total.cost_usd) : NONE} loading={!answered(payer)} href={calls} />
            <StatTile label="Calls, 30 days" value={total ? count(total.calls) : NONE} loading={!answered(payer)} href={calls} />
            <StatTile label={SPEND_WORD.operator} value={total ? money(paidBy('operator')) : NONE} loading={!answered(payer)} />
            <StatTile label={SPEND_WORD.tenant} value={total ? money(paidBy('tenant')) : NONE} loading={!answered(payer)} />
            <QuotaTile q={q} read={quotas} when={resets} />
          </div>
          <div className="tn-secs">
            <Block title="Keys" n={keys.data ? live.length : undefined}>
              {dotted ? <p className="tn-note">This tenant's keys cannot be read: its name is a path segment.</p> : (
                <Guard label="Keys" loading={!keys.data} error={keys.error} stub="Tenant keys are not built yet." onRetry={keys.reload}>
                  {() => (live.length ? <DataTable brief twoLine label="Keys" rows={live} columns={keyColumnsNow.filter((c) => !keysOut.includes(c.key))} rowKey={(k) => k.id} subRows={keyUnder} /> : (
                    // The command is the kit's code block, with its copy button; the tenant is written as a shell takes it.
                    <div className="tn-nokeys">
                      <p className="tn-note">No live keys. Set one from a terminal, with the vendor's name in place of &lt;vendor&gt;:</p>
                      <Snippet label="Set a key" tabs={[{ value: 'set', label: 'Shell', lang: 'sh', code: SET_KEY }]} values={{ tenant }} />
                    </div>
                  ))}
                </Guard>
              )}
            </Block>
            <Block title="Stored picks" n={picksIn && !picks.error ? picks.items.length : undefined}>
              <Guard label="Stored picks" loading={!picksIn} error={picks.error} stub="Stored picks are not built yet." onRetry={picks.reload}>
                {() => (picks.items.length ? (
                  <>
                    {picks.more && <p className="tn-note">Showing the first 10,000 picks.</p>}
                    <DataTable brief twoLine label="Stored picks" rows={picks.items} columns={pickColumnsNow} rowKey={pickId} />
                  </>
                ) : (
                  <EmptyState className="sm" icon="model" title="No stored picks" link={PICK_DOCS}>
                    A model chosen for this tenant on an operation or a group shows here.
                  </EmptyState>
                ))}
              </Guard>
            </Block>
            <Block title="Overrides that apply" n={objects.data ? mine.length : undefined}>
              <Guard label="Overrides" loading={!objects.data} error={objects.error} stub="Overrides are not built yet." onRetry={objects.reload}>
                {() => (mine.length ? <DataTable brief label="Overrides that apply" rows={mine} columns={OVERRIDE_COLUMNS} rowKey={(o) => o.name} />
                  : (
                    <EmptyState className="sm" icon="layers" title="No overrides name this tenant"
                      action={mayOverride && <Button size="sm" href={href('operations')}>Open Operations</Button>}>
                      {mayOverride
                        ? "An override changes an operation's settings for this tenant, and is added on the operation's page."
                        : "An override changes an operation's settings for this tenant."}
                    </EmptyState>
                  ))}
              </Guard>
            </Block>
            <Section fold title="Spend, 30 days">
              {noSpend ? (
                <Card>
                  <EmptyState className="sm" icon="calls" title="No calls in the last 30 days">
                    This tenant's spend by payer and by model shows here once a call names it.
                  </EmptyState>
                </Card>
              ) : (
                <div className="tn-two">
                  <SpendTable title="By payer" read={payer} columns={PAYER_COLUMNS} />
                  <SpendTable title="By model" read={model} columns={MODEL_COLUMNS} />
                </div>
              )}
            </Section>
          </div>
        </div>
      </div>
      {ask && <Confirm key={ask.title} ask={ask} onClose={() => setAsk(null)} />}
      {drawer === 'set' && <QuotaDrawer tenants={[tenant]} quotas={quotas.data ?? []} onClose={() => setDrawer(null)} onApplied={applied} />}
      {drawer === 'remove' && q && <RemoveQuotaDrawer quotas={[q]} onClose={() => setDrawer(null)} onApplied={applied} />}
      {done && <SetApplied message={done.message} result={done.result} onClose={() => setDone(undefined)} onUndone={reread} />}
    </>
  );
}
