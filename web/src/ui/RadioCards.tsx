// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// RadioCards is a choice between kinds, as a stack of cards: where an alert goes, how a caller signs in,
// what a chart draws. The picked card is ringed and opens its own fields (body) inside it. The radios are
// native and share a name, so the arrow keys move and pick. A card's radio and text are its label; its
// body sits beside the label, not inside it, so a press in a field of the body never picks the card.
import { type ReactElement, type ReactNode, useId } from 'react';
import { Icon, type IconName } from './kit';
import '../styles/cards.css';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// label names the group. An option's disabled is why it cannot be picked: the card is off and shows that
// in place of its hint. layout "row" lays the cards side by side in one row, equal in width and height, for
// a few short choices ("How do you call?"); on a phone they stack as the default does.
// pill, with layout "row", draws each choice as a pill: its icon and its label, no radio dot and no hint line,
// the chosen one ringed in violet with a violet icon. The pills keep their own width and wrap, on a phone too.
// The radio is still each pill's control (the arrow keys move and pick, a screen reader hears a radio group),
// drawn as nothing; a hint, or why a pill is off, stays its description, and why it is off is its tooltip too.
// The chosen pill's body opens under the row of pills, as wide as the group.
export function RadioCards<T extends string>({ label, value, onChange, options, layout, pill }: {
  label: string;
  value: T | undefined;
  onChange(v: T): void;
  options: { value: T; title: string; hint?: ReactNode; icon?: IconName; disabled?: string; body?: ReactNode }[];
  layout?: 'row';
  pill?: boolean;
}): ReactElement {
  const name = useId();
  const chosen = options.find((o) => o.value === value);
  return (
    <div className={cx('rcards', layout === 'row' && 'rcards-row', pill && 'rcards-pill')} role="radiogroup" aria-label={label}>
      {options.map((o, i) => {
        const on = o.value === value;
        const off = o.disabled !== undefined;
        const note = o.disabled ?? o.hint;
        const titleId = `${name}-${i}-t`;
        const noteId = `${name}-${i}-n`;
        return (
          <div key={o.value} className={cx('rcard', on && 'on', off && 'off')} title={pill ? o.disabled : undefined}>
            <label className="rcard-h">
              <input type="radio" name={name} value={o.value} checked={on} disabled={off}
                aria-labelledby={titleId} aria-describedby={note ? noteId : undefined} onChange={() => onChange(o.value)} />
              {o.icon && <Icon name={o.icon} size={pill ? 14 : undefined} />}
              <span className="rcard-t">
                <b id={titleId}>{o.title}</b>
                {note && <small id={noteId} className={pill ? 'sr' : undefined}>{note}</small>}
              </span>
            </label>
            {!pill && on && o.body && <div className="rcard-b">{o.body}</div>}
          </div>
        );
      })}
      {pill && chosen?.body && <div className="rcard-b">{chosen.body}</div>}
    </div>
  );
}
