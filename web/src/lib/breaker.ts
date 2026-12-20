// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// When bobr stops sending a model's calls to a vendor that keeps failing (internal/gate), in words: the rules, as
// GET /admin/v1/status gives them, and the circuits open now, as GET /admin/v1/capacity lists them.
import type { components } from '../api/schema';
import { count, duration } from './format';
import { useSharedGet } from './objects';

export type BreakerRules = components['schemas']['Breaker'];
type Status = components['schemas']['Status'];

// useBreakerRules is the server's breaker, read once for every route drawn on the page; undefined until it
// answers, when it fails, and when the server does not tell.
export function useBreakerRules(): BreakerRules | undefined {
  return useSharedGet<Status>('/admin/v1/status').data?.breaker;
}

const HOUR = 3_600_000;
const MINUTE = 60_000;

// wait is a cool-down: "1 hour", "5 minutes", else duration's "30 s".
function wait(ms: number): string {
  if (ms >= HOUR && ms % HOUR === 0) return ms === HOUR ? '1 hour' : `${count(ms / HOUR)} hours`;
  if (ms >= MINUTE && ms % MINUTE === 0) return ms === MINUTE ? '1 minute' : `${count(ms / MINUTE)} minutes`;
  return duration(ms);
}

// breakerWords is the route's "When a vendor keeps failing" rule.
export function breakerWords(b: BreakerRules): string {
  const failures = b.failures === 1 ? '1 failure' : `${count(b.failures)} failures`;
  return (
    `After ${failures} in a row, bobr stops sending this model's calls to that vendor for ${wait(b.cool_down_ms)}, then lets one call through to try it again. ` +
    `A rate limit with a wait stops it for that wait, never longer than ${wait(b.max_open_ms)}. ` +
    `A billing or key failure stops every model of that vendor for ${wait(b.vendor_cool_down_ms)}. ` +
    `A timeout counts as a failure only once the try has run ${duration(b.slow_timeout_ms)}, or the vendor's own timeout when that is shorter.`
  );
}

export type OpenCircuit = components['schemas']['OpenCircuit'];

// circuitOf is the circuit a route entry of model at vendor shows: the vendor's own, which stops every model,
// else the model's; undefined when neither is open.
export function circuitOf(circuits: OpenCircuit[] | undefined, model: string, vendor: string): OpenCircuit | undefined {
  const mine = (circuits ?? []).filter((c) => c.vendor === vendor);
  return mine.find((c) => !c.model) ?? mine.find((c) => c.model === model);
}

// circuitWords is an open circuit in words: "Stopped, 20 s left", "Stopped for every model, 4 min left", or, once
// its wait is over, "Trying again with the next call"; '' for none. Time left is rounded up: whole seconds under a
// minute, whole minutes from there, "ending" under a second.
export function circuitWords(c?: OpenCircuit, now: number = Date.now()): string {
  if (!c) return '';
  if (c.trial) return 'Trying again with the next call';
  const ms = Date.parse(c.until) - now;
  const s = Math.ceil(ms / 1000); // 59.5 s rounds up to a minute, never "60 s"
  const left = !(ms >= 1000) ? 'ending' : s < 60 ? `${count(s)} s left` : `${count(Math.ceil(ms / MINUTE))} min left`;
  return c.model ? `Stopped, ${left}` : `Stopped for every model, ${left}`;
}
