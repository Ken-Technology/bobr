// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// When bobr stops sending a model's calls to a vendor that keeps failing (internal/gate), as GET /admin/v1/status
// gives it, in words.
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
