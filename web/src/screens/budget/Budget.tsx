// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budget detail, #/budget/<name>: what the budget counts, its limit and window, the burn chart,
// its buckets, its alerts, the explain against the ledger, the bounds of a hard budget and the
// spend that bypassed it. ?bucket=<bucket> shows one bucket in the summary and the chart, and ?edit opens the
// budget's editor for an admin, so a reload keeps the sheet and Back closes it; ?edit=notify opens it on the field
// that names its channels. Each part loads on its own, so one
// that fails leaves the others. The parts are the kit's: the chart is a LineChart in a ChartCard, as a dashboard
// draws one (a title that names what is counted, a subtitle, expand, the legend under the plot), the buckets a
// brief DataTable, the query behind the explain a folded Section. A name the budget counts is a link wherever the
// page writes it outside a row that is a link itself.
import { Fragment, type KeyboardEvent, type ReactNode, useEffect, useMemo, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { count, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { closeSheet, href, navigate, parseHash, replaceHash } from '../../shell/route';
import { can, useSession } from '../../session/session';
import { ChartCard } from '../../ui/ChartCard';
import { Chip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { termOf } from '../../ui/filter';
import { Section } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader } from '../../ui/kit';
import { MeterKey } from '../../ui/Meter';
import { SearchField } from '../../ui/SearchField';
import { toast } from '../../ui/Toast';
import { KeyValues } from '../../ui/ValueRows';
import { amount, badge, barTone, blocks, type BudgetLevel, type BudgetSpec, type BudgetStatus, dateTime, dayIn, scopeParts, ticks, usedText, usedWord } from '../budgets/budgets';
import { BudgetEditor } from '../budgets/BudgetForm';
import { BudgetBar, BudgetMark, named, ScopeName, TYPE_WORD } from '../budgets/Budgets';
import { adhocHref } from '../dashboards/adhoc';
import { DEFAULT_RANGE } from '../dashboards/address';
import { isNotBuilt } from '../registry/registry';
import {
  alertWords, amountOf, bucketMatches, bucketParts, type BudgetAlertList, type BudgetBucket, type BudgetExplain, type BudgetPreview, burnPoints, chartLabel, delivery,
  focusOn, forecastLine, isZero, limitText, lookupBucket, NO_CHANNEL, resetsText, sentence, sortBuckets, windowEnd, windowText,
} from './budget';
import { BurnChart } from './BurnChart';

const message = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.');
const missing = (e: unknown) => e instanceof ApiError && e.status === 404 && e.code === 'not_found' && !isNotBuilt(e);

// PageName is one name the budget counts or splits by, as its link on this page: the list's own (ScopeName), and a
// caller as the kit's caller link, which opens its calls over all time (range=all) as wherever else a caller with
// calls of its own is named. The list's goes to the month's calls, beside a month's amounts.
function PageName({ field, name }: { field?: string; name: string }) {
  return field === 'caller' ? <EntityLink kind="caller" name={name} /> : <ScopeName field={field} name={name} />;
}

// BucketName is a bucket in words: tenant t-new, or "no tenant" for an empty value (bucketText); the name as the API
// writes it, tenant=t-new, is on hover. The kind is quieter than the name, as in a scope of the list. With link, a
// value that has a page or calls of its own (a tenant, an operation, a caller) is the link to them, as the Budgets
// list draws a scope's names; a row that is a link itself (the buckets table) draws it without.
function BucketName({ bucket, link }: { bucket: string; link?: boolean }) {
  return (
    <span title={bucket}>
      {bucketParts(bucket).map(([d, v], i) => (
        <Fragment key={i}>
          {i > 0 && ', '}
          {!d ? v : v ? <><span className="bud-k">{d}</span> {link && named(d) ? <PageName field={d} name={v} /> : v}</> : `no ${d}`}
        </Fragment>
      ))}
    </span>
  );
}

const upperFirst = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// Linked is a sentence about the budget with each name it counts drawn as that name's link (an operation, a
// group, a model, a vendor, a tenant to its page, a caller to its calls). The words stay the sentence's own: the
// explain answer writes it, each kind followed by its names ("vendor fake-a or fake-b", "made by ci-bot"), so names
// are found only there and a group named calls links no other "calls". Names it does not find stay words.
function Linked({ text, spec }: { text: string; spec: BudgetSpec }) {
  const esc = (v: string) => v.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const runs = scopeParts(spec).flatMap(({ field, names }) => {
    if (!named(field) || !names.length) return [];
    const list = names.join(' or ');
    const m = new RegExp(`\\b(?:${field === 'caller' ? 'caller|made by' : field}) ${esc(list)}(?![\\w@-]|\\.\\w)`).exec(text);
    return m ? [{ field, names, start: m.index + m[0].length - list.length, end: m.index + m[0].length }] : [];
  }).sort((a, b) => a.start - b.start);
  return (
    <>
      {runs.map((r, i) => (
        <Fragment key={r.start}>
          {text.slice(runs[i - 1]?.end ?? 0, r.start)}
          {r.names.map((n, j) => <Fragment key={n}>{j > 0 && ' or '}<PageName field={r.field} name={n} /></Fragment>)}
        </Fragment>
      ))}
      {text.slice(runs[runs.length - 1]?.end ?? 0)}
    </>
  );
}

// The measure a budget's metric is on a dashboard. Tokens have none: no one measure adds every kind of token.
const MEASURE: Partial<Record<string, string>> = { usd: 'cost_usd', calls: 'calls' };
// The burn chart's title names what the budget counts.
const BURN_TITLE: Record<string, string> = { usd: 'Spend in this window', calls: 'Calls in this window', tokens: 'Tokens in this window' };
// What other apps posted and the budget never counts, by what the budget counts in.
const UNTRUSTED_TITLE: Record<string, string> = { usd: 'Untrusted spend', calls: 'Untrusted calls', tokens: 'Untrusted tokens' };
const NOTHING_IN: Record<string, string> = { usd: 'No spend in', calls: 'No calls in', tokens: 'No tokens in' };
const HOUR = 3_600_000;
const iso = (t: number) => new Date(t).toISOString().replace(/\.\d+Z$/, 'Z');

// expandHref opens what the chart counts large, as a chart of the Overview dashboard: the budget's measure over
// its window so far, filtered to what it counts (and to the bucket shown), a line for each key it splits by, or
// for each of the first kind of thing it names.
function expandHref(st: BudgetStatus, bucket: string, now: number): string | undefined {
  const measure = MEASURE[st.spec.metric ?? 'usd'];
  if (!measure) return undefined;
  const parts = scopeParts(st.spec).filter((p) => p.field && p.names.length);
  const terms = parts.map((p) => termOf({ key: p.field!, op: 'eq', values: p.names, negate: p.kind.startsWith('not ') }));
  for (const [d, v] of bucket ? bucketParts(bucket) : []) if (d && v) terms.push(termOf({ key: d, op: 'eq', values: [v] }));
  const until = Math.min(st.resets_at ? Date.parse(st.resets_at) : Infinity, Math.floor(now / HOUR) * HOUR + HOUR);
  const by = st.spec.split_by?.[0] ?? parts.find((p) => !p.kind.startsWith('not '))?.field ?? 'operation';
  return adhocHref({ name: 'overview', range: DEFAULT_RANGE, since: iso(Date.parse(st.window_start)), until: iso(until), where: terms.join(' ') }, { measure, by });
}

// pageHref is the budget's page as the address writes it: with ?bucket= it shows that bucket, and with edit the
// budget's editor is open over it, on the field edit names when it names one (?edit=notify).
function pageHref(name: string, bucket?: string | null, edit: boolean | string = false): string {
  const q = [bucket ? String(new URLSearchParams({ bucket })) : '', edit === true ? 'edit' : edit ? String(new URLSearchParams({ edit })) : ''].filter(Boolean).join('&');
  return href('budget', name) + (q ? `?${q}` : '');
}

// bucketHref is the link that shows one bucket of the budget.
const bucketHref = (name: string, bucket: string) => pageHref(name, bucket);

// usePreview replays the budget's own spec, for the burn's days and crossing times.
function usePreview(spec: BudgetSpec | undefined): { data?: BudgetPreview; error?: unknown; reload(): void } {
  const key = spec ? JSON.stringify(spec) : null;
  const [answer, setAnswer] = useState<{ key: string; data?: BudgetPreview; error?: unknown } | null>(null);
  const [tick, setTick] = useState(0);
  useEffect(() => {
    if (key === null) return;
    let live = true;
    api.send<BudgetPreview>('POST', '/admin/v1/budget-preview', JSON.parse(key)).then(
      (data) => live && setAnswer({ key, data }),
      (error: unknown) => live && setAnswer({ key, error }),
    );
    return () => {
      live = false;
    };
  }, [key, tick]);
  const cur = answer?.key === key ? answer : undefined;
  return { data: cur?.data, error: cur?.error, reload: () => setTick((t) => t + 1) };
}

export function Budget({ name, query }: { name: string; query: URLSearchParams }) {
  const admin = can(useSession(), 'admin');
  const asked = query.get('bucket') || null;
  const path = `/admin/v1/budgets/${encodeURIComponent(name)}`;
  // #/budget with no name goes to the list (index.tsx); drawn with none, the page asks for nothing.
  const named = name !== '';
  const status = useApi<BudgetStatus>(named ? path : null, asked ? { bucket: asked } : undefined);
  const explain = useApi<BudgetExplain>(named ? `${path}/explain` : null);
  const alerts = useApi<BudgetAlertList>(named ? '/admin/v1/budget-alerts' : null, { budget: name });
  // While another bucket loads, the page keeps the last answer and the bucket it was for, so it does
  // not blank, the bucket table stays with its pages and search, and the preview is not asked again.
  const last = useRef<{ asked: string | null; data: BudgetStatus } | undefined>(undefined);
  if (status.data) last.current = { asked, data: status.data };
  const shown = status.error ? undefined : last.current;
  const st = shown?.data;
  const showing = shown?.asked ?? null;
  const split = !!st?.spec.split_by?.length;
  // With ?bucket= the status holds that bucket only; the bucket table reads the whole budget.
  const whole = useApi<BudgetStatus>(asked && split ? path : null);
  const preview = usePreview(st?.spec);
  // The editor is the address's, ?edit, for an admin: a reload keeps it and Back closes it. Edit is a step of the
  // history; closing the editor is none (see its onClose).
  const editing = admin && query.has('edit');
  const now = useMemo(() => Date.now(), [st, preview.data]);

  // The bucket table keeps the last whole budget while ?bucket= loads, so it does not blink.
  const lastAll = useRef<BudgetStatus | undefined>(undefined);
  const all = (asked ? whole.data : status.data) ?? lastAll.current;
  if (all) lastAll.current = all;
  const kind = st && badge(st.spec);
  const header = (
    <PageHeader
      icon="budget"
      title={name}
      crumbs={[{ label: 'Budgets', href: '#/budgets' }]}
      status={st && kind && (
        <span className="bdt-badges">
          <BudgetMark spec={st.spec} state={(all ?? st).state} word />
          <Chip size="sm" outline>{TYPE_WORD[kind]}</Chip>
        </span>
      )}
      actions={admin && st && <Button variant="primary" onClick={() => navigate(pageHref(name, asked, true))}>Edit</Button>}
    />
  );

  if (!named || missing(status.error)) {
    return (
      <div className="bud bdt">
        {header}
        <EmptyState gone icon="budget" title={`No budget named ${name}`} action={<Button variant="outline" href="#/budgets">All budgets</Button>}>
          It may have been renamed or deleted.
        </EmptyState>
      </div>
    );
  }

  return (
    <div className="bud bdt">
      {header}
      <div className="scroll">
        <div className="content bdt-page">
          {status.error ? (
            <Card><ErrorState error={status.error} onRetry={status.reload} /></Card>
          ) : !st ? (
            <p className="bdt-quiet">Loading the budget</p>
          ) : (
            <>
              <Summary name={name} st={st} asked={showing} explain={explain.data} />
              <Burn st={st} asked={showing} preview={preview} now={now} />
              {split && all && <Buckets key={name} name={name} path={path} status={all} asked={asked} />}
              {split && asked && whole.error !== undefined && <Card><ErrorState error={whole.error} onRetry={whole.reload} /></Card>}
            </>
          )}
          <div className="bdt-cols">
            <Card className="bdt-card">
              <CardHeader title="Alerts" />
              <Alerts r={alerts} notify={st && (st.spec.notify ?? [])} editHref={admin && st ? pageHref(name, asked, true) : undefined}
                channelsHref={admin && st ? pageHref(name, asked, 'notify') : undefined} />
            </Card>
            <div className="bdt-side">
              <Card className="bdt-card">
                <CardHeader title="Explain" />
                <Explain r={explain} metric={st?.spec.metric} />
              </Card>
              {st?.spec.hard && st.bounds && (
                <Card className="bdt-card">
                  <CardHeader title="Bounds" />
                  <ul className="bdt-lines">
                    <li>Can go over by about {amountOf(st.spec.metric, st.bounds.overshoot_estimate)} (tries in flight: {count(st.bounds.in_flight)})</li>
                    <li>Can refuse up to {amountOf(st.spec.metric, st.bounds.early_refusal_max)} early (other processes' unused leases)</li>
                  </ul>
                </Card>
              )}
              {st?.untrusted_spent !== undefined && (
                <Card className="bdt-card">
                  <CardHeader title={UNTRUSTED_TITLE[st.spec.metric ?? 'usd'] ?? UNTRUSTED_TITLE.usd} />
                  <p className={st.untrusted_spent > 0 ? 'bdt-line' : 'bdt-line muted'}>
                    {amountOf(st.spec.metric, st.untrusted_spent)} in rows other apps posted. They never count toward this budget.
                  </p>
                </Card>
              )}
            </div>
          </div>
        </div>
      </div>
      {editing && (
        <BudgetEditor
          name={name}
          field={query.get('edit') || undefined}
          // Cancel, Close, Escape and a save leave ?edit as the router's closeSheet does: back to the page when Edit
          // opened the editor from it, so one Back then leaves the page, and in place of the editor's entry when the
          // address alone opened it. Either way Back never opens the editor again. After a delete the address is the
          // list's already (the editor calls onDeleted first), so there is nothing left to leave.
          onClose={() => {
            if (parseHash(window.location.hash).query.has('edit')) closeSheet(pageHref(name, asked));
          }}
          onSaved={() => {
            status.reload();
            explain.reload();
            if (asked) whole.reload();
          }}
          // The list takes the editor's entry too: Back does not open an editor on a budget that is gone.
          onDeleted={() => replaceHash('#/budgets')}
        />
      )}
    </div>
  );
}

// Meter is a used share as the list's bar (BudgetBar), with a tick at each alert_at, each saying what it marks:
// grey, amber past the first alert mark and red once over the limit, as on the list. Past the limit it marks the
// limit, which limit names. With pct the percent is written beside the bar (a bucket's row); the summary's line
// under its bar writes it.
function Meter({ used, at, label, state, limit, pct }: { used: number; at: number[]; label: string; state: BudgetLevel; limit: string; pct?: boolean }) {
  return <BudgetBar used={used} at={at} label={label} tone={barTone(used, at, state)} titled limit={limit} pct={pct} />;
}

// Summary is the budget in label and value rows, as an alert's panel lists its details: what it counts (the explain
// answer's sentence, each name it counts a link), its limit, its window, when it starts again and, for a budget
// that moves its calls when spent, the model they run on. Beside the rows is what was spent, over its bar.
function Summary({ name, st, asked, explain }: { name: string; st: BudgetStatus; asked: string | null; explain?: BudgetExplain }) {
  const m = st.spec.metric;
  const resets = resetsText(st);
  const many = !!st.spec.split_by?.length && !asked;
  // Each row's label says what its value is, so the value drops the word its sentence began with.
  const said = (text: string, word: string) => upperFirst(text.startsWith(`${word} `) ? text.slice(word.length + 1) : text);
  const rows: [string, ReactNode][] = [
    ['Counts', <span className="bdt-sentence"><Linked text={said(sentence(st, explain), 'Counts')} spec={st.spec} /></span>],
    ['Limit', said(limitText(st), 'Limit')],
    ['Window', upperFirst(windowText(st.spec))],
    ...(resets ? [['Resets', said(resets, 'Resets')] as [string, ReactNode]] : []),
    ...(st.spec.switch_to ? [['When spent', <>Calls run on <EntityLink kind="model" name={st.spec.switch_to} /></>] as [string, ReactNode]] : []),
  ];
  return (
    <Card className="bdt-sum">
      <div className="bdt-sum-main">
        <KeyValues plain className="bdt-facts" aria-label="Summary" rows={rows} />
        {asked && (
          <p className="bdt-asked">
            <span>Bucket <BucketName bucket={asked} link /></span>
            <a className="link" href={href('budget', name)}>Show all buckets</a>
          </p>
        )}
      </div>
      <div className="bdt-sum-used">
        {/* Dollars are spent; calls and tokens are used. */}
        <div className="lb">{usedWord(m)}<MeterKey /></div>
        <div className="big">{amountOf(m, st.spent)}</div>
        {/* The bar and its line are the side's foot: beside the last fact when the facts make the left side the taller. */}
        <div className="bdt-sum-foot">
          <Meter used={st.used} at={ticks(st.spec)} label={`${name} used`} state={st.state} limit={amountOf(m, st.limit)} />
          <div className="dl">{many ? `${usedText(st)}; the most used at ${percent(st.used)}` : `${percent(st.used)} of ${amountOf(m, st.limit)} used`}</div>
        </div>
      </div>
    </Card>
  );
}

function Burn({ st, asked, preview, now }: { st: BudgetStatus; asked: string | null; preview: ReturnType<typeof usePreview>; now: number }) {
  const focus = focusOn(st, asked);
  const points = burnPoints(focus.status, preview.data, now, focus.bucket);
  const line = forecastLine(focus.status, now);
  const caption = focus.why === 'closest' ? 'the next bucket forecast to run out' : focus.why === 'most' ? 'the most used bucket' : '';
  const m = st.spec.metric ?? 'usd';
  return (
    <ChartCard className="bdt-burn" title={BURN_TITLE[m] ?? BURN_TITLE.usd}
      subtitle={`Running total since ${dayIn(st.window_start, st.spec.timezone)}`}
      total={amountOf(st.spec.metric, focus.status.spent)} expandHref={expandHref(st, focus.bucket, now)}>
      {/* Which bucket the chart shows is a line of the card, which wraps on a phone. Where the budget alerts is the
          chart's own: a dashed line at each level. */}
      {caption && (
        <p className="bdt-caption">
          <span>
            Showing <BucketName bucket={focus.bucket} link />, {caption}.
            {focus.why === 'closest' && <RanOut names={focus.ranOut} more={focus.moreRanOut} />}
          </span>
        </p>
      )}
      <BurnChart
        points={points}
        forecast={line}
        start={Date.parse(st.window_start)}
        end={Math.max(windowEnd(focus.status, now), line?.[line.length - 1].t ?? 0)}
        limit={focus.status.limit}
        soft={!blocks(st.spec)}
        alertAt={ticks(st.spec)}
        metric={st.spec.metric}
        ariaLabel={chartLabel(focus, line)}
      />
      {preview.error !== undefined && (
        isNotBuilt(preview.error)
          ? <p className="bdt-caption">The daily burn is not available yet: the line runs straight from the window's start to now.</p>
          : (
            <p className="bdt-caption">
              Could not load the daily burn: {message(preview.error)} <Button size="xs" onClick={preview.reload}>Try again</Button>
            </p>
          )
      )}
    </ChartCard>
  );
}

// RanOut names the buckets that already ran out beside the one the chart shows, which is forecast to:
// " tenant t-new and tenant t-sw already ran out." Nothing when none did.
function RanOut({ names, more }: { names: string[]; more: number }) {
  const parts = names.map((n) => <BucketName key={n} bucket={n} link />);
  if (more > 0) parts.push(<span key={'\u0000more'}>{parts.length ? `${count(more)} more` : `${count(more)} ${more === 1 ? 'bucket' : 'buckets'}`}</span>);
  if (!parts.length) return null;
  return (
    <>
      {' '}
      {parts.map((p, i) => <Fragment key={p.key}>{i === 0 ? '' : i === parts.length - 1 ? ' and ' : ', '}{p}</Fragment>)}
      {' already ran out.'}
    </>
  );
}

type Found = { bucket: string; row?: BudgetBucket; error?: string; pending?: boolean };

// Buckets lists a split budget's buckets by used share, with a search over the loaded rows, a
// lookup of one bucket by its exact name, and the next page.
function Buckets({ name, path, status, asked }: { name: string; path: string; status: BudgetStatus; asked: string | null }) {
  const spec = status.spec;
  // first is the first page as the server sent it. A reload whose first page changed starts the
  // pages again; the same page again, as after a click on a bucket, keeps the pages loaded.
  const first = JSON.stringify([status.buckets ?? [], status.next_cursor ?? '']);
  const [base, setBase] = useState(first);
  const [more, setMore] = useState<BudgetBucket[]>([]);
  const [cursor, setCursor] = useState(status.next_cursor);
  const [busy, setBusy] = useState(false);
  const [moreError, setMoreError] = useState<string | null>(null);
  const [text, setText] = useState('');
  const [found, setFound] = useState<Found | null>(null);
  const asking = useRef(0);
  const round = useRef(0); // counts the restarts, so a page asked before one is dropped
  if (base !== first) {
    round.current++;
    setBase(first);
    setMore([]);
    setCursor(status.next_cursor);
    setFound(null);
  }

  const seen = new Set<string>();
  const rows = sortBuckets([...(status.buckets ?? []), ...more].filter((b) => !seen.has(b.bucket) && seen.add(b.bucket)));
  const q = text.trim().toLowerCase();
  // A search matches each of its parts in the name as the API writes it, tenant=t-new, or as the table shows it,
  // tenant t-new, in any order.
  const shown = q ? rows.filter((r) => bucketMatches(r.bucket, q)) : rows;

  const loadMore = async () => {
    const at = round.current;
    setBusy(true);
    try {
      const page = await api.get<BudgetStatus>(path, { cursor });
      if (at !== round.current) return; // the pages started again while this one loaded
      setMore((m) => [...m, ...(page.buckets ?? [])]);
      setCursor(page.next_cursor);
      setMoreError(null);
    } catch (e) {
      if (at === round.current) setMoreError(message(e));
    } finally {
      setBusy(false);
    }
  };

  const onKey = async (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key !== 'Enter' || !q || shown.length) return;
    e.preventDefault();
    const n = ++asking.current;
    const bucket = lookupBucket(text, spec);
    if (!bucket) {
      setFound({ bucket: text.trim(), error: `Type the whole bucket as the table writes it, with a value for each of ${(spec.split_by ?? []).join(' and ')}.` });
      return;
    }
    setFound({ bucket, pending: true });
    try {
      const one = await api.get<BudgetStatus>(path, { bucket });
      const row = one.buckets?.[0] ?? { bucket, spent: one.spent, limit: one.limit, used: one.used, remaining: Math.max(0, one.limit - one.spent), state: one.state };
      if (n === asking.current) setFound({ bucket, row });
    } catch (err) {
      if (n === asking.current) setFound({ bucket, error: message(err) });
    }
  };

  // The kit's brief table: the state's mark first, as in the Budgets list, then the bucket's name, the row's link to
  // the bucket. The open bucket's row is marked. On a phone a row is one line: the mark, the name and what it spent.
  const columns: Column<BudgetBucket>[] = [
    { key: 'state', header: <span className="sr">State</span>, label: 'State', icon: true, cell: (b) => <BudgetMark spec={spec} state={b.state} /> },
    { key: 'bucket', header: 'Bucket', cell: (b) => <BucketName bucket={b.bucket} /> },
    { key: 'spent', header: usedWord(spec.metric), align: 'right', phone: 'end', cell: (b) => amount(spec.metric, b.spent) },
    { key: 'limit', header: 'Limit', align: 'right', phone: 'hide', cell: (b) => amount(spec.metric, b.limit) },
    // A budget in calls or tokens has "Used" for the amount, so its bar's column is the share.
    { key: 'used', header: usedWord(spec.metric) === 'Used' ? 'Share' : 'Used', phone: 'hide', cell: (b) => (
      <span className="bdt-u">
        <Meter used={b.used} at={ticks(spec)} label={`${b.bucket} used`} state={b.state} limit={amountOf(spec.metric, b.limit)} pct />
      </span>
    ) },
  ];
  const table = (list: BudgetBucket[]) => (
    <DataTable brief label="Buckets" rows={list} columns={columns} rowKey={(b) => b.bucket} activeKey={asked ?? undefined}
      rowHref={(b) => bucketHref(name, b.bucket)} />
  );

  let body;
  if (q && !shown.length) {
    if (!found) body = <p className="bdt-quiet">No loaded bucket holds "{text.trim()}". Press Enter to look it up.</p>;
    else if (found.pending) body = <p className="bdt-quiet">Looking up <BucketName bucket={found.bucket} /></p>;
    else if (found.error) body = <p className="bdt-quiet">{found.error}</p>;
    else if (found.row && found.row.spent === 0) body = <p className="bdt-quiet">{NOTHING_IN[spec.metric ?? 'usd'] ?? NOTHING_IN.usd} <BucketName bucket={found.bucket} /> this window</p>;
    else if (found.row) body = table([found.row]);
  } else if (!rows.length) {
    body = <EmptyState className="sm" icon="budget" title="No buckets yet">A bucket shows here once a call this budget counts is made in this window.</EmptyState>;
  } else {
    body = table(shown);
  }

  const total = Object.values(status.bucket_counts).reduce((s, n) => s + n, 0);
  return (
    <Card className="bdt-card">
      <CardHeader title="Buckets">
        <span className="bdt-count">{count(rows.length)} of {count(total)} loaded</span>
      </CardHeader>
      <div className="bdt-search">
        <SearchField
          aria-label="Search buckets"
          placeholder={`Search buckets by ${(spec.split_by ?? ['tenant']).join(' or ')}`}
          value={text}
          spellCheck={false}
          autoComplete="off"
          onChange={(v) => {
            asking.current++;
            setText(v);
            setFound(null);
          }}
          onKeyDown={onKey}
        />
      </div>
      {body}
      {(cursor || moreError) && !q && (
        <div className="bdt-more">
          {cursor && <Button size="sm" disabled={busy} onClick={loadMore}>Load more</Button>}
          {moreError && <span className="bdt-quiet">{moreError}</span>}
        </div>
      )}
    </Card>
  );
}

// Alerts is the budget's alerts, newest first. editHref opens the budget's editor, where its alert marks are set: the
// next step while there is none, for a person who may take it. channelsHref opens the editor on the field that
// names its channels: the line of an alert that reached no one, because the budget names none, ends with that link.
function Alerts({ r, notify, editHref, channelsHref }: { r: ReturnType<typeof useApi<BudgetAlertList>>; notify?: string[]; editHref?: string; channelsHref?: string }) {
  if (r.error) return isNotBuilt(r.error) ? <p className="bdt-quiet">Alerts are not available yet</p> : <ErrorState error={r.error} onRetry={r.reload} />;
  if (!r.data) return <p className="bdt-quiet">Loading</p>;
  if (!r.data.alerts.length) {
    return (
      <EmptyState className="sm" icon="bell" title="No alerts yet" action={editHref && <Button size="sm" href={editHref}>Edit the budget</Button>}>
        A line shows here each time this budget passes an alert mark.
      </EmptyState>
    );
  }
  return (
    <ol className="bdt-tl" aria-label="Alert timeline">
      {r.data.alerts.map((a) => {
        const d = delivery(a, notify);
        return (
          <li key={a.id} className="bdt-ev">
            <time dateTime={a.fired_at}>{dateTime(a.fired_at)}</time>
            <div className="bdt-ev-b">
              <div className="bdt-ev-k">{alertWords(a)}{a.mode === 'observe' && <Chip size="sm">{TYPE_WORD.observe}</Chip>}</div>
              <div className="bdt-ev-m">
                {a.bucket && <BucketName bucket={a.bucket} link />}
                <span>{amount(a.metric, a.spent)} of {amountOf(a.metric, a.limit)}</span>
              </div>
              <div className={`bdt-ev-d ${d.tone}`}>
                {d.text}
                {d.text === NO_CHANNEL && channelsHref && <> <a className="link" href={channelsHref}>Name a channel</a></>}
              </div>
            </div>
          </li>
        );
      })}
    </ol>
  );
}

function Explain({ r, metric }: { r: ReturnType<typeof useApi<BudgetExplain>>; metric?: BudgetSpec['metric'] }) {
  if (r.error) return isNotBuilt(r.error) ? <p className="bdt-quiet">Explain is not available yet</p> : <ErrorState error={r.error} onRetry={r.reload} />;
  if (!r.data) return <p className="bdt-quiet">Loading</p>;
  return <ExplainBody e={r.data} metric={metric} />;
}

function ExplainBody({ e, metric }: { e: BudgetExplain; metric?: BudgetSpec['metric'] }) {
  const pre = useRef<HTMLPreElement>(null);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(e.sql);
      toast('Copied the query.');
    } catch {
      // No clipboard, or it refused: select the text so a keyboard copy takes it.
      const sel = window.getSelection();
      if (pre.current && sel) {
        const range = document.createRange();
        range.selectNodeContents(pre.current);
        sel.removeAllRanges();
        sel.addRange(range);
      }
      toast({ message: 'Selected the query, so copy it with your keyboard.', wait: true });
    }
  };
  return (
    <div className="bdt-explain">
      {/* The counter is bobr's running count; the ledger is a fresh sum of the calls it counts (the SQL below). A
          count that matches is plain text; only one that is apart is a warning. */}
      <p className={isZero(e.drift) ? 'bdt-drift' : 'bdt-drift warn'}>
        {isZero(e.drift)
          ? `bobr's running count, ${amountOf(metric, e.counter)}, matches a fresh sum of the calls it counts.`
          : `bobr's running count is ${amountOf(metric, e.counter)}, and a fresh sum of the calls it counts is ${amountOf(metric, e.ledger)}: `
            + `${amountOf(metric, e.drift)} apart. The daily check recounts it.`}
      </p>
      {/* The query behind the sum, folded away: the kit's fold, closed until asked for. */}
      <Section fold defaultOpen={false} className="bdt-sqlbox" title="The query behind the sum">
        <pre className="mono bdt-sql" ref={pre}>{e.sql}</pre>
        <div className="bdt-copy">
          <Button size="xs" onClick={copy}>Copy SQL</Button>
        </div>
        <p className="bdt-quiet">Anyone with read access to the database can run this query.</p>
      </Section>
    </div>
  );
}
