// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One status for the whole app: statusOf reads a status string as the API sends it (a call's, a span's, a
// trace's, an attempt's, an alert's, a run's, a batch job's) and answers the tone StatusIcon draws and the
// word a person reads. A screen never maps a status itself, so one failed trace is not a red cross in the
// list, "No status" on its step and "error" on its page.
//   <StatusIcon {...statusOf(span.status, { ended: span.end_time !== undefined })} />   (label is the word)

// StatusTone is what the mark looks like: ok a green check, fail a red cross, warn an amber dash, run a
// spinning ring, off a grey slash (revoked, paused, disabled) and none an empty ring.
export type StatusTone = 'ok' | 'fail' | 'warn' | 'run' | 'off' | 'none';

export interface StatusRead {
  tone: StatusTone;
  word: string;
}

const READ: Record<string, StatusRead> = {
  // a call, an attempt, a trace, a span
  ok: { tone: 'ok', word: 'Success' },
  success: { tone: 'ok', word: 'Success' },
  error: { tone: 'fail', word: 'Error' },
  refused: { tone: 'warn', word: 'Refused' },
  recovered: { tone: 'warn', word: 'Recovered' },
  // a run, an upstream check
  running: { tone: 'run', word: 'Running' },
  done: { tone: 'ok', word: 'Done' },
  failed: { tone: 'fail', word: 'Failed' },
  stopped: { tone: 'warn', word: 'Stopped' },
  paused: { tone: 'off', word: 'Paused' },
  guarded: { tone: 'warn', word: 'Guarded' },
  not_modified: { tone: 'ok', word: 'Not modified' },
  // a batch job
  validating: { tone: 'run', word: 'Validating' },
  in_progress: { tone: 'run', word: 'In progress' },
  finalizing: { tone: 'run', word: 'Finalizing' },
  cancelling: { tone: 'run', word: 'Cancelling' },
  completed: { tone: 'ok', word: 'Completed' },
  expired: { tone: 'warn', word: 'Expired' },
  cancelled: { tone: 'off', word: 'Cancelled' },
  // an alert, a message it sent
  firing: { tone: 'fail', word: 'Firing' },
  pending: { tone: 'warn', word: 'Pending' },
  resolved: { tone: 'ok', word: 'Resolved' },
  sent: { tone: 'ok', word: 'Sent' },
  // what is switched off
  off: { tone: 'off', word: 'Off' },
  disabled: { tone: 'off', word: 'Off' },
  muted: { tone: 'off', word: 'Muted' },
  revoked: { tone: 'off', word: 'Revoked' },
};

// The values that say no status was set: a span's "unset", an empty string, nothing.
const UNSET = new Set(['', 'unset', 'none', 'unknown']);

// sentence is a word the table does not know, as a person reads it: "dry_run" is "Dry run".
function sentence(value: string): string {
  const words = value.replace(/[_-]+/g, ' ');
  return words[0].toUpperCase() + words.slice(1);
}

// statusOf reads value in any case. A status that was set wins. One that was not ("unset", "", undefined)
// is read from ended: an ended step that set no status passed (Success), one still going is Running, and
// with ended left out nothing is known (No status). A word this file does not list keeps its own text
// with the empty ring, so nothing the API says is hidden.
export function statusOf(value: string | undefined, opts?: { ended?: boolean }): StatusRead {
  const key = (value ?? '').trim().toLowerCase();
  const known = READ[key];
  if (known) return known;
  if (!UNSET.has(key)) return { tone: 'none', word: sentence(key) };
  if (opts?.ended === true) return READ.ok;
  if (opts?.ended === false) return READ.running;
  return { tone: 'none', word: 'No status' };
}

// STATUS_TONES is every tone with the word the kit shows beside it, in the order the kit draws them.
export const STATUS_TONES: readonly StatusRead[] = [
  READ.ok, READ.error, { tone: 'warn', word: 'Warning' }, READ.running, READ.off, { tone: 'none', word: 'No status' },
];
