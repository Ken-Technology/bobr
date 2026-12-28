// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A key's grants in words. A grant lets a key do one thing beyond its role (docs/concepts/projects-and-keys.md):
// tenant_keys, tenant_data, budget-limits:<budget>, rate-limits:<rate limit> and prompts:<entry>, an entry that ends
// in "/" covering the prompts under it.
import type { ReactNode } from 'react';
import { EntityLink } from '../../ui/EntityLink';

// Said is a grant taken apart: its words, the name they end with, and what that name is: a record with a page, code,
// or, with no as, plain text.
interface Said { words: string; name?: string; as?: 'budget' | 'prompt' | 'code' }

function said(grant: string, line: boolean): Said {
  const [sets, deletes, writes] = line ? ['Set', 'Delete', 'Write'] : ['sets', 'deletes', 'writes'];
  if (grant === 'tenant_keys') return { words: `${sets} tenant keys` };
  if (grant === 'tenant_data') return { words: `${deletes} tenant data` };
  const i = grant.indexOf(':');
  const kind = grant.slice(0, i);
  const name = grant.slice(i + 1);
  if (i > 0 && name) {
    if (kind === 'budget-limits') return { words: `${sets} bucket limits of budget`, name, as: 'budget' };
    if (kind === 'rate-limits') return { words: `${sets} bucket limits of rate limit`, name };
    if (kind === 'prompts') return name.endsWith('/') ? { words: `${writes} prompts under`, name, as: 'code' } : { words: `${writes} prompt`, name, as: 'prompt' };
  }
  return { words: '', name: grant, as: 'code' };
}

// grantWords is what a grant lets the key do. A record it names is named as everywhere else: a budget and a
// prompt are the kit's link to their page, in the text face, and a rate limit, which has no page, is its name in
// text. Mono is for what is written as code: the prefix of the prompts a grant covers, and a grant bobr does not
// know or one with no name after its colon, which reads as written. The words follow a subject ("ci-bot sets
// tenant keys"); line is for a line of its own in a list of what a key may do, worded as a role's line is
// ("Make AI calls"): "Set tenant keys".
export function grantWords(grant: string, line = false): ReactNode {
  const { words, name, as } = said(grant, line);
  if (name === undefined) return words;
  const named = as === 'code' ? <span className="mono">{name}</span> : as ? <EntityLink kind={as} name={name} /> : name;
  return words ? <>{words} {named}</> : named;
}

// grantText is the same words as plain text, for a tooltip: "sets bucket limits of budget support".
export function grantText(grant: string): string {
  const { words, name } = said(grant, false);
  return [words, name].filter(Boolean).join(' ');
}
