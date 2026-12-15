// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Creating and editing a suite from the app. NewSuiteButton sits in the Suites tab's header and EditSuiteButton
// in each suite's row; onSaved gets the suite as saved. Both need the role a suite write needs and draw nothing
// without it. Until the editor is built here they draw nothing at all: suites are applied with bobr apply.
import type { ReactElement } from 'react';
import type { ApiObject } from '../../api/types';

export interface NewSuiteButtonProps { onSaved(o: ApiObject): void }
export interface EditSuiteButtonProps { suite: ApiObject; onSaved(o: ApiObject): void }

export function NewSuiteButton(_props: NewSuiteButtonProps): ReactElement | null {
  return null;
}

export function EditSuiteButton(_props: EditSuiteButtonProps): ReactElement | null {
  return null;
}
