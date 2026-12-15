// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Spend > Keys and agents: the sub-tabs, and the table of everything that can spend (KeysTable.tsx),
// which also holds the revoke panel.
import { href } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { KeysTable } from './KeysTable';

// KEYS_TABS are the parts of Spend > Keys and agents.
export const KEYS_TABS: { value: 'keys' | 'connect'; label: string; href: string }[] = [
  { value: 'keys', label: 'API keys', href: href('keys') },
  { value: 'connect', label: 'Connect an agent', href: href('keys', 'connect') },
];

export function Keys() {
  return (
    <div className="ky">
      <SectionHeader tab="keys" />
      <SubTabs label="Keys and agents" value="keys" tabs={KEYS_TABS} />
      <KeysTable />
    </div>
  );
}
