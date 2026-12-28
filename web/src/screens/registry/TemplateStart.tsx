// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TemplateStart is the first step of New operation, New suite and New budget: a sheet that asks what the new thing
// should do and offers the templates as cards, with the empty form as a card beside them. A template the project
// cannot use yet is drawn off, with the reason in place of its hint. It keeps nothing: the editor that draws it
// mounts its form on the pick, in a sheet of the same name and place. The step's own sheet is the kit's wider one
// (template-start.css): two template cards of 320px beside the empty form's card need more than a form's 880px.
// It has no filled button, since a card is the way on. Styled by template-start.css.
import type { ReactElement } from 'react';
import { Icon, type IconName } from '../../ui/kit';
import { Sheet } from '../../ui/Sheet';
import { TemplateGrid } from '../../ui/TemplateGrid';
import './template-start.css';

export interface StartTemplate { key: string; title: string; hint: string; icon: IconName; disabled?: boolean; reason?: string }

// SCRATCH_HINT is the second line of the empty form's card, the same for every kind of new thing.
const SCRATCH_HINT = 'Name it and pick everything yourself.';

// title names the sheet ("New operation"), as the form after it is named. question and lede are the two lines over
// the cards; icon is the new thing's own, drawn beside them in the square a card's icon has. templates are the cards, in order; onPick gets the key of the one pressed. scratch is the label of the
// empty form's card and onScratch its press. onClose closes the editor: Cancel, the chevron, Escape and the scrim.
export function TemplateStart({ title, icon, question, lede, templates, onPick, scratch, onScratch, onClose }: {
  title: string;
  icon?: IconName;
  question: string;
  lede: string;
  templates: StartTemplate[];
  onPick(key: string): void;
  scratch: string;
  onScratch(): void;
  onClose(): void;
}): ReactElement {
  return (
    <Sheet title={title} initialFocus="title" onClose={onClose} className="stf-sheet">
      <div className="stf">
        <div className="stf-intro">
          {icon && <span className="tcard-kind"><Icon name={icon} size={18} /></span>}
          <div>
            <h3 className="stf-q">{question}</h3>
            <p className="stf-d">{lede}</p>
          </div>
        </div>
        <TemplateGrid label="Start from a template" templates={templates} onPick={onPick} scratch={{ label: scratch, hint: SCRATCH_HINT, onPick: onScratch }} />
      </div>
    </Sheet>
  );
}
