// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The parts of one step's detail, for a call here and for a trace's span in the traces screen: the frame
// (a header line, a line of measures, a line of linked tags, what leads the step, the jump links and the four
// folding sections) and the Input and Output sections, which draw messages as cards with a Rendered or
// JSON switch. The jump links are a nav, not tabs: every section stays on the page, and a link only brings its
// section to the top of the one box that scrolls the step. Each carries the count of what its section holds, and
// scrolling marks the link of the section being read. A frame that switches (switching) has real tabs in their
// place: one section shows, and the picked tab is its title. Text comes from an outside caller: it is only ever React
// text, never markup, a link or an image source. Rendered never shows JSON: an object is rows of keys and
// values, and a key bobr knows is said in words ("Arguments", not gen_ai.tool.call.arguments). The JSON side is
// MessageCard's and prints what was sent, with its own keys and nothing around it; nothing here indents JSON.
import { createContext, type ReactElement, type ReactNode, useCallback, useContext, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { count } from '../../lib/format';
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

type Open = Record<StepTab, boolean>;
type Counts = Partial<Record<StepTab, number>>;
interface FrameState {
  open: Open;
  setOpen(tab: StepTab, open: boolean): void;
  setCount(tab: StepTab, n: number | undefined): void;
  reveal(tab: StepTab): void;
  // In a frame that switches: the tab that shows, and the id its tabs and panels are named from.
  switching?: { at: StepTab; id: string };
}
const Frame = createContext<FrameState | null>(null);
const DEFAULT_OPEN: StepTab[] = ['input', 'output'];

// useStepReveal answers the frame's jump for a control inside a step: reveal('feedback') opens that
// section and brings it under the tabs. Outside a frame it does nothing.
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

// scroller is the nearest box around el that scrolls up and down: a panel's body, a peek's column.
function scroller(el: Element): HTMLElement | null {
  for (let p = el.parentElement; p; p = p.parentElement) {
    const flow = getComputedStyle(p).overflowY;
    if (flow === 'auto' || flow === 'scroll') return p;
  }
  return null;
}

// A section has reached the tabs when its title is within this many pixels of them.
const NEAR = 24;
// How long after a jump the scroll it made is not read as the person's own.
const QUIET_MS = 200;

// StepFrame is one step: with header, its kind's icon (kind says it in words, as the icon's tooltip), its name,
// its id (cut to its first letters by its box; the copy is whole) and the caller's actions; then its measures
// (meta), the records it ran for
// (tags, a line of linked tags), what must be read first (lead: an error, a note that no text is kept),
// the jump links and the sections (children). The links are a nav named "Step sections", each a button, as an
// address in this app is the page's and cannot name a place on it. Pressing one opens its section, brings it
// into view and calls onTab; each is a tab stop of its own, as any link is. A link shows the count its section
// gave (StepSection's count). With tab the caller keeps the picked section (in the address); without it the
// frame does. While the step scrolls, the link of the section that has reached the links is the marked one
// (aria-current), until the next press. open lists the sections that start open; the one tab names always does.
// With switching the links are tabs: a press shows that section alone, with no title of its own, and open and the
// scroll have no part in it. Every section stays mounted, so what it read, its counts and its format are kept.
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
  open?: StepTab[];
  switching?: boolean;
  children: ReactNode;
}): ReactElement {
  const held = useContext(StepHolder);
  const id = useId();
  const { header = true, tab, onTab, open = DEFAULT_OPEN, switching = false, lead, children } = props;
  const icon = held?.icon ?? props.icon;
  const kind = held?.kind ?? props.kind;
  const title = held?.title ?? props.title;
  const idChip = held?.idChip ?? props.idChip;
  const idLabel = held?.idLabel ?? props.idLabel;
  const actions = held?.actions ?? props.actions;
  const meta = held?.meta ?? props.meta;
  const tags = held?.tags ?? props.tags;
  const root = useRef<HTMLDivElement>(null);
  const [own, setOwn] = useState<StepTab>('input');
  const at = tab ?? own;
  const [shown, setShown] = useState<Open>(() => {
    const first = (t: StepTab) => open.includes(t) || t === at;
    return { input: first('input'), output: first('output'), attributes: first('attributes'), feedback: first('feedback') };
  });
  const [counts, setCounts] = useState<Counts>({});
  // The tab of the section being read, once the person scrolls; a press or a tab from outside clears it.
  const [seen, setSeen] = useState<StepTab>();
  const quiet = useRef(0);
  // A jump is one press of a tab, or a tab changed from outside: a new object each time, so the same tab
  // pressed twice jumps twice.
  const [jump, setJump] = useState<{ to: StepTab }>();
  const told = useRef(onTab);
  told.current = onTab;
  const reveal = useCallback((t: StepTab) => {
    if (switching) {
      setOwn(t);
      told.current?.(t);
      return;
    }
    setShown((s) => (s[t] ? s : { ...s, [t]: true }));
    setSeen(undefined);
    setJump({ to: t });
  }, [switching]);
  // held is how far under the top of the box a section's title stops: the box's own padding and the tabs,
  // which stay there.
  const heldBy = (box: HTMLElement) => (parseFloat(getComputedStyle(box).paddingTop) || 0) + (root.current?.querySelector<HTMLElement>('.sd-tabs')?.offsetHeight ?? 0);
  // Once the section is open, its title goes right under the tabs, which stay at the top of what scrolls:
  // under the box's own padding. Only that one box is scrolled: scrollIntoView would move every box
  // around it too, the panel's own (which slides its header out of view) and the page behind.
  useLayoutEffect(() => {
    const el = jump && root.current?.querySelector<HTMLElement>(`[data-step="${jump.to}"]`);
    const box = el && scroller(el);
    if (!el || !box) return;
    quiet.current = Date.now() + QUIET_MS;
    box.scrollTop += el.getBoundingClientRect().top - box.getBoundingClientRect().top - heldBy(box);
  }, [jump]);
  // While the box scrolls, the marked tab is the last section whose title has reached the tabs; at the
  // very end of the box it is the last section, which may be too short to reach them.
  useEffect(() => {
    const box = root.current && !switching && scroller(root.current);
    if (!box) return;
    const onScroll = () => {
      if (Date.now() < quiet.current) return;
      const line = box.getBoundingClientRect().top + heldBy(box) + NEAR;
      let now: StepTab = 'input';
      for (const t of STEP_TABS) {
        const el = root.current?.querySelector(`[data-step="${t.value}"]`);
        if (el && el.getBoundingClientRect().top <= line) now = t.value;
      }
      if (box.scrollHeight > box.clientHeight && box.scrollTop + box.clientHeight >= box.scrollHeight - 2) now = 'feedback';
      setSeen(now);
    };
    box.addEventListener('scroll', onScroll, { passive: true });
    return () => box.removeEventListener('scroll', onScroll);
  }, [switching]);
  // A tab that changes from outside (the address) opens its section too. Input is where a step starts.
  // pressed is the tab a press just jumped to, so the change that press causes does not jump again.
  const last = useRef<StepTab>('input');
  const pressed = useRef<StepTab | null>(null);
  useEffect(() => {
    if (switching || last.current === at) return;
    last.current = at;
    const done = pressed.current === at;
    pressed.current = null;
    if (!done) reveal(at);
  }, [at, reveal, switching]);
  const pick = (t: StepTab) => {
    pressed.current = t === at ? null : t;
    if (tab === undefined) setOwn(t);
    onTab?.(t);
    reveal(t);
  };
  const marked = seen ?? at;
  const setOpen = useCallback((t: StepTab, o: boolean) => setShown((s) => ({ ...s, [t]: o })), []);
  const setCount = useCallback((t: StepTab, n: number | undefined) => setCounts((c) => (c[t] === n ? c : { ...c, [t]: n })), []);
  const frame = useMemo(() => ({ open: shown, setOpen, setCount, reveal, switching: switching ? { at, id } : undefined }),
    [shown, setOpen, setCount, reveal, switching, at, id]);
  return (
    <Frame.Provider value={frame}>
      <div className="sd" ref={root}>
        <div className="sd-top">
          {header && (
            <div className="sd-h">
              <span className="sd-kind" title={kind}><Icon name={icon} /></span>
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
        {switching ? (
          <ButtonTabs className="sd-tabs" label="Step sections" controls={id} value={at} onChange={reveal}
            tabs={STEP_TABS.map((t) => ({ ...t, count: counts[t.value] }))} />
        ) : (
          /* Jump links, not tabs: every section stays visible, so nothing here is a tab or selects one. */
          <nav className="tabs btabs sd-tabs" aria-label="Step sections">
            {STEP_TABS.map((t) => (
              <button key={t.value} type="button" aria-current={t.value === marked ? 'true' : undefined}
                className={t.value === marked ? 'tab on' : 'tab'} onClick={() => pick(t.value)}>
                {t.label}
                {counts[t.value] !== undefined && <>{' '}<span className="n">{count(counts[t.value]!)}</span></>}
              </button>
            ))}
          </nav>
        )}
        <div className="sd-secs">{children}</div>
      </div>
    </Frame.Provider>
  );
}

// StepSection is one of a step's four sections. Inside a StepFrame the frame keeps it open or folded, so
// a jump link can open it; alone it folds by itself. count is how many things it holds (messages, attributes,
// scores): its link shows it, and so does its title line, in the words of countLine when given ("5
// messages"). aside sits at the right of the title line: a format switch, a copy button, "Add feedback". In a
// frame that switches it is the panel of its tab, which is its title: it draws none, and a line over what it holds
// only for a countLine or an aside.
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
  const held = frame ? { open: frame.open[tab], onOpenChange: (o: boolean) => frame.setOpen(tab, o) } : {};
  const line = countLine ?? (n === undefined ? undefined : count(n));
  const has = aside !== undefined && aside !== null && aside !== false;
  if (frame?.switching) {
    const { at, id } = frame.switching;
    return (
      <div role="tabpanel" className="sd-panel" id={`${id}-${tab}`} aria-labelledby={`${id}-${tab}-tab`} data-step={tab} hidden={at !== tab}>
        {(countLine !== undefined || has) && <div className="sd-panel-h">{countLine !== undefined && <span className="sd-n">{countLine}</span>}<span className="sd-sp" />{aside}</div>}
        {children}
      </div>
    );
  }
  return (
    <Section fold className="sd-sec" data-step={tab} title={title} {...held}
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
export function TextSection({ tab, parsed, sent, value, tool, wait, note, empty }: {
  tab: 'input' | 'output';
  parsed?: Parsed;
  sent?: string;
  value?: unknown;
  tool?: string;
  wait?: boolean;
  note?: ReactNode;
  empty?: ReactNode;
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
      body = (
        <>
          {found && <TurnCards turns={found.turns} />}
          {(!found || found.rest) && <Value value={found ? found.rest : value} tool={tool} />}
        </>
      );
    }
  } else body = empty !== undefined && typeof empty !== 'string' ? empty : <p className="sd-empty">{empty ?? `No ${tab} text.`}</p>;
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
