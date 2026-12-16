// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A key's grants in words. A grant lets a key do one thing beyond its role (docs/concepts/projects-and-keys.md):
// tenant_keys, tenant_data, budget-limits:<budget>, rate-limits:<rate limit> and prompts:<entry>, an entry that ends
// in "/" covering the prompts under it.
import type { ReactNode } from 'react';
import { Pill } from '../../ui/kit';

// grantWords is what a grant lets the key do, its names in mono. A grant bobr does not know, or one with no name
// after its colon, reads as written.
export function grantWords(grant: string): ReactNode {
  if (grant === 'tenant_keys') return 'sets tenant keys';
  if (grant === 'tenant_data') return 'deletes tenant data';
  const i = grant.indexOf(':');
  const kind = grant.slice(0, i);
  const name = grant.slice(i + 1);
  const mono = <span className="mono">{name}</span>;
  if (i > 0 && name) {
    if (kind === 'budget-limits') return <>sets bucket limits of budget {mono}</>;
    if (kind === 'rate-limits') return <>sets bucket limits of rate limit {mono}</>;
    if (kind === 'prompts') return name.endsWith('/') ? <>writes prompts under {mono}</> : <>writes prompt {mono}</>;
  }
  return <span className="mono">{grant}</span>;
}

// GrantPill is one grant beside the key's role in the keys table: the words, and the grant as written on hover.
// ky-grant lets the words wrap inside the pill on a phone (keys.css).
export function GrantPill({ grant }: { grant: string }) {
  return <Pill tone="neutral" className="ky-grant" title={`A grant beyond the key's role: ${grant}`}>{grantWords(grant)}</Pill>;
}
