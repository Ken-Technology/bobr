// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One step of a trace in the step frame (calls/CallParts.tsx): a span's own detail, or the call's for a
// step that went through bobr. Its header is its tree row's: the same name, status and measures, then the
// records it ran for as linked tags (agent, operation, model, vendor) and "Open call" when a call of
// bobr's is behind it. A model step names its vendor: the one that answered a call of bobr's, after the one it
// fell back from when there is one, and for a step the app made itself the vendor of its ledger row (LedgerVendor),
// or with no such row the one registry vendor its span names (SpanVendor).
// A span shows its error first when it failed, then four tabs that show one panel at a
// time, as an open call's do (the frame and its parts are the call panel's): its input and its output in the
// format the server answers, its facts, media, attributes and events as rows, and its scores and comments. No
// panel has a title of its tab's name. The picked tab is its caller's (the address), so it stays from step to
// step for as long as the caller keeps it. A step through bobr leads with its attempts: each vendor tried,
// with how it ended.
// Span text comes from an outside app: it is only ever React text, never markup, a link or an image source.
import { Fragment, type ReactElement, type ReactNode, useEffect, useMemo, useState } from 'react';
import { ApiError } from '../../api/client';
import { count, duration, utcStamp, utcTime } from '../../lib/format';
import { useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { Chip, DurationChip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import { quote } from '../../ui/filter';
import { Section } from '../../ui/form';
import { HoverCard } from '../../ui/HoverCard';
import { Button, ErrorState, Icon } from '../../ui/kit';
import { countText } from '../../ui/listTools';
import { StatusMark } from '../../ui/StatusIcon';
import { KeyValues } from '../../ui/ValueRows';
import { errorWords } from '../calls/calls';
import { CallStep, CallView, useCall } from '../calls/CallPanel';
import { CostCell } from '../calls/CallCost';
import { AttemptModel, StepFrame, type StepHeld, StepHolder, StepSection, type StepTab, TextSection, useStepReveal } from '../calls/CallParts';
import { parseRequest, parseResponse } from '../calls/capture';
import { Feedback } from './Feedback';
import { ALL_TIME, listHref } from './list';
import { type CallNode, fetchMedia, providerOf, type SpanDetail, splitPrompt, type TraceDetail, type TraceSpan, vendorOf } from './traces';
import { fellWords, kindIcon, kindWords, rowOf, StepChips, type StepItem, StepKind, StepName, type StepRow, stepStatus, TYPE_WORD } from './TreeRow';
import './traces.css';

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);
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

// factRows are a span's own facts, as a label and its value. status is what the step's header says (stepStatus):
// the facts say the same, so a root that went on after a failed step is "Recovered" in both places, never
// "Success" under it.
function factRows(s: SpanDetail['span'], status: ReturnType<typeof stepStatus>): [string, ReactNode][] {
  const rows: [string, ReactNode][] = [
    ['Type', TYPE_WORD[s.type] ?? s.type],
    ['Status', <StatusMark {...status} word className="tv-own-st" />],
    ['Duration', duration(s.latency_ms)],
    ['Started', `${utcStamp(s.started_at, true)} UTC`],
  ];
  for (const [label, v] of [['Service', s.service], ['Operation', s.operation], ['Tool', s.tool], ['Agent', s.agent], ['Model', s.model]]) {
    if (v) rows.push([label as string, v]);
  }
  if (s.call_id) rows.push(['Call', <a className="ent mono" href={href('calls', s.call_id)}>{s.call_id}</a>]);
  return rows;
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
    <Section className="sd-part" title="Media">
      <div className="tv-media">{ids.map((id) => <Fragment key={id}>{view(id, items[id])}</Fragment>)}</div>
    </Section>
  );
}

// Attributes is a span's facts, its media, its attributes sorted by key, and its events, each as rows: a
// long key wraps in its own column and never pushes its value out of view.
function Attributes({ d, status }: { d: SpanDetail; status: ReturnType<typeof stepStatus> }) {
  const s = d.span;
  return (
    <>
      <KeyValues plain className="tv-own" rows={factRows(s, status)} />
      <Media ids={d.media ?? NO_MEDIA} />
      {Object.keys(s.attributes ?? {}).length > 0 && (
        <Section className="sd-part" title="Step attributes">
          <KeyValues className="tv-attrs" rows={attrRows(s.attributes)} />
        </Section>
      )}
      {(s.dropped_attributes ?? 0) > 0 && (
        <p className="note tv-dropped">
          <Icon name="info" size={14} />
          <span>{`${countText(s.dropped_attributes!, s.dropped_attributes!, 'attributes')} not kept: capture is off for this step`}</span>
        </p>
      )}
      {(s.events ?? []).length > 0 && (
        <Section className="sd-part" title="Events">
          {s.events!.map((e, i) => (
            <div key={i} className="tv-event">
              <b>{e.name}</b> <span className="muted">{utcTime(e.at)} UTC</span>
              {Object.keys(e.attributes ?? {}).length > 0 && <KeyValues className="tv-attrs" rows={attrRows(e.attributes)} />}
            </div>
          ))}
        </Section>
      )}
    </>
  );
}

// AddFeedback sits on the line over the Feedback panel: it shows that panel and puts the cursor in its first
// field, the score's name or the comment.
function AddFeedback(): ReactElement {
  const reveal = useStepReveal();
  const [to, setTo] = useState<{ section: Element | null }>();
  useEffect(() => {
    to?.section?.querySelector<HTMLElement>('form input:not(:disabled), form textarea:not(:disabled)')?.focus();
  }, [to]);
  return (
    <Button size="sm" variant="ghost" icon="plus" className="sd-add"
      onClick={(e) => {
        reveal('feedback');
        setTo({ section: e.currentTarget.closest('[data-step="feedback"]') });
      }}>
      Add feedback
    </Button>
  );
}

// agentTag is the agent a step ran for, as a tag. An agent has no page of its own: the tag opens the
// traces of that agent, and its card says where that leads.
function agentTag(agent: string): ReactElement {
  // A step names no range, so the link asks for All time: the trace list's own range is the last 24 hours.
  const traces = listHref({ q: `agent:${quote(agent)}`, range: ALL_TIME });
  return (
    <HoverCard key="agent" title={agent} icon="bot" label={`Agent ${agent}`} note="The agent this step ran for." links={[{ label: 'Its traces', href: traces }]}>
      <Chip href={traces} outline icon="bot">{agent}</Chip>
    </HoverCard>
  );
}

// LedgerVendor is the vendor of a step the app made itself that has a ledger row (the span's call_id), as a tag:
// the vendor that row holds, which is the one the Calls list names. The server chose it when it wrote the row, by
// the provider the span names and the model's route; the span's own name for it is not read here. No tag while the
// row is read, and none when it cannot be read or holds no vendor.
function LedgerVendor({ call }: { call: string }): ReactElement | null {
  const vendor = useCall(call).last?.vendor;
  return vendor ? <EntityLink kind="vendor" name={vendor} variant="tag" /> : null;
}

// SpanVendor is the vendor a model step with no ledger row names, as a tag. The span holds the name its
// instrumentation wrote ("fakesdk", "cloud.fake"); the tag is the registry's one vendor for it (vendorOf). It
// waits for the registry's vendors, which every vendor card on the page shares. No tag when the registry has no
// vendor for the name or more than one, or cannot be read: a tag never guesses.
function SpanVendor({ provider }: { provider: string }): ReactElement | null {
  const name = vendorOf(provider, useObjects('vendor').data);
  return name ? <EntityLink kind="vendor" name={name} variant="tag" /> : null;
}

// call is the id of the ledger row of a step the app made itself, and provider the vendor its span names, for a
// model step that has no such row.
type Ran = { agent?: string; operation?: string; model?: string; vendor?: string; call?: string; provider?: string };

// headOf is the two lines under a step's name. meta: its status in a word, then its row's measures, which go to
// the next line together when they do not fit beside a long status, so no chip is left alone on it. tags: the
// records it ran for, as linked tags in one order (agent, operation, model, vendor), then that it went through
// bobr, as a plain chip of the same line (StepKind). What type of step it is stands over both, in the tile before
// the name. The line wraps: in a narrow column a chip that does not fit beside the tags starts the next line,
// whole, and none is cut at the column's edge. A step that ran for no record has no tags line: "through bobr"
// follows its measures.
// An operation, a model and a vendor open their own cards (EntityLink); a name the registry does not have says
// so there. A call that fell back to another vendor draws both: the one tried first, an arrow, the one that
// answered, as one group named by the sentence ("Fell back from fake-a to fake-b").
function headOf(row: StepRow, o: Ran, below?: number, costDigits?: number): { meta: ReactNode; tags?: ReactNode } {
  const tagged = !!(o.agent || o.operation || o.model || o.vendor || o.call || o.provider);
  const fell = fellWords(row);
  return {
    meta: (
      <>
        <StatusMark {...stepStatus(row, below)} word className="sd-st" />
        <span className="chips">
          <StepChips row={row} all costDigits={costDigits} />
          {!tagged && <StepKind row={row} />}
        </span>
      </>
    ),
    tags: tagged && (
      <>
        {o.agent && agentTag(o.agent)}
        {o.operation && <EntityLink kind="operation" name={o.operation} variant="tag" />}
        {o.model && <EntityLink kind="model" name={o.model} variant="tag" />}
        {fell ? (
          <span className="tv-fell" role="group" aria-label={fell}>
            <EntityLink kind="vendor" name={row.fellFrom!} variant="tag" />
            <Icon name="arrow" size={12} />
            <EntityLink kind="vendor" name={row.fellTo!} variant="tag" />
          </span>
        ) : o.vendor ? <EntityLink kind="vendor" name={o.vendor} variant="tag" />
          : o.call ? <LedgerVendor call={o.call} /> : o.provider && <SpanVendor provider={o.provider} />}
        <StepKind row={row} />
      </>
    ),
  };
}

// SpanStep is one span. span is the tree's row, so the chips draw at once; the detail (text, attributes,
// events, media) is read here. The scores and comments have reads of their own, so they show while the
// detail loads or when it fails. item is the span's row in the tree, agent the agent it ran for and below
// how many steps under it failed: with them the header says what the row says, and costDigits, the tree's, has its
// cost say it too. That a step kept no text is said once, in the text's place under Input and under Output, as an
// open call says it.
export function SpanStep({ traceId, trace, span, tab, onTab, header = true, item, agent, below, costDigits }: {
  traceId: string;
  trace: TraceDetail['trace'];
  span: TraceSpan;
  tab?: StepTab;
  onTab?(tab: StepTab): void;
  header?: boolean;
  open?: StepTab[]; // not read: no section folds, each is its tab's panel
  item?: StepItem;
  agent?: string;
  below?: number;
  costDigits?: number;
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
  const row = rowOf(item ?? { kind: 'span', span, depth: 0 });
  // The step's one status, in its header and among its facts.
  const status = stepStatus(row, below);
  // On a phone the banner alone says the error: the header's red chip of the same kind is left out there, and so are
  // the rows of the output that hold the same sentence.
  const phone = usePhone();
  const headRow = phone && err !== undefined && s?.error_type === row.reason ? { ...row, reason: undefined } : row;
  const [feedback, setFeedback] = useState<number>();
  const session = useSession();
  // The Feedback section has a form to go to when a key can score or the person may comment.
  const canAdd = session.mode === 'key' || (can(session, 'change') && !trace.sensitive);
  const facts = s ?? span;
  // A read that failed is said once, by its error: the panels do not then claim there is no text. A step that
  // kept none says why where the text would be.
  const none = data?.text_format === 'none' && (
    <p className="tv-none">
      {s?.sensitive ? <><Icon name="lock" size={14} />Not stored: this step is sensitive, so bobr keeps no text of it</> : 'No text is stored for this step'}
    </p>
  );
  const empty = d.error !== undefined ? 'Not loaded.' : none || undefined;
  return (
    <StepFrame icon={kindIcon(span.type)} kind={kindWords(row)} title={<StepName row={row} />} idChip={span.span_id} idLabel="span id" header={header} tab={tab} onTab={onTab}
      actions={span.call_id && <Button size="sm" href={href('calls', span.call_id)}>Open call</Button>}
      // Its vendor is its ledger row's when it has one; else, for a model step alone, the one its span names.
      {...headOf(headRow, { agent, operation: span.operation, model: span.model, call: span.call_id || undefined,
        provider: span.type === 'generation' ? providerOf(span) : undefined }, below, costDigits)}
      lead={<>
        {d.error !== undefined && <ErrorState error={d.error} onRetry={d.error instanceof ApiError && d.error.status === 404 ? undefined : d.reload} />}
        {/* The box is for the message. A kind with no message is said once, by the red chip in the step's header. */}
        {s?.status === 'error' && err && (
          <div className="tv-err">{s.error_type && <b className="mono">{s.error_type}</b>}<div>{err}</div></div>
        )}
      </>}>
      <TextSection tab="input" parsed={request} sent={call && typeof data.input === 'string' ? data.input : undefined} value={own ? data.input : undefined} tool={span.tool} wait={wait} empty={empty} />
      <TextSection tab="output" parsed={response} sent={call && typeof data.output === 'string' ? data.output : undefined} value={own ? data.output : undefined} tool={span.tool} wait={wait} empty={empty} said={phone ? err : undefined}
        note={data?.truncated && 'Cut to fit 1 MiB'} />
      <StepSection tab="attributes" title="Attributes" count={wait ? undefined : factRows(facts, status).length + Object.keys(facts.attributes ?? {}).length}>
        {/* When the detail cannot be read, the facts the tree's row holds are still true. */}
        {data ? <Attributes d={data} status={status} /> : wait ? <div className="sd-wait" aria-busy="true" aria-label="Loading" /> : <KeyValues plain className="tv-own" rows={factRows(span, status)} />}
      </StepSection>
      <StepSection tab="feedback" title="Feedback" count={feedback} aside={canAdd && <AddFeedback />}>
        <Feedback trace={trace} span={span} onCount={setFeedback} />
      </StepSection>
    </StepFrame>
  );
}

// Attempts is the ledger of a call a step went through: each vendor attempt in order with how it ended,
// its vendor and that vendor's model, its tier (counted from 0, as the ledger and the calls screen count
// them), how long it took and what it cost, and the prompt version the call used. It folds: the line beside
// its title says how many there were, and it starts open only on a call that failed, where the attempts are
// what the step is opened for.
function Attempts({ node, ms, costDigits }: { node: CallNode; ms: number; costDigits?: number }): ReactElement {
  const prompt = splitPrompt(node.prompt);
  const n = node.attempts.length;
  const rows: [string, ReactNode][] = node.attempts.map((a, i) => [
    `Attempt ${count(i + 1)}, tier ${a.tier}`,
    <span className="sd-at">
      <StatusMark value={a.status} ended word />
      <AttemptModel vendor={a.vendor} model={a.vendor_model} />
      <span className="chips">
        {/* Why the attempt failed is red, as the step's own reason is; its time is plain. */}
        <DurationChip ms={a.latency_ms} />
        {a.error_kind && <Chip tone="fail" title={a.error_kind}>{errorWords(a.error_kind)}</Chip>}
        {a.cost_usd > 0 && <CostCell usd={a.cost_usd} digits={costDigits} />}
      </span>
    </span>,
  ]);
  if (prompt) {
    rows.push(['Prompt', <a className="ent mono" href={`${href('prompts', prompt.name)}?version=${encodeURIComponent(prompt.version)}`}>{node.prompt}</a>]);
  }
  // The call's own time, said when it is not the step's: the app's span waits a little longer than bobr works.
  const through = node.latency_ms !== ms ? `, ${duration(node.latency_ms)} in bobr` : '';
  return (
    <Section fold className="sd-sec sd-atts" title="Attempts" defaultOpen={node.status === 'error'}
      aside={<span className="sd-n">{`${countText(n, n, 'attempts')}${through}`}</span>}>
      <KeyValues plain className="sd-at-rows" rows={rows} />
    </Section>
  );
}

export type Step =
  | { kind: 'span'; traceId: string; trace: TraceDetail['trace']; span: TraceSpan; item?: StepItem; agent?: string; below?: number }
  | { kind: 'call'; callId: string; traceUrl?: string; item?: StepItem; agent?: string };

// open was the sections that start open, when they folded down one page: it is not read any more.
// costDigits is the digits after the point of the costs in the tree the step was picked in (StepChips).
type FrameProps = { tab?: StepTab; onTab?(tab: StepTab): void; header?: boolean; open?: StepTab[]; costDigits?: number };

// heldOf is what the trace knows about a step that went through bobr, for the call's frame to draw in
// place of its own: the row's name, measures and tags, "Open call" and the attempts.
function heldOf(id: string, item: StepItem, agent?: string, costDigits?: number): StepHeld {
  const row = rowOf(item);
  const node = row.node;
  return {
    icon: kindIcon(row.type), kind: kindWords(row), title: <StepName row={row} />, idChip: id, idLabel: 'call id',
    actions: <Button size="sm" href={href('calls', id)}>Open call</Button>,
    ...headOf(row, { agent, operation: node?.operation, model: node?.model, vendor: node?.attempts.at(-1)?.vendor }, undefined, costDigits),
    lead: node && <Attempts node={node} ms={row.ms} costDigits={costDigits} />,
  };
}

// HeldCall is a step that went through bobr, drawn by the call's own reader (calls/CallPanel.tsx) under
// what the trace knows about it. Until the call is read, and when it cannot be, the same header stands
// over the call's answer, so a step never loses its name.
function HeldCall({ id, traceUrl, item, agent, ...frame }: { id: string; traceUrl?: string; item: StepItem; agent?: string } & Omit<FrameProps, 'open'>): ReactElement {
  const call = useCall(id);
  const held = heldOf(id, item, agent, frame.costDigits);
  const wait = !call.last && !call.missing && !call.error;
  return (
    <StepHolder.Provider value={held}>
      {call.last ? <CallView id={id} call={call} traceUrl={traceUrl} {...frame} /> : (
        <StepFrame icon={held.icon!} title={held.title} {...frame} lead={<CallView id={id} call={call} />}>
          <TextSection tab="input" wait={wait} empty="Not loaded." />
          <TextSection tab="output" wait={wait} empty="Not loaded." />
        </StepFrame>
      )}
    </StepHolder.Provider>
  );
}

// StepDetail is a trace's selected step: a span's own detail, or the call's for a step that went through
// bobr. A new step starts a new detail (its key), so no text or format of the last one shows under it; the
// tab it opens on is the one its caller holds.
export function StepDetail({ step, open: _open, ...frame }: { step: Step } & FrameProps): ReactElement | null {
  if (step.kind === 'span') return <SpanStep key={step.span.span_id} traceId={step.traceId} trace={step.trace} span={step.span} item={step.item} agent={step.agent} below={step.below} {...frame} />;
  return step.item
    ? <HeldCall key={step.callId} id={step.callId} traceUrl={step.traceUrl} item={step.item} agent={step.agent} {...frame} />
    : <CallStep key={step.callId} id={step.callId} traceUrl={step.traceUrl} {...frame} />;
}
