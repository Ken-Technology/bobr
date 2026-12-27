// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactElement } from 'react';
import { NONE } from '../../lib/format';
import { Chip, CostChip } from '../../ui/Chip';

// hasCost says whether a call has a cost to show: any amount above zero, and the zero of one that answered for
// free. A call that failed or was refused and cost nothing has none recorded, and every place that says one
// call's cost shows a dash for it, as an empty cell of the calls list does.
export const hasCost = (usd: number | undefined, status: string | undefined): boolean => !!usd || status === 'ok';

// CallCost is one call's cost as a chip: the amount, or the dash.
export function CallCost({ usd, status, size }: { usd?: number; status?: string; size?: 'md' | 'sm' }): ReactElement {
  return hasCost(usd, status) ? <CostChip usd={usd ?? 0} size={size} /> : <Chip size={size} title="No cost recorded">{NONE}</Chip>;
}
