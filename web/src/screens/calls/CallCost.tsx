// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactElement } from 'react';
import { costDecimals, money, NONE } from '../../lib/format';
import { Chip, CostChip } from '../../ui/Chip';

// hasCost says whether a call has a cost to show: any amount above zero, and the zero of one that answered for
// free. A call that failed or was refused and cost nothing has none recorded, and every place that says one
// call's cost shows a dash for it, as an empty cell of the calls list does.
export const hasCost = (usd: number | undefined, status: string | undefined): boolean => !!usd || status === 'ok';

// costDigits is how many decimals a column of costs writes, the same for every row of it: the kit's costDecimals
// (lib/format.ts) over the column's amounts, two, or as many as the smallest amount under a cent takes. A call
// with no cost recorded counts as none. A list reads it from the rows it shows and hands it to each cell
// (costText, CostCell, CallCost), so the costs of a column line up at their right edge.
export function costDigits(amounts: readonly (number | undefined)[]): number {
  return costDecimals(amounts.map((usd) => usd ?? 0));
}

// costText is an amount with that many decimals, as the kit's money writes it: "$0.0100", "$0.0042",
// "$1,204.5000". An amount the decimals would write as nothing keeps its own two digits, so a small cost never
// reads as free. Without digits it is money's own text.
export function costText(usd: number, digits?: number): string {
  return money(usd, digits);
}

// CostCell is one cost of a column: the kit's cost chip with the column's decimals.
export function CostCell({ usd, digits, size }: { usd: number; digits?: number; size?: 'md' | 'sm' }): ReactElement {
  return <CostChip usd={usd} size={size} digits={digits} />;
}

// CallCost is one call's cost as a chip: the amount, or the dash. digits is the column's (costDigits), where the
// chip stands in a column of them.
export function CallCost({ usd, status, size, digits }: { usd?: number; status?: string; size?: 'md' | 'sm'; digits?: number }): ReactElement {
  return hasCost(usd, status) ? <CostCell usd={usd ?? 0} size={size} digits={digits} /> : <Chip size={size} title="No cost recorded">{NONE}</Chip>;
}
