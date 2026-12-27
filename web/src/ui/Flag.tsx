// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Flag is an icon that says one thing about a row: a lock on a call whose text is not stored, a mark on a pick
// that went stale. An icon alone says it to nobody who cannot hover, so a flag carries its word (label) as text:
// a screen reader reads it, where a tooltip may never reach one, and on a phone it is drawn beside the icon.
// help is the sentence that says why, shown as a Term shows it: on hover, on focus and on a press, and read as
// the word's description. compact keeps the icon alone on a phone too, for a line with no room (after a row's
// name); the press still says the sentence. tone warn is amber and fail red; without one the icon is muted.
// A chip that is already a word ("stale") needs no flag: put it in a Term. Styled by styles/parts.css.
import type { ReactElement } from 'react';
import { Term } from './form';
import { Icon, type IconName } from './Icon';
import '../styles/parts.css';

export function Flag({ icon, label, help, tone, compact, className }: {
  icon: IconName;
  label: string;
  help: string;
  tone?: 'warn' | 'fail';
  compact?: boolean;
  className?: string;
}): ReactElement {
  return (
    <Term help={help} className={['flag', compact && 'flag-c', tone, className].filter(Boolean).join(' ')}>
      <Icon name={icon} size={12} />
      <span className="flag-w">{label}</span>
    </Term>
  );
}
