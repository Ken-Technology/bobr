// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { HTMLAttributes } from 'react';
import { costDecimals, count, duration, money, tokens, underDecimals } from '../lib/format';
import { Icon, type IconName } from './Icon';
import type { StatusTone } from './status';
import '../styles/chip.css';

// A chip's tones are a status's (ui/status.ts), so statusOf's answer goes straight in: <Chip tone={statusOf(v).tone}>.
// neutral, none and off draw the same plain chip: a ring with a dash and a slash have no color.
type Tone = 'neutral' | StatusTone;
type Size = 'md' | 'sm';
const PLAIN: ReadonlySet<Tone> = new Set<Tone>(['neutral', 'none', 'off']);

// Chip is one measure or tag of a row, in a small box: neutral unless tone says it passes (ok), runs (run: the
// same green, "Catching up"), warns (warn) or is the row's problem (fail): a failing step's duration is a red chip,
// and so is its reason ("timeout"); a reason that only warns ("retried") is amber. mono sets an id or a model id
// in the code font. size sm is the 20px chip of a tree row, where a line of chips must not wrap. outline draws a
// tag (a label, an environment) as a hairline box with no fill. With href the whole chip is a link, as a record's
// tag is (EntityLink's variant "tag" draws those; an href here is for what EntityLink has no kind for, or a count
// of the tags that did not fit, "+1"). Such a tag of a linked record passes outline too, so it is drawn as
// EntityLink's tag is. A chip that is a value of its row (a role, a status by its tone) stays filled when it
// also leads somewhere: an address alone rings nothing.
export function Chip({ icon, tone = 'neutral', mono, size = 'md', outline, href, className, children, ...rest }:
  { icon?: IconName; tone?: Tone; mono?: boolean; size?: Size; outline?: boolean; href?: string } & HTMLAttributes<HTMLSpanElement>) {
  const cls = ['chip', !PLAIN.has(tone) && tone, size === 'sm' && 'sm', outline && 'ol', mono && 'mono', className].filter(Boolean).join(' ');
  const inside = (
    <>
      {icon && <Icon name={icon} size={12} />}
      {children}
    </>
  );
  return href === undefined ? <span {...rest} className={cls}>{inside}</span> : <a {...(rest as HTMLAttributes<HTMLElement>)} href={href} className={cls}>{inside}</a>;
}

// DurationChip is how long something took. It is red when fail says the time is the row's problem (the step
// failed), or with slowMs from that many milliseconds up, and amber when warn says the time only warns (an alert
// on it is pending). Red wins over amber.
export function DurationChip({ ms, slowMs, fail, warn, size }: { ms: number; slowMs?: number; fail?: boolean; warn?: boolean; size?: Size }) {
  return <Chip icon="clock" size={size} tone={fail || (slowMs !== undefined && ms >= slowMs) ? 'fail' : warn ? 'warn' : 'neutral'}>{duration(ms)}</Chip>;
}

// TokensChip is a token count, short ("1.2k"); its tooltip and a screen reader get the whole count and the unit.
// dir says which way the tokens went, after the number: "1.2k in", "340 out".
export function TokensChip({ n, size, dir }: { n: number; size?: Size; dir?: 'in' | 'out' }) {
  const unit = n === 1 ? 'token' : 'tokens';
  return (
    <Chip icon="tokens" size={size} title={`${count(n)} ${unit}${dir ? ` ${dir}` : ''}`}>
      {tokens(n)}
      <span className="chip-sr"> {unit}</span>
      {dir && ` ${dir}`}
    </Chip>
  );
}

// CostChip is an amount in dollars after the cost icon, as a duration is after its clock: a measure chip says
// what it measures. It is red when the cost is the row's problem and amber when warn says it only warns (a
// budget near its limit); red wins over amber. digits is for a column of costs, which share
// one precision: the decimals every chip of the column has (costDecimals in lib/format.ts, over the column's
// amounts: two, or four with an amount under a dollar, never more), "$0.0300" over "$0.0042". An amount under the
// least those decimals say reads as under it, "<$0.0001", and the chip's tooltip holds the amount as money
// writes it, "$0.000051"; a zero is "$0.0000". Without digits it is one record's cost with no column around it, by
// the same rule: "$0.0270", as the record's row says, and "$1.25". In a
// column the chip stands at the right, as a number does: the column says align right. A chip of a column has
// digits of one width (chip.css's nums), so the decimal points of the column are under one another. title is a
// tooltip its caller gives in place of that one: the whole amount of one the column's decimals cut.
export function CostChip({ usd, fail, warn, size, digits, title }: { usd: number; fail?: boolean; warn?: boolean; size?: Size; digits?: number; title?: string }) {
  const to = digits ?? costDecimals([usd]);
  return (
    <Chip icon="coin" size={size} tone={fail ? 'fail' : warn ? 'warn' : 'neutral'} className={digits === undefined ? undefined : 'nums'} title={title ?? (underDecimals(usd, to) ? money(usd) : undefined)}>
      {money(usd, to)}
    </Chip>
  );
}
