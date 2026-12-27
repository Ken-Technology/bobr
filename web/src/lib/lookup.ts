// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// lookup is table[key] when the table itself holds key, else undefined. A plain object answers constructor,
// toString and __proto__ for a key it was never given: they are Object.prototype's. So a table read by a
// name that a person, a caller or the address chose is read through lookup. A key's client, an operation, a
// variant or a message's role may be named constructor, and `TABLE[name] ?? name` would then hand a
// function to code that expects words.
export function lookup<T extends object>(table: T | null | undefined, key: string | null | undefined): T[keyof T] | undefined {
  return table && key != null && Object.hasOwn(table, key) ? table[key as keyof T] : undefined;
}
