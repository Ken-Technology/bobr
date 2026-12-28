// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A result as a list's Result column says it, the same part in the runs list, the suites list and the experiments
// list: the kit's word for it in plain text, then what the list knows about it (the score it read, in the text's
// own tone as a <b>, and how many cases failed) in the secondary tone on the same line. The word has no mark and
// no color: the row's first mark holds the state's color, so a row says its state once. A result that decides
// nothing ("Undecided") is in the secondary tone itself, so the passed and the failed rows are the ones a person's
// eye stops on.
import type { ReactElement, ReactNode } from 'react';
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
