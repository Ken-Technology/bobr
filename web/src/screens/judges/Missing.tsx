// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Missing is the line a new object's form starts with while Review and create is held: what the button waits
// for, in words a person reads without hovering over it. The object editor holds the button until the required
// fields are filled (its ready) and says why only in the button's tooltip, which a phone and a keyboard never
// show. A form passes what is still missing, in the form's order ("a name", "a rubric"); with nothing missing
// the line is not drawn. It is a status, so a screen reader hears what is left as fields are filled.
import type { ReactElement } from 'react';

// missingLine is the sentence: "Review and create waits for a name, a rubric and a model."
export function missingLine(parts: string[]): string {
  const list = parts.length < 2 ? parts.join('') : `${parts.slice(0, -1).join(', ')} and ${parts[parts.length - 1]}`;
  return `Review and create waits for ${list}.`;
}

export function Missing({ parts }: { parts: string[] }): ReactElement | null {
  if (!parts.length) return null;
  return <div className="field-hint" role="status">{missingLine(parts)}</div>;
}
