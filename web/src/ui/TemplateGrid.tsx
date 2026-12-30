// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TemplateGrid is how a new thing starts: starting points under their heading (a card each: an icon, a
// title, one line that says what it sets up) and, when the caller offers it, "from scratch" as one more card,
// in a column of its own under its own heading, with the border every card has at rest (on a phone, where there
// is one column, it is drawn first: after the templates it would be a screen or more down). A pick fills the form the caller opens next; the grid itself keeps nothing.
// A template the project cannot use now is disabled: its card is faint, takes no press, and says why (reason) in
// place of its hint. It still takes the focus, so the reason is heard. A card that is on is the picked one, ringed:
// the one whose sheet is open over the grid. A template that leaves the page (leaves: its pick opens another
// screen in place of a form) ends in the kit's arrow, at the card's end on its title's line: an icon for the
// eye, drawn from the flag, where a screen wrote an arrow character at the end of the hint. The hint says in
// words where the card goes.
import { type ReactElement, useId } from 'react';
import { Icon, type IconName } from './kit';
import '../styles/cards.css';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// label is the heading over the templates. A template's key comes back in onPick. scratch is the card for
// an empty form; its label is the card's title ("Empty operation"), hint a second line under it and icon the
// icon in place of the plus. on marks the picked card, a template's or the scratch one: it is ringed and says
// aria-current.
export function TemplateGrid({ label, templates, onPick, scratch }: {
  label: string;
  templates: { key: string; title: string; hint: string; icon?: IconName; disabled?: boolean; reason?: string; on?: boolean; leaves?: boolean }[];
  onPick(key: string): void;
  scratch?: { label: string; onPick(): void; hint?: string; icon?: IconName; on?: boolean };
}): ReactElement {
  const id = useId();
  return (
    <div className={scratch ? 'tpl' : 'tpl only'}>
      <div className="tpl-col" role="group" aria-labelledby={`${id}-t`}>
        <h3 id={`${id}-t`}>{label}</h3>
        <div className="tgrid">
          {templates.map((t, i) => (
            <button key={t.key} type="button" className={cx('tcard', t.disabled && 'off', t.on && 'on')} aria-labelledby={`${id}-${i}-t`} aria-describedby={`${id}-${i}-h`}
              aria-disabled={t.disabled || undefined} aria-current={t.on || undefined} onClick={() => !t.disabled && onPick(t.key)}>
              {t.icon && <span className="tcard-kind"><Icon name={t.icon} size={18} /></span>}
              <span className="tcard-t">
                <b id={`${id}-${i}-t`}>{t.title}</b>
                <small id={`${id}-${i}-h`}>{(t.disabled && t.reason) || t.hint}</small>
              </span>
              {t.leaves && <span className="tcard-go"><Icon name="arrow" size={14} /></span>}
            </button>
          ))}
        </div>
      </div>
      {scratch && (
        <div className="tpl-col" role="group" aria-labelledby={`${id}-s`}>
          <h3 id={`${id}-s`}>Start from scratch</h3>
          <div className="tgrid c1">
            <button type="button" className={cx('tcard scratch', scratch.on && 'on')} aria-labelledby={`${id}-sl`} aria-describedby={scratch.hint ? `${id}-sh` : undefined}
              aria-current={scratch.on || undefined} onClick={() => scratch.onPick()}>
              <span className="tcard-kind"><Icon name={scratch.icon ?? 'plus'} size={18} /></span>
              <span className="tcard-t">
                <b id={`${id}-sl`}>{scratch.label}</b>
                {scratch.hint && <small id={`${id}-sh`}>{scratch.hint}</small>}
              </span>
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
