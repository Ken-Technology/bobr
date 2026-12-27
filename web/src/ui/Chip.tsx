// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { HTMLAttributes } from 'react';
import { count, duration, money, tokens } from '../lib/format';
import { Icon, type IconName } from './Icon';
import '../styles/chip.css';

// Chip is one measure or tag of a row, in a small box: neutral unless tone says it passes (ok), warns (warn) or is
// the row's problem (fail). mono sets an id or a model id in the code font.
export function Chip({ icon, tone = 'neutral', mono, className, children, ...rest }:
  { icon?: IconName; tone?: 'neutral' | 'ok' | 'warn' | 'fail'; mono?: boolean } & HTMLAttributes<HTMLSpanElement>) {
  return (
    <span {...rest} className={['chip', tone !== 'neutral' && tone, mono && 'mono', className].filter(Boolean).join(' ')}>
      {icon && <Icon name={icon} size={12} />}
      {children}
    </span>
  );
}

// DurationChip is how long something took. With slowMs it is red from that many milliseconds up.
export function DurationChip({ ms, slowMs }: { ms: number; slowMs?: number }) {
  return <Chip icon="clock" tone={slowMs !== undefined && ms >= slowMs ? 'fail' : 'neutral'}>{duration(ms)}</Chip>;
}

// TokensChip is a token count, short ("1.2k"); its tooltip and a screen reader get the whole count and the unit.
export function TokensChip({ n }: { n: number }) {
  const unit = n === 1 ? 'token' : 'tokens';
  return (
    <Chip icon="coin" title={`${count(n)} ${unit}`}>
      {tokens(n)}
      <span className="chip-sr"> {unit}</span>
    </Chip>
  );
}

// CostChip is an amount in dollars, red when the cost is the row's problem.
export function CostChip({ usd, fail }: { usd: number; fail?: boolean }) {
  return <Chip tone={fail ? 'fail' : 'neutral'}>{money(usd)}</Chip>;
}
