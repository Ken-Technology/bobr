// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ThinkingSelect is where a form picks a thinking level: Not set, then the six levels lowest first, in
// words. Not set is undefined: the setting is left to the level above it (the group, the project). A
// stored level it does not list shows as itself, so the select never claims another. model is the one
// model the level runs on, when the setting has one (an operation, a variant, an override with its own
// model): the select then offers only that model's levels (GET /admin/v1/thinking/levels), each under the
// word its route's first vendor is sent, with a line under it that says what each vendor gets. A model with
// no thinking control gets no select, only a line that says so. A level the model lacks stays shown, with
// the level calls send in its place (or, with mustFix, a request to pick one it has; with said, only the button,
// since the form says the refusal) and a button that picks the nearest. unsetLabel names Not set where the form
// calls it otherwise (a playground column: "the operation's"). With no model, while the levels load, and
// for a name the server does not know (a model not saved yet), it offers the six levels: the server still
// checks the write. Styled by styles/form.css.
import { type ReactElement, useId, useRef } from 'react';
import { flushSync } from 'react-dom';
import type { ModelThinking, ThinkingLevel } from '../api/types';
import { forVendors, levelLabels, nearestLevel, sentLine, useModelThinking } from '../lib/thinking';
import { Select } from './form';
import { Button } from './kit';

// LEVEL_WORDS are the thinking levels as forms and sentences name them.
export const LEVEL_WORDS: Record<string, string> = { none: 'None', minimal: 'Minimal', low: 'Low', medium: 'Medium', high: 'High', max: 'Max' };

const LEVELS: ThinkingLevel[] = ['none', 'minimal', 'low', 'medium', 'high', 'max'];
const SIX: { value: string; label: string }[] = LEVELS.map((l) => ({ value: l, label: LEVEL_WORDS[l] }));

const word = (l: string) => LEVEL_WORDS[l] ?? l;

export interface ThinkingSelectProps {
  model?: string;
  value: string | undefined;
  onChange: (v: string | undefined) => void;
  id?: string;
  disabled?: boolean;
  // thinking is model's levels when the form around it read them already: the select then reads none itself.
  thinking?: { data?: ModelThinking; loading: boolean };
  // vendors is the vendor order in force: the labels and the line under the select follow its vendors.
  vendors?: string[];
  // mustFix: the level is the setting's own and the server will not save it on this model, so the note asks for a
  // level it has, or for clearing it, instead of saying what calls send.
  mustFix?: boolean;
  // unsetLabel names the empty choice: 'Not set' in a settings form; a playground column says "the operation's".
  unsetLabel?: string;
  // said: the form shows the refusal under the field itself, so the note keeps only its button (Use <level>, Clear).
  said?: boolean;
}

export function ThinkingSelect({
  model, value, onChange, id, disabled, thinking, vendors, mustFix, unsetLabel = 'Not set', said,
}: ThinkingSelectProps): ReactElement {
  const read = useModelThinking(thinking ? undefined : model);
  const answer = (thinking ?? read).data;
  const data = answer && forVendors(answer, vendors);
  const uid = useId();
  const root = useRef<HTMLDivElement>(null);
  const pick = (v: string) => onChange(v === '' ? undefined : v);

  if (model && data && data.levels.length === 0) {
    // With disabled the form around it says why (SettingsForm turns the field off for such a model), so only
    // the line is drawn. It keeps the id, so a label's for= still points at something.
    return (
      <div className="th-pick">
        <span id={id} className="th-none"><span className="mono">{model}</span> has no thinking control.</span>
        {value && !disabled && (
          <div className={said ? undefined : 'th-note'}>
            {!said && (
              <span>
                <span className="mono">{model}</span>{mustFix ? ' has no thinking control: clear the level to save.' : ' takes no thinking level. Calls send none.'}
              </span>
            )}
            <Button size="xs" onClick={() => onChange(undefined)}>Clear</Button>
          </div>
        )}
      </div>
    );
  }

  // levels is undefined for the six: no model, levels loading, or a name the server does not know.
  const levels: readonly string[] | undefined = model ? data?.levels : undefined;
  const lacks = levels && value && !levels.includes(value) ? value : undefined;
  const fix = levels && lacks ? nearestLevel(levels, lacks) : undefined;
  const sent = data && levels && value && !lacks ? sentLine(data, value) : '';
  const unset = { value: '', label: unsetLabel };
  let options = [unset, ...SIX];
  if (data && levels) {
    const labels = levelLabels(data);
    options = [unset, ...levels.map((l) => ({ value: l, label: labels[l] }))];
    if (lacks) options.push({ value: lacks, label: `${word(lacks)} (not on ${model})` });
  }
  const use = () => {
    // The notice goes once the level is one the model has: the focus goes back to the select.
    flushSync(() => onChange(fix));
    root.current?.querySelector('select')?.focus();
  };
  // noted is the lacked level the note is drawn for. With said and no level to use, the note would hold nothing: the
  // form's own line says it all. With said, the button stands alone, out of the amber box: the warning is the form's.
  const noted = said && !fix ? undefined : lacks;
  const describedBy = [sent && `${uid}-sent`, noted && `${uid}-note`].filter(Boolean).join(' ') || undefined;
  // One element in every case, so the select a person is on stays the same one when the levels come.
  return (
    <div ref={root} className="th-pick">
      {/* Not set is the field with nothing picked, so it is written in the placeholder tone (.sel-ph), as the
          combobox beside it writes its own: one of two fields that say "Not set" must not read as the disabled one. */}
      <Select id={id} value={value ?? ''} options={options} disabled={disabled} onChange={pick} aria-describedby={describedBy}
        className={value ? undefined : 'sel-ph'} />
      {sent && <div id={`${uid}-sent`} className="field-hint">{sent}</div>}
      {noted && (
        <div id={`${uid}-note`} className={said ? undefined : 'th-note'}>
          {!said && (
            <span>
              <span className="mono">{model}</span> does not have {word(noted)}
              {mustFix ? ': pick a level it has to save.' : `.${fix ? ` Calls send ${word(fix)}.` : ''}`}
            </span>
          )}
          {fix && <Button size="xs" disabled={disabled} onClick={use}>Use {word(fix)}</Button>}
        </div>
      )}
    </div>
  );
}
