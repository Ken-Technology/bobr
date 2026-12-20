// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The call list: every call through the gateway, newest first, one row per call with its attempts
// under a chevron, a filter field that takes the filter grammar, and the open call's panel floating
// over the rows.
import { type KeyboardEvent, useCallback, useEffect, useId, useRef, useState } from 'react';
import { api, ApiError, type Query } from '../../api/client';
import type { ApiObject, CallList, CallRow, SettingsSpec } from '../../api/types';
import { count, duration, money, utcWhen } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button, EmptyState, ErrorState, Icon, IconButton, Pill, Segmented, Status } from '../../ui/kit';
import { CallPanel } from './CallPanel';
import { type CallGroup, callQuery, groupCalls, outcomeOf, pickOf, readText, span, statusOf, terms, textOf, type View, viewFromUrl, zeroRetention } from './calls';
import './calls.css';

const PAGE = 100;
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
// hint is the filter field's example, with a vendor from the calls loaded when there is one.
const hint = (vendor?: string) => `Filter, e.g. ${vendor ? `vendor:${vendor} ` : ''}-status:ok tier:1 cost:>0.01`;
// The list's column heads that are not plain words say what they mean on hover.
const TIER_NOTE = 'The route tier that answered: 0 is the first choice, 1 the first fallback. Filters, the CLI and the API count it the same way.';
const ATTEMPT_NOTE = 'How many tries the call took. More than 1 means a try failed and bobr tried again or moved on to the next vendor.';
const TTFT_NOTE = 'Time to first token: how long until the first part of the answer arrived. Only a streamed call has one.';
const SETTINGS = '/admin/v1/objects/settings/project';
const staleTitle = (r: CallRow) => `Picked ${r.picked}; ${r.model} ran`;

type Show = 'all' | 'failed' | 'other';
type Params = [string, string | undefined][];

// callHref is the list, with the call id's panel open when id is set, and params, each encoded, as
// its hash query: "#/calls?q=vendor%3Afake-a%20-status%3Aok".
function callHref(id: string | undefined, params: Params): string {
  const e = encodeURIComponent;
  const s = params.filter(([, v]) => v).map(([k, v]) => `${e(k)}=${e(v!)}`).join('&');
  return `#/calls${id ? `/${e(id)}` : ''}${s ? `?${s}` : ''}`;
}

// viewParams is a view as the hash writes it: q, the window, then the screen's own keys.
const viewParams = (v: View): Params => [['q', v.q], ['since', v.since], ['until', v.until], ['outcome', v.outcome], ['job_id', v.job_id]];

// refused is the list's 400: the filter the server would not read, with its message.
interface List { key: string; rows: CallRow[]; next: string; loading: boolean; error?: unknown; failed?: string; refused?: string }

// useCallList loads the list's pages for the query: the first on a new filter, the next on more().
// Every row loaded so far is kept; an answer to an older request is dropped. A new filter keeps the
// rows shown until its answer, so a filter the server refuses (400) leaves them on screen.
function useCallList(request: Query) {
  const key = JSON.stringify(request);
  const [list, setList] = useState<List>({ key, rows: [], next: '', loading: true });
  const seq = useRef(0);

  const load = useCallback((cursor: string) => {
    const id = ++seq.current;
    setList((l) => (cursor && l.key === key ? { ...l, loading: true, error: undefined } : { key, rows: l.rows, next: '', loading: true }));
    const query: Query = { ...(JSON.parse(key) as Query), limit: PAGE, cursor: cursor || undefined };
    api.get<CallList>('/admin/v1/calls', query).then(
      (page) => {
        if (seq.current !== id) return;
        const calls = page.calls ?? [];
        setList((l) => ({ key, rows: cursor ? [...l.rows, ...calls] : calls, next: page.next_cursor ?? '', loading: false }));
      },
      (error: unknown) => {
        if (seq.current !== id) return;
        if (!cursor && error instanceof ApiError && error.status === 400) setList((l) => ({ ...l, key, loading: false, refused: error.message }));
        else setList((l) => ({ ...l, key, rows: cursor ? l.rows : [], loading: false, error, failed: cursor }));
      },
    );
  }, [key]);

  useEffect(() => {
    load('');
    return () => {
      seq.current++;
    };
  }, [load]);

  const current: List = list.key === key ? list : { key, rows: list.rows, next: '', loading: true };
  return { ...current, more: () => load(current.next), retry: () => load(current.failed ?? '') };
}

// when is a call's time in UTC: the time of day for a call today, else the date and the minute,
// "Nov 20, 14:03".
const when = (iso: string | undefined, now: Date) => (iso ? utcWhen(iso, now) : '');

// The columns this list adds for an attempt: the tier counted from 0, as the ledger, a filter, the
// CLI and the API count it; the response cache's word, off as "-"; the time to the first chunk, "-"
// without one.
const tierOf = (r: CallRow) => r.tier ?? 0;
const cacheOf = (r: CallRow) => (!r.cache_status || r.cache_status === 'off' ? '-' : r.cache_status);
const ttftOf = (r: CallRow) => (r.ttft_ms ? duration(r.ttft_ms) : '-');

function AttemptCells({ r }: { r: CallRow }) {
  const tries = r.attempt ?? 1;
  return (
    <>
      <span className="r c-tier">{tierOf(r)}</span>
      <span className="r c-att">
        {tries > 1 && <span className="fbk" title={`Fell back after ${tries} attempts`}><Icon name="fallback" size={14} /></span>}
        {tries}
      </span>
      <span className="c-cache">{cacheOf(r)}</span>
      <span className="r c-ttft">{ttftOf(r)}</span>
    </>
  );
}

// AttemptRow is one attempt under its call, in the call's columns; it opens the call as the call does.
function AttemptRow({ a, href }: { a: CallRow; href: string }) {
  const st = statusOf(a);
  return (
    <a className="ctr sub" href={href}>
      <span className="c-time" />
      <span className="cell c-op">Attempt {a.attempt ?? 1}</span>
      <span className="cell c-model"><span className="mono">{a.model}</span></span>
      <span className="cell c-vendor"><span className="mono">{a.vendor}</span></span>
      <AttemptCells r={a} />
      <span className="r c-cost">{money(a.cost_usd ?? 0)}</span>
      <span className="r c-lat">{duration(a.latency_ms ?? 0)}</span>
      <span className="c-st"><Status tone={st.tone}>{st.text}</Status></span>
      <span className="c-meta">
        <span className={`c-dot ${st.tone}`} />
        <span>{st.text}</span>
        <span className="dt">·</span>
        <span className="mono">{a.vendor}</span>
        <span className="dt">·</span>
        <span>Tier {tierOf(a)}</span>
      </span>
    </a>
  );
}

// Call is one call's row and, under its chevron, its loaded attempts. Only a call with more than
// one loaded row has the chevron; a later page can add an older attempt to it.
function Call({ g, open, href, now }: { g: CallGroup; open: boolean; href: string; now: Date }) {
  const [shown, setShown] = useState(false);
  const many = g.rows.length > 1;
  return (
    <div className="cgrp">
      {many && (
        <IconButton
          className="c-chev" icon={shown ? 'chev' : 'chevr'} label={shown ? 'Hide attempts' : 'Show attempts'}
          aria-expanded={shown} onClick={() => setShown(!shown)}
        />
      )}
      <Row g={g} open={open} href={href} now={now} />
      {many && shown && g.rows.map((a, i) => <AttemptRow key={a.id || i} a={a} href={href} />)}
    </div>
  );
}

function Row({ g, open, href, now }: { g: CallGroup; open: boolean; href: string; now: Date }) {
  const r = g.latest;
  const tries = r.attempt ?? 1;
  const st = statusOf(r);
  const at = when(r.started_at, now);
  return (
    <a className={open ? 'ctr sel' : 'ctr'} href={href} aria-current={open ? 'true' : undefined}>
      <span className="c-time">{at}</span>
      <span className="cell c-op">
        <span className="mono">{r.operation}</span>
        {r.sensitive && <span className="lk" title={zeroRetention(r) ? 'Text not stored: the call required zero retention' : 'Text not stored: its operation is sensitive'}><Icon name="lock" size={12} /></span>}
        {st.tone !== 'ok' && <span className={`c-why ${st.tone}`}>{st.text}</span>}
      </span>
      <span className="cell c-model">
        <span className="mono">{r.model}</span>
        {pickOf(r)?.stale && <Pill tone="amber" title={staleTitle(r)}>stale</Pill>}
      </span>
      <span className="cell c-vendor">
        <span className="mono">{r.vendor}</span>
        {r.payer === 'tenant' && <Pill tone="outline" title="Paid by the tenant's own key">tenant key</Pill>}
      </span>
      <AttemptCells r={r} />
      <span className="r c-cost">{money(g.cost)}</span>
      <span className="r c-lat">{duration(span(g.first, r))}</span>
      <span className="c-st"><Status tone={st.tone}>{st.text}</Status></span>
      <span className="c-meta">
        <span className={`c-dot ${st.tone}`} />
        <span className="mono">{r.model}</span>
        {pickOf(r)?.stale && <Pill tone="amber" title={staleTitle(r)}>stale</Pill>}
        <span className="dt">·</span>
        <span className="mono">{r.vendor}</span>
        {r.payer === 'tenant' && <Pill tone="outline">tenant key</Pill>}
        {tries > 1 && <span className="fbk"><Icon name="fallback" size={12} /></span>}
        <span className="dt">·</span>
        <span>{at}</span>
      </span>
    </a>
  );
}

// QueryBar is the filter field: the grammar, held as typed. Enter applies it, and an error from
// onApply or the server's message shows under it; Esc puts back the applied text.
function QueryBar({ value, refused, placeholder, onApply }: { value: string; refused?: string; placeholder: string; onApply(text: string): string[] }) {
  const [text, setText] = useState(value);
  const [errors, setErrors] = useState<string[]>([]);
  const errId = useId();

  // Follow a change from outside, a link or the back button, unless the text already says the same;
  // replacing the text drops its errors, which were about the text replaced.
  useEffect(() => {
    if (JSON.stringify(readText(text).view) === JSON.stringify(readText(value).view)) return;
    setText(value);
    setErrors([]);
    // Only value: the text typed since the last change is the person's own.
  }, [value]);

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      setErrors(onApply(text));
    } else if (e.key === 'Escape' && text !== value) {
      e.stopPropagation();
      setText(value);
      setErrors([]);
    }
  };

  const shown = errors.length ? errors : refused ? [refused] : [];
  return (
    <div className="filter">
      <div className="filter-in">
        <Icon name="search" size={14} />
        <input
          className="input"
          value={text}
          placeholder={placeholder}
          aria-label="Filter or call id"
          aria-invalid={shown.length ? true : undefined}
          aria-describedby={shown.length ? errId : undefined}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={onKeyDown}
        />
      </div>
      {shown.length > 0 && (
        <div id={errId} className="filter-err" role="alert">
          {shown.map((e) => <div key={e}>{e}</div>)}
        </div>
      )}
    </div>
  );
}

// Empty says why no call shows; a filter that matches nothing offers to clear it.
function Empty({ view, onClear }: { view: View; onClear(): void }) {
  const narrowed = !!(view.q || view.since || view.until || view.job_id);
  if (!narrowed && !view.outcome) return <EmptyState title="No calls yet.">Calls through the gateway show up here.</EmptyState>;
  if (!narrowed && view.outcome === 'failed') return <EmptyState title="No failed calls." />;
  return <EmptyState title="No calls match these filters." action={<Button size="sm" onClick={onClear}>Clear filters</Button>} />;
}

const statusTerm = (t: string) => /^-?status:/.test(t);

export function Calls({ openId, query }: { openId?: string; query: URLSearchParams }) {
  const view = viewFromUrl(query);
  const list = useCallList(callQuery(view));
  const phone = usePhone(); // on a phone the Show control moves under the header
  // The settings are read once, for the trace link; a failed read only leaves the link out.
  const settings = useApi<ApiObject>(SETTINGS);
  const traceUrl = (settings.data?.spec as SettingsSpec | undefined)?.observability?.trace_url;
  // outcome is read from the rows here, as the API filters rows; see callQuery.
  const groups = groupCalls(list.rows).filter((g) => !view.outcome || outcomeOf(g.latest) === view.outcome);
  // A stale pill says only "stale": one line above the list says what it means.
  const stale = groups.some((g) => pickOf(g.latest)?.stale);
  const now = new Date();

  const go = (id: string | undefined, v: View) => navigate(callHref(id, viewParams(v)));
  // Opening and closing a call keeps the hash query as it is.
  const here = (id: string | undefined) => callHref(id, [...query]);

  // The whole text as one call id opens that call and keeps the filters; any other text is the filter.
  const onApply = (text: string): string[] => {
    const id = text.trim();
    if (UUID.test(id)) {
      navigate(here(id.toLowerCase()));
      return [];
    }
    const read = readText(text);
    if (!read.errors.length) go(openId, read.view);
    return read.errors;
  };

  // Failed is the failed calls, outcome:failed. It drops the status terms, which are an attempt's.
  const show: Show = view.outcome === 'failed' ? 'failed' : view.outcome || terms(view.q).some(statusTerm) ? 'other' : 'all';
  const setShow = (v: Show) => {
    go(openId, { ...view, q: terms(view.q).filter((t) => !statusTerm(t)).join(' '), outcome: v === 'failed' ? 'failed' : undefined });
  };
  const showControl = (
    <Segmented<Show>
      label="Show"
      value={show}
      onChange={setShow}
      options={[{ value: 'all', label: 'All' }, { value: 'failed', label: 'Failed' }]}
    />
  );

  let body;
  if (list.error && !groups.length) {
    body = <ErrorState error={list.error} onRetry={list.retry} />;
  } else if (list.refused && !groups.length) {
    body = null; // the server's message under the field says why
  } else if (!list.loading && !groups.length && list.next) {
    // The outcome filter kept none of the calls loaded so far, and older ones are left to load.
    const loaded = groupCalls(list.rows).length;
    const what = !(view.q || view.since || view.until || view.job_id) && view.outcome === 'failed' ? 'failed' : 'match these filters';
    body = (
      <EmptyState
        title={`None of the latest ${count(loaded)} ${loaded === 1 ? 'call' : 'calls'} ${what}.`}
        action={<Button size="sm" onClick={list.more}>Load more</Button>}
      />
    );
  } else if (!list.loading && !groups.length) {
    body = <Empty view={view} onClear={() => go(openId, { q: '' })} />;
  } else {
    body = (
      <div className="scroll calls">
        <div className="ctr th">
          <span>Time (UTC)</span><span>Operation</span><span>Model</span><span>Vendor</span>
          <span className="r c-tier" title={TIER_NOTE}>Tier</span><span className="r c-att" title={ATTEMPT_NOTE}>Attempt</span>
          <span className="c-cache">Cache</span><span className="r c-ttft" title={TTFT_NOTE}>TTFT</span>
          <span className="r">Cost</span><span className="r">Latency</span><span>Status</span>
        </div>
        {/* A phone hides the column heads, so it says the zone once here rather than on every line. */}
        <p className="c-utc">Times in UTC</p>
        {groups.map((g) => {
          const id = g.latest.call_id || g.latest.id;
          return <Call key={id} g={g} open={!!openId && id === openId} href={here(id)} now={now} />;
        })}
        {list.error ? (
          <ErrorState className="calls-more" error={list.error} onRetry={list.retry} />
        ) : list.next ? (
          <div className="calls-more">
            <Button size="sm" disabled={list.loading} onClick={list.more}>{list.loading ? 'Loading' : 'Load more'}</Button>
          </div>
        ) : null}
        {groups.length > 0 && (
          <div className="legend2">
            <span><Icon name="fallback" size={14} className="fbk" />Fell back to another vendor</span>
            <span><Icon name="lock" size={12} />Text not stored</span>
          </div>
        )}
      </div>
    );
  }

  return (
    <div className="calls-page">
      <SectionHeader tab="calls" actions={phone ? undefined : showControl} />
      <div className="calls-bar">
        {/* Keyed by the open call: opening or closing one resets the field to the filters, so a typed call id does not stay. */}
        <QueryBar key={openId ?? ''} value={textOf(view)} refused={list.refused} placeholder={hint(list.rows.find((r) => r.vendor)?.vendor)} onApply={onApply} />
        {phone && showControl}
      </div>
      {stale && (
        <p className="calls-note">
          <Pill tone="amber">stale</Pill>
          <span>means the model picked for the call is not the one that ran.</span>
        </p>
      )}
      {body}
      {openId && <CallPanel key={openId} id={openId} traceUrl={traceUrl} onClose={() => navigate(here(undefined))} />}
    </div>
  );
}
