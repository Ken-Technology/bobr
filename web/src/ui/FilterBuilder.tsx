// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { type FormEvent, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { lookup } from '../lib/lookup';
import { type Facet, type Filter, isFilterNumber, parseTerm, splitTerms, termOf, withoutTerm, withTerm } from './filter';
import { Select } from './form';
import { ICONS } from './icons';
import { Button, Icon, type IconName } from './kit';
import { roomOf } from './Popover';
import '../styles/filterbuilder.css';

// FilterField is one field the builder offers. A plain Facet is one: it takes "is" and one value. ops lists
// the operators it takes instead (default: eq, and the four comparisons too when number is set). negatable
// adds "is not" and "does not start with". number takes a number only. many joins a second exact value to
// the first as key:a,b; a field without it replaces the value it has. Its label is shown as given, in the
// field list, on a chip and in a refusal: a screen passes it in sentence case ("Duration"). format writes a
// value for a person, in the chips and in the list of values, as the list's column writes it: "3.0 s" for
// 3000, "$0.01" for 0.01; the filter text keeps the value itself, and a value format cannot read ("abc" typed
// by hand for a duration) is shown as typed. first is the value the panel starts on: the
// pick of a list of values (the failed ones, not the first of the list), or the text in the value box. typed
// marks a key that is only typed, or written by the page's search field: it names its chips and is not in the
// field list. free makes a field's values a list of suggestions: the panel draws a text box that offers them
// and takes any other value too, for names that come and go (a suite's runs outlive the suite), where a pick
// alone could never name the ones that are gone.
export type FilterField = Facet & {
  ops?: Filter['op'][]; negatable?: boolean; number?: boolean; many?: boolean;
  format?: (value: string) => string; first?: string; typed?: boolean; free?: boolean;
};

// The word or the sign a chip and the operator list show; the text keeps >= and <=.
const WORD: Record<Filter['op'], string> = { eq: 'is', prefix: 'starts with', gt: '>', gte: '≥', lt: '<', lte: '≤' };
const NOT: Partial<Record<Filter['op'], string>> = { eq: 'is not', prefix: 'does not start with' };
// The filter icon comes with another change; until ICONS has it the button shows the plus.
const ADD = ('filter' in ICONS ? 'filter' : 'plus') as string as IconName;

// One row of the operator picker: the word a person reads, and the op and sign it writes.
interface Choice { id: string; word: string; op: Filter['op']; negate: boolean }

function choices(f: FilterField): Choice[] {
  const ops: readonly Filter['op'][] = f.ops ?? (f.number ? ['eq', 'gt', 'gte', 'lt', 'lte'] : ['eq']);
  return ops.flatMap((op) => {
    const not = f.negatable ? NOT[op] : undefined;
    return [{ id: op, word: WORD[op], op, negate: false }, ...(not ? [{ id: `not-${op}`, word: not, op, negate: true }] : [])];
  });
}

// wordsOf is a term as its chip reads, or undefined when the builder cannot name it: text that is no term, or
// a term whose key is none of the fields (an alias, a typo). That chip shows the text as typed.
function wordsOf(term: string, fields: FilterField[]): { key: string; op: string; value: string } | undefined {
  const f = parseTerm(term);
  const field = f && fields.find((x) => x.key === f.key);
  if (!f || !field) return undefined;
  return {
    key: field.label,
    op: f.negate ? NOT[f.op] ?? `not ${WORD[f.op]}` : WORD[f.op],
    value: f.values.map((v) => shownValue(field, v)).join(' or '),
  };
}

// shownValue is a value as a person reads it: the field's own writing of it, else its word, else itself. A
// value the field's format cannot read (a word typed by hand where a number goes) is shown as typed, never as
// "NaN s": a number field's format is not asked about what is no number, and an answer that is empty, holds NaN
// or "Invalid Date", or a format that throws, is dropped.
function shownValue(field: FilterField, v: string): string {
  if (v === '') return '(empty)';
  const typed = lookup(field.words, v) ?? v;
  if (!field.format || (field.number && !isFilterNumber(v))) return typed;
  try {
    const out = field.format(v);
    return typeof out !== 'string' || out === '' || /\bNaN\b|Invalid Date/.test(out) ? typed : out;
  } catch {
    return typed;
  }
}

// picked says a field's value is a pick from its list: it has values, and they are not only suggestions.
const picked = (f: FilterField | undefined): f is FilterField & { values: string[] } => !!f?.values && !f.free;

// startOf is the text the value box of a field starts with: its first value, for a field whose value is typed.
const startOf = (f: FilterField | undefined): string => (f && !picked(f) ? f.first ?? '' : '');

// FilterBuilder is the "Add filter" button of a list's toolbar, the small panel it opens (field, operator,
// value, and the same filter as text) and the row of chips that shows every term of the filter text. value is
// that text in the server's term form and onChange gets the new text; the builder keeps nothing else. It
// returns the button and the chips row as two siblings: in a Toolbar the chips take a line of their own.
// Beside a peek both are hidden. label names the button and the panel, and the chips too when it is not the
// default, so two builders on a page read apart. A chip reads as the field's label, the operator's word or
// sign and the value as the field writes it: "Duration ≥ 3.0 s". inSearch says which terms the page's search
// field already shows: they draw no chip, and Clear all leaves them in the text. It gets the term and its place
// among the text's terms (splitTerms), so a page whose field shows one term says that place: a second term of
// the same shape keeps its chip.
//
// By keyboard: Escape closes the panel wherever the focus is and gives the focus back to the button, and the
// panel closes when the focus leaves it and the button. After a chip is removed the focus is on the next
// chip's remove button, or on the button when there is none; after Clear all it is on the button.
export function FilterBuilder({ fields, value, onChange, label = 'Add filter', inSearch }: {
  fields: FilterField[];
  value: string;
  onChange(text: string): void;
  label?: string;
  inSearch?(term: Filter, index: number): boolean;
}) {
  const [open, setOpen] = useState(false);
  // Where the panel hangs when the button's left edge would push it out of its room: from the button's right
  // edge ('end'), or, where that leaves the room too (a phone), this many pixels from the button's left edge.
  // max is the widest it may be in a room narrower than the window (a peek's body), and up says it is drawn
  // above the button, where the room under it is too short and the room above is longer.
  const [side, setSide] = useState<'end' | number>();
  const [max, setMax] = useState<number>();
  const [up, setUp] = useState(false);
  const [key, setKey] = useState('');
  const [opId, setOpId] = useState('');
  const [text, setText] = useState('');
  const wrap = useRef<HTMLSpanElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const pop = useRef<HTMLDivElement>(null);
  const chips = useRef<HTMLDivElement>(null);
  // The chip whose remove button takes the focus once the text has changed; -1 is the Add filter button.
  const focusAt = useRef<number | undefined>(undefined);
  const errId = useId();
  const listId = useId();

  const shut = () => {
    setOpen(false);
    setSide(undefined);
    setMax(undefined);
    setUp(false);
    setText('');
  };

  // place keeps the panel inside its room: the window, or what the boxes around the button that scroll or clip
  // leave of it (a peek's body, a sheet's form), where the window's own edges would let it be cut. Its width
  // does not depend on where it hangs, so the button's box and that width say where it fits; in a room
  // narrower than the window it is at most the room less 8px a side. It opens above the button when the room
  // under it is too short and there is more above.
  const place = () => {
    if (!pop.current || !wrap.current) return;
    const width = document.documentElement.clientWidth;
    const room = roomOf(wrap.current);
    const widest = width > 0 && room.right - room.left < width ? Math.max(0, room.right - room.left - 16) : undefined;
    const panel = Math.min(pop.current.getBoundingClientRect().width, widest ?? Infinity);
    const host = wrap.current.getBoundingClientRect();
    setSide(width <= 0 || host.left + panel <= room.right - 8 ? undefined : host.right - panel >= room.left + 8 ? 'end' : room.left + 8 - host.left);
    setMax(widest);
    // A panel with no height is not laid out (a test's page): it stays under the button.
    const need = pop.current.offsetHeight + 14;
    const below = room.bottom - host.bottom;
    setUp(pop.current.offsetHeight > 0 && need > below && host.top - room.top > below);
  };

  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => {
      if (!wrap.current?.contains(e.target as Node)) shut();
    };
    // Heard on the document, on the way down: wherever the focus is (a press on the panel's own text leaves it
    // on nothing) and before the page's own listeners. Used here, so a Panel around the builder stays open.
    const escape = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      e.preventDefault();
      e.stopPropagation();
      shut();
      button.current?.focus();
    };
    document.addEventListener('mousedown', away);
    document.addEventListener('keydown', escape, true);
    window.addEventListener('resize', place);
    return () => {
      document.removeEventListener('mousedown', away);
      document.removeEventListener('keydown', escape, true);
      window.removeEventListener('resize', place);
    };
  }, [open]);

  useLayoutEffect(() => {
    if (!open) return;
    place();
    pop.current?.querySelector('select')?.focus();
  }, [open]);
  // A panel held to a width wraps its fields, so it is taller: which side it opens on is read again.
  useLayoutEffect(() => {
    if (open && max !== undefined) place();
  }, [open, max]);

  // Removing a chip takes its button, and the focus with it, out of the page. The focus moves only when it is
  // on nothing: a screen that changes the text later finds it where the person put it.
  useEffect(() => {
    const at = focusAt.current;
    focusAt.current = undefined;
    if (at === undefined || (document.activeElement && document.activeElement !== document.body)) return;
    const removes = chips.current?.querySelectorAll<HTMLElement>('.fchip-x');
    (removes?.[at] ?? button.current ?? removes?.[removes.length - 1])?.focus();
  }, [value]);

  // The fields the panel offers: a key that is only typed names its chips and is not picked here.
  const offered = fields.filter((f) => !f.typed);
  const field = offered.find((f) => f.key === key) ?? offered[0];
  const ops = field ? choices(field) : [];
  const op = ops.find((o) => o.id === opId) ?? ops[0];
  const firstOf = (vs: string[]) => (field?.first !== undefined && vs.includes(field.first) ? field.first : vs[0] ?? '');
  const val = picked(field) ? (field.values.includes(text) ? text : firstOf(field.values)) : text.trim();
  // The values a typed field suggests under its box: the browser's own list, as a select's is.
  const suggested = field?.free && field.values?.length ? field.values : undefined;
  const numeric = !!field?.number || (!!op && op.op !== 'eq' && op.op !== 'prefix');
  const why = !field || val === '' ? undefined : numeric && !isFilterNumber(val) ? `${field.label} takes a number.` : field.check?.(val);
  const draft: Filter | undefined = !field || !op || val === '' || why ? undefined
    : op.negate ? { key: field.key, op: op.op, values: [val], negate: true } : { key: field.key, op: op.op, values: [val] };

  const add = (e: FormEvent) => {
    e.preventDefault();
    if (!draft || !field) return;
    const terms = splitTerms(value);
    const at = terms.findIndex((t) => {
      const g = parseTerm(t);
      return g !== undefined && g.key === draft.key && g.op === draft.op && !!g.negate === !!draft.negate;
    });
    const old = at < 0 ? undefined : parseTerm(terms[at]);
    const joins = old !== undefined && !!field.many && (draft.op === 'eq' || draft.op === 'prefix');
    const next = joins ? { ...old, values: old.values.includes(val) ? old.values : [...old.values, val] } : draft;
    onChange(withTerm(value, next, at < 0 ? undefined : at));
    shut();
    button.current?.focus();
  };

  const terms = splitTerms(value);
  // The chips to draw, each with its place in the text: a term the search field shows has none.
  const drawn = terms.map((t, i) => ({ t, i })).filter(({ t, i }) => {
    const f = inSearch ? parseTerm(t) : undefined;
    return !(f && inSearch?.(f, i));
  });
  return (
    <>
      {offered.length > 0 && (
        <span ref={wrap} className="fbld-wrap pk-hide" onBlur={(e) => {
          // The focus going to something outside closes the panel, so it never stays open behind the focus. A
          // press on a part of it that takes no focus sends the focus nowhere (no relatedTarget): not leaving.
          const to = e.relatedTarget;
          if (open && to instanceof Node && !wrap.current?.contains(to)) shut();
        }}>
          {/* title: the button is its icon alone where a toolbar has no room for its words (toolbar.css) */}
          <button ref={button} type="button" className="btn gh" aria-haspopup="dialog" aria-expanded={open} title={label}
            onClick={() => {
              if (open) return shut();
              setText(startOf(field));
              setOpen(true);
            }}>
            <Icon name={ADD} size={14} />
            {/* The button says its label on a phone as on a wide screen; the chips under the toolbar are the count. */}
            <span className="fbld-l">{label}</span>
          </button>
          {open && field && op && (
            <div ref={pop} className={side === 'end' ? 'fbld-pop end' : 'fbld-pop'} role="dialog" aria-label={label}
              style={typeof side === 'number' || max !== undefined || up
                ? { left: typeof side === 'number' ? side : undefined, maxWidth: max, ...(up ? { top: 'auto', bottom: 'calc(100% + 6px)' } : undefined) }
                : undefined}>
              <form className="fbld" onSubmit={add}>
                <Select className="fbld-k" aria-label="Field" value={field.key} options={offered.map((f) => ({ value: f.key, label: f.label }))}
                  onChange={(k) => { setKey(k); setOpId(''); setText(startOf(offered.find((f) => f.key === k))); }} />
                <Select className="fbld-o" aria-label="Operator" value={op.id} options={ops.map((o) => ({ value: o.id, label: o.word }))} onChange={setOpId} />
                {picked(field) ? (
                  <Select className="fbld-v" aria-label="Value" value={val} options={field.values.map((v) => ({ value: v, label: shownValue(field, v) }))}
                    onChange={setText} />
                ) : (
                  // A box with suggestions leaves autocomplete alone: a browser that reads "off" as no list at all shows none.
                  <input className="input fbld-v" aria-label="Value" value={text} inputMode={numeric ? 'decimal' : undefined}
                    autoComplete={suggested ? undefined : 'off'} list={suggested ? listId : undefined}
                    spellCheck={false} aria-invalid={why ? true : undefined} aria-describedby={why ? errId : undefined}
                    onChange={(e) => setText(e.target.value)} />
                )}
                {suggested && (
                  <datalist id={listId}>
                    {/* A value with a word of its own says it beside the value; the box takes the value. */}
                    {suggested.map((v) => <option key={v} value={v} label={shownValue(field, v) === v ? undefined : shownValue(field, v)} />)}
                  </datalist>
                )}
                {/* Outline: the one filled button is the page's own. */}
                <Button type="submit" disabled={!draft}>Add</Button>
              </form>
              {why && <div id={errId} className="field-err fbld-err" role="alert">{why}</div>}
              <div className="fbld-code" title="The same filter as text">{draft ? termOf(draft) : `${field.key}:`}</div>
            </div>
          )}
        </span>
      )}
      {drawn.length > 0 && (
        <div ref={chips} className="tb-chips pk-hide" role="group" aria-label={label === 'Add filter' ? 'Filters' : `Filters: ${label}`}>
          {drawn.map(({ t, i }, at) => {
            const w = wordsOf(t, fields);
            return (
              <span key={`${i}:${t}`} className="fchip">
                {/* A long value is cut at the chip's end; its title holds all of it. */}
                {w ? <><span className="fchip-k">{w.key}</span>{' '}<span className="fchip-o">{w.op}</span>{' '}<b title={w.value}>{w.value}</b></>
                  : <code className="mono" title={`Shown as typed: ${t}`}>{t}</code>}
                <button type="button" className="fchip-x" aria-label={`Remove filter: ${w ? `${w.key} ${w.op} ${w.value}` : t}`}
                  onClick={() => { focusAt.current = at; onChange(withoutTerm(value, i)); }}>
                  <Icon name="x" size={12} />
                </button>
              </span>
            );
          })}
          {drawn.length > 1 && (
            <Button variant="ghost" size="xs" onClick={() => {
              focusAt.current = -1;
              // What the search field shows is its own to clear.
              onChange(terms.filter((_, i) => !drawn.some((d) => d.i === i)).join(' '));
            }}>Clear all</Button>
          )}
        </div>
      )}
    </>
  );
}
