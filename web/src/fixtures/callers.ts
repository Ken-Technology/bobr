// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The demo's key renames: a key's name is the caller of its calls, and the server counts a renamed key's
// calls under its new name. The keys fixture records each rename here and the spend fixture reads it.
// Only fixtures mode and tests import this file.
const renamed = new Map<string, string>(); // a former name, to the name it became

// renameCaller records a key rename. The new name is no longer a former one, as on the server, so a key
// that takes back its own former name leaves no loop.
export function renameCaller(from: string, to: string): void {
  renamed.delete(to);
  renamed.set(from, to);
}

// callerNow follows a caller's renames to its name now.
export function callerNow(name: string): string {
  let n = name;
  for (let i = 0; i < 100 && renamed.has(n); i++) n = renamed.get(n)!;
  return n;
}

export function resetCallers(): void {
  renamed.clear();
}
