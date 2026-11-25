// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The X-Bobr-Reason rule: the server takes at most 1000 bytes of UTF-8, trimmed, with no control
// characters. reasonProblem says what to fix, or undefined when the reason can be sent.
export function reasonProblem(reason: string): string | undefined {
  const r = reason.trim();
  if (!r) return 'Say why you make this change.';
  if (new TextEncoder().encode(r).length > 1000 || /\p{Cc}/u.test(r)) return 'Keep the message under 1000 bytes, on one line.';
  return undefined;
}
