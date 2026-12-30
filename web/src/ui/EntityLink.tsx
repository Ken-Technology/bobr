// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// EntityLink is how a screen names a thing that has a page of its own: an operation, a model, a prompt,
// a budget, a tenant, a run and the rest. The name links to that page, in the color of the text around
// it, or, as a tag beside a row or a step, as one outlined chip with the kind's icon. For the kinds people
// often need a fact or two about (an operation's group and model, a tenant's spend), a hover or a keyboard
// focus opens a small card with those facts, the last 24 hours of calls and spend, and a link to those calls;
// a screen that knows more passes its own card. The card is HoverCard's (ui/HoverCard.tsx):
// the down arrow moves focus into it, and Escape or tabbing out of it brings focus back to the name. callsHref is
// the call list for a set of filters, the link a number takes to the calls behind it.
//
// The kinds, and what name is for each:
//   operation, group, model, vendor, tenant, prompt   a registry name; these have a built-in card
//   budget, experiment, dataset, judge, label (a rubric), suite, family, alert   the object's name
//   run, trace, batch   the id
//   catalog     a catalog identity, "fake/large-1"
//   agent       a key's id or its name (the text is the children); key is the same page by the key's name
//   caller      a caller that has no key, a person or bobr's own work (its eval runs, its catalog): its calls
//   channel     a notification channel's name: its sheet over the list
//   user, session   the ids the traces carry
//   dashboard   a dashboard's stored name, written as its words ("cost-by-operation" is "Cost by operation")
import { type AnchorHTMLAttributes, Fragment, type ReactElement, type ReactNode } from 'react';
import type { components } from '../api/schema';
import type { ApiObject, APIKey, CallList, ChangeList, ModelSpec, ObjectKind, Quota, QuotaList, SpendReport } from '../api/types';
import { ago, count, money, oneCost, utcStamp } from '../lib/format';
import { useObjects, useSharedGet } from '../lib/objects';
import { callerTerm, formerNames } from '../screens/agents/agent';
import { errorWords } from '../screens/calls/calls';
import { included, listPrices, priceText, span, unitRates } from '../screens/registry/price';
import { dayStart, RANGE } from '../screens/registry/opsUse';
import { effectiveRoute } from '../screens/registry/registry';
import { href } from '../shell/route';
import { Chip, CostChip, DurationChip } from './Chip';
import { HoverCard, type HoverCardRow, useHoverCard } from './HoverCard';
import { Icon, type IconName } from './Icon';
import { Meter } from './Meter';
import { statusOf } from './status';
import { StatusMark } from './StatusIcon';
import { viewWords } from './ViewPicker';
import '../styles/chip.css';
import '../styles/entity.css';

export type EntityKind =
  | 'operation' | 'group' | 'model' | 'vendor' | 'tenant' | 'prompt' | 'budget' | 'experiment' | 'dataset'
  | 'run' | 'judge' | 'label' | 'trace' | 'batch' | 'alert'
  | 'agent' | 'user' | 'session' | 'suite' | 'family' | 'catalog'
  | 'key' | 'caller' | 'channel' | 'dashboard';

const NOUN: Record<EntityKind, string> = {
  operation: 'Operation', group: 'Group', model: 'Model', vendor: 'Vendor', tenant: 'Tenant', prompt: 'Prompt',
  budget: 'Budget', experiment: 'Experiment', dataset: 'Dataset', run: 'Eval run', judge: 'Judge', label: 'Rubric',
  trace: 'Trace', batch: 'Batch job', alert: 'Alert',
  agent: 'Agent', user: 'User', session: 'Session', suite: 'Suite', family: 'Family', catalog: 'Catalog model',
  key: 'API key', caller: 'Caller', channel: 'Channel', dashboard: 'Dashboard',
};

// ENTITY_KINDS is every kind, in the order above: for what draws them all (the kit page's row of tags).
export const ENTITY_KINDS = Object.keys(NOUN) as EntityKind[];

// quoted writes a value as one term of the Calls search: in double quotes when it holds what the grammar
// reads (a space, a comma, a quote, a star, a comparison, a backslash), as the Calls page quotes one.
const quoted = (v: string) => (v === '' || /[\s,"*<>\\]/.test(v) ? `"${v.replace(/["\\]/g, '\\$&')}"` : v);

// entityHref is the page of a thing. A group has no page of its own: it opens the operations list
// filtered to it. A vendor opens its page. An agent's name here is its key id, which is its address; the
// words a person reads are the link's children: <EntityLink kind="agent" name={key.id}>{key.name}</EntityLink>.
// A user and a session are the ones the traces carry. A suite has no page either: it opens its eval runs. A
// catalog model's name is its identity, a path ("fake/large-1"), each part a part of the address.
// A key's page is addressed by the key's name. A caller with no key has no page: it opens its calls, through
// the Calls search, which filters on caller, over all time: the record that names it (a job of last week) may be
// older than the list's own last 24 hours. A channel has none either: it opens its sheet over the channel
// list (for a reader who may not edit, the list). The first dashboard, "overview", is the section's own address.
export function entityHref(kind: EntityKind, name: string): string {
  switch (kind) {
    case 'operation': return href('operations', name);
    case 'group': return `${href('operations')}?group=${encodeURIComponent(name)}`;
    case 'model': return href('models', name);
    case 'vendor': return href('vendors', name);
    case 'tenant': return href('tenants', name);
    case 'prompt': return href('prompts', name);
    case 'budget': return href('budget', name);
    case 'experiment': return href('experiments', name);
    case 'dataset': return href('datasets', name);
    case 'run': return href('evals', 'runs', name);
    case 'judge': return href('judges', name);
    case 'label': return href('labels', name);
    case 'trace': return href('traces', 't', name);
    case 'batch': return href('batch', name);
    case 'alert': return href('alerts', name);
    case 'agent': return href('agents', name);
    case 'user': return href('traces', 'users', name);
    case 'session': return href('traces', 'sessions', name);
    case 'suite': return `${href('evals')}?suite=${encodeURIComponent(name)}`;
    case 'family': return href('families', name);
    case 'catalog': return href('catalog', ...name.split('/'));
    case 'key': return href('agents', name);
    case 'caller': return `${href('calls')}?${new URLSearchParams({ q: `caller:${quoted(name)}`, range: 'all' }).toString()}`;
    case 'channel': return `${href('channels')}?edit=${encodeURIComponent(name)}`;
    case 'dashboard': return name === 'overview' ? href('dashboards') : href('dashboards', name);
  }
}

// CallFilters are the call list's filters a link can carry; since and until are days ("2026-12-01") or
// moments. Empty values are left out.
export type CallFilters = Partial<Record<'operation' | 'group' | 'model' | 'vendor' | 'tenant' | 'status' | 'outcome' | 'payer' | 'job_id' | 'since' | 'until', string>>;

// callsHref is the call list with filters: callsHref({ operation: 'support.reply', since: '2026-12-01' }) is
// "#/calls?operation=support.reply&since=2026-12-01".
export function callsHref(filters: CallFilters = {}): string {
  const q = Object.entries(filters).filter(([, v]) => v).map(([k, v]) => `${k}=${encodeURIComponent(v!)}`).join('&');
  return href('calls') + (q ? `?${q}` : '');
}

// The kinds the call list can filter by, and the spend report can sum by.
const CALLS_BY: Partial<Record<EntityKind, keyof CallFilters>> = { operation: 'operation', group: 'group', model: 'model', vendor: 'vendor', tenant: 'tenant' };
// The kinds with a preview: those with facts a list often needs, or with calls to count.
const PREVIEW: EntityKind[] = ['operation', 'group', 'model', 'vendor', 'tenant', 'prompt', 'agent', 'trace', 'budget', 'user', 'session'];

// KIND_ICON is the icon of each kind: in a tag, and in the tile of its card.
const KIND_ICON: Record<EntityKind, IconName> = {
  operation: 'ops', group: 'layers', model: 'model', vendor: 'vendor', tenant: 'users', prompt: 'prompt', budget: 'budget',
  experiment: 'experiment', dataset: 'table', run: 'eval', judge: 'scale', label: 'label', trace: 'trace', batch: 'stack', alert: 'bell',
  agent: 'bot', user: 'user', session: 'timeline', suite: 'suite', family: 'graph', catalog: 'book',
  key: 'key', caller: 'terminal', channel: 'send', dashboard: 'chart',
};

// cardWindow is the range every card counts, in words, with its start for the spend report, the call list and
// the link to the calls behind a number: the last 24 hours, the range the lists and pages of the registry count,
// from the same hour (screens/registry/opsUse.ts). The start is the top of an hour, so every card of a page
// shares one request per kind.
function cardWindow(): { words: string; since: string } {
  return { words: `last ${RANGE}`, since: dayStart(Date.now()) };
}

type Fact = [label: string, value: ReactNode];
const specOf = <T,>(o: ApiObject | undefined) => (o?.spec ?? {}) as unknown as T;
const byName = (list: ApiObject[] | undefined, name: string) => list?.find((o) => o.name === name);
// word is a type in sentence case, as the lists write it: "chat" is "Chat".
const word = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// modelPrice is a model's price in a sentence, as the ledger bills its calls (screens/registry/price.ts, which the
// Models list reads too): "$3.00 in and $15.00 out per 1M tokens", each a range when its route vendors bill their
// own prices. A price that is not just the two token rates (a unit price, one a plan includes, none) is said in
// the list's own words: "$0.006 per second", "Included", "No price".
function modelPrice(m: ModelSpec): string {
  const { prices } = listPrices(m);
  const rated = prices.filter((p) => !included(p));
  const input = span(rated, (p) => [p.input]);
  const output = span(rated, (p) => [p.output]);
  const plain = input && output && rated.length === prices.length && !span(rated, unitRates);
  return plain ? `${input} in and ${output} out per 1M tokens` : priceText(prices);
}

// modelNote is the sentence of a model's card: the vendors that serve it, every tier's of the route a live call
// runs on, each its link, then its price. All of it is in the model's registry object, which the card reads anyway.
function modelNote(m: ModelSpec): ReactNode {
  const vendors = [...new Set(effectiveRoute(m).tiers.flatMap((t) => (t.vendors ?? []).map((v) => v.vendor)).filter(Boolean))];
  return (
    <>
      {vendors.length > 0 && (
        <>
          Served by{' '}
          {vendors.map((v, i) => (
            <Fragment key={v}>
              {i > 0 && (i === vendors.length - 1 ? ' and ' : ', ')}
              <EntityLink kind="vendor" name={v} preview={false} />
            </Fragment>
          ))}
          {'. '}
        </>
      )}
      {modelPrice(m)}.
    </>
  );
}

// useFacts are the preview's rows for a registry object: what a list beside it most often leaves out, and for a
// model also the card's sentence (note).
function useFacts(kind: EntityKind, name: string): { facts: Fact[]; note?: ReactNode; missing: boolean; loading: boolean } {
  const objKind: ObjectKind | undefined = kind === 'operation' || kind === 'group' || kind === 'model' || kind === 'vendor' || kind === 'prompt' ? kind : undefined;
  const list = useObjects(objKind ?? 'operation');
  const groups = useObjects('group');
  const ops = useObjects('operation');
  if (!objKind) return { facts: [], missing: false, loading: false };
  const o = byName(list.data, name);
  const facts: Fact[] = [];
  if (kind === 'operation' && o) {
    const s = specOf<{ group?: string; type?: string; settings?: { model?: string } }>(o);
    if (s.group) facts.push(['Group', <EntityLink kind="group" name={s.group} preview={false} />]);
    if (s.type) facts.push(['Type', word(s.type)]);
    const own = s.settings?.model;
    const fromGroup = s.group ? specOf<{ settings?: { model?: string } }>(byName(groups.data, s.group)).settings?.model : undefined;
    const m = own ?? fromGroup;
    if (m) facts.push(['Model', <><EntityLink kind="model" name={m} preview={false} />{!own && <span className="faint"> from group</span>}</>]);
  } else if (kind === 'group' && o) {
    const m = specOf<{ settings?: { model?: string } }>(o).settings?.model;
    if (m) facts.push(['Model', <EntityLink kind="model" name={m} preview={false} />]);
    const n = (ops.data ?? []).filter((x) => specOf<{ group?: string }>(x).group === name).length;
    facts.push(['Operations', count(n)]);
  } else if (kind === 'model' && o) {
    const s = specOf<ModelSpec>(o);
    if (s.types?.length) facts.push([s.types.length > 1 ? 'Types' : 'Type', s.types.map(word).join(', ')]);
    // The vendors are in the card's sentence, with the price; how many tiers stand behind the first is a fact.
    const tiers = effectiveRoute(s).tiers.length;
    if (tiers > 1) facts.push(['Fallback tiers', count(tiers - 1)]);
    return { facts, note: modelNote(s), missing: false, loading: false };
  } else if (kind === 'vendor' && o) {
    const a = specOf<{ adapter?: string }>(o).adapter;
    if (a) facts.push(['Adapter', a]);
  } else if (kind === 'prompt' && o) {
    const t = specOf<{ type?: string }>(o).type;
    if (t) facts.push(['Type', word(t)]);
  }
  return { facts, missing: !o && list.data !== undefined, loading: list.data === undefined && list.error === undefined };
}

// The kinds the spend report filters by name, with the filter's name: for these it answers for one name.
const SPEND_FILTER: Partial<Record<EntityKind, 'operation' | 'group' | 'tenant'>> = { operation: 'operation', group: 'group', tenant: 'tenant' };
// The most names the spend report keeps a row each for; the rest it sums into its others row.
const SPEND_ROWS = 1000;

// used writes calls and their cost as the value of the card's usage row ("Last 24 hours").
function used(calls: number, cost: number): ReactNode {
  return calls ? `${count(calls)} ${calls === 1 ? 'call' : 'calls'} · ${money(cost)}` : <span className="faint">No calls</span>;
}

// OneUsage is the calls and spend of one name since a time, asked for by that name: the report's total is that
// name's alone.
function OneUsage({ kind, filter, name, since }: { kind: EntityKind; filter: 'operation' | 'group' | 'tenant'; name: string; since: string }) {
  const spend = useSharedGet<SpendReport>('/admin/v1/spend', { by: kind, [filter]: name, since });
  if (spend.error !== undefined) return <span className="faint">Could not be read</span>;
  if (spend.data === undefined) return <span className="faint">Loading</span>;
  return used(spend.data.total.calls, spend.data.total.cost_usd);
}

// useUsage is the value of the card's usage row: the calls and spend, over the cards' window, of a kind the spend
// report sums by. Every card of a kind shares one report, which holds a row for each of the 1000 names
// that cost the most and one others row for the rest. So a name with no row of its own has no calls only
// when there is no others row. Under an others row it may have calls: it is asked for by name where the
// report filters by its kind, and where it does not (a model, a vendor) the answer is null and the card
// leaves the row out, rather than say "No calls" of a name that has some.
function useUsage(kind: EntityKind | 'caller', name: string): ReactNode | null {
  const { since } = cardWindow();
  const spend = useSharedGet<SpendReport>('/admin/v1/spend', { by: kind, since, limit: SPEND_ROWS });
  if (spend.error !== undefined) return <span className="faint">Could not be read</span>;
  if (spend.data === undefined) return <span className="faint">Loading</span>;
  const row = spend.data.rows.filter((r) => r.key === name && !r.others);
  if (row.length === 0 && spend.data.rows.some((r) => r.others)) {
    const filter = kind === 'caller' ? undefined : SPEND_FILTER[kind];
    return filter && kind !== 'caller' ? <OneUsage kind={kind} filter={filter} name={name} since={since} /> : null;
  }
  return used(row.reduce((n, r) => n + r.calls, 0), row.reduce((n, r) => n + r.cost_usd, 0));
}

// MONO are the kinds whose name is an id: a catalog identity, and the ids of a run, a trace and a batch. A model's
// name is a name, in the text face as an operation's and a vendor's are.
const MONO: EntityKind[] = ['run', 'trace', 'batch', 'catalog'];

// Preview draws the card of a kind that has one: its facts from the registry, then usage, the value of its usage
// row ("Last 24 hours"), when there is one.
function Preview({ kind, name, usage }: { kind: EntityKind; name: string; usage?: ReactNode }) {
  const { facts, note, missing } = useFacts(kind, name);
  const by = CALLS_BY[kind];
  const { words, since } = cardWindow();
  const rows: HoverCardRow[] = usage !== undefined && usage !== null ? [...facts, [word(words), usage]] : facts;
  return (
    <HoverCard
      title={name} mono={MONO.includes(kind)} icon={KIND_ICON[kind]} rows={rows}
      note={missing ? 'Not in the registry. Calls can still name it.' : note}
      links={[
        { label: kind === 'group' ? 'Its operations' : `Open ${NOUN[kind].toLowerCase()}`, href: entityHref(kind, name) },
        ...(by ? [{ label: `Calls, ${words}`, href: callsHref({ [by]: name, since }) }] : []),
      ]}
    />
  );
}

// PreviewWithUsage is the card of a kind the spend report sums by: its facts and its usage.
function PreviewWithUsage({ kind, name }: { kind: EntityKind; name: string }) {
  const usage = useUsage(kind, name);
  return <Preview kind={kind} name={name} usage={usage} />;
}

// The cards below are of the kinds that are no registry object: each reads the one answer that says where the
// record stands, when the card opens and not before, and every card of a page that asks the same shares the
// request (useSharedGet). Until it is read the card says so, and a read that failed says that: the ways on are
// there either way.
const unread = (data: unknown, error: unknown): ReactNode => (error !== undefined ? 'Could not be read.' : data === undefined ? 'Loading' : undefined);
const when = (t: string) => `${utcStamp(t)} UTC`;
const enc = encodeURIComponent;

type S = components['schemas'];

// quotaTone is the color of a quota's bar: amber from its alert on and past its limit, and red only when a
// quota past its limit blocks the calls. One that only alerts, or moved the calls to a cheaper model, stops nothing.
const quotaTone = (q: Quota): 'fail' | 'warn' | undefined => (q.share >= 1 && q.at_limit === 'block' ? 'fail' : q.share >= Math.min(1, q.alert_at) ? 'warn' : undefined);
// What a quota past its limit does to its holder's calls now.
const overWords = (q: Quota): string => (q.at_limit === 'block' ? 'calls blocked' : q.at_limit === 'alert' ? 'not blocking' : `switched to ${q.switch_to ?? 'a cheaper model'}`);

// QuotaFact is the value of an agent's quota row, whose label says the quota's window ("Monthly quota"): what it
// has spent of its limit, on one line, under it the kit's bar, and past the limit a line that says what that does
// to its calls.
function QuotaFact({ q, of }: { q: Quota; of: string }) {
  return (
    <>
      {money(q.spent_usd)} of {money(q.limit_usd)}
      <Meter size="sm" value={q.share} tone={quotaTone(q)} label={`${of} quota used`} />
      {q.share >= 1 && <span className="hc-sub">Over, {overWords(q)}</span>}
    </>
  );
}

// How many of a caller's newest failed attempts the card asks for: it shows the first. More than one, so the read
// is a list's and not the one-row poll a first call is waited for with.
const FAILED_ROWS = 5;
// The most change rows one read of a key's changes answers: the server's largest page.
const CHANGE_ROWS = 500;

// LastFailure is the value of an agent's "Last failed attempt" row in the kit's agent card, the one the Agents list
// opens too: the caller's newest attempt of the last 24 hours, the window every card counts, that did not answer,
// as what went wrong and on which vendor, a link to its call, and when, which goes to a line of its own whole when
// the two do not fit one and says its moment on hover. The call list holds a row an attempt, so the row found may
// be one of a call that failed over to the next vendor and was answered: the words say an attempt, never a failed
// call, and the link opens the call, where every attempt of it is listed. An attempt the gateway refused did not
// answer either, and shows. former are the names a renamed key had: a call keeps the name its key had when it was
// made, so the attempt is looked for under each. It is asked for with a start, so the server stops at the day and
// never walks the whole ledger for a caller with no failed attempt. now is the moment the time is counted from, for
// a list that draws every time from one.
export function LastFailure({ caller, former = [], now }: { caller: string; former?: string[]; now?: Date }) {
  const list = useSharedGet<CallList>('/admin/v1/calls', { q: `${callerTerm(caller, former)} -status:ok`, since: cardWindow().since, limit: FAILED_ROWS });
  if (list.error !== undefined) return <span className="faint">Could not be read</span>;
  if (list.data === undefined) return <span className="faint">Loading</span>;
  const c = list.data.calls[0];
  const id = c?.call_id ?? c?.id;
  if (!c?.started_at || !id) return <span className="faint">None in {RANGE}</span>;
  const what = c.error_kind ? errorWords(c.error_kind) : c.status === 'refused' ? 'Refused' : 'Failed';
  return (
    <span className="hc-pair">
      <a className="ent" href={href('calls', id)}>{what}{c.vendor ? ` on ${c.vendor}` : ''}</a>{' '}
      <span><time dateTime={c.started_at} title={when(c.started_at)}>{ago(c.started_at, now)}</time></span>
    </span>
  );
}

// Former reads the change rows of the key called caller for the names it had before a rename (formerNames), once
// for the whole card: its failed attempt and its calls are looked for under each. Until the rows answer it gives
// undefined; a reader the changes refuse gets none, so the card goes by the name the key has now.
function Former({ caller, children }: { caller: string; children(former: string[] | undefined): ReactElement }) {
  const changes = useSharedGet<ChangeList>('/admin/v1/changes', { kind: 'key', name: caller, limit: CHANGE_ROWS });
  return children(changes.data === undefined && changes.error === undefined ? undefined : formerNames(changes.data?.changes ?? [], caller));
}

// AgentCard is an agent's card, by its key's id or name: what a list's row does not say of it. Its quota, where it
// has one, as what it spent of its limit with the bar, from the project's quotas; and its last failed attempt with
// its time, from the call list asked for that caller's newest attempts that did not answer, under the names the
// key's change rows say it had. Its link to its calls names those too, so the list it opens holds that attempt.
// Its client, its role, when it was last used and its week are on its row in every list that has them, and on its
// page: the card does not repeat them. The key list, an admin's, says which key an id is and whether the key is
// revoked: for anyone else the card is by the name it was given. It is the card of EntityLink kind "agent"; a
// screen that draws the card itself (the kit page, in place) draws this one.
export function AgentCard({ name }: { name: string }) {
  const keys = useSharedGet<APIKey[]>('/admin/v1/keys');
  const quotas = useSharedGet<QuotaList>('/admin/v1/quotas');
  const k = keys.data?.find((x) => x.id === name) ?? keys.data?.find((x) => x.name === name && !x.revoked_at) ?? keys.data?.find((x) => x.name === name);
  const caller = k?.name ?? name;
  // The calls name their caller by the key's name: the key's change rows and the failed attempt are asked for once
  // the key list has answered, so never by an id the link carries.
  const named = keys.data !== undefined || keys.error !== undefined;
  const q = quotas.data?.quotas.find((x) => x.caller === caller);
  const day = cardWindow();
  // former are the names the key had, undefined until they are read: the attempt is asked for once, under all of them.
  const card = (former?: string[]) => {
    const rows: HoverCardRow[] = [];
    if (q) rows.push([q.window === 'day' ? 'Daily quota' : 'Monthly quota', <QuotaFact q={q} of={caller} />]);
    rows.push(['Last failed attempt', former ? <LastFailure caller={caller} former={former} /> : <span className="faint">Loading</span>]);
    return (
      <HoverCard title={caller} icon="bot" rows={rows} label={`Agent ${caller}`}
        aside={k?.revoked_at ? <StatusMark value="revoked" word /> : undefined}
        note={k?.revoked_at ? `Revoked ${ago(k.revoked_at)}.` : undefined}
        links={[
          { label: 'Open agent', href: entityHref('agent', name) },
          { label: `Calls, ${day.words}`, href: `${href('calls')}?${new URLSearchParams({ q: callerTerm(caller, former), since: day.since }).toString()}` },
        ]} />
    );
  };
  return named ? <Former caller={caller}>{card}</Former> : card();
}

// TraceCard is a trace's card, by its id: its name, how it ended, how long it took, what it cost and its steps,
// from the trace list asked for that one trace, which is its summary without its steps.
function TraceCard({ id }: { id: string }) {
  const list = useSharedGet<{ traces: S['TraceSummary'][] }>('/admin/v1/traces', { q: `trace_id:${id}`, limit: 1 });
  const t = list.data?.traces.find((x) => x.trace_id === id);
  // A trace that went on after a failed step recovered, as its row in the trace list says.
  const status = t && (t.status === 'error' && t.root_status === 'ok' ? 'recovered' : t.status);
  const rows: HoverCardRow[] = t ? [
    ...(t.name ? [['Trace id', <span className="mono">{t.trace_id}</span>] as HoverCardRow] : []),
    ...(t.failed_steps?.length ? [[t.failed_steps.length === 1 ? 'Failed step' : 'Failed steps', t.failed_steps.join(', ')] as HoverCardRow] : []),
    ['Started', when(t.started_at)],
  ] : [];
  return (
    <HoverCard title={t?.name || id} mono={!t?.name} icon="trace" label={`Trace ${t?.name || id}`} rows={rows}
      aside={status && <StatusMark value={status} word />}
      chips={t && <><DurationChip ms={t.duration_ms} /><CostChip usd={t.cost_usd} /><Chip size="sm">{count(t.spans)} {t.spans === 1 ? 'step' : 'steps'}</Chip></>}
      note={unread(list.data, list.error) ?? (t ? undefined : 'No trace has this id.')}
      links={[{ label: 'Open trace', href: entityHref('trace', id) }]} />
  );
}

// BudgetCard is a budget's card: where it stands in its window, from the list of budgets every card shares.
function BudgetCard({ name }: { name: string }) {
  const list = useSharedGet<S['BudgetList']>('/admin/v1/budgets');
  const b = list.data?.budgets.find((x) => x.name === name);
  const m = b?.spec.metric;
  const amount = (n: number) => (m === 'tokens' ? `${count(n)} tokens` : m === 'calls' ? `${count(n)} ${n === 1 ? 'call' : 'calls'}` : money(n));
  const rows: HoverCardRow[] = b ? [
    ['Spent', amount(b.spent)], ['Limit', amount(b.limit)],
    ...(b.resets_at ? [['Resets', when(b.resets_at)] as HoverCardRow] : []),
  ] : [];
  return (
    <HoverCard title={name} icon="budget" label={`Budget ${name}`} rows={rows}
      aside={b && <StatusMark value={b.state} of="budget" word />}
      note={unread(list.data, list.error) ?? (b ? undefined : 'No budget has this name.')}
      links={[{ label: 'Open budget', href: entityHref('budget', name) }]} />
  );
}

// UserCard and SessionCard are the cards of the two records the traces carry: the record's totals over all time.
// A session's mark is red when a trace of it failed. A user's cost is a total, in cents; a session is one record,
// and its cost is written as its row and its page write it (oneCost).
function UserCard({ id }: { id: string }) {
  const { data, error } = useSharedGet<S['UserDetail']>(`/admin/v1/users/${enc(id)}`);
  const u = data?.user;
  const rows: HoverCardRow[] = u ? [
    ['Traces', count(u.traces)], ['Sessions', count(u.sessions)], ['Cost', money(u.cost_usd)], ['Errors', count(u.errors)], ['Last seen', when(u.last_at)],
  ] : [];
  return (
    <HoverCard title={id} mono icon="user" label={`User ${id}`} note={unread(data, error)} rows={rows}
      links={[{ label: 'Open user', href: entityHref('user', id) }, { label: 'Their traces', href: `${href('traces')}?${new URLSearchParams({ q: `user:${quoted(id)}`, ...(u ? { since: u.first_at } : {}) }).toString()}` }]} />
  );
}

function SessionCard({ id }: { id: string }) {
  const { data, error } = useSharedGet<S['SessionDetail']>(`/admin/v1/sessions/${enc(id)}`);
  const s = data?.session;
  const rows: HoverCardRow[] = s ? [
    ['Traces', count(s.traces)], ['Calls', count(s.calls)], ['Cost', oneCost(s.cost_usd)], ['Errors', count(s.errors)],
    ...(s.user_id ? [['User', <span className="mono">{s.user_id}</span>] as HoverCardRow] : []), ['Last', when(s.last_at)],
  ] : [];
  return (
    <HoverCard title={id} mono icon="timeline" label={`Session ${id}`} note={unread(data, error)} rows={rows}
      aside={s && <StatusMark tone={s.errors > 0 ? 'fail' : 'ok'} word={s.errors > 0 ? `${count(s.errors)} ${s.errors === 1 ? 'error' : 'errors'}` : statusOf('ok').word} />}
      links={[{ label: 'Open session', href: entityHref('session', id) }, { label: 'Its traces', href: `${href('traces')}?${new URLSearchParams({ q: `session:${quoted(id)}`, ...(s ? { since: s.first_at } : {}) }).toString()}` }]} />
  );
}

// PreviewBody is the card of a kind that has one. Only a kind with calls to count reads the spend report.
function PreviewBody({ kind, name }: { kind: EntityKind; name: string }) {
  if (kind === 'agent') return <AgentCard name={name} />;
  if (kind === 'trace') return <TraceCard id={name} />;
  if (kind === 'budget') return <BudgetCard name={name} />;
  if (kind === 'user') return <UserCard id={name} />;
  if (kind === 'session') return <SessionCard id={name} />;
  return CALLS_BY[kind] ? <PreviewWithUsage kind={kind} name={name} /> : <Preview kind={kind} name={name} />;
}

type LinkProps = Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href'>;

// versionWords is a prompt's version as its link writes it: "v3", and "draft" for version 0.
const versionWords = (v: number) => (v > 0 ? `v${count(v)}` : 'draft');

// EntityLink names kind's name and links to its page. children replace the name as the text (the name
// stays the card's title); with none, a dashboard is written as its words and anything else as its name.
// mono sets the name in the code font; by default only an id is (a run, a trace, a batch, a catalog identity),
// and the name of anything else is in the text face, a model's too.
// variant "text" (default) is a link in the color of its text; "tag" is the record's tag beside a row or a
// step: one outlined chip, the kind's icon and the name, the whole chip the link. It is the one chip for a
// linked record: a screen draws no chip of its own for one, and a Chip that tags a record this has no kind for
// (a channel with its type's icon, "+1" more of them) passes outline with its address (ui/Chip.tsx), so the tag
// of a record has one look. The kit page shows every kind as a tag.
// version is a prompt's version, written after the name in the code font and grey: "support/reply-system v3",
// one link, to that version of the prompt; version 0 is "draft", and opens the prompt.
// icon replaces the kind's icon in a tag, for a record whose own type says more than its kind: a channel's tag
// shows a Slack channel's hash or a webhook's globe. The card's tile keeps the kind's icon, and a name in a line
// of text has no icon.
// href replaces the address the name opens, for a list whose rows open beside it: Home's trace name opens the
// trace in the peek. The card's "Open" link still goes to the record's own page.
// preview (default: the kinds that have one) opens the card on hover and on keyboard focus; Escape or
// leaving closes it, and it never opens on a touch screen. An operation, a group, a model, a vendor, a tenant
// and a prompt have a card from the registry, and an agent, a trace, a budget, a user and a session one from
// the answer that says where the record stands, read when the card opens. card is a screen's own card for this
// record: a <HoverCard title icon rows links /> with no children, or any node; it replaces the built-in one
// (a list that already holds the facts draws them and asks the server nothing) and gives a kind without one
// (an alert, a key, a caller, a channel, a suite, a family, a catalog model, a dashboard) a card. With the card
// open, the down arrow moves focus to its first link, and Escape, Tab past its last link or Shift+Tab before its
// first brings focus back to the name and closes it. A link drawn inside an open card (another link's, or a
// HoverCard's) is a plain link whatever preview and card say: the hook turns itself off there.
// A caller with no key says where its link goes in its tooltip, "Calls by ana@example.com": it has no page.
export function EntityLink({ kind, name, children, mono = MONO.includes(kind), preview, variant = 'text', card, version, href: to, icon, className, ...rest }: {
  kind: EntityKind; name: string; children?: ReactNode; mono?: boolean; preview?: boolean; variant?: 'text' | 'tag'; card?: ReactNode;
  version?: number; href?: string; icon?: IconName;
} & LinkProps) {
  const own = card !== undefined && card !== null && card !== false;
  const has = (preview ?? true) && (own || PREVIEW.includes(kind));
  const hover = useHoverCard<HTMLAnchorElement>({
    on: has, label: `${NOUN[kind]} ${name}`, card: own ? card : <PreviewBody kind={kind} name={name} />, own: rest,
  });
  const tag = variant === 'tag';
  const text = children ?? (kind === 'dashboard' ? viewWords(name) : name);
  const cls = tag ? ['chip', 'ol', className] : ['ent', mono && 'mono', className];
  const page = version !== undefined && version > 0 && kind === 'prompt' ? `${entityHref(kind, name)}?version=${version}` : entityHref(kind, name);
  return (
    <>
      <a title={kind === 'caller' ? `Calls by ${name}` : undefined} {...rest} {...hover.events} ref={hover.ref} href={to ?? page}
        className={cls.filter(Boolean).join(' ')}
        aria-describedby={hover.open ? hover.id : rest['aria-describedby']}>
        {tag && <Icon name={icon ?? KIND_ICON[kind]} size={12} />}
        {tag && mono ? <span className="mono">{text}</span> : text}
        {version !== undefined && <>{' '}<span className="mono ent-ver">{versionWords(version)}</span></>}
      </a>
      {hover.portal}
    </>
  );
}
