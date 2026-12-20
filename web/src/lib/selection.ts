// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// useSelection keeps the rows a person ticked in a list, for DataTable's selected and onSelect. scope is
// the list's filter as text: a new filter starts from nothing, so a bulk action never reaches a row the
// person cannot see, and going back to an earlier filter does not bring its ticks back. live is the keys
// the list holds now; a ticked key that left the list (deleted, renamed) drops out.
import { useMemo, useRef, useState } from 'react';

export interface Selection {
  selected: Set<string>;
  size: number;
  onSelect(keys: Set<string>): void;
  clear(): void;
  anchor: { current: string | undefined }; // the last row clicked, for Shift+click across the tables of one list (DataTable's range)
}

const NOTHING: Set<string> = new Set();

export function useSelection(scope: string, live?: readonly string[]): Selection {
  const [state, setState] = useState<{ scope: string; keys: Set<string> }>({ scope, keys: NOTHING });
  const anchor = useRef<string | undefined>(undefined);
  let keys = state.keys;
  if (state.scope !== scope) {
    // A new filter: forget the ticks now, while rendering, so no render shows the old ones under it.
    keys = NOTHING;
    setState({ scope, keys });
  }
  // liveKey stands for live, so a new array with the same keys keeps the same selection object.
  const liveKey = live?.join('\u0000');
  const selected = useMemo(() => {
    if (liveKey === undefined || keys.size === 0) return keys;
    const has = new Set(liveKey ? liveKey.split('\u0000') : []);
    const kept = [...keys].filter((k) => has.has(k));
    return kept.length === keys.size ? keys : new Set(kept);
  }, [keys, liveKey]);
  return {
    selected,
    size: selected.size,
    onSelect: (next) => setState({ scope, keys: next }),
    clear: () => setState({ scope, keys: NOTHING }),
    anchor,
  };
}
