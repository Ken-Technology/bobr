// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactElement } from 'react';
import { money, NONE } from '../../lib/format';
import { Chip, CostChip } from '../../ui/Chip';

// hasCost says whether a call has a cost to show: any amount above zero, and the zero of one that answered for
// free. A call that failed or was refused and cost nothing has none recorded, and every place that says one
// call's cost shows a dash for it, as an empty cell of the calls list does.
export const hasCost = (usd: number | undefined, status: string | undefined): boolean => !!usd || status === 'ok';

// costDigits is how many digits after the point a column of costs writes, the same for every row of it: two, as
// money has them, and four as soon as one cost of the column is under a cent. So the costs of a column line up at
// their right edge, and the cheapest call has no longer a chip than the dearest. A list reads it from the rows
// it shows and hands it to each cell (costText, CallCost).
export function costDigits(amounts: readonly (number | undefined)[]): 2 | 4 {
  return amounts.some((usd) => !!usd && Math.round(Math.abs(usd) * 1e4) < 100) ? 4 : 2;
}

// costText is an amount with that many digits after the point: "$0.0100", "$0.0001", "$1,204.5000". The dollars
// and the cents are money's (lib/format.ts), and the digits past the cents follow them. An amount the digits
// would write as nothing says it is under the smallest one they write, "<$0.0001", so a small cost never reads
// as free. Without digits it is money's own text, which gives an amount under a cent two significant digits.
export function costText(usd: number, digits?: number): string {
  if (digits === undefined || digits < 2) return money(usd);
  const scale = 10 ** digits;
  const a = Math.abs(usd);
  const steps = Math.round(a * scale);
  if (steps === 0 && a > 0) return `<${costText(1 / scale, digits)}`;
  const past = 10 ** (digits - 2); // how many steps a cent holds
  const cents = money(Math.floor(steps / past) / 100);
  return (usd < 0 ? '-' : '') + cents + (digits > 2 ? String(steps % past).padStart(digits - 2, '0') : '');
}

// costFact is one call's cost among its facts, where no tooltip holds the whole amount: with the column's digits
// where they say as much of it as money does ("$0.0114" beside a row that reads "$0.0114"), else money's own text.
// So an amount under a cent is never written as "<$0.01", rounded up to "$0.01" or cut to one digit.
export function costFact(usd: number, digits?: number): string {
  const whole = money(usd);
  const said = whole.length - whole.indexOf('.') - 1; // the digits after the point money gives the amount
  return digits === undefined || said > digits ? whole : costText(usd, digits);
}

// CostCell is one cost of a column as the kit's chip: the amount with the column's digits, and the whole amount
// in its tooltip when the digits cut it.
export function CostCell({ usd, digits, size, className }: { usd: number; digits?: number; size?: 'md' | 'sm'; className?: string }): ReactElement {
  if (digits === undefined && !className) return <CostChip usd={usd} size={size} />;
  const text = costText(usd, digits);
  const whole = money(usd);
  const cut = digits !== undefined && Math.abs(Math.round(Math.abs(usd) * 10 ** digits) / 10 ** digits - Math.abs(usd)) > 1e-12;
  return <Chip size={size} className={className} title={cut ? whole : undefined}>{text}</Chip>;
}

// CallCost is one call's cost as a chip: the amount, or the dash. digits is the column's (costDigits), where the
// chip stands in a column of them.
export function CallCost({ usd, status, size, digits }: { usd?: number; status?: string; size?: 'md' | 'sm'; digits?: number }): ReactElement {
  return hasCost(usd, status) ? <CostCell usd={usd ?? 0} size={size} digits={digits} /> : <Chip size={size} title="No cost recorded">{NONE}</Chip>;
}
