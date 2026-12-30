// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactElement } from 'react';
import { costDecimals, money, NONE, oneCost } from '../../lib/format';
import { Chip, CostChip } from '../../ui/Chip';

// hasCost says whether a call has a cost to show: any amount above zero, and the zero of one that answered for
// free. A call that failed or was refused and cost nothing has none recorded, and every place that says one
// call's cost shows a dash for it, as an empty cell of the calls list does.
export const hasCost = (usd: number | undefined, status: string | undefined): boolean => !!usd || status === 'ok';

// costDigits is how many decimals a column of costs writes, the same for every row of it: the kit's costDecimals
// (lib/format.ts) over the column's amounts: four when one of them is under a dollar, else two. A call with no cost
// recorded (undefined) counts as none. A list reads it from the rows it shows and hands it to each cell
// (costText, CostCell, CallCost), so the costs of a column line up at their right edge.
export function costDigits(amounts: readonly (number | undefined)[]): number {
  return costDecimals(amounts.filter((usd) => usd !== undefined));
}

// costText is one cost with that many decimals, as the kit's money writes it: "$0.0100", "$0.0042", "$1,204.5000",
// and "<$0.0001" for an amount those decimals would write as nothing. Without digits it is the text of a cost with
// no column around it, by the same rule (the kit's oneCost): "$0.0270", "$1.25".
export function costText(usd: number, digits?: number): string {
  return digits === undefined ? oneCost(usd) : money(usd, digits);
}

// decimalsOf is how many digits after the point money gives an amount of its own: two, and as many as two
// significant digits take under a cent.
const decimalsOf = (usd: number): number => {
  const whole = money(usd);
  return whole.length - whole.indexOf('.') - 1;
};

// wholeOf is the whole amount, as money writes it, of a cost its decimals cut ("$0.000051" of "<$0.0001"): the
// tooltip of what shows the cost. undefined for one that says its amount.
const wholeOf = (usd: number, digits?: number): string | undefined => (decimalsOf(usd) > (digits ?? costDigits([usd])) ? money(usd) : undefined);

// costFact is a cost where no tooltip can hold the whole amount, such as a name a screen reader says: costText's
// words where they say as much of it as money does, else money's own text. So an amount under a cent is never
// said as "<$0.0001" or cut to one digit there.
export function costFact(usd: number, digits?: number): string {
  return wholeOf(usd, digits) ?? costText(usd, digits);
}

// CostValue is a cost as plain text, in a line of facts or a cell of numbers: costText's words, with the whole
// amount as the tooltip of one its decimals cut.
export function CostValue({ usd, digits }: { usd: number; digits?: number }): ReactElement {
  const whole = wholeOf(usd, digits);
  return whole ? <span title={whole}>{costText(usd, digits)}</span> : <>{costText(usd, digits)}</>;
}

// CostCell is one cost as the kit's cost chip, with the column's decimals, or without digits those of a cost with no
// column around it. Where they cut the amount, the whole amount is the chip's tooltip.
// className is for a caller that still passes one: it gets a wrapper of that class around the chip.
export function CostCell({ usd, digits, size, className }: { usd: number; digits?: number; size?: 'md' | 'sm'; className?: string }): ReactElement {
  const chip = <CostChip usd={usd} size={size} digits={digits ?? costDigits([usd])} title={wholeOf(usd, digits)} />;
  return className ? <span className={className}>{chip}</span> : chip;
}

// CallCost is one call's cost as a chip: the amount, or the dash. digits is the column's (costDigits), where the
// chip stands in a column of them.
export function CallCost({ usd, status, size, digits }: { usd?: number; status?: string; size?: 'md' | 'sm'; digits?: number }): ReactElement {
  return hasCost(usd, status) ? <CostCell usd={usd ?? 0} size={size} digits={digits} /> : <Chip size={size} title="No cost recorded">{NONE}</Chip>;
}
