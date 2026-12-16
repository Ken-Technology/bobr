// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// mismatchText is a thinking warning with its object names in backticks, so ChangeLine draws them in mono:
// "operation `agents.plan` takes thinking low from group `support`, but model `mid-1` ...".
export function mismatchText(message: string): string {
  return message.replace(/\b(operation|override|group|model|family|variant) ([a-z0-9][a-z0-9._-]*)/g, '$1 `$2`');
}
