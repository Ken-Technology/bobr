// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A result as a list's Result column says it, the same part in the runs list, the suites list and the experiments
// list: the kit's word for it in plain text, then what the list knows about it (how many cases failed, the score
// it read) in the secondary tone on the same line. The word has no mark and no color: the row's first mark holds
// the state's color, so a row says its state once. A result that decides nothing ("Undecided") is in the
// secondary tone itself, so the passed and the failed rows are the ones a person's eye stops on.
//
// UndecidedMark is the mark of an undecided result where a row leads with one: the kit's dash in a circle, in
// grey. It is not the empty ring, which reads as a radio button beside a row's checkbox, and not the amber dash,
// which is a warning: a result its interval leaves open is neither.
import type { ReactElement, ReactNode } from 'react';
import { Icon } from '../../ui/Icon';
import './result-word.css';

// ResultWord is one result: word, then children as its detail. quiet sets the word in the secondary tone. title
// is the result said whole (a verdict's sentence), on hover.
export function ResultWord({ word, quiet, title, children }: { word: string; quiet?: boolean; title?: string; children?: ReactNode }): ReactElement {
  const detail = children !== undefined && children !== null && children !== false && children !== '';
  return (
    <span className={quiet ? 'resw quiet' : 'resw'} title={title}>
      <span className="resw-w">{word}</span>
      {detail && <span className="resw-d">{children}</span>}
    </span>
  );
}

// UndecidedMark is the neutral dash in a circle, as wide as the kit's status mark of the same size, named by
// label for a screen reader and on hover. With word the label is drawn after it and the mark is decoration.
// data-tone is "none", the kit's tone for a state that is neither good nor bad.
export function UndecidedMark({ label, word, size = 16 }: { label: string; word?: boolean; size?: 14 | 16 }): ReactElement {
  const mark = (named: boolean) => (
    <span className={['resw-und', size === 14 && 's14', !named && 'in-w'].filter(Boolean).join(' ')} data-tone="none" role={named ? 'img' : undefined}
      aria-label={named ? label : undefined} aria-hidden={named ? undefined : true} title={named ? label : undefined}>
      <Icon name="dash-circle" size={size === 14 ? 18 : 20} />
    </span>
  );
  if (!word) return mark(true);
  return <span className="si-w" data-tone="none">{mark(false)}{label}</span>;
}
