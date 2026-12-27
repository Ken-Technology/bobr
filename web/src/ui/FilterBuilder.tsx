// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { type FormEvent, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { type Facet, type Filter, isFilterNumber, parseTerm, splitTerms, termOf, withoutTerm, withTerm } from './filter';
import { Select } from './form';
import { ICONS } from './icons';
import { Button, Icon, type IconName } from './kit';
import '../styles/filterbuilder.css';

// FilterField is one field the builder offers. A plain Facet is one: it takes "is" and one value. ops lists
// the operators it takes instead (default: eq, and the four comparisons too when number is set). negatable
// adds "is not" and "does not start with". number takes a number only. many joins a second exact value to
// the first as key:a,b; a field without it replaces the value it has.
export type FilterField = Facet & { ops?: Filter['op'][]; negatable?: boolean; number?: boolean; many?: boolean };

const WORD: Record<Filter['op'], string> = { eq: 'is', prefix: 'starts with', gt: '>', gte: '>=', lt: '<', lte: '<=' };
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
    value: f.values.map((v) => field.words?.[v] ?? (v === '' ? '(empty)' : v)).join(' or '),
  };
}

// FilterBuilder is the "Add filter" button of a list's toolbar, the small panel it opens (field, operator,
// value, and the same filter as text) and the row of chips that shows every term of the filter text. value is
// that text in the server's term form and onChange gets the new text; the builder keeps nothing else. It
// returns the button and the chips row as two siblings: in a Toolbar the chips take a line of their own.
// Beside a peek both are hidden.
export function FilterBuilder({ fields, value, onChange, label = 'Add filter' }: {
  fields: FilterField[];
  value: string;
  onChange(text: string): void;
  label?: string;
}) {
  const [open, setOpen] = useState(false);
  // Where the panel hangs when the button's left edge would push it out of the window: from the button's right
  // edge ('end'), or, where that leaves the window too (a phone), this many pixels from the button's left edge.
  const [side, setSide] = useState<'end' | number>();
  const [key, setKey] = useState('');
  const [opId, setOpId] = useState('');
  const [text, setText] = useState('');
  const wrap = useRef<HTMLSpanElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const pop = useRef<HTMLDivElement>(null);
  const errId = useId();

  const shut = () => {
    setOpen(false);
    setSide(undefined);
    setText('');
  };

  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => {
      if (!wrap.current?.contains(e.target as Node)) shut();
    };
    document.addEventListener('mousedown', away);
    return () => document.removeEventListener('mousedown', away);
  }, [open]);

  useLayoutEffect(() => {
    if (!open || !pop.current || !wrap.current) return;
    const width = document.documentElement.clientWidth;
    const box = pop.current.getBoundingClientRect();
    const host = wrap.current.getBoundingClientRect();
    if (width > 0 && box.right > width - 8) setSide(host.right - box.width >= 8 ? 'end' : 12 - host.left);
    pop.current.querySelector('select')?.focus();
  }, [open]);

  const field = fields.find((f) => f.key === key) ?? fields[0];
  const ops = field ? choices(field) : [];
  const op = ops.find((o) => o.id === opId) ?? ops[0];
  const val = field?.values ? (field.values.includes(text) ? text : field.values[0] ?? '') : text.trim();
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
  return (
    <>
      {fields.length > 0 && (
        <span ref={wrap} className="fb-wrap pk-hide" onKeyDown={(e) => {
          if (e.key !== 'Escape' || !open) return;
          // Used here: a Panel around the builder stays open.
          e.preventDefault();
          e.stopPropagation();
          shut();
          button.current?.focus();
        }}>
          <button ref={button} type="button" className="btn gh" aria-haspopup="dialog" aria-expanded={open}
            onClick={() => (open ? shut() : setOpen(true))}>
            <Icon name={ADD} size={14} />
            {label}
          </button>
          {open && field && op && (
            <div ref={pop} className={side === 'end' ? 'fb-pop end' : 'fb-pop'} style={typeof side === 'number' ? { left: side } : undefined}
              role="dialog" aria-label={label}>
              <form className="fb" onSubmit={add}>
                <Select className="fb-k" aria-label="Field" value={field.key} options={fields.map((f) => ({ value: f.key, label: f.label }))}
                  onChange={(k) => { setKey(k); setOpId(''); setText(''); }} />
                <Select className="fb-o" aria-label="Operator" value={op.id} options={ops.map((o) => ({ value: o.id, label: o.word }))} onChange={setOpId} />
                {field.values ? (
                  <Select className="fb-v" aria-label="Value" value={val} options={field.values.map((v) => ({ value: v, label: field.words?.[v] ?? v }))}
                    onChange={setText} />
                ) : (
                  <input className="input fb-v" aria-label="Value" value={text} inputMode={numeric ? 'decimal' : undefined} autoComplete="off"
                    spellCheck={false} aria-invalid={why ? true : undefined} aria-describedby={why ? errId : undefined}
                    onChange={(e) => setText(e.target.value)} />
                )}
                <Button variant="primary" type="submit" disabled={!draft}>Add</Button>
              </form>
              {why && <div id={errId} className="field-err fb-err" role="alert">{why}</div>}
              <div className="fb-code" title="The same filter as text">{draft ? termOf(draft) : `${field.key}:`}</div>
            </div>
          )}
        </span>
      )}
      {terms.length > 0 && (
        <div className="tb-chips pk-hide" role="group" aria-label="Filters">
          {terms.map((t, i) => {
            const w = wordsOf(t, fields);
            return (
              <span key={`${i}:${t}`} className="fchip">
                {w ? <><span className="k">{w.key}</span>{' '}<span className="o">{w.op}</span>{' '}<b>{w.value}</b></>
                  : <code className="mono" title="Shown as typed">{t}</code>}
                <button type="button" className="fchip-x" aria-label={`Remove filter: ${w ? `${w.key} ${w.op} ${w.value}` : t}`}
                  onClick={() => onChange(withoutTerm(value, i))}>
                  <Icon name="x" size={12} />
                </button>
              </span>
            );
          })}
          {terms.length > 1 && <Button variant="ghost" size="xs" onClick={() => onChange('')}>Clear all</Button>}
        </div>
      )}
    </>
  );
}
