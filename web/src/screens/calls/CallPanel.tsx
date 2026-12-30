// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One call's detail: its chips and tags, its attempts, its captured request and response as Input and Output,
// its attributes (the header facts and stats, the route, the tokens) and its feedback, drawn in the step frame
// (CallParts.tsx) the traces screen uses too. CallPanel is that detail in a peek: beside the call list, or
// floating over another page. Captured text comes from an outside caller: it is only ever React text, never
// markup, a link or an image source.
import { type ReactElement, type ReactNode, useContext, useMemo, useState } from 'react';
import { ApiError } from '../../api/client';
import type { CallDetail, CallRow, CaptureText, ModelThinking, ThinkingLevels } from '../../api/types';
import { count, duration, NONE, utcStamp, utcWhen } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { Chip, DurationChip, TokensChip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import { Section } from '../../ui/form';
import { Button, EmptyState, ErrorState, Icon, type IconName, IdChip, Status } from '../../ui/kit';
import { Peek } from '../../ui/Peek';
import { StatusMark } from '../../ui/StatusIcon';
import { KeyValues, ValueRows } from '../../ui/ValueRows';
import type { TenantKeyList } from '../registry/registry';
import { CallerLink } from './CallerLink';
import { CallCost, CostCell, CostValue, hasCost } from './CallCost';
import { errorWords, finishNote, pickOf, span, thinkingLine, traceLink, traceTool, zeroRetention } from './calls';
import { AttemptModel, StepFrame, StepHolder, StepSection, type StepTab, TextSection } from './CallParts';
import { CallRoute } from './CallRoute';
import { SLOW_MS, StaleChip } from './columns';
import { parseRequest, parseResponse } from './capture';
import { MediaFacts } from './MediaFacts';
import { Verdicts } from './Verdicts';
import { CallEval } from '../datasets/Dataset';

const is404 = (e: unknown) => e instanceof ApiError && e.status === 404;

type ModelOf = (a: CallRow) => ModelThinking | undefined;

// wireRepeats says that the request fields a vendor was sent ("reasoning_effort: high, thinking.type: adaptive")
// say again what the thinking line's words have said: one of their values is a word of it. A budget of tokens the
// words do not name is not a repeat.
const wireRepeats = (text: string, wire: string): boolean => {
  const words = new Set(text.toLowerCase().split(/[^a-z0-9]+/));
  return wire.split(', ').some((f) => words.has(f.slice(f.indexOf(': ') + 2).toLowerCase()));
};

// attemptNotes are the lines only the call knows about an attempt: the thinking level it ran with and what
// its vendor was sent (model is the levels route's entry for its model, absent when not known), and how it
// ended in words, the finish note of an answer or the vendor's message of a failure. null when it has neither.
// The level is said once: the request fields stand after the words only where they say more, and else are the
// line's tooltip.
function attemptNotes(a: CallRow, model?: ModelThinking): ReactNode {
  const ok = a.status === 'ok';
  const thinking = thinkingLine(a, model);
  const note = ok ? finishNote(a.finish_reason) : a.error_message;
  if (!thinking && !note) return null;
  const again = !!thinking?.wire && wireRepeats(thinking.text, thinking.wire);
  return (
    <>
      {thinking && (
        <span className="sd-at-l sd-at-th" title={again ? `Sent as ${thinking.wire}` : undefined}>
          {thinking.text}
          {thinking.wire && !again && <> <span className="mono muted">{thinking.wire}</span></>}
        </span>
      )}
      {note && <span className={ok ? 'sd-at-l sd-at-fn' : 'sd-at-l sd-at-em'}>{note}</span>}
    </>
  );
}

// whyNot is why an attempt did not answer, for the chip in its row: the error kind in words with the HTTP
// status when the vendor answered with one that is not 200 ("Rate limit (429)"), the status alone when the
// row names no kind, '' for an answer and for a failure that says neither.
function whyNot(a: CallRow): string {
  if (a.status === 'ok') return '';
  const http = a.http_status && a.http_status !== 200 ? a.http_status : undefined;
  if (a.error_kind) return `${errorWords(a.error_kind)}${http ? ` (${http})` : ''}`;
  return http ? `HTTP ${http}` : '';
}

// Attempts is the call's own ledger, the section that leads the step where no trace leads it with its own
// (traces/StepDetail.tsx draws the same section from the trace's rows, and its styles are that section's):
// one row per vendor attempt, with its status, its vendor and that vendor's model (AttemptModel), its tier (counted
// from 0, as the list counts them), how long it took (red when it was slow, as in the list, and not because it
// failed: its mark says that), why it did not answer and what it cost, then the lines only the call knows. It folds,
// and starts open: a call is opened for its attempts as often as for its text. costDigits is the call's own
// (StepProps), so the cost of a call's one attempt reads as the call's.
function Attempts({ attempts, modelOf, costDigits }: { attempts: CallRow[]; modelOf: ModelOf; costDigits?: number }): ReactElement {
  const n = attempts.length;
  const rows: [string, ReactNode][] = attempts.map((a, i) => {
    const why = whyNot(a);
    return [
      `Attempt ${count(i + 1)}, tier ${count(a.tier ?? 0)}`,
      <span className="sd-at">
        <StatusMark value={a.status} ended word />
        <AttemptModel vendor={a.vendor} model={a.vendor_model} />
        <span className="chips">
          {/* The attempt's mark says that it failed: its time is plain beside it, and red only when it was slow, by
              the list's rule. */}
          <DurationChip ms={a.latency_ms ?? 0} slowMs={SLOW_MS} />
          {why && <Chip tone={a.status === 'refused' ? 'warn' : 'fail'} title={a.error_kind || undefined}>{why}</Chip>}
          {(a.cost_usd ?? 0) > 0 && <CostCell usd={a.cost_usd ?? 0} digits={costDigits} />}
        </span>
        {attemptNotes(a, modelOf(a))}
      </span>,
    ];
  });
  return (
    <Section fold className="sd-sec sd-atts" title="Attempts" aside={<span className="sd-n">{`${count(n)} ${n === 1 ? 'attempt' : 'attempts'}`}</span>}>
      <KeyValues plain className="sd-at-rows" rows={rows} />
    </Section>
  );
}

// AttemptNotes are those lines alone, for Attributes where a trace's own section leads the step: that section
// has the attempts and not these lines. Nothing when no attempt has one.
function AttemptNotes({ attempts, modelOf }: { attempts: CallRow[]; modelOf: ModelOf }): ReactElement | null {
  const rows: [string, ReactNode][] = [];
  attempts.forEach((a, i) => {
    const notes = attemptNotes(a, modelOf(a));
    if (notes) rows.push([`Attempt ${count(i + 1)}`, <span className="sd-at">{notes}</span>]);
  });
  if (!rows.length) return null;
  return (
    <Section title="Attempt notes">
      <KeyValues plain className="sd-at-rows sd-at-notes" rows={rows} />
    </Section>
  );
}

// tokenRows are the tokens an attempt used, a row a kind: cache writes only when it wrote any.
function tokenRows(a: CallRow): [string, string][] {
  const u = a.usage ?? {};
  const writes = (u.cache_write_tokens ?? 0) + (u.cache_write_long_tokens ?? 0);
  const rows: [string, number][] = [
    ['Input', u.input_tokens ?? 0],
    ['Cached', u.cache_read_tokens ?? 0],
    ['Output', u.output_tokens ?? 0],
    ['Thinking', u.reasoning_tokens ?? 0],
  ];
  if (writes > 0) rows.push(['Cache writes', writes]);
  return rows.map(([label, n]) => [label, count(n)]);
}

// Tokens are rows, a row a kind, and under them what the vendor itself reported, folded away.
function Tokens({ a }: { a: CallRow }) {
  const raw = a.usage?.raw;
  return (
    <Section title="Tokens">
      <KeyValues plain className="ptoks" rows={tokenRows(a)} />
      {raw && (
        <Section fold defaultOpen={false} className="vusage" title="Vendor's usage">
          <ValueRows value={raw} />
        </Section>
      )}
    </Section>
  );
}

// Note is the kit's note (styles/kit-more.css, .note): an icon, a title and its sentence. pnote is this screen's
// class beside it, for where a call places it.
function Note({ icon, title, children }: { icon: IconName; title: string; children?: string }) {
  return (
    <div className="note pnote">
      <Icon name={icon} size={14} />
      <div>
        <b>{title}</b>
        {children && <>{' '}<span>{children}</span></>}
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

// TraceValue is the call's trace: its id, which a press copies (the kit's IdChip), then "Open trace", which is
// always bobr's own trace view, for a trace id of 32 lowercase hex. When the project's trace_url makes a link
// of the id (see traceLink), "Open in <tool>" sits beside it and opens that tool in a new tab: the way to
// bobr's trace stays.
function TraceValue({ id, template }: { id: string; template?: string }) {
  const external = traceLink(template, id);
  const own = /^[0-9a-f]{32}$/.test(id) ? href('traces', 't', id) : undefined;
  return (
    <div className="ptrace">
      <IdChip value={id} label="trace id" maxWidth={168} />
      {own && <a className="link" href={own}>Open trace</a>}
      {external && (
        <a className="link" href={external} target="_blank" rel="noopener noreferrer" title="Opens in a new tab">
          Open in {traceTool(template)}<Icon name="ext" size={12} />
        </a>
      )}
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
// is no text to show, in the text's place; wait is true while the text loads; sent is the text itself, for the
// JSON side.
function useCaptured(id: string, attempts: CallRow[]) {
  const sensitive = attempts.find((a) => a.sensitive);
  const kept = attempts.some((a) => a.has_capture);
  const capture = useApi<CaptureText & { truncated?: boolean }>(
    !sensitive && kept ? `/admin/v1/calls/${encodeURIComponent(id)}/capture` : null,
  );
  // Each text can be megabytes, and the list beside the peek draws it again often: parse once per answer.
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
    const gone = is404(capture.error);
    note = gone
      ? <Note icon="info" title="The text has expired">Captured text is kept for the number of days in the project's settings.</Note>
      : <ErrorState className="cerr" error={capture.error} onRetry={capture.reload} />;
  }
  const data = capture.data;
  return {
    note, wait: !note && !data,
    request: data ? request : undefined, response: data ? response : undefined,
    // The text itself, for the JSON side: what was sent and what came back, whole.
    sent: data ? { request: data.request || undefined, response: data.response || undefined } : undefined,
    truncated: !!data?.truncated,
  };
}

// factRows are a call's facts, a label and a value each, as a span's step has them: when it started, its id and its
// trace, how long it took and what it cost, its variant and its prompt, who it ran for and who called it, who paid,
// the privacy it asked for and whether it was met, and the model a pick chose. costDigits is how many digits the
// cost has after the point where a list said it first (StepProps). Its words are the cost chip's, with the whole
// amount in the tooltip of one they cut (CostValue).
function factRows(id: string, attempts: CallRow[], traceUrl?: string, costDigits?: number): [string, ReactNode][] {
  const first = attempts[0];
  const last = attempts[attempts.length - 1];
  const pick = pickOf(last);
  const trace = last.trace_id || first.trace_id;
  const cost = attempts.reduce((sum, a) => sum + (a.cost_usd ?? 0), 0);
  const rows: ([string, ReactNode] | false | undefined | '')[] = [
    first.started_at && ['Started', `${utcStamp(first.started_at, true)} UTC`],
    ['Call id', <span className="mono">{first.call_id || id}</span>],
    trace && ['Trace', <TraceValue id={trace} template={traceUrl} />],
    ['Duration', duration(span(first, last))],
    ['Cost', hasCost(cost, last.status) ? <CostValue usd={cost} digits={costDigits} /> : NONE],
    ['Variant', last.variant || 'default'],
    last.prompt_name && ['Prompt', <><EntityLink kind="prompt" name={last.prompt_name} />{last.prompt_version ? ` v${last.prompt_version}` : ''}</>],
    last.tenant && ['Tenant', <EntityLink kind="tenant" name={last.tenant} />],
    last.entity && ['Entity', last.entity],
    last.caller && ['Caller', <CallerLink name={last.caller} />],
    last.session_id && ['Session', <EntityLink kind="session" name={last.session_id} />],
    ['Paid by', last.payer === 'tenant' ? <>Tenant <KeyHint tenant={last.tenant} id={last.tenant_key_id} /></> : 'Operator'],
    // What was asked, then whether it was met: a mark and one word, not a colored word beside the mark.
    last.privacy && ['Privacy', <><span className="mono">{last.privacy}</span> <Status tone={last.privacy_met ? 'ok' : 'fail'}>{last.privacy_met ? 'met' : 'not met'}</Status></>],
    pick && ['Picked', <><EntityLink kind="model" name={pick.picked} variant="tag" />{pick.stale && <> <StaleChip row={last} /> {`${last.model} ran: the pick is no longer allowed`}</>}</>],
  ];
  return rows.filter((f): f is [string, ReactNode] => Boolean(f));
}

// factCount is how many facts a call's attributes hold, for their tab, as a span's step counts its own: the
// rows, "Left out" and a row a kind of tokens. The route, the media facts and the verdicts have reads and sections
// of their own and are not counted.
function factCount(id: string, attempts: CallRow[]): number {
  const last = attempts[attempts.length - 1];
  return factRows(id, attempts).length + (last.left_out ? 1 : 0) + tokenRows(last).length;
}

// Detail is a call's attributes: its facts as rows, the route, the tokens, the media facts and, for an evaluation
// call, its verdicts. notes are the attempts' own lines, given where a trace's section leads the step and they would
// otherwise be lost.
function Detail({ id, attempts, traceUrl, notes, costDigits }: { id: string; attempts: CallRow[]; traceUrl?: string; notes?: ReactNode; costDigits?: number }) {
  const last = attempts[attempts.length - 1];
  return (
    <>
      <KeyValues plain className="pfacts" rows={factRows(id, attempts, traceUrl, costDigits)} />
      <CallRoute attempts={attempts} />
      {notes}
      {last.left_out && <Note icon="info" title="Left out">{last.left_out}</Note>}
      <Tokens a={last} />
      <MediaFacts a={last} />
      {last.type === 'evaluation' && last.status === 'ok' && (
        <Section title="Verdicts">
          {last.sensitive
            ? <Note icon="lock" title="Not stored">{`${last.operation} is marked sensitive. bobr keeps no verdicts for it.`}</Note>
            : <Verdicts callId={last.call_id || id} />}
        </Section>
      )}
    </>
  );
}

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

// open and switching are not read: the frame (CallParts.tsx) always shows one panel under its tabs, and none folds.
// costDigits is how many digits after the point the call's cost has: the ones the list beside the call writes its
// Cost column with (CallCost.tsx's costDigits of the rows shown), so the open call says the amount its row says,
// "$0.0114" beside a row that reads "$0.0114". Without it (the call's own page, a trace's step, a call opened over a
// list it is no row of) it has the digits one cost has with no column around it.
type StepProps = { traceUrl?: string; tab?: StepTab; onTab?(tab: StepTab): void; header?: boolean; open?: StepTab[]; switching?: boolean; costDigits?: number };

// NoCall is what stands in for a call the ledger does not have: the kit's empty state, with the way back to the
// list. onBack closes the peek that holds it and keeps the list's filter; without it the button is a link to
// the list. Under a holder (a trace's step) there is no list to go back to, and the holder has its own way out.
function NoCall({ onBack }: { onBack?(): void }): ReactElement {
  const held = useContext(StepHolder);
  const back = held ? undefined : onBack ? <Button onClick={onBack}>Back to Calls</Button> : <Button href={href('calls')}>Back to Calls</Button>;
  return (
    <EmptyState gone icon="calls" title="No call with this id" action={back}>
      The ledger holds no call with this id. Check the address, or find the call in the list.
    </EmptyState>
  );
}

function CallBody({ id, attempts, traceUrl, tab, onTab, header = true, costDigits }: { id: string; attempts: CallRow[] } & StepProps) {
  const first = attempts[0];
  const last = attempts[attempts.length - 1];
  const cost = attempts.reduce((sum, a) => sum + (a.cost_usd ?? 0), 0);
  const u = last.usage ?? {};
  const used = (u.input_tokens ?? 0) + (u.cache_read_tokens ?? 0) + (u.cache_write_tokens ?? 0) + (u.cache_write_long_tokens ?? 0)
    + (u.reasoning_tokens ?? 0) + (u.output_tokens ?? 0);
  const text = useCaptured(id, attempts);
  // A trace that leads the step with its own Attempts section (StepHeld.lead) is the one place they show:
  // the call then adds none, and keeps only its own lines about them, under Attributes.
  const led = Boolean(useContext(StepHolder)?.lead);
  // The vendors' words for the thinking levels, read once for every attempt. A failed read is not shown:
  // each attempt's thinking line falls back to bobr's words.
  const levels = useApi<ThinkingLevels>('/admin/v1/thinking/levels');
  const modelOf: ModelOf = (a) => levels.data?.models.find((m) => m.name === a.model);
  // How many scores the call has, for the Feedback tab: the section that reads and draws them says (CallEval), so
  // an open call reads its scores once. Nothing while they load, and when they cannot be read.
  const [scores, setScores] = useState<number>();
  return (
    // The call's own rules sit under .sd-call, on any screen that draws a call; it is display: contents.
    <div className="sd-call">
      <StepFrame icon="calls" title={last.operation || first.call_id || id} idChip={first.call_id || id} idLabel="call id" header={header}
        tab={tab} onTab={onTab}
        lead={!led && <Attempts attempts={attempts} modelOf={modelOf} costDigits={costDigits} />}
        meta={<>
          {header && <StatusMark className="sd-st" value={last.status} word />}
          <DurationChip ms={span(first, last)} />
          {used > 0 && <TokensChip n={used} />}
          <CallCost usd={cost} status={last.status} digits={costDigits} />
        </>}
        tags={<>
          {last.operation && <EntityLink kind="operation" name={last.operation} variant="tag" />}
          {last.model && <EntityLink kind="model" name={last.model} variant="tag" />}
          {last.vendor && <EntityLink kind="vendor" name={last.vendor} variant="tag" />}
          {last.caller && <CallerLink name={last.caller} variant="tag" />}
        </>}>
        {/* Why there is no text is said where a person looks for it: in the text's place under its tab. */}
        <TextSection tab="input" parsed={text.request} sent={text.sent?.request} wait={text.wait} empty={text.note} />
        <TextSection tab="output" parsed={text.response} sent={text.sent?.response} wait={text.wait} empty={text.note}
          note={text.truncated && 'Cut to the capture size limit: the start was kept.'} />
        {/* Each tab says how much its panel holds, as on a span's step: the facts here, the scores there. */}
        <StepSection tab="attributes" title="Attributes" count={factCount(id, attempts)}>
          <Detail id={id} attempts={attempts} traceUrl={traceUrl} costDigits={costDigits} notes={led ? <AttemptNotes attempts={attempts} modelOf={modelOf} /> : undefined} />
        </StepSection>
        <StepSection tab="feedback" title="Feedback" count={scores}><CallEval key={id} id={id} attempts={attempts} onCount={setScores} /></StepSection>
      </StepFrame>
    </div>
  );
}

// CallView is a call's detail from a call already read: "No call with this id" (NoCall; onBack is its way
// back), the read's error, or the step frame. traceUrl is the project's observability.trace_url, read once by
// the screen.
export function CallView({ id, call, onBack, ...step }: { id: string; call: Call; onBack?(): void } & StepProps): ReactElement | null {
  if (call.missing) return <NoCall onBack={onBack} />;
  if (call.error) return <ErrorState error={call.error} onRetry={call.reload} />;
  if (!call.last) return null;
  // A new call starts a new detail (its key), so no fold or format of the last one shows under it.
  return <CallBody key={id} id={id} attempts={call.attempts} {...step} />;
}

// CallStep reads the call and draws it: a trace's step that went through bobr.
export function CallStep({ id, ...step }: { id: string } & StepProps): ReactElement | null {
  const call = useCall(id);
  return <CallView id={id} call={call} {...step} />;
}

// CallPanel is the call in a peek: its attempts, which a call is opened for as often as for its text, then tabs that
// show its input, its output, its attributes or its feedback: the picked tab stays while J and K move through the
// calls. Its bar is the trace peek's: the status mark, the name as the row that opened it says it (a step's name under
// a StepHolder, else the operation, else the call id), the id to copy, the start time and Copy link. onPrev, onNext and position come from a list that knows the call's place;
// without them the bar has no moves. name is what that list's row calls the call: the bar says it until the
// call is read, so a move to the next call (J, K) never shows the word "Call" in between. costDigits is that list's
// too, for a call that is one of its rows: the digits its Cost column has, which the call's cost keeps here (StepProps).
export function CallPanel({ id, traceUrl, onClose, onPrev, onNext, position, name, costDigits }: {
  id: string; traceUrl?: string; onClose(): void; onPrev?(): void; onNext?(): void; position?: string; name?: string; costDigits?: number;
}): ReactElement {
  const call = useCall(id);
  const held = useContext(StepHolder);
  const [tab, setTab] = useState<StepTab>('input');
  const first = call.attempts[0];
  const callId = first?.call_id || id;
  return (
    <Peek className="cpanel" onClose={onClose} onPrev={onPrev} onNext={onNext} position={position}
      status={call.last && <StatusMark value={call.last.status} />}
      title={<span className="cp-t">{held?.title ?? (call.last ? call.last.operation || callId : name || 'Call')}</span>}
      idChip={<IdChip value={callId} label="call id" />}
      meta={first?.started_at ? <span title="Started, UTC">{utcWhen(first.started_at, new Date())}</span> : undefined}
      link>
      <CallView id={id} call={call} traceUrl={traceUrl} header={false} tab={tab} onTab={setTab} onBack={onClose} costDigits={costDigits} />
    </Peek>
  );
}
