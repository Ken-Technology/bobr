// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// OptionalField is a Field whose label can say "optional", and whose hint can hold a link (kit's Field takes a
// string hint). Like Field, it gives its input the id, the hint or error as aria-describedby, and
// aria-invalid. The suite form's fields use it. Styled by suite-editor.css (.se-opt).
import { cloneElement, type HTMLAttributes, type ReactElement, type ReactNode, useId } from 'react';

const cx = (...names: (string | false | undefined)[]) => names.filter(Boolean).join(' ');

export function OptionalField({ label, optional = true, hint, error, children, className, ...rest }: {
  label: string;
  optional?: boolean;
  hint?: ReactNode;
  error?: string;
  children: ReactElement<{ id?: string }>;
} & HTMLAttributes<HTMLDivElement>): ReactElement {
  const auto = useId();
  const id = children.props.id ?? auto;
  const note = error || hint ? `${id}-note` : undefined;
  return (
    <div {...rest} className={cx('field', className)}>
      <label htmlFor={id}>
        {label}
        {optional && <> <span className="se-opt">optional</span></>}
      </label>
      {cloneElement(children as ReactElement<Record<string, unknown>>, { id, 'aria-describedby': note, 'aria-invalid': error ? true : undefined })}
      {error ? <div id={note} className="field-err">{error}</div> : hint && <div id={note} className="field-hint">{hint}</div>}
    </div>
  );
}
