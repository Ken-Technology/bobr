// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The parts of one step's detail, for a call here and for a trace's span in the traces screen: the frame
// (a header line, chips, what leads the step, the jump tabs and the four folding sections) and the Input
// and Output sections, which draw messages as cards with a Rendered or JSON switch. Text comes from an
// outside caller: it is only ever React text, never markup, a link or an image source. The JSON side is
// MessageCard's; nothing here indents JSON.
import { createContext, type ReactElement, type ReactNode, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { count } from '../../lib/format';
import { ButtonTabs, Section } from '../../ui/form';
import { Icon, IdChip, type IconName, Segmented } from '../../ui/kit';
import { MessageCard } from '../../ui/MessageCard';
import { ValueRows } from '../../ui/ValueRows';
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
const Frame = createContext<{ open: Open; setOpen(tab: StepTab, open: boolean): void } | null>(null);
const DEFAULT_OPEN: StepTab[] = ['input', 'output'];

// scroller is the nearest box around el that scrolls up and down: a panel's body, a peek's column.
function scroller(el: Element): HTMLElement | null {
  for (let p = el.parentElement; p; p = p.parentElement) {
    const flow = getComputedStyle(p).overflowY;
    if (flow === 'auto' || flow === 'scroll') return p;
  }
  return null;
}

// StepFrame is one step: with header, its kind's icon, its name, its id and the caller's actions; then
// its chips (meta), what must be read first (lead: an error, a note that no text is kept), the tabs and
// the sections (children). The tabs jump: pressing one opens its section, brings it into view and calls
// onTab. With tab the caller keeps the picked tab (in the address); without it the frame does. open
// lists the sections that start open; the one tab names always does.
export function StepFrame({ icon, title, idChip, actions, header = true, meta, lead, tab, onTab, open = DEFAULT_OPEN, children }: {
  icon: IconName;
  title: ReactNode;
  idChip?: string;
  actions?: ReactNode;
  header?: boolean;
  meta?: ReactNode;
  lead?: ReactNode;
  tab?: StepTab;
  onTab?(tab: StepTab): void;
  open?: StepTab[];
  children: ReactNode;
}): ReactElement {
  const root = useRef<HTMLDivElement>(null);
  const [own, setOwn] = useState<StepTab>('input');
  const at = tab ?? own;
  const [shown, setShown] = useState<Open>(() => {
    const first = (t: StepTab) => open.includes(t) || t === at;
    return { input: first('input'), output: first('output'), attributes: first('attributes'), feedback: first('feedback') };
  });
  // A jump is one press of a tab, or a tab changed from outside: a new object each time, so the same tab
  // pressed twice jumps twice.
  const [jump, setJump] = useState<{ to: StepTab }>();
  const reveal = (t: StepTab) => {
    setShown((s) => (s[t] ? s : { ...s, [t]: true }));
    setJump({ to: t });
  };
  // Once the section is open, its title goes right under the tabs, which stay at the top of what scrolls:
  // under the box's own padding. Only that one box is scrolled: scrollIntoView would move every box
  // around it too, the panel's own (which slides its header out of view) and the page behind.
  useLayoutEffect(() => {
    const el = jump && root.current?.querySelector<HTMLElement>(`[data-step="${jump.to}"]`);
    const box = el && scroller(el);
    if (!el || !box) return;
    const tabs = root.current?.querySelector<HTMLElement>('.sd-tabs');
    const held = (parseFloat(getComputedStyle(box).paddingTop) || 0) + (tabs?.offsetHeight ?? 0);
    box.scrollTop += el.getBoundingClientRect().top - box.getBoundingClientRect().top - held;
  }, [jump]);
  // A tab that changes from outside (the address) opens its section too. Input is where a step starts.
  // pressed is the tab a press just jumped to, so the change that press causes does not jump again.
  const last = useRef<StepTab>('input');
  const pressed = useRef<StepTab | null>(null);
  useEffect(() => {
    if (last.current === at) return;
    last.current = at;
    const done = pressed.current === at;
    pressed.current = null;
    if (!done) reveal(at);
  }, [at]);
  const pick = (t: StepTab) => {
    pressed.current = t === at ? null : t;
    if (tab === undefined) setOwn(t);
    onTab?.(t);
    reveal(t);
  };
  const frame = useMemo(() => ({ open: shown, setOpen: (t: StepTab, o: boolean) => setShown((s) => ({ ...s, [t]: o })) }), [shown]);
  return (
    <Frame.Provider value={frame}>
      <div className="sd" ref={root}>
        <div className="sd-top">
          {header && (
            <div className="sd-h">
              <span className="sd-kind"><Icon name={icon} /></span>
              <h2>{title}</h2>
              {idChip && <IdChip value={idChip} />}
              <span className="sd-sp" />
              {actions}
            </div>
          )}
          {meta && <div className="sd-meta">{meta}</div>}
          {lead}
        </div>
        <ButtonTabs className="sd-tabs" label="Step" value={at} tabs={STEP_TABS} onChange={pick} />
        <div className="sd-secs">{children}</div>
      </div>
    </Frame.Provider>
  );
}

// StepSection is one of a step's four sections. Inside a StepFrame the frame keeps it open or folded, so
// a tab can open it; alone it folds by itself.
export function StepSection({ tab, title, aside, children }: { tab: StepTab; title: string; aside?: ReactNode; children: ReactNode }): ReactElement {
  const frame = useContext(Frame);
  const held = frame ? { open: frame.open[tab], onOpenChange: (o: boolean) => frame.setOpen(tab, o) } : {};
  return <Section fold className="sd-sec" data-step={tab} title={title} aside={aside} {...held}>{children}</Section>;
}

const META: Partial<Record<Turn['kind'], string>> = { tool_call: 'Tool call', tool_result: 'Tool result', thinking: 'Thinking' };

// TurnCards draws a call's turns: a card each, a tool call's arguments and a tool result as code exactly
// as sent, and thinking folded away. json draws every turn as its card's JSON side.
export function TurnCards({ turns, json }: { turns: Turn[]; json?: boolean }): ReactElement {
  return (
    <>
      {turns.map((t, i) => {
        if (t.kind === 'thinking' && !json) {
          return <details key={i} className="sd-think"><summary>Thinking</summary><div>{t.text}</div></details>;
        }
        const format = json ? 'json' : t.kind === 'tool_call' || t.kind === 'tool_result' ? 'code' : 'text';
        return <MessageCard key={i} role={t.role} name={t.name} meta={META[t.kind]} text={t.text} format={format} />;
      })}
    </>
  );
}

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);
const isMessages = (v: unknown): v is Obj[] =>
  Array.isArray(v) && v.length > 0 && v.every((m) => isObj(m) && typeof m.role === 'string' && 'content' in m);
const turnOf = (m: Obj): Turn => ({
  role: m.role as string, kind: 'text', name: typeof m.name === 'string' ? m.name : undefined,
  text: typeof m.content === 'string' ? m.content : JSON.stringify(m.content),
});

// messagesOf finds the messages in a span's own input or output: the value itself when it is a list of
// { role, content }, else each of its keys that holds such a list. rest is what is left, for rows.
// undefined when the value holds no messages.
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

type Format = 'rendered' | 'json';
const FORMATS: { value: Format; label: string }[] = [{ value: 'rendered', label: 'Rendered' }, { value: 'json', label: 'JSON' }];

// TextSection is a step's Input or Output. parsed is a call's text as capture.ts reads it: turns as
// cards, or text it could not read, as sent. value is a span's own object: its messages as cards and the
// rest as rows of keys and values. wait holds the place while the text loads; note sits under the text
// (the server cut it). The format switch shows when there are messages or a value to switch.
export function TextSection({ tab, parsed, value, wait, note }: {
  tab: 'input' | 'output';
  parsed?: Parsed;
  value?: unknown;
  wait?: boolean;
  note?: ReactNode;
}): ReactElement {
  const [format, setFormat] = useState<Format>('rendered');
  const title = tab === 'input' ? 'Input' : 'Output';
  const has = value !== null && value !== undefined;
  const found = useMemo(() => (has ? messagesOf(value) : undefined), [has, value]);
  // The JSON side's text: a value that is text already stays that text, not text in quotes.
  const whole = useMemo(() => (!has ? '' : typeof value === 'string' ? value : JSON.stringify(value)), [has, value]);
  const turns = parsed && 'turns' in parsed ? parsed.turns : undefined;
  const json = format === 'json';
  let body: ReactNode;
  if (wait) body = <div className="sd-wait" aria-busy="true" aria-label="Loading" />;
  else if (parsed && 'raw' in parsed) {
    body = (
      <>
        {parsed.raw ? <MessageCard role={tab === 'input' ? 'request' : 'response'} text={parsed.raw} format="code" /> : <p className="sd-empty">Empty.</p>}
        {parsed.cut && <p className="sd-empty">Cut at {count(LIMIT)} characters.</p>}
      </>
    );
  } else if (turns) body = turns.length ? <TurnCards turns={turns} json={json} /> : <p className="sd-empty">Empty.</p>;
  else if (has && json) body = <MessageCard role={tab} text={whole} format="json" />;
  else if (has) {
    body = (
      <>
        {found && <TurnCards turns={found.turns} />}
        {(!found || found.rest) && <div className="sd-rows"><ValueRows value={found ? found.rest : value} /></div>}
      </>
    );
  } else body = <p className="sd-empty">{`No ${tab} text.`}</p>;
  const switchable = !wait && (turns ? turns.length > 0 : !parsed && has);
  return (
    <StepSection tab={tab} title={title}
      aside={switchable && <Segmented<Format> className="sd-fmt" label={`${title} format`} value={format} options={FORMATS} onChange={setFormat} />}>
      {body}
      {note && <p className="sd-empty">{note}</p>}
    </StepSection>
  );
}
