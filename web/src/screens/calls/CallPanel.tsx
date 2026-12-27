// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One call's detail: its chips, its captured request and response as Input and Output, its attributes
// (the header facts and stats, the route, the timeline of vendor attempts, the tokens) and its feedback,
// drawn in the step frame (CallParts.tsx) the traces screen uses too. CallPanel is that detail in a side
// panel. Captured text comes from an outside caller: it is only ever React text, never markup, a link or
// an image source.
import { type ReactElement, type ReactNode, useId, useMemo, useState } from 'react';
import { ApiError } from '../../api/client';
import type { CallDetail, CallRow, CaptureText, ModelThinking, ThinkingLevels } from '../../api/types';
import { duration, money, tokens, utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { Chip, CostChip, DurationChip, TokensChip } from '../../ui/Chip';
import { Button, EmptyState, ErrorState, Icon, type IconName, Kbd, Panel, Pill, Status } from '../../ui/kit';
import { StatusIcon } from '../../ui/StatusIcon';
import { ValueRows } from '../../ui/ValueRows';
import { tierName } from '../registry/Load';
import type { TenantKeyList } from '../registry/registry';
import { errorWords, finishNote, pickOf, span, statusOf, thinkingLine, traceLink, zeroRetention } from './calls';
import { StepFrame, StepSection, type StepTab, TextSection } from './CallParts';
import { CallRoute } from './CallRoute';
import { parseRequest, parseResponse } from './capture';
import { MediaFacts } from './MediaFacts';
import { Verdicts } from './Verdicts';
import { CallEval } from '../datasets/Dataset';

const is404 = (e: unknown) => e instanceof ApiError && e.status === 404;

// Attempt is one vendor attempt: its route entry, how it ended, the thinking level it ran with and what
// its vendor was sent (model is the levels route's entry for its model, absent when not known), and its cost.
function Attempt({ a, model }: { a: CallRow; model?: ModelThinking }) {
  const ok = a.status === 'ok';
  let line: string;
  if (ok) line = `Answered in ${duration(a.latency_ms ?? 0)}`;
  else if (a.status === 'refused') line = a.error_kind ? `Refused: ${errorWords(a.error_kind)}` : 'Refused';
  else {
    const http = a.http_status && a.http_status !== 200 ? ` (${a.http_status})` : '';
    line = `${a.error_kind ? errorWords(a.error_kind) : 'Failed'}${http} after ${duration(a.latency_ms ?? 0)}`;
  }
  const note = ok ? finishNote(a.finish_reason) : a.error_message;
  const thinking = thinkingLine(a, model);
  return (
    <div className="at">
      <span className={ok ? 'nd ok' : 'nd x'}><Icon name={ok ? 'check' : 'x'} size={12} /></span>
      <div>
        <div className="t1">
          {a.vendor} <span className="mono muted vm">{a.vendor_model}</span> <span className="tr">{tierName(a.tier ?? 0)}</span>
        </div>
        <div className="t2">{line}</div>
        {thinking && (
          <div className="t2 th">
            {thinking.text}
            {thinking.wire && <> <span className="mono muted">{thinking.wire}</span></>}
          </div>
        )}
        {note && <div className={ok ? 't2 fn' : 't2 em'}>{note}</div>}
      </div>
      <div className="t3">{money(a.cost_usd ?? 0)}</div>
    </div>
  );
}

function Tokens({ a }: { a: CallRow }) {
  const u = a.usage ?? {};
  const writes = (u.cache_write_tokens ?? 0) + (u.cache_write_long_tokens ?? 0);
  const boxes: [string, number][] = [
    ['Input', u.input_tokens ?? 0],
    ['Cached', u.cache_read_tokens ?? 0],
    ['Output', u.output_tokens ?? 0],
    ['Thinking', u.reasoning_tokens ?? 0],
  ];
  if (writes > 0) boxes.push(['Cache writes', writes]);
  return (
    <div className="tk">
      <div className="toks">
        {boxes.map(([label, n]) => <div key={label}><small>{label}</small><b>{tokens(n)}</b></div>)}
      </div>
      {u.raw && (
        <details className="vusage">
          <summary>Vendor's usage</summary>
          <ValueRows value={u.raw} />
        </details>
      )}
    </div>
  );
}

function Note({ icon, title, children }: { icon: IconName; title: string; children?: string }) {
  return (
    <div className="ns">
      <Icon name={icon} size={14} />
      <div>
        <b>{title}</b>
        {children && <span className="muted">{children}</span>}
      </div>
    </div>
  );
}

// KeyHint shows a tenant key as its id and, when the tenant's key list still has it, its hint.
// It never shows more: the list holds no key. A tenant named "." or ".." is a path segment: the
// browser drops it from the path, and the read would reach another route (".." reaches the API
// keys). Its list is not read, so the id shows alone.
function KeyHint({ tenant, id }: { tenant?: string; id?: string }) {
  const readable = !!id && !!tenant && tenant !== '.' && tenant !== '..';
  const list = useApi<TenantKeyList>(readable ? `/admin/v1/tenants/${encodeURIComponent(tenant)}/keys` : null, { limit: 500 });
  if (!id) return null;
  // Loading, a failed or not yet built list, and a revoked key (no longer listed) all show the id alone.
  const key = list.error ? undefined : list.data?.keys?.find((k) => k.id === id);
  return <span className="mono">{key ? `key ${id}, hint ...${key.hint}` : `key ${id}`}</span>;
}

// TraceLine is the call's trace id, a Copy button when the browser has a clipboard, and "Open trace":
// a new tab at the project's trace_url when it makes a link of the id (see traceLink), else bobr's own
// trace view for a trace id of 32 lowercase hex.
function TraceLine({ id, template }: { id: string; template?: string }) {
  const [copied, setCopied] = useState(false);
  const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard;
  const external = traceLink(template, id);
  const own = !external && /^[0-9a-f]{32}$/.test(id) ? href('traces', 't', id) : undefined;
  return (
    <div className="ptrace">
      <span>Trace</span>
      <span className="mono">{id}</span>
      {clipboard?.writeText && (
        <Button
          size="xs" variant="ghost" icon={copied ? 'check' : 'copy'} aria-label="Copy trace id"
          onClick={() => clipboard.writeText(id).then(() => setCopied(true), () => undefined)}
        >
          {copied ? 'Copied' : 'Copy'}
        </Button>
      )}
      {external && <a href={external} target="_blank" rel="noopener noreferrer">Open trace</a>}
      {own && <a href={own}>Open trace</a>}
    </div>
  );
}

// noText says why a call that is not sensitive kept no text. The gateway keeps text only for an
// answer, so a call that failed or was refused says how it ended, not that capture was off.
function noText(last: CallRow): string {
  if (last.status === 'ok') return 'Capture was off for this call.';
  const why = last.error_kind ? `: ${errorWords(last.error_kind)}` : '';
  return last.status === 'refused' ? `The call was refused${why}.` : `The call failed${why}.`;
}

// useCaptured asks for the text only when no attempt is sensitive and one kept text. note says why there
// is no text to show; wait is true while the text loads.
function useCaptured(id: string, attempts: CallRow[]) {
  const sensitive = attempts.find((a) => a.sensitive);
  const kept = attempts.some((a) => a.has_capture);
  const capture = useApi<CaptureText & { truncated?: boolean }>(
    !sensitive && kept ? `/admin/v1/calls/${encodeURIComponent(id)}/capture` : null,
  );
  // Each text can be megabytes, and the list behind the panel draws it again often: parse once per answer.
  const request = useMemo(() => parseRequest(capture.data?.request ?? ''), [capture.data]);
  const response = useMemo(() => parseResponse(capture.data?.response ?? ''), [capture.data]);
  let note: ReactNode;
  if (sensitive) {
    note = (
      <Note icon="lock" title="Not stored">
        {zeroRetention(sensitive)
          ? 'This call required zero retention. bobr keeps tokens, cost and timing for it, but never the request or response text.'
          : `${sensitive.operation} is marked sensitive. bobr keeps tokens, cost and timing for it, but never the request or response text.`}
      </Note>
    );
  } else if (!kept) {
    note = <Note icon="info" title="No text was kept">{noText(attempts[attempts.length - 1])}</Note>;
  } else if (capture.error) {
    note = is404(capture.error)
      ? <Note icon="info" title="The text has expired">Captured text is kept for the number of days in the project's settings.</Note>
      : <ErrorState className="cerr" error={capture.error} onRetry={capture.reload} />;
  }
  const data = capture.data;
  return { note, wait: !note && !data, request: data ? request : undefined, response: data ? response : undefined, truncated: !!data?.truncated };
}

// Detail is a call's attributes: when and who, the trace, the stats, the route, each vendor attempt, the
// tokens, the media facts and, for an evaluation call, its verdicts.
function Detail({ id, attempts, traceUrl }: { id: string; attempts: CallRow[]; traceUrl?: string }) {
  const first = attempts[0];
  const last = attempts[attempts.length - 1];
  const traceId = last.trace_id || first.trace_id;
  const cost = attempts.reduce((sum, a) => sum + (a.cost_usd ?? 0), 0);
  const pick = pickOf(last);
  // The vendors' words for the thinking levels, read once for every attempt. A failed read is not shown:
  // each attempt's thinking line falls back to bobr's words.
  const levels = useApi<ThinkingLevels>('/admin/v1/thinking/levels');
  const modelOf = (a: CallRow) => levels.data?.models.find((m) => m.name === a.model);
  return (
    <>
      <div className="pmeta">
        {first.started_at && <span>{`${utcStamp(first.started_at, true)} UTC`}</span>}
        <span className="mono">{first.call_id || id}</span>
        {last.tenant && <span>Tenant <span className="mono">{last.tenant}</span></span>}
        {last.entity && <span>Entity <span className="mono">{last.entity}</span></span>}
        {last.payer === 'tenant'
          ? <span>Paid by tenant <KeyHint tenant={last.tenant} id={last.tenant_key_id} /></span>
          : <span>Paid by operator</span>}
        {last.privacy && (
          <span>
            Privacy <span className="mono">{last.privacy}</span> <Status tone={last.privacy_met ? 'ok' : 'fail'}>{last.privacy_met ? 'met' : 'not met'}</Status>
          </span>
        )}
        {pick && (
          <span>
            Picked <span className="mono">{pick.picked}</span>
            {pick.stale && <> <Pill tone="amber" title={`${last.model} ran: the pick is no longer allowed`}>stale</Pill></>}
          </span>
        )}
      </div>
      {traceId && <TraceLine id={traceId} template={traceUrl} />}
      <div className="pstats">
        <div><small>Cost</small><b>{money(cost)}</b></div>
        <div><small>Latency</small><b>{duration(span(first, last))}</b></div>
        <div>
          <small>Variant</small>
          <b>{last.variant || 'default'}</b>
          {last.prompt_name && <span className="pv">prompt {last.prompt_name} v{last.prompt_version}</span>}
        </div>
      </div>
      <CallRoute attempts={attempts} />
      <h3 className="ps-h">Attempts</h3>
      <div className="att">{attempts.map((a, i) => <Attempt key={a.id || i} a={a} model={modelOf(a)} />)}</div>
      {last.left_out && <Note icon="info" title="Left out">{last.left_out}</Note>}
      <h3 className="ps-h">Tokens</h3>
      <Tokens a={last} />
      <MediaFacts a={last} />
      {last.type === 'evaluation' && last.status === 'ok' && (
        <>
          <h3 className="ps-h">Verdicts</h3>
          {last.sensitive
            ? <Note icon="lock" title="Not stored">{`${last.operation} is marked sensitive. bobr keeps no verdicts for it.`}</Note>
            : <Verdicts callId={last.call_id || id} />}
        </>
      )}
    </>
  );
}

const ALL: StepTab[] = ['input', 'output', 'attributes', 'feedback'];

// useCall reads one call: its attempts in order, the last one, and whether no call has the id.
export function useCall(id: string): { attempts: CallRow[]; last: CallRow | undefined; missing: boolean; error?: unknown; reload(): void } {
  const detail = useApi<CallDetail>(`/admin/v1/calls/${encodeURIComponent(id)}`);
  const attempts = detail.data?.attempts ?? [];
  return {
    attempts, last: attempts[attempts.length - 1],
    missing: Boolean((detail.data && !attempts.length) || is404(detail.error)), error: detail.error, reload: detail.reload,
  };
}
export type Call = ReturnType<typeof useCall>;

type StepProps = { traceUrl?: string; tab?: StepTab; onTab?(tab: StepTab): void; header?: boolean; open?: StepTab[] };

function CallBody({ id, attempts, traceUrl, tab, onTab, header = true, open }: { id: string; attempts: CallRow[] } & StepProps) {
  const first = attempts[0];
  const last = attempts[attempts.length - 1];
  const st = statusOf(last);
  const cost = attempts.reduce((sum, a) => sum + (a.cost_usd ?? 0), 0);
  const u = last.usage ?? {};
  const used = (u.input_tokens ?? 0) + (u.cache_read_tokens ?? 0) + (u.cache_write_tokens ?? 0) + (u.cache_write_long_tokens ?? 0)
    + (u.reasoning_tokens ?? 0) + (u.output_tokens ?? 0);
  const text = useCaptured(id, attempts);
  return (
    // The call's own rules sit under .calls-page; sd-call is display: contents.
    <div className="calls-page sd-call">
      <StepFrame icon="calls" title={<span className="mono">{last.operation}</span>} idChip={first.call_id || id} header={header}
        tab={tab} onTab={onTab} open={open} lead={text.note}
        meta={<>
          {header && <span className="sd-st"><StatusIcon tone={st.tone} label={st.text} />{st.text}</span>}
          <DurationChip ms={span(first, last)} />
          {used > 0 && <TokensChip n={used} />}
          <CostChip usd={cost} />
          {last.model && <Chip mono>{last.model}</Chip>}
          {last.vendor && <Chip>{last.vendor}</Chip>}
        </>}>
        <TextSection tab="input" parsed={text.request} wait={text.wait} />
        <TextSection tab="output" parsed={text.response} wait={text.wait}
          note={text.truncated && 'Cut to the capture size limit: the start was kept.'} />
        <StepSection tab="attributes" title="Attributes"><Detail id={id} attempts={attempts} traceUrl={traceUrl} /></StepSection>
        <StepSection tab="feedback" title="Feedback"><CallEval key={id} id={id} attempts={attempts} /></StepSection>
      </StepFrame>
    </div>
  );
}

// CallView is a call's detail from a call already read: "No call with this id.", the read's error, or
// the step frame. traceUrl is the project's observability.trace_url, read once by the screen.
export function CallView({ id, call, ...step }: { id: string; call: Call } & StepProps): ReactElement | null {
  if (call.missing) return <EmptyState title="No call with this id." />;
  if (call.error) return <ErrorState error={call.error} onRetry={call.reload} />;
  if (!call.last) return null;
  // A new call starts a new detail (its key), so no tab, fold or format of the last one shows under it.
  return <CallBody key={id} id={id} attempts={call.attempts} {...step} />;
}

// CallStep reads the call and draws it: a trace's step that went through bobr.
export function CallStep({ id, ...step }: { id: string } & StepProps): ReactElement | null {
  const call = useCall(id);
  return <CallView id={id} call={call} {...step} />;
}

// CallPanel is the call in a side panel, named by its operation, with every section open: a call is
// opened for its attempts and route as often as for its text.
export function CallPanel({ id, traceUrl, onClose }: { id: string; traceUrl?: string; onClose(): void }): ReactElement {
  const call = useCall(id);
  const titleId = useId();
  const st = call.last && statusOf(call.last);
  return (
    <Panel
      className="cpanel"
      aria-labelledby={titleId}
      onClose={onClose}
      actions={<Kbd className="hide-phone">Esc</Kbd>}
      title={
        <span id={titleId} className="cp-t">
          {call.last ? <><span className="mono">{call.last.operation}</span><Status tone={st!.tone}>{st!.text}</Status></> : 'Call'}
        </span>
      }
    >
      <CallView id={id} call={call} traceUrl={traceUrl} header={false} open={ALL} />
    </Panel>
  );
}
