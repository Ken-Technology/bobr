// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TrafficShares picks each variant's share of an operation's traffic, in whole percents that add up to 100: one row
// per variant, the control first, each with a slider and a number. A share changes only when the person changes it:
// no other share moves to keep the total, so what they type stays, and the total line says when it is off. Styled by
// page.css (.ts-*).
import { type ReactElement, useId, useState } from 'react';
import { lookup } from '../../lib/lookup';
import { NumberField } from '../../ui/form';
import { Chip } from '../../ui/Chip';
import { Button } from '../../ui/kit';

const SMALL_HINT = '10% to each new variant, so a mistake reaches few users';
// COLORS is how many segment colors page.css has (.ts-c0 to .ts-c3); more variants take them again.
const COLORS = 4;

const cx = (...n: (string | false | undefined)[]) => n.filter(Boolean).join(' ');
const round = (n: number) => Number(n.toFixed(2));

// ordered is variants with the control first and the rest in their order.
export function ordered(variants: string[], control: string): string[] {
  return variants.includes(control) ? [control, ...variants.filter((v) => v !== control)] : variants;
}

// evenShares splits 100 evenly between variants, the remainder to the control (the first variant when control is not
// given): 34/33/33 for three.
export function evenShares(variants: string[], control = variants[0]): Record<string, number> {
  if (!variants.length) return {};
  const each = Math.floor(100 / variants.length);
  const out = Object.fromEntries(variants.map((v) => [v, each]));
  out[variants.includes(control) ? control : variants[0]] += 100 - each * variants.length;
  return out;
}

// smallStart gives 10% to each variant other than the control and the rest to the control. With more than nine others,
// each gets what still leaves the control at least as much as one of them.
export function smallStart(variants: string[], control: string): Record<string, number> {
  const others = variants.filter((v) => v !== control).length;
  const each = Math.min(10, Math.floor(100 / Math.max(variants.length, 1)));
  return Object.fromEntries(variants.map((v) => [v, v === control ? 100 - each * others : each]));
}

// One row per variant of the operation, the control first: a range slider and a number field in percent.
// Shares are whole percents; the total must be 100.
export function TrafficShares(p: { variants: string[]; control: string; value: Record<string, number>; onChange(v: Record<string, number>): void; disabled?: boolean }): ReactElement {
  const uid = useId();
  const rows = ordered(p.variants, p.control);
  // blank holds the variants whose number the person cleared: the share counts as 0 and the field stays empty.
  const [blank, setBlank] = useState<ReadonlySet<string>>(new Set());
  const share = (v: string) => lookup(p.value, v) ?? 0;
  const total = rows.reduce((n, v) => n + share(v), 0);
  const all = (next: Record<string, number>) => Object.fromEntries(rows.map((v) => [v, lookup(next, v) ?? 0]));

  const set = (v: string, n: number | null) => {
    setBlank((b) => {
      const next = new Set(b);
      if (n === null) next.add(v);
      else next.delete(v);
      return next;
    });
    p.onChange(all({ ...p.value, [v]: n ?? 0 }));
  };
  const preset = (next: Record<string, number>) => {
    setBlank(new Set());
    p.onChange(all(next));
  };
  // The bar's segments are each share of 100, or of the total when it is above 100.
  const width = (v: string) => round((Math.min(100, Math.max(0, share(v))) / Math.max(total, 100)) * 100);

  return (
    <div className="ts">
      <div className="ts-rows">
        {rows.map((v, i) => {
          const n = share(v);
          return (
            <div key={v} className={cx('ts-row', n === 0 && 'zero')}>
              <span className="ts-n">
                <span className={`ts-sw ts-c${i % COLORS}`} aria-hidden="true" />
                <span className="mono ts-name">{v}</span>
                {v === p.control && <Chip outline>Control</Chip>}
                {n === 0 && <span className="ts-none">no traffic</span>}
              </span>
              <input type="range" className="ts-range" min={0} max={100} step={1} value={Math.min(100, Math.max(0, n))}
                aria-label={`${v} share`} disabled={p.disabled} onChange={(e) => set(v, Number(e.target.value))} />
              <NumberField className="ts-num" aria-label={`${v} share`} value={blank.has(v) && n === 0 ? null : n} unit="%" integer min={0} max={100}
                disabled={p.disabled} onChange={(x) => set(v, x)} />
            </div>
          );
        })}
      </div>
      <div className="ts-bar" aria-hidden="true">
        {rows.map((v, i) => {
          const w = width(v);
          // A name shows in its segment when it fits there, at phone width too.
          const fits = w >= (v.length * 7 + 14) / 3.4;
          return <span key={v} className={cx('ts-seg', `ts-c${i % COLORS}`, w === 0 && 'off')} style={{ width: `${w}%` }}>{fits ? v : ''}</span>;
        })}
      </div>
      <p className={cx('ts-total', total !== 100 && 'bad')} aria-live="polite">
        {total === 100 ? 'Total 100%' : `Total ${total}%. Make the shares add up to 100%.`}
      </p>
      <div className="ts-presets">
        <Button size="sm" disabled={p.disabled} onClick={() => preset(evenShares(rows, p.control))}>Split evenly</Button>
        <Button size="sm" disabled={p.disabled} aria-describedby={`${uid}-small`} onClick={() => preset(smallStart(rows, p.control))}>Start small</Button>
        <span className="ts-hint" id={`${uid}-small`}>{SMALL_HINT}</span>
      </div>
    </div>
  );
}
