// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One step of a trace in the step frame (calls/CallParts.tsx): a span's own detail, or the call's for a
// step that went through bobr. A span shows its error first when it failed, its text in the format the
// server answers, then under Attributes its facts, media, attributes and events, and under Feedback its
// scores and comments. Span text comes from an outside app: it is only ever React text, never markup, a
// link or an image source.
import { Fragment, type ReactElement, type ReactNode, useEffect, useMemo, useState } from 'react';
import { ApiError } from '../../api/client';
import { duration, utcStamp, utcTime } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { Chip, CostChip, DurationChip, TokensChip } from '../../ui/Chip';
import { ErrorState, Icon, Status } from '../../ui/kit';
import { StatusIcon } from '../../ui/StatusIcon';
import { CallStep } from '../calls/CallPanel';
import { StepFrame, StepSection, type StepTab, TextSection } from '../calls/CallParts';
import { parseRequest, parseResponse } from '../calls/capture';
import { Feedback } from './Feedback';
import { fetchMedia, type SpanDetail, type TraceDetail, type TraceSpan, TYPE_ICON } from './traces';
import './traces.css';

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);
const TONE = { ok: 'ok', error: 'fail', unset: 'none' } as const;
const NO_MEDIA: string[] = [];

// Media shows inline only as these images, or as audio/* and video/*, which a browser plays but never
// runs. Any other type, SVG and HTML among them, is a download whose bytes are retyped, so even a
// link opened in a new tab never renders them as a page of bobr's origin.
const IMAGES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp'];
const inline = (type: string) => IMAGES.includes(type) || type.startsWith('audio/') || type.startsWith('video/');

// errorText is the first of the first exception's message and the status message that is set.
function errorText(d: SpanDetail): string | undefined {
  const out = d.text_format === 'span' && isObj(d.output) ? d.output : {};
  const ex = Array.isArray(out.exceptions) && isObj(out.exceptions[0]) ? out.exceptions[0] : {};
  return [ex.message, out.status_message].find((v): v is string => typeof v === 'string' && v !== '');
}

function Pairs({ rows, className }: { rows: [string, ReactNode][]; className: string }) {
  return <dl className={className}>{rows.map(([k, v]) => <Fragment key={k}><dt>{k}</dt><dd>{v}</dd></Fragment>)}</dl>;
}

function Facts({ s }: { s: SpanDetail['span'] }) {
  const rows: [string, ReactNode][] = [
    ['Type', s.type],
    ['Status', <Status tone={TONE[s.status]}>{s.status}</Status>],
    ['Duration', duration(s.latency_ms)],
    ['Started', `${utcStamp(s.started_at, true)} UTC`],
  ];
  for (const [label, v] of [['Service', s.service], ['Operation', s.operation], ['Tool', s.tool], ['Agent', s.agent], ['Model', s.model]]) {
    if (v) rows.push([label as string, v]);
  }
  if (s.call_id) rows.push(['Call', <a className="ent mono" href={href('calls', s.call_id)}>{s.call_id}</a>]);
  return <Pairs className="tv-facts" rows={rows} />;
}

const attrRows = (a?: Record<string, string>): [string, ReactNode][] => Object.keys(a ?? {}).sort().map((k) => [k, a![k]]);

type Item = { url: string; type: string } | { error: string };

// Media fetches each item with the signed-in credential and shows it from a blob URL. Closing the
// panel stops the downloads still running and revokes the URLs.
function Media({ ids }: { ids: string[] }) {
  const [items, setItems] = useState<Record<string, Item>>({});
  useEffect(() => {
    let live = true;
    const urls: string[] = [];
    const stop = new AbortController();
    for (const id of ids) {
      fetchMedia(id, stop.signal).then(
        (blob) => {
          if (!live) return;
          const type = blob.type.split(';')[0].trim().toLowerCase();
          const url = URL.createObjectURL(inline(type) ? blob : new Blob([blob], { type: 'application/octet-stream' }));
          urls.push(url);
          setItems((m) => ({ ...m, [id]: { url, type } }));
        },
        (e: unknown) => {
          if (live) setItems((m) => ({ ...m, [id]: { error: e instanceof ApiError && e.status === 404 ? 'Expired' : 'Could not load' } }));
        },
      );
    }
    return () => {
      live = false;
      stop.abort();
      urls.forEach((u) => URL.revokeObjectURL(u));
    };
  }, [ids]);
  if (!ids.length) return null;
  const view = (id: string, it?: Item) => {
    if (!it) return <span className="tv-note">Loading</span>;
    if ('error' in it) return <span className="tv-note">{it.error}</span>;
    if (IMAGES.includes(it.type)) return <img src={it.url} alt={`Media ${id}`} />;
    if (it.type.startsWith('audio/')) return <audio controls src={it.url} />;
    if (it.type.startsWith('video/')) return <video controls src={it.url} />;
    return <a className="link" href={it.url} download={`media-${id}`}>Download ({it.type || 'unknown type'})</a>;
  };
  return (
    <>
      <h4 className="sd-sub">Media</h4>
      <div className="tv-media">{ids.map((id) => <Fragment key={id}>{view(id, items[id])}</Fragment>)}</div>
    </>
  );
}

const WORD = { ok: 'Success', error: 'Error', unset: 'No status' } as const;

// Attributes is a span's facts, its media, its attributes sorted by key, and its events.
function Attributes({ d }: { d: SpanDetail }) {
  const s = d.span;
  return (
    <>
      <Facts s={s} />
      <Media ids={d.media ?? NO_MEDIA} />
      {Object.keys(s.attributes ?? {}).length > 0 && (
        <>
          <h4 className="sd-sub">Span attributes</h4>
          <Pairs className="tv-attrs" rows={attrRows(s.attributes)} />
        </>
      )}
      {(s.dropped_attributes ?? 0) > 0 && (
        <p className="tv-note tv-dropped">
          {s.dropped_attributes === 1 ? '1 attribute' : `${s.dropped_attributes} attributes`} not kept: capture is off for this step
        </p>
      )}
      {(s.events ?? []).length > 0 && (
        <>
          <h4 className="sd-sub">Events</h4>
          {s.events!.map((e, i) => (
            <div key={i} className="tv-event">
              <b>{e.name}</b> <span className="muted">{utcTime(e.at)} UTC</span>
              <Pairs className="tv-attrs" rows={attrRows(e.attributes)} />
            </div>
          ))}
        </>
      )}
    </>
  );
}

// SpanStep is one span. span is the tree's row, so the chips draw at once; the detail (text, attributes,
// events, media) is read here. The scores and comments have reads of their own, so they show while the
// detail loads or when it fails.
export function SpanStep({ traceId, trace, span, tab, onTab, header = true, open }: {
  traceId: string;
  trace: TraceDetail['trace'];
  span: TraceSpan;
  tab?: StepTab;
  onTab?(tab: StepTab): void;
  header?: boolean;
  open?: StepTab[];
}): ReactElement {
  const d = useApi<SpanDetail>(`/admin/v1/traces/${encodeURIComponent(traceId)}/spans/${encodeURIComponent(span.span_id)}`);
  const data = d.data;
  const call = data?.text_format === 'call';
  // A call's text can be megabytes: parse once per answer.
  const request = useMemo(() => (call && typeof data.input === 'string' ? parseRequest(data.input) : undefined), [call, data]);
  const response = useMemo(() => (call && typeof data.output === 'string' ? parseResponse(data.output) : undefined), [call, data]);
  const own = data?.text_format === 'span';
  const wait = !data && !d.error;
  const s = data?.span;
  const err = data && s?.status === 'error' ? errorText(data) : undefined;
  const used = span.input_tokens + span.cache_read_tokens + span.cache_write_tokens + span.reasoning_tokens + span.output_tokens;
  return (
    <StepFrame icon={TYPE_ICON[span.type] ?? 'hist'} title={span.name} idChip={span.span_id} header={header} tab={tab} onTab={onTab} open={open}
      actions={span.call_id && <a className="btn out sm" href={href('calls', span.call_id)}>Open call</a>}
      meta={<>
        <span className="sd-st"><StatusIcon tone={TONE[span.status]} label={WORD[span.status]} />{WORD[span.status]}</span>
        <DurationChip ms={span.latency_ms} />
        {used > 0 && <TokensChip n={used} />}
        {span.cost_usd > 0 && <CostChip usd={span.cost_usd} />}
        <Chip>{span.type}</Chip>
        {span.model && <Chip mono>{span.model}</Chip>}
      </>}
      lead={<>
        {d.error !== undefined && <ErrorState error={d.error} onRetry={d.error instanceof ApiError && d.error.status === 404 ? undefined : d.reload} />}
        {s?.status === 'error' && (s.error_type || err) && (
          <div className="tv-err">{s.error_type && <b className="mono">{s.error_type}</b>}{err && <div>{err}</div>}</div>
        )}
        {data?.text_format === 'none' && (
          <p className="tv-none">
            {s?.sensitive ? <><Icon name="lock" size={14} />Sensitive: bobr keeps no text for this step</> : 'No text is stored for this step'}
          </p>
        )}
      </>}>
      <TextSection tab="input" parsed={request} value={own ? data.input : undefined} wait={wait} />
      <TextSection tab="output" parsed={response} value={own ? data.output : undefined} wait={wait} note={data?.truncated && 'Cut to fit 1 MiB'} />
      <StepSection tab="attributes" title="Attributes">
        {/* When the detail cannot be read, the facts the tree's row holds are still true. */}
        {data ? <Attributes d={data} /> : wait ? <div className="sd-wait" aria-busy="true" aria-label="Loading" /> : <Facts s={span} />}
      </StepSection>
      <StepSection tab="feedback" title="Feedback"><Feedback trace={trace} span={span} /></StepSection>
    </StepFrame>
  );
}

export type Step =
  | { kind: 'span'; traceId: string; trace: TraceDetail['trace']; span: TraceSpan }
  | { kind: 'call'; callId: string; traceUrl?: string };

// StepDetail is a trace's selected step: a span's own detail, or the call's for a step that went through
// bobr. A new step starts a new detail (its key), so no text or fold of the last one shows under it.
export function StepDetail({ step, ...frame }: { step: Step; tab?: StepTab; onTab?(tab: StepTab): void; header?: boolean; open?: StepTab[] }): ReactElement | null {
  return step.kind === 'call'
    ? <CallStep key={step.callId} id={step.callId} traceUrl={step.traceUrl} {...frame} />
    : <SpanStep key={step.span.span_id} traceId={step.traceId} trace={step.trace} span={step.span} {...frame} />;
}
