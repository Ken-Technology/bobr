// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Where key sign-in keeps the key: sessionStorage, or localStorage when the person ticks
// "Keep me signed in on this device". The API client reads it for every request.
const NAME = 'bobr-key';

// A browser that blocks storage throws on reading the sessionStorage and localStorage globals
// themselves, so each is read inside a try.
function read(s: () => Storage): string | null {
  try {
    return s().getItem(NAME);
  } catch {
    return null;
  }
}

// storedKey returns the key the app signs in with, or null.
export function storedKey(): string | null {
  return read(() => sessionStorage) ?? read(() => localStorage);
}

// storeKey keeps key in one storage and removes it from the other.
export function storeKey(key: string, keep: boolean): void {
  forgetKey();
  try {
    (keep ? localStorage : sessionStorage).setItem(NAME, key);
  } catch {
    // A browser that refuses storage signs in for this page only; the next request has no key.
  }
}

// forgetKey removes the key from both storages.
export function forgetKey(): void {
  for (const s of [() => sessionStorage, () => localStorage]) {
    try {
      s().removeItem(NAME);
    } catch {
      // Nothing stored.
    }
  }
}
