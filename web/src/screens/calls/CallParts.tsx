// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The parts of one step's detail, for a call here and for a trace's span in the traces screen: the frame
// (a header line, a line of measures, a line of linked tags, what leads the step, four tabs and their four
// panels) and the Input and Output panels, which draw messages as cards with a Rendered or JSON switch. The tabs
// are real tabs: one panel shows at a time, the picked tab is its title, and no panel repeats that title. Each
// tab carries the count of what its panel holds. Text comes from an outside caller: it is only ever React
// text, never markup, a link or an image source. Rendered never shows JSON: an object is rows of keys and
// values, and a key bobr knows is said in words ("Arguments", not gen_ai.tool.call.arguments). The JSON side is
// MessageCard's and prints what was sent, with its own keys and nothing around it; nothing here indents JSON.
import { createContext, type ReactElement, type ReactNode, useCallback, useContext, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { count } from '../../lib/format';
import { EntityLink } from '../../ui/EntityLink';
import { ButtonTabs, Section } from '../../ui/form';
import { Icon, IconButton, IdChip, type IconName, Segmented } from '../../ui/kit';
import { MessageCard } from '../../ui/MessageCard';
import { KeyValues, ValueRows } from '../../ui/ValueRows';
import { LIMIT, type Parsed, type Turn } from './capture';
import './calls.css';

export type StepTab = 'input' | 'output' | 'attributes' | 'feedback';
export const STEP_TABS: { value: StepTab; label: string }[] = [
  { value: 'input', label: 'Input' }, { value: 'output', label: 'Output' },
  { value: 'attributes', label: 'Attributes' }, { value: 'feedback', label: 'Feedback' },
];

// stepTabOf reads a tab from an address; anything that is not a tab is Input.
export function stepTabOf(v: string | null | undefined): StepTab {
  return STEP_TABS.find((t) => t.value === v)?.value ?? 'input';
}

type Counts = Partial<Record<StepTab, number>>;
interface FrameState {
  setCount(tab: StepTab, n: number | undefined): void;
  reveal(tab: StepTab): void;
  at: StepTab; // the tab that shows
  id: string;  // what the tabs and their panels are named from
}
const Frame = createContext<FrameState | null>(null);

// useStepReveal picks a tab for a control inside a step: reveal('feedback') shows that panel. Outside a
// frame it does nothing.
export function useStepReveal(): (tab: StepTab) => void {
  const frame = useContext(Frame);
  return frame ? frame.reveal : NO_REVEAL;
}
const NO_REVEAL = () => undefined;

// StepHeld is what the holder of a step knows about it that the step's own reader does not. A trace knows
// the name the step has in its tree, the row's measures, the records it ran for and the attempts behind it;
// the call that step went through knows only itself. A frame drawn under a StepHolder takes each part given
// here in place of its own (the lead comes before its own), so the step reads the same in the tree and in
// its detail whichever reader draws it.
export interface StepHeld {
  icon?: IconName;
  kind?: string;
  title?: ReactNode;
  idChip?: string;
  idLabel?: string;
  actions?: ReactNode;
  meta?: ReactNode;
  tags?: ReactNode;
  lead?: ReactNode;
}
export const StepHolder = createContext<StepHeld | null>(null);

// AttemptModel is what an attempt ran on, said once: the vendor's own name for the model, the whole of it the
// vendor's link, where that name starts with the vendor ("fake-a/large-1"), else the vendor's link and the name after
// it. The attempts of an open call and of a trace's step are written with it.
export function AttemptModel({ vendor, model }: { vendor?: string; model?: string }): ReactElement {
  if (vendor && model?.startsWith(`${vendor}/`)) return <EntityLink kind="vendor" name={vendor} mono>{model}</EntityLink>;
  return <>{vendor && <EntityLink kind="vendor" name={vendor} />}{model && <span className="mono muted">{model}</span>}</>;
}

// StepFrame is one step: with header, its kind's icon (kind says it in words, as the icon's tooltip), its name,
// its id (cut to its first letters by its box; the copy is whole) and the caller's actions; then its measures
// (meta), the records it ran for (tags, a line of linked tags), what must be read first (lead: an error, a
// call's attempts), the tabs and their panels (children). The tabs are the kit's, named "Step sections": a press
// or an arrow key shows that panel alone and calls onTab. A tab shows the count its panel gave (StepSection's
// count). With tab the caller keeps the picked tab (in the address, or across the calls of a list); without it
// the frame does. Every panel stays mounted, so what it read, its counts and its format are kept.
export function StepFrame(props: {
  icon: IconName;
  kind?: string; // the kind of step in words, for the icon's tooltip: "Model call, through bobr"
  title: ReactNode;
  idChip?: string;
  idLabel?: string; // what the id is, for the chip's name: "call id", "span id"
  actions?: ReactNode;
  header?: boolean;
  meta?: ReactNode;
  tags?: ReactNode;
  lead?: ReactNode;
  tab?: StepTab;
  onTab?(tab: StepTab): void;
  open?: StepTab[]; // not read: no section folds
  switching?: boolean; // not read: the frame always switches
  children: ReactNode;
}): ReactElement {
  const held = useContext(StepHolder);
  const id = useId();
  const { header = true, tab, onTab, lead, children } = props;
  const icon = held?.icon ?? props.icon;
  const kind = held?.kind ?? props.kind;
  const title = held?.title ?? props.title;
  const idChip = held?.idChip ?? props.idChip;
  const idLabel = held?.idLabel ?? props.idLabel;
  const actions = held?.actions ?? props.actions;
  const meta = held?.meta ?? props.meta;
  const tags = held?.tags ?? props.tags;
  const [own, setOwn] = useState<StepTab>('input');
  const at = tab ?? own;
  const [counts, setCounts] = useState<Counts>({});
  const told = useRef(onTab);
  told.current = onTab;
  const reveal = useCallback((t: StepTab) => {
    setOwn(t);
    told.current?.(t);
  }, []);
  const setCount = useCallback((t: StepTab, n: number | undefined) => setCounts((c) => (c[t] === n ? c : { ...c, [t]: n })), []);
  const frame = useMemo(() => ({ setCount, reveal, at, id }), [setCount, reveal, at, id]);
  return (
    <Frame.Provider value={frame}>
      <div className="sd">
        <div className="sd-top">
          {header && (
            <div className="sd-h">
              <span className="sd-kind" {...(kind ? { role: 'img', 'aria-label': kind, title: kind } : {})}><Icon name={icon} /></span>
              <h2 title={typeof title === 'string' ? title : undefined}>{title}</h2>
              {idChip && <IdChip value={idChip} label={idLabel} />}
              <span className="sd-sp" />
              {actions}
            </div>
          )}
          {meta && <div className="sd-meta">{meta}</div>}
          {tags && <div className="sd-tags">{tags}</div>}
          {held?.lead}
          {lead}
        </div>
        <ButtonTabs className="sd-tabs" label="Step sections" controls={id} value={at} onChange={reveal}
          tabs={STEP_TABS.map((t) => ({ ...t, count: counts[t.value] }))} />
        <div className="sd-secs">{children}</div>
      </div>
    </Frame.Provider>
  );
}

// StepSection is one of a step's four panels: inside a StepFrame, the panel of its tab, which is its title, so it
// draws none. count is how many things it holds (messages, attributes, scores): its tab shows it. countLine says
// it in words ("5 messages") and aside is the panel's tools (a format switch, a copy button, "Add feedback"): a
// line over what the panel holds, drawn only for one of the two. Alone, outside a frame, it is a section that
// folds under its own title, with the count and the tools on the title's line.
export function StepSection({ tab, title, aside, count: n, countLine, children }: {
  tab: StepTab;
  title: string;
  aside?: ReactNode;
  count?: number;
  countLine?: string;
  children: ReactNode;
}): ReactElement {
  const frame = useContext(Frame);
  const setCount = frame?.setCount;
  useLayoutEffect(() => {
    setCount?.(tab, n);
    return () => setCount?.(tab, undefined);
  }, [setCount, tab, n]);
  const line = countLine ?? (n === undefined ? undefined : count(n));
  const has = aside !== undefined && aside !== null && aside !== false;
  if (frame) {
    return (
      <div role="tabpanel" className="sd-panel" id={`${frame.id}-${tab}`} aria-labelledby={`${frame.id}-${tab}-tab`} data-step={tab} hidden={frame.at !== tab}>
        {(countLine !== undefined || has) && <div className="sd-panel-h">{countLine !== undefined && <span className="sd-n">{countLine}</span>}<span className="sd-sp" />{aside}</div>}
        {children}
      </div>
    );
  }
  return (
    <Section fold className="sd-sec" data-step={tab} title={title}
      aside={(line !== undefined || has) && <>{line !== undefined && <span className="sd-n">{line}</span>}<span className="sd-sp" />{aside}</>}>
      {children}
    </Section>
  );
}

const META: Partial<Record<Turn['kind'], string>> = { tool_call: 'Tool call', tool_result: 'Tool result', thinking: 'Thinking' };

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);

// A turn of a span's own messages carries the message as it was sent, for the JSON side and for the keys
// a card draws under its text (tool_calls, tool_call_id, finish_reason).
type SentTurn = Turn & { raw?: Obj };

// jsonOf is text as the JSON object or list it holds, else undefined.
function jsonOf(text: string): object | undefined {
  const t = text.trim();
  if (!t.startsWith('{') && !t.startsWith('[')) return undefined;
  try {
    const v: unknown = JSON.parse(t);
    return v !== null && typeof v === 'object' ? v : undefined;
  } catch {
    return undefined;
  }
}

// sentOf is a turn as a message of the call: the message itself when the turn kept it, else one built in
// the shape bobr keeps a call in, a lowercase role with its content, its content parts or its tool calls.
function sentOf(t: SentTurn): unknown {
  if (t.raw) return t.raw;
  const role = t.role.toLowerCase();
  const value = jsonOf(t.text) ?? t.text;
  if (t.kind === 'tool_call') return { role, tool_calls: [{ name: t.name, arguments: value }] };
  if (t.kind === 'thinking') return { role, content: [{ type: 'thinking', text: t.text }] };
  return t.name ? { role, name: t.name, content: value } : { role, content: value };
}

// TurnCards draws a call's turns: a card each, a tool call's arguments and a tool result as rows of keys
// and values (text that is no JSON object stays text), and thinking folded away. A turn of a span's own
// messages also shows the keys the message carried beside its text. json draws every turn as its card's
// JSON side: the message as it was sent.
export function TurnCards({ turns, json }: { turns: Turn[]; json?: boolean }): ReactElement {
  return (
    <>
      {turns.map((t: SentTurn, i) => {
        if (t.kind === 'thinking' && !json) {
          return <Section key={i} fold defaultOpen={false} className="sd-think" title="Thinking"><div>{t.text}</div></Section>;
        }
        return <MessageCard key={i} role={t.role} name={t.name} meta={META[t.kind]} text={t.text} format={json ? 'json' : 'text'} raw={json ? sentOf(t) : t.raw} />;
      })}
    </>
  );
}

const isMessages = (v: unknown): v is Obj[] =>
  Array.isArray(v) && v.length > 0 && v.every((m) => isObj(m) && typeof m.role === 'string' && 'content' in m);
// A message with no content (null: it only called tools) has no text.
const contentText = (c: unknown): string => (c === null || c === undefined ? '' : typeof c === 'string' ? c : JSON.stringify(c));
const turnOf = (m: Obj): SentTurn => ({
  role: m.role as string, kind: 'text', name: typeof m.name === 'string' ? m.name : undefined, text: contentText(m.content), raw: m,
});

// messagesOf finds the messages in a span's own input or output: the value itself when it is a list of
// { role, content }, else each of its keys that holds such a list. Each turn keeps its message (raw).
// rest is what is left, for rows. undefined when the value holds no messages.
export function messagesOf(value: unknown): { turns: Turn[]; rest?: Obj } | undefined {
  if (isMessages(value)) return { turns: value.map(turnOf) };
  if (!isObj(value)) return undefined;
  const turns: Turn[] = [];
  const rest: Obj = {};
  for (const [k, v] of Object.entries(value)) {
    if (isMessages(v)) turns.push(...v.map(turnOf));
    else rest[k] = v;
  }
  if (!turns.length) return undefined;
  return Object.keys(rest).length ? { turns, rest } : { turns };
}

// WORDS says the keys a step's text arrives under in words: the attributes bobr reads as a span's text
// (internal/otlp/span_attrs.go) and the two it writes itself on a failed step's output. A key not listed
// here is shown as it was sent.
const WORDS: Record<string, string> = {
  'bobr.input': 'Input', 'bobr.output': 'Output', 'input.value': 'Input', 'output.value': 'Output',
  'traceloop.entity.input': 'Input', 'traceloop.entity.output': 'Output', 'mlflow.spanInputs': 'Input', 'mlflow.spanOutputs': 'Output',
  'langfuse.observation.input': 'Input', 'langfuse.trace.input': 'Input', 'langfuse.observation.output': 'Output', 'langfuse.trace.output': 'Output',
  'gen_ai.system_instructions': 'System instructions', 'gen_ai.input.messages': 'Messages', 'gen_ai.output.messages': 'Messages',
  'gen_ai.tool.definitions': 'Tools', 'gen_ai.tool.call.arguments': 'Arguments', 'gen_ai.tool.call.result': 'Result',
  'ai.toolCall.args': 'Arguments', 'ai.toolCall.result': 'Result', 'ai.prompt': 'Prompt', 'ai.prompt.messages': 'Messages',
  'ai.response.text': 'Answer', 'ai.response.object': 'Answer', 'ai.response.toolCalls': 'Tool calls',
  'gen_ai.retrieval.query.text': 'Query', 'gen_ai.retrieval.documents': 'Documents', 'retrieval.query': 'Query', 'retrieval.documents': 'Documents',
  status_message: 'Status message', exceptions: 'Exceptions',
};
// The keys a tool's run arrives under: its card is the tool's, not a message's.
const TOOL_KEYS = new Set(['gen_ai.tool.call.arguments', 'gen_ai.tool.call.result', 'ai.toolCall.args', 'ai.toolCall.result']);

// worded is an object's keys in words, each with its value. Two keys with one word keep their own names,
// so no row hides another.
function worded(value: Obj): [string, unknown][] {
  const keys = Object.keys(value);
  const word = (k: string) => (Object.hasOwn(WORDS, k) ? WORDS[k] : k);
  return keys.map((k) => [keys.filter((o) => word(o) === word(k)).length > 1 ? k : word(k), value[k]]);
}

// asText is a value as the text a card holds: text as it is, an object or a list as JSON, which the card
// draws as rows, and a number or yes and no in its own letters.
const asText = (v: unknown): string | null => (v === null || v === undefined ? null : typeof v === 'string' ? v : typeof v === 'object' ? JSON.stringify(v) : String(v));

// Value draws a span's own input or output with no messages in it. A value under one key bobr knows is a
// card named by that key's word, or the tool's card with "Arguments" or "Result" beside its name; any
// other object is rows, its keys in words; text is text.
function Value({ value, tool }: { value: unknown; tool?: string }): ReactElement {
  const keys = isObj(value) ? Object.keys(value) : [];
  if (isObj(value) && keys.length === 1 && Object.hasOwn(WORDS, keys[0])) {
    const word = WORDS[keys[0]];
    const text = asText(value[keys[0]]);
    return tool && TOOL_KEYS.has(keys[0])
      ? <MessageCard role="tool" name={tool} meta={word} text={text} />
      : <MessageCard role={word} text={text} />;
  }
  if (!isObj(value) || !keys.length) return <div className="sd-rows"><ValueRows value={value} /></div>;
  return <KeyValues plain className="sd-rows" rows={worded(value).map(([k, v]) => [k, <ValueRows value={v} />])} />;
}

// unsaid is a failed step's output without the rows that only say its error again (said): the status message and
// an exception's message, where it is that same sentence. An exception keeps its type, its time and its trace.
// undefined when nothing else is left.
function unsaid(value: unknown, said?: string): unknown {
  if (!said || !isObj(value)) return value;
  const left: Obj = {};
  for (const [k, v] of Object.entries(value)) {
    if (k === 'status_message' && v === said) continue;
    if (k !== 'exceptions' || !Array.isArray(v)) { left[k] = v; continue; }
    const list = v.map((e: unknown) => (isObj(e) && e.message === said ? Object.fromEntries(Object.entries(e).filter(([f]) => f !== 'message')) : e))
      .filter((e) => !isObj(e) || Object.keys(e).length > 0);
    if (list.length) left[k] = list;
  }
  return Object.keys(left).length ? left : undefined;
}

// CopyAll copies a whole section: the JSON it holds, on one line as a call sends it, or the text when the
// section is text. Its icon and its name say "Copied" for a moment, to a screen reader too; it is left out
// where the browser gives the page no clipboard.
function CopyAll({ what, text }: { what: string; text: string }): ReactElement | null {
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard;
  if (!clipboard?.writeText) return null;
  const copy = () => {
    void clipboard.writeText(text).then(() => {
      setCopied(true);
      clearTimeout(timer.current);
      timer.current = setTimeout(() => setCopied(false), 2000);
    }, () => undefined);
  };
  return (
    <>
      <IconButton icon={copied ? 'check' : 'copy'} label={copied ? 'Copied' : `Copy ${what}`} className="sd-copy" onClick={copy} />
      <span className="sr" aria-live="polite">{copied ? 'Copied' : ''}</span>
    </>
  );
}

type Format = 'rendered' | 'json';
const FORMATS: { value: Format; label: string }[] = [{ value: 'rendered', label: 'Rendered' }, { value: 'json', label: 'JSON' }];

// TextSection is a step's Input or Output. parsed is a call's text as capture.ts reads it: turns as
// cards, or text it could not read, as sent; sent is that text itself, which the JSON side then prints
// whole in place of one card a turn. value is a span's own object: its messages as cards and the rest in
// words (Value above); tool names the tool when the step is a tool's run. wait holds the place while the
// text loads; note sits under the text (the server cut it); empty is what the section says with no text
// to show ("No input text." by default; a caller whose read failed says that instead, once, and passes
// what is true here: a word, or the note itself). The format switch shows when there are messages or an object to
// switch; the copy button beside it copies the whole section. The section counts its messages for its tab.
// said is the error the step already says over its tabs: the rendered rows of value leave it out (unsaid), and
// the JSON side and the copy hold the whole of value.
export function TextSection({ tab, parsed, sent, value, tool, wait, note, empty, said }: {
  tab: 'input' | 'output';
  parsed?: Parsed;
  sent?: string;
  value?: unknown;
  tool?: string;
  wait?: boolean;
  note?: ReactNode;
  empty?: ReactNode;
  said?: string;
}): ReactElement {
  const [format, setFormat] = useState<Format>('rendered');
  const title = tab === 'input' ? 'Input' : 'Output';
  const has = value !== null && value !== undefined;
  const found = useMemo(() => (has ? messagesOf(value) : undefined), [has, value]);
  const turns = parsed && 'turns' in parsed ? parsed.turns : undefined;
  // The call's text as the JSON it is, for the JSON side; text that is no JSON object is not offered there.
  const whole = useMemo(() => (turns && sent ? jsonOf(sent) : undefined), [turns, sent]);
  const json = format === 'json';
  const cards = (turns ?? found?.turns)?.filter((t) => t.kind !== 'thinking').length;
  const nothing = empty !== undefined && typeof empty !== 'string' ? empty : <p className="sd-empty">{empty ?? `No ${tab} text.`}</p>;
  let body: ReactNode;
  let copy: string | undefined;
  if (wait) body = <div className="sd-wait" aria-busy="true" aria-label="Loading" />;
  else if (parsed && 'raw' in parsed) {
    copy = parsed.raw || undefined;
    body = (
      <>
        {parsed.raw ? <MessageCard role={tab === 'input' ? 'request' : 'response'} text={parsed.raw} format="code" /> : <p className="sd-empty">Empty.</p>}
        {parsed.cut && <p className="sd-empty">Cut at {count(LIMIT)} characters.</p>}
      </>
    );
  } else if (turns) {
    if (turns.length) copy = sent ?? JSON.stringify(turns.map(sentOf));
    if (!turns.length) body = <p className="sd-empty">Empty.</p>;
    else if (json && whole) body = <MessageCard role={tab === 'input' ? 'request' : 'response'} text={null} raw={whole} format="json" />;
    else body = <TurnCards turns={turns} json={json} />;
  } else if (has) {
    copy = typeof value === 'string' ? value : JSON.stringify(value);
    if (json) body = <MessageCard role={tab} text={null} raw={value} format="json" />;
    else {
      const rows = unsaid(found ? found.rest : value, said);
      body = (
        <>
          {found && <TurnCards turns={found.turns} />}
          {rows !== undefined && <Value value={rows} tool={tool} />}
          {!found && rows === undefined && nothing}
        </>
      );
    }
  } else body = nothing;
  // JSON is offered for messages and for an object or a list: text and a bare number read the same both ways.
  const switchable = !wait && (turns ? turns.length > 0 : !parsed && has && typeof value === 'object');
  return (
    <StepSection tab={tab} title={title} count={cards || undefined} countLine={cards ? `${count(cards)} ${cards === 1 ? 'message' : 'messages'}` : undefined}
      aside={(switchable || copy !== undefined) && !wait && (
        <>
          {switchable && <Segmented<Format> className="sd-fmt" label={`${title} format`} value={format} options={FORMATS} onChange={setFormat} />}
          {copy !== undefined && <CopyAll what={tab} text={copy} />}
        </>
      )}>
      {body}
      {note && <p className="sd-empty">{note}</p>}
    </StepSection>
  );
}
