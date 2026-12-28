// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the settings form's cache and privacy blocks (CacheFields.tsx, PrivacyFields.tsx) share: their props,
// one field drawn as SettingsForm draws its own (label, its control, then what it is, then where the value
// in force comes from), and that last line's words. Styled by settings-form.css.
//
// On a page (PageForm, Settings > General) a field is a row instead: its label and one line of help at the left,
// its control at the right (PageRow, the kit's Field with its label at the left). FormRow is that row for a field of the
// project settings that is no Settings field.
import { cloneElement, createContext, type HTMLAttributes, type ReactElement, type ReactNode, useContext, useId } from 'react';
import type { Settings } from '../../api/types';
import { specKey } from '../../lib/objects';
import { EntityLink } from '../../ui/EntityLink';
import { Field } from '../../ui/kit';
import { NOT_SET } from '../../ui/form';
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

// PageForm is true inside a settings form that is a page, not a sheet over one: Settings > General. There the project
// is the top level, so a value is set here or nowhere: a field says what an unset value does in its control
// (notSetWords), and has no line for where the value comes from.
export const PageForm = createContext(false);
export const usePageForm = (): boolean => useContext(PageForm);

// notSetWords is an empty control's words: "Not set" in a sheet, whose line under the field says what that does, and
// "Not set: the model's default" on the page.
export const notSetWords = (page: boolean, runs: string): string => (page ? `${NOT_SET}: ${runs}` : NOT_SET);

// PageRow is a field as a row of the page, the kit's Field with its label at the left: the label, with a help mark
// for what one line cannot hold (more) and what stands beside it (by), and the line under it (what), then the control
// with what is said about it. group: the control is a group of controls, named by the label through aria-labelledby.
export function PageRow({ id, label, group, what, more, by, children, className, ...rest }: {
  id: string;
  label: string;
  group?: boolean;
  what?: ReactNode;
  more?: string;
  by?: ReactNode;
  children: ReactNode;
} & HTMLAttributes<HTMLDivElement>): ReactElement {
  return <Field {...rest} layout="left" control={id} group={group} label={label} hint={what} help={more} beside={by} className={className}>{children}</Field>;
}

// FormRow is one field of the project settings on the page: PageRow around a control, which gets the row's id, its
// help line and its error. A control of several parts is a function of those, and gives them to the part the label names.
export interface ControlProps { id: string; 'aria-describedby'?: string; 'aria-invalid'?: true }
export function FormRow({ label, hint, more, error, below, children, ...rest }: {
  label: string;
  hint?: string;
  more?: string;
  error?: string;
  below?: ReactNode; // a line under the control: what bobr says about the value it holds
  children: ReactElement<Partial<ControlProps>> | ((p: ControlProps) => ReactNode);
} & Omit<HTMLAttributes<HTMLDivElement>, 'children'>): ReactElement {
  const id = useId();
  const given: ControlProps = {
    id, 'aria-describedby': [hint && `${id}-what`, error && `${id}-err`].filter(Boolean).join(' ') || undefined, 'aria-invalid': error ? true : undefined,
  };
  return (
    <PageRow {...rest} id={id} label={label} what={hint} more={more}>
      {typeof children === 'function' ? children(given) : cloneElement(children, given)}
      {error && <div className="field-err" id={`${id}-err`}>{error}</div>}
      {below}
    </PageRow>
  );
}

// SettingLine is one field, in the two parts SettingsForm's own fields have (sf-fl, sf-fc: a sheet draws them side
// by side): its label (for the control id, or naming a group of controls) and one line of what it is, then the
// control, its error, notes, and where its value comes from. field is the wrapper's data-field, the
// full dot path a problem names: "settings.picks", "settings.cache.buckets". A control that shows the error
// points aria-describedby at `${id}-err`.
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
  if (usePageForm()) {
    // The control says what an unset value does, and Set here says nothing on a page with one level: the line stays
    // for a screen reader, whose control is described by it. Any other word about the value is drawn.
    const plain = typeof source === 'string' && (source === 'Set here' || source.startsWith(`${NOT_SET}:`));
    return (
      <PageRow id={id} label={label} group={group} what={what} data-field={field}>
        {children}
        {error && <div className="field-err" id={`${id}-err`}>{error}</div>}
        {notes}
        {source !== undefined && <div className={plain ? 'sf-src sr' : 'sf-src'} id={`${id}-src`}><span>{source}</span></div>}
      </PageRow>
    );
  }
  return (
    <div className="field sf-f" data-field={field}>
      <div className="sf-fl">
        <div className="sf-lh">
          {group ? <span className="sf-l" id={`${id}-l`}>{label}</span> : <label htmlFor={id} id={`${id}-l`}>{label}</label>}
          {source === 'Set here' && <span className="sf-set" aria-hidden="true">Set here</span>}
        </div>
        {what && <div className="sf-what" id={`${id}-what`}>{what}</div>}
      </div>
      <div className="sf-fc">
        {children}
        {error && <div className="field-err" id={`${id}-err`}>{error}</div>}
        {notes}
        {/* A plain "Set here" is on the label's row, as SettingsForm's own fields say it: the line stays for a
            screen reader, whose control it describes. */}
        {source !== undefined && <div className={source === 'Set here' ? 'sf-src sr' : 'sf-src'} id={`${id}-src`}><span>{source}</span></div>}
      </div>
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
