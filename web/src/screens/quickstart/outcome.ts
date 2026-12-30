// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// How the call a wait caught ended, for the wait's banner (FirstCall): the word that ends its sentence, and for a
// call that did not go through why, as the server wrote it, and whether a model it does not know is the reason.
import type { CallRow } from '../../api/types';
import { errorWords } from '../calls/calls';

export interface Outcome {
  ok: boolean;
  word: string; // the name of the banner's mark
  said: string; // "The first call" goes before it
  why?: string; // the server's reason; undefined for a call that went through, and when the row holds none
  noModel?: boolean; // the call named a model the project has not
}

// UNKNOWN_MODEL is the server's sentence for a call whose model the registry does not hold (internal/registry
// Resolve). The row has no code of its own for it: its error kind is bad_request, as for any other wrong call.
const UNKNOWN_MODEL = /^model [^]+ is not registered$/;

export function outcomeOf(call: CallRow): Outcome {
  if (call.status === 'ok') return { ok: true, word: 'Arrived', said: 'arrived' };
  const refused = call.status === 'refused';
  // A sensitive call's row, and one with capture off, keep the kind of the error and not its message.
  const why = call.error_message || (call.error_kind && errorWords(call.error_kind)) || undefined;
  return { ok: false, word: refused ? 'Refused' : 'Failed', said: refused ? 'was refused' : 'failed', why, noModel: UNKNOWN_MODEL.test(call.error_message ?? '') };
}
