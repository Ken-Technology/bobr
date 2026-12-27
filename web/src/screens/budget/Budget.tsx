// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budget detail, #/budget/<name>: what the budget counts, its limit and window, the burn chart,
// its buckets, its alerts, the explain against the ledger, the bounds of a hard budget and the
// spend that bypassed it. ?bucket=<bucket> shows one bucket in the summary and the chart. Each part
// loads on its own, so one that fails leaves the others.
import { Fragment, type KeyboardEvent, useEffect, useMemo, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { count, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { can, useSession } from '../../session/session';
import { Chip } from '../../ui/Chip';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader, Pill } from '../../ui/kit';
import { toast } from '../../ui/Toast';
import { amount, badge, blocks, type BudgetSpec, type BudgetStatus, dateTime, fillTone, ticks, usedText } from '../budgets/budgets';
import { BudgetEditor } from '../budgets/BudgetForm';
import { BudgetMark, TYPE_WORD } from '../budgets/Budgets';
import { isNotBuilt } from '../registry/registry';
import {
  alertWords, amountOf, bucketMatches, bucketParts, type BudgetAlertList, type BudgetBucket, type BudgetExplain, type BudgetPreview, burnPoints, chartLabel, delivery,
  focusOn, forecastLine, isZero, limitText, lookupBucket, resetsText, sentence, sortBuckets, windowEnd, windowText,
} from './budget';
import { BurnChart } from './BurnChart';

const message = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.');
const missing = (e: unknown) => e instanceof ApiError && e.status === 404 && e.code === 'not_found' && !isNotBuilt(e);

// BucketName is a bucket in words, each value in mono: tenant `t-new`, or "no tenant" for an empty value
// (bucketText); the name as the API writes it, tenant=t-new, is on hover.
function BucketName({ bucket }: { bucket: string }) {
  return (
    <span title={bucket}>
      {bucketParts(bucket).map(([d, v], i) => (
        <Fragment key={i}>
          {i > 0 && ', '}
          {!d ? <span className="mono">{v}</span> : v ? <>{d} <span className="mono">{v}</span></> : `no ${d}`}
        </Fragment>
      ))}
    </span>
  );
}

// bucketHref is the link that shows one bucket of the budget.
const bucketHref = (name: string, bucket: string) => `${href('budget', name)}?${new URLSearchParams({ bucket })}`;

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
  // #/budget with no name, only ever typed, names no budget: the page asks for nothing.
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
  const [editing, setEditing] = useState(false);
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
      actions={admin && st && <Button variant="primary" onClick={() => setEditing(true)}>Edit</Button>}
    />
  );

  if (!named || missing(status.error)) {
    return (
      <div className="bud bdt">
        {header}
        <EmptyState icon="budget" title={`No budget named ${name}`} action={<Button variant="outline" href="#/budgets">All budgets</Button>}>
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
              <Alerts r={alerts} notify={st && (st.spec.notify ?? [])} />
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
                  <CardHeader title="Untrusted spend" />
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
          onClose={() => setEditing(false)}
          onSaved={() => {
            status.reload();
            explain.reload();
            if (asked) whole.reload();
          }}
          onDeleted={() => navigate('#/budgets')}
        />
      )}
    </div>
  );
}

// Meter is a used share as a bar, with a tick at each alert_at, as on the list: red once spent only when the
// budget blocks.
function Meter({ used, at, label, blocking }: { used: number; at: number[]; label: string; blocking: boolean }) {
  return (
    <span className="bud-bar" role="meter" aria-label={label} aria-valuenow={Math.round(used * 100)} aria-valuemin={0} aria-valuemax={100}
      aria-valuetext={`${percent(used)} used`}>
      <i className={`bud-fill ${fillTone(used, at, blocking)}`.trim()} style={{ width: `${Math.min(used, 1) * 100}%` }} />
      {at.map((f) => <b key={f} className="bud-tick" style={{ left: `${f * 100}%` }} />)}
    </span>
  );
}

function Summary({ name, st, asked, explain }: { name: string; st: BudgetStatus; asked: string | null; explain?: BudgetExplain }) {
  const m = st.spec.metric;
  const resets = resetsText(st);
  const many = !!st.spec.split_by?.length && !asked;
  return (
    <Card className="bdt-sum">
      <div className="bdt-sum-main">
        <p className="bdt-sentence">{sentence(st, explain)}</p>
        <ul className="bdt-facts">
          <li>{limitText(st)}</li>
          <li>Window: {windowText(st.spec)}</li>
          {resets && <li>{resets}</li>}
          {st.spec.switch_to && <li>When spent, calls run on {st.spec.switch_to}</li>}
        </ul>
        {asked && (
          <p className="bdt-asked">
            <span>Bucket <BucketName bucket={asked} /></span>
            <a className="link" href={href('budget', name)}>Show all buckets</a>
          </p>
        )}
      </div>
      <div className="bdt-sum-used">
        <div className="lb">Spent</div>
        <div className="big">{amountOf(m, st.spent)}</div>
        <Meter used={st.used} at={ticks(st.spec)} label={`${name} used`} blocking={blocks(st.spec)} />
        <div className="dl">{many ? `${usedText(st)}; the most used at ${percent(st.used)}` : `${percent(st.used)} of ${amountOf(m, st.limit)} used`}</div>
      </div>
    </Card>
  );
}

function Burn({ st, asked, preview, now }: { st: BudgetStatus; asked: string | null; preview: ReturnType<typeof usePreview>; now: number }) {
  const focus = focusOn(st, asked);
  const points = burnPoints(focus.status, preview.data, now, focus.bucket);
  const line = forecastLine(focus.status, now);
  const caption = focus.why === 'closest' ? 'the next bucket forecast to run out' : focus.why === 'most' ? 'the most used bucket' : '';
  return (
    <Card className="bdt-card bdt-burn">
      <CardHeader title="Spend in this window">
        <span className="bdt-legend"><span><i />Spent</span><span><i className="fc" />Forecast</span></span>
      </CardHeader>
      {caption && (
        <p className="bdt-caption">
          Showing <BucketName bucket={focus.bucket} />, {caption}.
          {focus.why === 'closest' && <RanOut names={focus.ranOut} more={focus.moreRanOut} />}
        </p>
      )}
      <BurnChart
        points={points}
        forecast={line}
        start={Date.parse(st.window_start)}
        end={Math.max(windowEnd(focus.status, now), line?.[line.length - 1].t ?? 0)}
        limit={focus.status.limit}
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
    </Card>
  );
}

// RanOut names the buckets that already ran out beside the one the chart shows, which is forecast to:
// " tenant t-new and tenant t-sw already ran out." Nothing when none did.
function RanOut({ names, more }: { names: string[]; more: number }) {
  const parts = names.map((n) => <BucketName key={n} bucket={n} />);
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

  const table = (list: BudgetBucket[]) => (
    <div className="bdt-table" role="table" aria-label="Buckets">
      <div className="bdt-tr bdt-th" role="row">
        <span role="columnheader">Bucket</span>
        <span role="columnheader">Spent</span>
        <span role="columnheader">Limit</span>
        <span role="columnheader">Used</span>
        <span role="columnheader">State</span>
      </div>
      {list.map((b) => (
        <div key={b.bucket} className={b.bucket === asked ? 'bdt-tr on' : 'bdt-tr'} role="row">
          <span className="bdt-b" role="cell"><a className="ent" href={bucketHref(name, b.bucket)}><BucketName bucket={b.bucket} /></a></span>
          <span className="bdt-n" role="cell">{amount(spec.metric, b.spent)}</span>
          <span className="bdt-n bdt-lim" role="cell">{amount(spec.metric, b.limit)}</span>
          <span className="bdt-u" role="cell">
            <Meter used={b.used} at={ticks(spec)} label={`${b.bucket} used`} blocking={blocks(spec)} />
            <span className="bdt-pct">{percent(b.used)}</span>
          </span>
          <span className="bdt-s" role="cell"><BudgetMark spec={spec} state={b.state} word /></span>
        </div>
      ))}
    </div>
  );

  let body;
  if (q && !shown.length) {
    if (!found) body = <p className="bdt-quiet">No loaded bucket holds "{text.trim()}". Press Enter to look it up.</p>;
    else if (found.pending) body = <p className="bdt-quiet">Looking up <BucketName bucket={found.bucket} /></p>;
    else if (found.error) body = <p className="bdt-quiet">{found.error}</p>;
    else if (found.row && found.row.spent === 0) body = <p className="bdt-quiet">No spend in <BucketName bucket={found.bucket} /> this window</p>;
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
        <input
          className="input mono"
          aria-label="Search buckets"
          placeholder={`Search buckets by ${(spec.split_by ?? ['tenant']).join(' or ')}`}
          value={text}
          spellCheck={false}
          autoComplete="off"
          onChange={(e) => {
            asking.current++;
            setText(e.target.value);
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

function Alerts({ r, notify }: { r: ReturnType<typeof useApi<BudgetAlertList>>; notify?: string[] }) {
  if (r.error) return isNotBuilt(r.error) ? <p className="bdt-quiet">Alerts are not available yet</p> : <ErrorState error={r.error} onRetry={r.reload} />;
  if (!r.data) return <p className="bdt-quiet">Loading</p>;
  if (!r.data.alerts.length) return <EmptyState className="sm" icon="bell" title="No alerts yet">A line shows here each time this budget passes an alert mark.</EmptyState>;
  return (
    <ol className="bdt-tl" aria-label="Alert timeline">
      {r.data.alerts.map((a) => {
        const d = delivery(a, notify);
        return (
          <li key={a.id} className="bdt-ev">
            <time dateTime={a.fired_at}>{dateTime(a.fired_at)}</time>
            <div className="bdt-ev-b">
              <div className="bdt-ev-k">{alertWords(a)}{a.mode === 'observe' && <Pill tone="neutral">observe</Pill>}</div>
              <div className="bdt-ev-m">
                {a.bucket && <BucketName bucket={a.bucket} />}
                <span>{amount(a.metric, a.spent)} of {amountOf(a.metric, a.limit)}</span>
              </div>
              <div className={`bdt-ev-d ${d.tone}`}>{d.text}</div>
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
      {/* The counter is bobr's running count; the ledger is a fresh sum of the calls it counts (the SQL below). */}
      <p className={isZero(e.drift) ? 'bdt-drift ok' : 'bdt-drift warn'}>
        {isZero(e.drift)
          ? `bobr's running count, ${amountOf(metric, e.counter)}, matches a fresh sum of the calls it counts.`
          : `bobr's running count is ${amountOf(metric, e.counter)}, and a fresh sum of the calls it counts is ${amountOf(metric, e.ledger)}: `
            + `${amountOf(metric, e.drift)} apart. The daily check recounts it.`}
      </p>
      <details className="bdt-sqlbox">
        <summary>The query behind the sum</summary>
        <pre className="mono bdt-sql" ref={pre}>{e.sql}</pre>
        <div className="bdt-copy">
          <Button size="xs" onClick={copy}>Copy SQL</Button>
        </div>
        <p className="bdt-quiet">Anyone with read access to the database can run this query.</p>
      </details>
    </div>
  );
}
