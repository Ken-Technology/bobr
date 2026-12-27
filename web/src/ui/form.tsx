// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The form kit: the inputs every create and edit form is built from, styled by styles/form.css. Extra
// props go to the root element. Inside Field, the id, aria-describedby and aria-invalid Field sets go
// to the input itself, so the label names what a person types in.
import {
  type HTMLAttributes,
  type KeyboardEvent,
  type MouseEvent,
  type ReactElement,
  type ReactNode,
  type SelectHTMLAttributes,
  type TextareaHTMLAttributes,
  createElement,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { createPortal, flushSync } from 'react-dom';
import { count, decimal } from '../lib/format';
import { Chip } from './Chip';
import { Button, Icon, IconButton } from './kit';
import { NoteField } from './NoteField';
import '../styles/form.css';

function cx(...names: (string | false | null | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// The props that name and describe a control: a wrapper passes them to its input.
type Named = Pick<HTMLAttributes<HTMLElement>, 'id' | 'aria-describedby' | 'aria-invalid' | 'aria-label' | 'aria-labelledby'>;

function named<P extends Named>(p: P) {
  const { id, 'aria-describedby': describedBy, 'aria-invalid': invalid, 'aria-label': label, 'aria-labelledby': labelledBy, ...rest } = p;
  return [{ id, describedBy, invalid: invalid === true || invalid === 'true', label, labelledBy }, rest] as const;
}

function ids(...list: (string | false | undefined)[]): string | undefined {
  return list.filter(Boolean).join(' ') || undefined;
}

// FOCUSABLE finds what Tab can reach inside an element.
const FOCUSABLE = 'a[href], button:not(:disabled), input:not(:disabled):not([type="hidden"]), select:not(:disabled), ' +
  'textarea:not(:disabled), [tabindex]:not([tabindex="-1"])';

function focusables(root: Element | null): HTMLElement[] {
  return root ? [...root.querySelectorAll<HTMLElement>(FOCUSABLE)].filter((el) => !el.closest('[hidden]')) : [];
}

// Switch turns one setting on or off at once, with its label and an optional one-line hint beside it.
export function Switch({ checked, onChange, label, hint, disabled, className, ...props }: {
  checked: boolean;
  onChange(v: boolean): void;
  label: string;
  hint?: string;
  disabled?: boolean;
} & Omit<HTMLAttributes<HTMLDivElement>, 'onChange'>): ReactElement {
  const [a, rest] = named(props);
  const auto = useId();
  const id = a.id ?? auto;
  return (
    <div {...rest} className={cx('swt-row', className)}>
      <button
        type="button"
        role="switch"
        id={id}
        className="swt"
        aria-checked={checked}
        aria-label={a.label}
        aria-labelledby={a.labelledBy}
        aria-describedby={ids(a.describedBy, hint && `${id}-hint`)}
        aria-invalid={a.invalid || undefined}
        disabled={disabled}
        onClick={() => onChange(!checked)}
      />
      <span className="swt-t">
        <label htmlFor={id}>{label}</label>
        {hint && <small id={`${id}-hint`}>{hint}</small>}
      </span>
    </div>
  );
}

// NOT_SET is how every kit field says a value nobody set: a select with nothing picked, the first choice of a
// ThinkingSelect. A form that names an empty choice of its own uses the same words.
export const NOT_SET = 'Not set';

// Select is a native select for a short, fixed list of choices. value '' shows the placeholder (NOT_SET
// when the caller names none), unless an option has the value '' (an "All of them" choice): then it shows
// that option. A value that is not among the options (one the server added later, or the CLI wrote) shows
// as an extra option, "embedding (not in this list)", so the select never claims the first option is set.
// An option may name a group: options that follow each other under one name are drawn under it, as the
// browser draws a group of options, and one with no group stands alone.
export function Select<T extends string>({ value, options, onChange, placeholder, disabled, className, ...rest }: {
  value: T | '';
  options: { value: T; label: string; disabled?: boolean; group?: string }[];
  // NoInfer: T comes from value and options, so a state setter passes as onChange.
  onChange(v: NoInfer<T>): void;
  placeholder?: string;
  disabled?: boolean;
} & Omit<SelectHTMLAttributes<HTMLSelectElement>, 'value' | 'defaultValue' | 'onChange' | 'multiple'>): ReactElement {
  const empty = value === '' && !options.some((o) => o.value === '');
  // runs are the options in order, those that follow each other under one group's name together.
  const runs: { group?: string; options: typeof options }[] = [];
  for (const o of options) {
    const last = runs[runs.length - 1];
    if (o.group && last?.group === o.group) last.options.push(o);
    else runs.push({ group: o.group, options: [o] });
  }
  const option = (o: (typeof options)[number]) => <option key={o.value} value={o.value} disabled={o.disabled}>{o.label}</option>;
  return (
    <select {...rest} className={cx('input', 'sel-in', empty && 'sel-ph', className)} value={value} disabled={disabled}
      onChange={(e) => onChange(e.target.value as T)}>
      {empty && <option value="" disabled hidden>{placeholder ?? NOT_SET}</option>}
      {value !== '' && !options.some((o) => o.value === value) && <option value={value}>{value} (not in this list)</option>}
      {runs.map((r) => (r.group
        ? <optgroup key={`${r.group} ${r.options[0].value}`} label={r.group}>{r.options.map(option)}</optgroup>
        : option(r.options[0])))}
    </select>
  );
}

// readNumber reads what a person typed: null for nothing yet ('', '-', '.'), undefined when it is
// too long to be a number.
function readNumber(text: string): number | null | undefined {
  if (/^-?\.?$/.test(text)) return null;
  const n = Number(text);
  return Number.isFinite(n) ? n + 0 : undefined; // + 0 turns -0 into 0
}

// A number shows as a plain decimal, never with an exponent: 0.0000001, not 1e-7, which no key could edit.
const showNumber = (v: number | null) => (v === null || !Number.isFinite(v) ? '' : decimal(v));
const decimals = (n: number) => (decimal(n).split('.')[1] ?? '').length;

// NumberField is a number with its unit after it ("tokens", "USD", "a minute"). Empty is null, and it
// never reports NaN: it takes only digits, a leading minus and, unless integer, one point. A value
// outside min..max is kept and marked invalid, not clamped. above is an exclusive lower bound, for
// "more than 0" (a limit, a price, a weight): a value at or below it is marked invalid the same way.
// The arrow keys step it by step, within the bounds. prefix is drawn inside the field before the number
// ("$"), as unit is after it. readOnly only shows the value: its text can be selected and copied, and no
// key changes it.
export function NumberField({ value, onChange, unit, prefix, min, max, above, step, integer, placeholder, disabled, readOnly, className, ...props }: {
  value: number | null;
  onChange(v: number | null): void;
  unit?: string;
  prefix?: string;
  min?: number;
  max?: number;
  above?: number;
  step?: number;
  integer?: boolean;
  placeholder?: string;
  disabled?: boolean;
  readOnly?: boolean;
} & Omit<HTMLAttributes<HTMLDivElement>, 'onChange' | 'prefix'>): ReactElement {
  const [a, rest] = named(props);
  const auto = useId();
  const id = a.id ?? auto;
  const field = useRef<HTMLInputElement>(null);
  const [text, setText] = useState(() => showNumber(value));
  // The typed text stays while it reads as the value ("1." or "-"); a value from outside replaces it.
  const shown = readNumber(text) === value ? text : showNumber(value);
  const out = value !== null && ((min !== undefined && value < min) || (max !== undefined && value > max) ||
    (above !== undefined && value <= above) || (!!integer && !Number.isInteger(value)));
  const bad = a.invalid || out;

  const type = (raw: string) => {
    const t = raw.replace(/\s/g, '');
    if (!(integer ? /^-?\d*$/ : /^-?\d*\.?\d*$/).test(t)) return;
    const n = readNumber(t);
    if (n === undefined) return;
    setText(t);
    if (n !== value) onChange(n);
  };
  const stepBy = (dir: 1 | -1) => {
    const s = step ?? 1;
    const from = value ?? 0;
    const n = Math.min(max ?? Infinity, Math.max(min ?? -Infinity, Number((from + dir * s).toFixed(Math.max(decimals(s), decimals(from))))));
    if (dir < 0 && above !== undefined && n <= above) return;
    setText(showNumber(n));
    if (n !== value) onChange(n);
  };

  return (
    <div {...rest} className={cx('numf', bad && 'bad', disabled && 'off', readOnly && 'ro', className)} onMouseDown={(e) => {
      rest.onMouseDown?.(e);
      // A press on the prefix or the unit goes to the input.
      if (e.target === field.current || disabled) return;
      e.preventDefault();
      field.current?.focus();
    }}>
      {prefix && <span className="numf-u pre" id={`${id}-pre`}>{prefix}</span>}
      <input
        ref={field}
        id={id}
        type="text"
        role="spinbutton"
        // A phone's number pad has no minus sign, so it shows only for a number that cannot be negative.
        inputMode={(min ?? above ?? -1) >= 0 ? (integer ? 'numeric' : 'decimal') : undefined}
        autoComplete="off"
        aria-valuenow={value ?? undefined}
        aria-valuemin={min}
        aria-valuemax={max}
        aria-label={a.label}
        aria-labelledby={a.labelledBy}
        aria-describedby={ids(a.describedBy, prefix && `${id}-pre`, unit && `${id}-unit`)}
        aria-invalid={bad || undefined}
        value={shown}
        placeholder={placeholder}
        disabled={disabled}
        readOnly={readOnly}
        onChange={(e) => type(e.target.value)}
        onBlur={() => setText(showNumber(value))}
        onKeyDown={(e) => {
          if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
          e.preventDefault();
          if (!readOnly) stepBy(e.key === 'ArrowUp' ? 1 : -1);
        }}
      />
      {unit && <span className="numf-u" id={`${id}-unit`}>{unit}</span>}
    </div>
  );
}

// TextArea is a text area that grows with its text, from rows lines (default 3) to most of the
// screen. mono sets the code font, for templates, code and other exact text.
export function TextArea({ value, onChange, rows = 3, mono, placeholder, disabled, className, ...rest }: {
  value: string;
  onChange(v: string): void;
  rows?: number;
  mono?: boolean;
  placeholder?: string;
  disabled?: boolean;
} & Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, 'value' | 'defaultValue' | 'onChange' | 'rows'>): ReactElement {
  const ref = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    const el = ref.current!;
    el.style.height = '';
    // A hidden text area measures 0: it keeps the height its rows give it.
    if (el.scrollHeight > el.clientHeight) el.style.height = `${el.scrollHeight}px`;
  }, [value, rows]);
  return (
    <textarea {...rest} ref={ref} rows={rows} className={cx('input', 'ta-grow', mono && 'mono', className)} value={value}
      placeholder={placeholder} disabled={disabled} spellCheck={mono ? false : rest.spellCheck}
      onChange={(e) => onChange(e.target.value)} />
  );
}

// Section is one titled block of a form or of a detail: its title, a line that says what the fields are
// for, then the fields. title is text or a node (a name in the code font, a word with a Term). aside sits
// right of the title, for a count, a reset button, a format switch or a copy button. With fold the title is
// a button that hides and shows the hint and the body; the body stays drawn while closed, so a field keeps
// what was typed. defaultOpen (true) is the first state; open makes the caller the keeper of the state, told
// of each press through onOpenChange.
//
// number draws the section as a step: its place among the numbered sections around it, in a small disc
// before the title. The stylesheet counts (a CSS counter), so a step that is not drawn takes no number, and
// no caller writes a digit. The count starts over in each sheet, dialog and drawer; on a page, the element
// around the steps carries the class fsec-steps.
//
// foldNote says what a closed fold holds ("2 set"), in a small chip after its title. It is drawn only while
// the fold is closed, and it describes the title's button without being part of its name.
//
// problem says something is wrong in the section: true, or the problem's own text. A fold with a problem is
// open, from the draw that sets it (so its field can be seen and take the focus in that same draw), and stays
// open while the problem is set: a press does not close it over one. Once the problem is gone it stays open
// until a press. A problem that is text is said in a red line over the fields, in a section that does not fold
// too. A caller that keeps the state (open) is told through onOpenChange that the fold opened.
//
// A fold opens inside a read-only form too. A disabled fieldset (the object editor's, for a reader who may
// not edit) turns every button inside it off, so there the title is a button by role, which no fieldset
// reaches: what the fold holds can always be read.
export function Section({ title, hint, aside, fold, defaultOpen = true, open, onOpenChange, number, foldNote, problem, children, className, ...rest }: {
  title: ReactNode;
  hint?: ReactNode;
  aside?: ReactNode;
  fold?: boolean;
  defaultOpen?: boolean;
  open?: boolean;
  onOpenChange?(open: boolean): void;
  number?: boolean;
  foldNote?: ReactNode;
  problem?: boolean | string;
  children: ReactNode;
} & Omit<HTMLAttributes<HTMLElement>, 'title'>): ReactElement {
  const id = useId();
  const root = useRef<HTMLElement>(null);
  const [own, setOwn] = useState(defaultOpen);
  const wrong = problem !== undefined && problem !== false && problem !== '';
  // Opened while drawing, not in an effect: an editor puts the focus in the field in a layout effect of this draw.
  if (fold && wrong && !own) setOwn(true);
  // A caller that keeps the state hears of it once per problem, after the draw.
  const told = useRef(false);
  const tell = useRef(onOpenChange);
  tell.current = onOpenChange;
  useEffect(() => {
    if (!fold || !wrong) told.current = false;
    else if (!told.current && open === false) {
      told.current = true;
      tell.current?.(true);
    }
  }, [fold, wrong, open]);
  // held: a disabled fieldset around the section holds its buttons off. Read after each draw, before the
  // browser paints, as the editor turns its fieldset off and on (while a check runs).
  const [held, setHeld] = useState(false);
  useLayoutEffect(() => {
    if (!fold) return;
    const off = !!root.current?.closest('fieldset:disabled');
    if (off !== held) setHeld(off);
  });
  const shown = !fold || wrong || (open ?? own);
  const toggle = () => {
    if (wrong) return;
    if (open === undefined) setOwn(!shown);
    onOpenChange?.(!shown);
  };
  const noted = fold && !shown && foldNote !== undefined && foldNote !== null && foldNote !== false && foldNote !== '';
  const press = {
    className: 'fsec-tg', 'aria-expanded': shown, 'aria-controls': `${id}-body`, 'aria-describedby': noted ? `${id}-note` : undefined, onClick: toggle,
  };
  const inside = (
    <>
      <Icon name="chev" size={14} />
      {title}
    </>
  );
  return (
    <section {...rest} ref={root} className={cx('fsec', fold && 'fold', !shown && 'closed', number && 'numbered', className)} aria-labelledby={id}>
      <div className="fsec-h">
        <h3 id={id}>
          {!fold ? title : held ? (
            <span {...press} role="button" tabIndex={0} onKeyDown={(e) => {
              if (e.key !== 'Enter' && e.key !== ' ') return;
              // Space would scroll the form.
              e.preventDefault();
              toggle();
            }}>
              {inside}
            </span>
          ) : <button type="button" {...press}>{inside}</button>}
        </h3>
        {noted && <Chip size="sm" id={`${id}-note`} className="fsec-note">{foldNote}</Chip>}
        {aside}
      </div>
      {hint && <div className="fsec-d" hidden={!shown}>{hint}</div>}
      <div id={`${id}-body`} className="fsec-body" hidden={!shown}>
        {typeof problem === 'string' && problem !== '' && <div className="field-err fsec-err" role="alert">{problem}</div>}
        {children}
      </div>
    </section>
  );
}

// ButtonTabs are underline tabs that switch a view in place (kit's Tabs are links that change the
// address). The arrow keys, Home and End move between them. Tabs wider than their row scroll sideways
// inside it, never the page, and the picked one is kept in view. controls names the panels: tab v is
// `${controls}-${v}-tab` and controls the element `${controls}-${v}`, which the caller draws as
// <div role="tabpanel" id={`${controls}-${v}`} aria-labelledby={`${controls}-${v}-tab`}>.
// A tab's count (how many things its view holds) is drawn after its label as a page tab's is: faint, in the
// tab's color on the picked tab, and no number for a zero or for a tab that gives none.
export function ButtonTabs<T extends string>({ value, tabs, onChange, label, controls, className, ...rest }: {
  value: T;
  tabs: { value: T; label: string; count?: number }[];
  onChange(v: NoInfer<T>): void;
  label: string;
  controls?: string;
} & Omit<HTMLAttributes<HTMLDivElement>, 'onChange'>): ReactElement {
  // With a value no tab has, the first tab is the one Tab reaches.
  const on = tabs.some((t) => t.value === value) ? value : tabs[0]?.value;
  const strip = useRef<HTMLDivElement>(null);
  // Tabs wider than their row scroll sideways inside it (form.css): the picked one is brought into view
  // there, with room for a bit of the next, and the page itself never moves.
  useLayoutEffect(() => {
    const row = strip.current;
    const tab = row?.querySelector<HTMLElement>('[aria-selected="true"]');
    if (!row || !tab || row.scrollWidth <= row.clientWidth) return;
    const r = row.getBoundingClientRect();
    const t = tab.getBoundingClientRect();
    if (t.right > r.right) row.scrollLeft += t.right - r.right + 24;
    else if (t.left < r.left) row.scrollLeft -= r.left - t.left + 24;
    if (row.scrollLeft < 0) row.scrollLeft = 0;
  }, [value]);
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const at = tabs.findIndex((t) => t.value === on);
    const moves: Partial<Record<string, number>> = { ArrowRight: at + 1, ArrowLeft: at - 1, Home: 0, End: tabs.length - 1 };
    const to = moves[e.key];
    if (to === undefined || !tabs.length) return;
    e.preventDefault();
    const i = (to + tabs.length) % tabs.length;
    onChange(tabs[i].value);
    e.currentTarget.querySelectorAll<HTMLElement>('[role="tab"]')[i]?.focus();
  };
  return (
    <div {...rest} ref={strip} role="tablist" aria-label={label} className={cx('tabs', 'btabs', className)} onKeyDown={onKeyDown}>
      {tabs.map((t) => (
        <button key={t.value} type="button" role="tab" aria-selected={t.value === value} tabIndex={t.value === on ? 0 : -1}
          id={controls && `${controls}-${t.value}-tab`} aria-controls={controls && `${controls}-${t.value}`}
          className={cx('tab', t.value === value && 'on')} onClick={() => onChange(t.value)}>
          {t.label}
          {!!t.count && <>{' '}<span className="n">{count(t.count)}</span></>}
        </button>
      ))}
    </div>
  );
}

// Dialog is a centered modal for a short question or task. Focus moves into it (the first field, else
// the first action, never a link or a Term in its text) and stays there; Escape and the close button call onClose, and focus goes back to
// what opened it. Full screen on a phone. size sm fits a confirm, md (default) a short form.
export function Dialog({ title, onClose, children, actions, size = 'md', className, ...rest }: {
  title: ReactNode;
  onClose(): void;
  children: ReactNode;
  actions?: ReactNode;
  size?: 'sm' | 'md';
} & Omit<HTMLAttributes<HTMLDivElement>, 'title'>): ReactElement {
  const ref = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);
  close.current = onClose;
  const titleId = useId();
  const [opener] = useState(() => document.activeElement);
  useEffect(() => {
    const el = ref.current!;
    if (!el.contains(document.activeElement)) {
      const field = focusables(el.querySelector('.dlg-b')).find((f) => f.matches('input, select, textarea, [role="switch"]'));
      (field ?? focusables(el.querySelector('.dlg-f'))[0] ?? el).focus();
    }
    return () => {
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }, [opener]);

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const el = ref.current!;
    // A dialog opened from this one is drawn outside it, and handles its own keys.
    if (e.defaultPrevented || !el.contains(e.target as Node)) return;
    if (e.key === 'Escape') {
      // Stopped here, so a panel under the dialog stays open.
      e.stopPropagation();
      close.current();
    } else if (e.key === 'Tab') {
      const all = focusables(el);
      const at = document.activeElement;
      if (!all.length) e.preventDefault();
      else if (e.shiftKey && (at === all[0] || at === el)) {
        e.preventDefault();
        all[all.length - 1].focus();
      } else if (!e.shiftKey && at === all[all.length - 1]) {
        e.preventDefault();
        all[0].focus();
      }
    }
  };

  return createPortal(
    <div className="dlg-scrim" onMouseDown={(e) => e.target === e.currentTarget && e.preventDefault()}>
      <div {...rest} ref={ref} role="dialog" aria-modal="true" aria-labelledby={titleId} tabIndex={-1}
        className={cx('dlg', size === 'sm' && 'dlg-sm', className)} onKeyDown={onKeyDown}>
        <div className="dlg-h">
          <h2 id={titleId}>{title}</h2>
          <IconButton icon="x" label="Close" onClick={() => close.current()} />
        </div>
        <div className="dlg-b">{children}</div>
        {actions && <div className="dlg-f">{actions}</div>}
      </div>
    </div>,
    document.body,
  );
}

// ConfirmDialog asks before an action, on a small Dialog. With note it draws an optional NoteField and
// passes its trimmed text to onConfirm (else ''): Confirm never waits on it, and Enter in it confirms. The
// caller checks a note that is given (headerProblem) and shows its problem as error. danger colours the
// confirm button red. error shows the server's answer as it is; busy holds the button while the request
// runs, with aria-disabled, so it keeps the focus; disabled keeps it off for an action a check refused (a
// dry run that says no). below is drawn under the note, for a field the action also sends (On behalf of,
// from useBehalf), so the fields keep the editor's order.
export function ConfirmDialog({ title, children, below, confirmLabel, danger, note, busy, disabled, error, onConfirm, onClose, ...rest }: {
  title: string;
  children?: ReactNode;
  below?: ReactNode;
  confirmLabel: string;
  danger?: boolean;
  note?: boolean;
  busy?: boolean;
  disabled?: boolean;
  error?: string;
  onConfirm(note: string): void;
  onClose(): void;
} & Omit<HTMLAttributes<HTMLDivElement>, 'title'>): ReactElement {
  const [text, setText] = useState('');
  const ready = !busy && !disabled;
  const confirm = () => {
    if (ready) onConfirm(note ? text.trim() : '');
  };
  return (
    <Dialog
      {...rest}
      title={title}
      onClose={onClose}
      size="sm"
      aria-busy={busy || undefined}
      actions={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" className={cx(danger && 'danger')} disabled={!busy && !ready} aria-disabled={busy || undefined}
            onClick={confirm}>{confirmLabel}</Button>
        </>
      }
    >
      {children && <div className="dlg-text">{children}</div>}
      {note && <NoteField value={text} onChange={setText} onEnter={confirm} />}
      {below}
      {error && <div className="dlg-err" role="alert">{error}</div>}
    </Dialog>
  );
}

let seq = 0;

interface KV { key: number; k: string; v: string }

// article is "a" or "an" before a word: "an id", "a header".
const article = (word: string) => (/^[aeiou]/.test(word) ? 'an' : 'a');

// toRows makes the rows of a record. A row keeps the key of the row it replaces, so a parent that
// rewrites a key (lowercases it) does not take the focus out of it.
const toRows = (r: Record<string, string>, old: KV[] = []): KV[] => Object.entries(r).map(([k, v], i) => ({ key: old[i]?.key ?? ++seq, k, v }));

// toRecord keeps the rows with a key, the first of each key, in order.
function toRecord(rows: KV[]): Record<string, string> {
  const seen = new Set<string>();
  const out: [string, string][] = [];
  for (const r of rows) {
    const k = r.k.trim();
    if (k && !seen.has(k)) {
      seen.add(k);
      out.push([k, r.v]);
    }
  }
  return Object.fromEntries(out);
}

function sameRecord(a: Record<string, string>, b: Record<string, string>): boolean {
  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length && keys.every((k) => Object.hasOwn(b, k) && a[k] === b[k]);
}

// KeyValueRows edits a small map of text, such as headers or labels: one row of key and value inputs
// each, with Add and Remove. The rows keep their order while a person types. A key used twice is
// flagged on the later row, which does not count until it is renamed; a row with a value and no key
// is flagged too, and a row with no key does not count. A flagged row's key carries its line in
// data-pending, as a MultiSelect's text not added does, with data-pending-shown since the line is drawn
// under the row: ObjectEditor holds its review on it and asks before closing, so no row is dropped
// unseen. Inside Field, the label names the first key.
export function KeyValueRows({ value, onChange, keyLabel, valueLabel, addLabel, className, ...props }: {
  value: Record<string, string>;
  onChange(v: Record<string, string>): void;
  keyLabel: string;
  valueLabel: string;
  addLabel: string;
} & Omit<HTMLAttributes<HTMLDivElement>, 'onChange'>): ReactElement {
  const [a, rest] = named(props);
  const uid = useId();
  const root = useRef<HTMLDivElement>(null);
  const [rows, setRows] = useState(() => toRows(value));
  // A value that is not the echo of these rows (a reset, another object) replaces them.
  const [seen, setSeen] = useState(value);
  if (seen !== value) {
    setSeen(value);
    if (!sameRecord(value, toRecord(rows))) setRows(toRows(value, rows));
  }

  const update = (next: KV[]) => {
    setRows(next);
    const rec = toRecord(next);
    if (!sameRecord(rec, value)) onChange(rec);
  };
  const edit = (key: number, part: Partial<KV>) => update(rows.map((r) => (r.key === key ? { ...r, ...part } : r)));
  // Add and Remove draw at once, so focus can go to the new row or the next one.
  const add = () => {
    flushSync(() => update([...rows, { key: ++seq, k: '', v: '' }]));
    [...(root.current?.querySelectorAll<HTMLElement>('.kvr-k') ?? [])].at(-1)?.focus();
  };
  const remove = (i: number) => {
    flushSync(() => update(rows.filter((_, j) => j !== i)));
    const left = [...(root.current?.querySelectorAll<HTMLElement>('.kvr-rm') ?? [])];
    (left[i] ?? left[i - 1] ?? root.current?.querySelector<HTMLElement>('.kvr-add'))?.focus();
  };

  const firstOf = new Map<string, number>();
  const noun = keyLabel.toLowerCase();
  return (
    <div {...rest} ref={root} id={rows.length ? undefined : a.id} role="group" aria-label={a.label} aria-labelledby={a.labelledBy}
      aria-describedby={a.describedBy} className={cx('kvr', className)}>
      {rows.length > 0 && (
        <div className="kvr-g kvr-head" aria-hidden="true">
          <span>{keyLabel}</span>
          <span>{valueLabel}</span>
        </div>
      )}
      {rows.map((r, i) => {
        const k = r.k.trim();
        const first = k === '' ? undefined : firstOf.get(k);
        if (k !== '' && first === undefined) firstOf.set(k, i);
        const problem = first !== undefined ? `"${k}" is in row ${first + 1} already. Remove row ${i + 1}, or change it.`
          : k === '' && r.v !== '' ? `Row ${i + 1} has a value but no ${noun}. Add ${article(noun)} ${noun}, or remove the row.` : undefined;
        const err = `${uid}-${r.key}`;
        return (
          <div key={r.key} className="kvr-row">
            <div className="kvr-g">
              <input className="input mono kvr-k" id={i === 0 ? a.id : undefined} value={r.k} aria-label={`${keyLabel} ${i + 1}`}
                aria-invalid={problem ? true : undefined} aria-describedby={problem ? err : undefined} autoComplete="off" spellCheck={false}
                data-pending={problem} data-pending-shown={problem ? '' : undefined}
                onChange={(e) => edit(r.key, { k: e.target.value })} />
              <input className="input kvr-v" value={r.v} aria-label={`${valueLabel} ${i + 1}`} autoComplete="off" spellCheck={false}
                onChange={(e) => edit(r.key, { v: e.target.value })} />
              <IconButton icon="trash" className="kvr-rm" label={`Remove row ${i + 1}`} onClick={() => remove(i)} />
            </div>
            {problem && <div id={err} className="field-err">{problem}</div>}
          </div>
        );
      })}
      <Button size="sm" variant="ghost" icon="plus" className="kvr-add" onClick={add}>
        {addLabel}
      </Button>
    </div>
  );
}

// RowList is a list of rows the caller draws, with Add, Remove and, with reorder, Up and Down. render
// gets a row, a setter for it and its index; blank makes the row Add appends. min and max bound how
// many rows there may be.
export function RowList<T>({ rows, onChange, render, blank, addLabel, label, reorder, min = 0, max = Infinity, className, ...rest }: {
  rows: T[];
  onChange(rows: T[]): void;
  render(row: T, set: (row: T) => void, index: number): ReactNode;
  blank(): T;
  addLabel: string;
  label: string;
  reorder?: boolean;
  min?: number;
  max?: number;
} & Omit<HTMLAttributes<HTMLDivElement>, 'onChange'>): ReactElement {
  const root = useRef<HTMLDivElement>(null);
  // Each row keeps its key when rows move, so what the caller draws (and focus) moves with it.
  const [keys, setKeys] = useState(() => rows.map(() => ++seq));
  let ks = keys;
  if (ks.length !== rows.length) {
    ks = rows.map((_, i) => keys[i] ?? ++seq);
    setKeys(ks);
  }

  const commit = (next: T[], nextKeys: number[]) => {
    flushSync(() => {
      setKeys(nextKeys);
      onChange(next);
    });
  };
  // The selectors stop at this list's own rows and buttons, so a RowList drawn inside a row keeps its own.
  const inRow = (key: number, sel: string) => root.current?.querySelector<HTMLElement>(`:scope > [data-row="${key}"] > .rowlist-acts > ${sel}`);
  const add = () => {
    const key = ++seq;
    commit([...rows, blank()], [...ks, key]);
    focusables(root.current?.querySelector(`:scope > [data-row="${key}"] > .rowlist-body`) ?? null)[0]?.focus();
  };
  const remove = (i: number) => {
    commit(rows.filter((_, j) => j !== i), ks.filter((_, j) => j !== i));
    // Focus goes to the next row's Remove, else the last one's, else (at min) to Add.
    const left = [...(root.current?.querySelectorAll<HTMLButtonElement>(':scope > .rowlist-row > .rowlist-acts > .rowlist-rm') ?? [])];
    const to = left[i] ?? left[i - 1];
    (to && !to.disabled ? to : root.current?.querySelector<HTMLElement>(':scope > .rowlist-add'))?.focus();
  };
  const move = (i: number, d: 1 | -1) => {
    const next = [...rows];
    const nextKeys = [...ks];
    [next[i], next[i + d]] = [next[i + d], next[i]];
    [nextKeys[i], nextKeys[i + d]] = [nextKeys[i + d], nextKeys[i]];
    commit(next, nextKeys);
    const same = inRow(ks[i], d < 0 ? '.rowlist-up' : '.rowlist-down') as HTMLButtonElement | undefined;
    (same && !same.disabled ? same : inRow(ks[i], d < 0 ? '.rowlist-down' : '.rowlist-up'))?.focus();
  };

  return (
    <div {...rest} ref={root} role="group" aria-label={label} className={cx('rowlist', className)}>
      {rows.map((row, i) => (
        <div key={ks[i]} data-row={ks[i]} className="rowlist-row">
          <div className="rowlist-body">{render(row, (r) => onChange(rows.map((x, j) => (j === i ? r : x))), i)}</div>
          <div className="rowlist-acts">
            {reorder && (
              <>
                <IconButton icon="down" className="rowlist-up" label={`Move row ${i + 1} up`} disabled={i === 0} onClick={() => move(i, -1)} />
                <IconButton icon="down" className="rowlist-down" label={`Move row ${i + 1} down`} disabled={i === rows.length - 1}
                  onClick={() => move(i, 1)} />
              </>
            )}
            <IconButton icon="trash" className="rowlist-rm" label={`Remove row ${i + 1}`} disabled={rows.length <= min} onClick={() => remove(i)} />
          </div>
        </div>
      ))}
      <Button size="sm" variant="ghost" icon="plus" className="rowlist-add" disabled={rows.length >= max} onClick={add}>{addLabel}</Button>
    </div>
  );
}

// Term is a word a new user may not know, with a dotted underline. Hovering or focusing it shows a
// one-line explanation; Escape hides it. The hover is a pointer moving over the word itself: a word drawn
// under a pointer that has not moved (a drawer opening where Edit was clicked) gets a mouseenter from the
// browser, and its tip would cover the field below. The explanation sits beside the word, not in it, so a
// screen reader says it once, as the word's description. A press on the word shows it too, as a phone has no
// pointer to move: the press is the word's own, so a row that opens on a press stays where it is, and the
// explanation hides when the focus or the pointer leaves, on Escape and on a scroll. With href the word is a
// link to that address (a page header's link to a report), which a Term cannot sit inside; a press there
// follows the link.
export function Term({ help, href, children, className, ...rest }: { help: string; href?: string; children: ReactNode } & HTMLAttributes<HTMLSpanElement>): ReactElement {
  const id = useId();
  const word = useRef<HTMLElement>(null);
  const tip = useRef<HTMLSpanElement>(null);
  const [open, setOpen] = useState(false);
  useLayoutEffect(() => {
    if (!open) return;
    // Fixed under the word, kept inside the window, so no scroll box clips it or grows sideways.
    const r = word.current!.getBoundingClientRect();
    const t = tip.current!;
    const below = r.bottom + 6 + t.offsetHeight <= window.innerHeight;
    t.style.left = `${Math.max(8, Math.min(r.left, window.innerWidth - t.offsetWidth - 8))}px`;
    t.style.top = `${below ? r.bottom + 6 : r.top - 6 - t.offsetHeight}px`;
    const hide = () => setOpen(false);
    window.addEventListener('scroll', hide, true);
    return () => window.removeEventListener('scroll', hide, true);
  }, [open]);
  return (
    <span {...rest} className={cx('term-w', className)}>
      {createElement(href ? 'a' : 'span', {
        ref: word, href, tabIndex: href ? undefined : 0, className: href ? 'term term-a' : 'term', 'aria-describedby': id,
        onMouseMove: () => !open && setOpen(true),
        onMouseLeave: () => document.activeElement !== word.current && setOpen(false),
        onFocus: () => setOpen(true), onBlur: () => setOpen(false),
        onClick: href ? undefined : (e: MouseEvent) => {
          // Inside a button or a link the press is that control's: it goes on, and the word explains itself too.
          if (!(e.currentTarget as Element).closest('a,button,summary')) e.stopPropagation();
          setOpen(true);
        },
        onKeyDown: (e: KeyboardEvent) => {
          if (e.key !== 'Escape' || !open) return;
          e.preventDefault();
          e.stopPropagation();
          setOpen(false);
        },
      }, children)}
      <span ref={tip} id={id} role="tooltip" className="term-tip" hidden={!open}>{help}</span>
    </span>
  );
}
