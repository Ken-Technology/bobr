// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TemplateGrid is how a new thing starts: starting points under their heading (a card each: an icon, a
// title, one line that says what it sets up) and, when the caller offers it, "from scratch" as an outlined
// card in a column of its own. A pick fills the form the caller opens next; the grid itself keeps nothing.
import { type ReactElement, useId } from 'react';
import { Icon, type IconName } from './kit';
import '../styles/cards.css';

// label is the heading over the templates. A template's key comes back in onPick. scratch is the card for
// an empty form; its label is the card's title ("Empty operation").
export function TemplateGrid({ label, templates, onPick, scratch }: {
  label: string;
  templates: { key: string; title: string; hint: string; icon?: IconName }[];
  onPick(key: string): void;
  scratch?: { label: string; onPick(): void };
}): ReactElement {
  const id = useId();
  return (
    <div className={scratch ? 'tpl' : 'tpl only'}>
      <div className="tpl-col" role="group" aria-labelledby={`${id}-t`}>
        <h3 id={`${id}-t`}>{label}</h3>
        <div className="tgrid">
          {templates.map((t) => (
            <button key={t.key} type="button" className="tcard" aria-labelledby={`${id}-${t.key}-t`} aria-describedby={`${id}-${t.key}-h`}
              onClick={() => onPick(t.key)}>
              {t.icon && <span className="tcard-kind"><Icon name={t.icon} size={18} /></span>}
              <span className="tcard-t">
                <b id={`${id}-${t.key}-t`}>{t.title}</b>
                <small id={`${id}-${t.key}-h`}>{t.hint}</small>
              </span>
            </button>
          ))}
        </div>
      </div>
      {scratch && (
        <div className="tpl-col" role="group" aria-labelledby={`${id}-s`}>
          <h3 id={`${id}-s`}>Start from scratch</h3>
          <div className="tgrid c1">
            <button type="button" className="tcard scratch" onClick={() => scratch.onPick()}>
              <span className="tcard-kind"><Icon name="plus" size={18} /></span>
              <span className="tcard-t"><b>{scratch.label}</b></span>
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
