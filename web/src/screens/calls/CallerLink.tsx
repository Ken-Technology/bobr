// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// CallerLink is who made a call, drawn one way wherever a call or a job names it: a link. A caller that is an API
// key's name opens that agent's page; a person or bobr's own work (its eval runs, its catalog) has no page, so its
// link opens the calls it made, in the same look: the kit's link of a caller with no key. variant tag is the outlined
// tag of a detail's header.
import type { ReactElement } from 'react';
import { NAME } from '../../lib/objects';
import { EntityLink } from '../../ui/EntityLink';
import { OWN_CALLERS } from '../keys/spenders';

export function CallerLink({ name, variant = 'text' }: { name: string; variant?: 'text' | 'tag' }): ReactElement {
  if (NAME.test(name) && !OWN_CALLERS.includes(name)) return <EntityLink kind="agent" name={name} variant={variant} title={`Agent ${name}`} />;
  return <EntityLink kind="caller" name={name} variant={variant} />;
}
