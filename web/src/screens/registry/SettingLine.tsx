// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the settings form's cache and privacy blocks (CacheFields.tsx, PrivacyFields.tsx) share: their props,
// one field drawn as SettingsForm draws its own (label, what it is for, the control, notes, then where the
// value in force comes from), and that last line's words. Styled by settings-form.css.
import type { ReactElement, ReactNode } from 'react';
import type { Settings } from '../../api/types';
import { specKey } from '../../lib/objects';
import { EntityLink } from '../../ui/EntityLink';
import type { FromAbove, Inherited, SettingsLevel } from './SettingsForm';

// FieldsProps are a block's props: SettingsForm's own. value is the whole Settings object, and onChange
// gets the next one (built with patch), so a field the block does not draw is kept. path is where the
// Settings object sits in the spec ("settings"): each field's data-field, and the field its problems name,
// is path.key ("settings.cache.buckets"). errorFor is the editor's, for the error under a field. saved is
// the stored Settings, for the rules that let through what is already stored.
export interface FieldsProps {
  value: Settings | undefined;
  onChange(next: Settings): void;
  level: SettingsLevel;
  inherited: Inherited;
  admin: boolean;
  disabled?: boolean;
  path: string;
  errorFor?(field: string): string | undefined;
  saved: Settings | undefined;
}

// describedBy is what a control of SettingLine id is described by: the line of what it is, the line of
// where its value comes from, its error, and extra ids, each only when it is drawn.
export function describedBy(id: string, what: boolean, source: boolean, ...extra: (string | false | undefined)[]): string | undefined {
  return [what && `${id}-what`, source && `${id}-src`, ...extra].filter(Boolean).join(' ') || undefined;
}

// SettingLine is one field: its label (for the control id, or naming a group of controls), one line of what
// it is, the control, its error, notes under it, and where its value comes from. field is the wrapper's
// data-field, the full dot path a problem names: "settings.picks", "settings.cache.buckets". A control
// that shows the error points aria-describedby at `${id}-err`.
export function SettingLine({ field, id, label, what, group, source, error, notes, children }: {
  field: string;
  id: string;
  label: string;
  what?: ReactNode;
  group?: boolean;
  source?: ReactNode;
  error?: string;
  notes?: ReactNode;
  children: ReactNode;
}): ReactElement {
  return (
    <div className="field sf-f" data-field={field}>
      {group ? <span className="sf-l" id={`${id}-l`}>{label}</span> : <label htmlFor={id} id={`${id}-l`}>{label}</label>}
      {what && <div className="sf-what" id={`${id}-what`}>{what}</div>}
      {children}
      {error && <div className="field-err" id={`${id}-err`}>{error}</div>}
      {notes}
      {source !== undefined && <div className="sf-src" id={`${id}-src`}><span>{source}</span></div>}
    </div>
  );
}

// FromName is where an inherited value comes from ("group support", "operation support.reply", "project defaults"),
// with a group's or an operation's name a link to its page.
export function FromName({ from }: { from: string }) {
  const g = /^group (.+)$/.exec(from);
  if (g) return <>group <EntityLink kind="group" name={g[1]} preview={false} /></>;
  const o = /^operation (.+)$/.exec(from);
  return o ? <>operation <EntityLink kind="operation" name={o[1]} preview={false} /></> : <>{from}</>;
}

// sourceText says where a value in force comes from, as SettingsForm's lines do: "Set here", "Set here, the
// same as group support", "Set here, over 60 seconds from group support", "Inherited: required, from group
// support", "Not set: use". own is the value this level sets (undefined or null for none).
export function sourceText(own: unknown, above: FromAbove | undefined, words: (v: unknown) => string, notSet: string): ReactNode {
  if (own !== undefined && own !== null) {
    if (!above) return 'Set here';
    const from = <FromName from={above.from} />;
    return specKey(above.value) === specKey(own) ? <>Set here, the same as {from}</> : <>Set here, over {words(above.value)} from {from}</>;
  }
  return above ? <>Inherited: {words(above.value)}, from <FromName from={above.from} /></> : `Not set: ${notSet}`;
}

// unsetWord is the choice that leaves a field to the level above: "Inherit", or at the project, which has no
// level above, "Not set", as the line beside the field says it.
export const unsetWord = (level: SettingsLevel): string => (level === 'project' ? 'Not set' : 'Inherit');
