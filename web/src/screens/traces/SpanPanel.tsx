// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The side panel of one span: its error first when it failed, its facts, its text in the format
// the server answers, its media, its attributes and its events. Span text comes from an outside app:
// it is only ever React text, never markup, a link or an image source.
import { Fragment, type ReactNode, useEffect, useState } from 'react';
import { ApiError } from '../../api/client';
import { duration, utcStamp, utcTime } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { ErrorState, Icon, Kbd, Panel, Status } from '../../ui/kit';
import { ValueRows } from '../../ui/ValueRows';
import { LIMIT, type Parsed, parseRequest, parseResponse } from '../calls/capture';
import { Feedback } from './Feedback';
import { fetchMedia, type SpanDetail, type TraceDetail, type TraceSpan } from './traces';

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

// Turns is a call's request or response as capture.ts reads it.
function Turns({ label, parsed }: { label: string; parsed: Parsed }) {
  return (
    <section>
      <h3>{label}</h3>
      {'raw' in parsed ? (
        <>
          <pre className="tv-pre mono">{parsed.raw}</pre>
          {parsed.cut && <p className="tv-note">Cut at {LIMIT.toLocaleString('en-US')} characters.</p>}
        </>
      ) : parsed.turns.map((t, i) => (
        <div key={i} className="tv-turn">
          <span className="tv-role">{t.role}</span>
          {t.kind !== 'text' && <span className="tv-role">{t.kind.replace('_', ' ')}{t.name && <> <span className="mono">{t.name}</span></>}</span>}
          {t.text}
        </div>
      ))}
    </section>
  );
}

// Fields is a span's own input or output, in rows of its keys and values.
function Fields({ label, value }: { label: string; value: unknown }) {
  if (value === null || value === undefined) return null;
  return <section><h3>{label}</h3><div className="tv-rows"><ValueRows value={value} /></div></section>;
}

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
    <section>
      <h3>Media</h3>
      <div className="tv-media">{ids.map((id) => <Fragment key={id}>{view(id, items[id])}</Fragment>)}</div>
    </section>
  );
}

function Body({ d }: { d: SpanDetail }) {
  const s = d.span;
  const err = s.status === 'error' ? errorText(d) : undefined;
  return (
    <>
      {s.status === 'error' && (s.error_type || err) && (
        <div className="tv-err">{s.error_type && <b className="mono">{s.error_type}</b>}{err && <div>{err}</div>}</div>
      )}
      <Facts s={s} />
      {d.text_format === 'none' && (
        <p className="tv-none">
          {s.sensitive ? <><Icon name="lock" size={14} />Sensitive: bobr keeps no text for this step</> : 'No text is stored for this step'}
        </p>
      )}
      {d.text_format === 'call' && typeof d.input === 'string' && <Turns label="Input" parsed={parseRequest(d.input)} />}
      {d.text_format === 'call' && typeof d.output === 'string' && <Turns label="Output" parsed={parseResponse(d.output)} />}
      {d.text_format === 'span' && <><Fields label="Input" value={d.input} /><Fields label="Output" value={d.output} /></>}
      {d.truncated && <p className="tv-note">Cut to fit 1 MiB</p>}
      <Media ids={d.media ?? NO_MEDIA} />
      {Object.keys(s.attributes ?? {}).length > 0 && <section><h3>Attributes</h3><Pairs className="tv-attrs" rows={attrRows(s.attributes)} /></section>}
      {(s.dropped_attributes ?? 0) > 0 && (
        <p className="tv-note tv-dropped">
          {s.dropped_attributes === 1 ? '1 attribute' : `${s.dropped_attributes} attributes`} not kept: capture is off for this step
        </p>
      )}
      {(s.events ?? []).length > 0 && (
        <section>
          <h3>Events</h3>
          {s.events!.map((e, i) => (
            <div key={i} className="tv-event">
              <b>{e.name}</b> <span className="muted">{utcTime(e.at)} UTC</span>
              <Pairs className="tv-attrs" rows={attrRows(e.attributes)} />
            </div>
          ))}
        </section>
      )}
    </>
  );
}

export function SpanPanel({ traceId, trace, span, onClose }: { traceId: string; trace: TraceDetail['trace']; span: TraceSpan; onClose(): void }) {
  const d = useApi<SpanDetail>(`/admin/v1/traces/${encodeURIComponent(traceId)}/spans/${encodeURIComponent(span.span_id)}`);
  let body: ReactNode = <div className="tv-wait" aria-busy="true" aria-label="Loading" />;
  if (d.error) body = <ErrorState error={d.error} onRetry={d.error instanceof ApiError && d.error.status === 404 ? undefined : d.reload} />;
  else if (d.data) body = <Body d={d.data} />;
  // The scores and comments have reads of their own, so they show while the detail loads or when it fails.
  return (
    <Panel className="tv-panel" title={span.name} onClose={onClose} actions={<Kbd className="hide-phone">Esc</Kbd>}>
      {body}
      <Feedback trace={trace} span={span} />
    </Panel>
  );
}
