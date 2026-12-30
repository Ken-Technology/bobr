// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { Fragment, type ReactElement } from 'react';

// PlaceTitle is the title of the sheet that holds a stored object's place while a form reads it: the title
// ObjectEditor gives the object once it is there, its noun and then its name, which may wrap after each dot, dash
// and slash and never inside a part. A form draws it instead of a title of its own, so the title does not change
// when the object arrives; each form's test compares the two.
export function PlaceTitle({ noun, name }: { noun: string; name: string }): ReactElement {
  return (
    <span className="oe-title">
      <span className="oe-kind">{noun}</span>{' '}
      <span className="oe-name">
        {/* Keyed by place: the parts of a name are never reordered. */}
        {name.split(/(?<=[./-])(?=.)/).map((part, i) => <Fragment key={i}>{i > 0 && <wbr />}{part}</Fragment>)}
      </span>
    </span>
  );
}
