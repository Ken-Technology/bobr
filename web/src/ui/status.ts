// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One status for the whole app: statusOf reads a status string as the API sends it (a call's, a span's, a
// trace's, an attempt's, an alert's, a run's, a batch job's, an experiment's, a budget's, a key's, a model's upstream
// and in the catalog, a family's move, a review item's) and answers the tone StatusIcon draws and the word a
// person reads. A screen never maps a status itself, so one failed trace is not a red cross in the list, "No
// status" on its step and "error" on its page.
//   <StatusIcon {...statusOf(span.status, { ended: span.end_time !== undefined })} />   (label is the word)
// The tones follow the design system: green is running or passing, amber a warning or stale, red failing, and
// grey what is off (the slash) or neutral (a dash in a ring). A state a screen works out itself (an agent is stale
// by its last call) uses the same words: statusOf('stale'), or StatusMark's tone and word.

// StatusTone is what the mark looks like: ok a green check, fail a red cross, warn an amber dash, run a
// spinning ring, off a grey slash (revoked, paused, disabled) and none a grey dash in a ring.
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
  // a batch job: a vendor's own batch spells it with two l's, bobr's batch job with one
  validating: { tone: 'run', word: 'Validating' },
  in_progress: { tone: 'run', word: 'In progress' },
  finalizing: { tone: 'run', word: 'Finalizing' },
  cancelling: { tone: 'run', word: 'Cancelling' },
  canceling: { tone: 'run', word: 'Canceling' },
  completed: { tone: 'ok', word: 'Completed' },
  expired: { tone: 'warn', word: 'Expired' },
  cancelled: { tone: 'off', word: 'Cancelled' },
  canceled: { tone: 'off', word: 'Canceled' },
  draft: { tone: 'none', word: 'Draft' },
  // a batch job's chunks and rows
  planned: { tone: 'none', word: 'Planned' },
  queued: { tone: 'none', word: 'Queued' },
  submitting: { tone: 'run', word: 'Submitting' },
  succeeded: { tone: 'ok', word: 'Succeeded' },
  ended: { tone: 'ok', word: 'Ended' },
  abandoned: { tone: 'off', word: 'Abandoned' },
  // an experiment, an eval run's result, a gate, a case
  concluded: { tone: 'ok', word: 'Concluded' },
  passed: { tone: 'ok', word: 'Passed' },
  pass: { tone: 'ok', word: 'Passed' },
  regression: { tone: 'fail', word: 'Got worse' },
  undecided: { tone: 'warn', word: 'Undecided' },
  reused: { tone: 'ok', word: 'Reused' },
  skipped: { tone: 'off', word: 'Skipped' },
  grader_error: { tone: 'warn', word: 'Grader error' },
  // an experiment's result, and what overrules it: a split check that failed, a guardrail an arm broke
  better: { tone: 'ok', word: 'Better' },
  worse: { tone: 'fail', word: 'Worse' },
  equivalent: { tone: 'none', word: 'Equivalent' },
  untrustworthy: { tone: 'fail', word: 'Untrustworthy' },
  guardrail: { tone: 'fail', word: 'Guardrail broken' },
  // an experiment's split check: the units each arm got against its weight
  too_few: { tone: 'none', word: 'Too few units yet' },
  mismatch: { tone: 'fail', word: 'Shares off plan' },
  leak: { tone: 'fail', word: 'Units leaked' },
  // a judge: at gate its scores count, advisory is calibrated and under the bar, uncalibrated was never checked
  gate: { tone: 'ok', word: 'Trusted' },
  advisory: { tone: 'warn', word: 'Not trusted yet' },
  uncalibrated: { tone: 'none', word: 'Not calibrated' },
  // a budget: red only while it blocks calls. within and near are how the home page says ok and alert.
  blocking: { tone: 'fail', word: 'Blocking' },
  over: { tone: 'warn', word: 'Over' },
  exhausted: { tone: 'warn', word: 'Over' },
  alert: { tone: 'warn', word: 'Alert' },
  counting: { tone: 'run', word: 'Catching up' },
  within: { tone: 'ok', word: 'Within its limit' },
  near: { tone: 'warn', word: 'Near its limit' },
  // an upstream check, a notification
  dry_run: { tone: 'ok', word: 'Dry run' },
  not_found: { tone: 'fail', word: 'Not found' },
  // a model's upstream state: every state but "up to date" waits on a person
  up_to_date: { tone: 'ok', word: 'Up to date' },
  newer_version: { tone: 'warn', word: 'Newer version' },
  price_changed: { tone: 'warn', word: 'Price changed' },
  retiring: { tone: 'warn', word: 'Retiring' },
  // a catalog model's life: ga is generally available
  ga: { tone: 'ok', word: 'Available' },
  preview: { tone: 'warn', word: 'Preview' },
  deprecated: { tone: 'warn', word: 'Deprecated' },
  retired: { tone: 'off', word: 'Retired' },
  // an id a vendor lists, and where the project stands with it
  new: { tone: 'none', word: 'New' },
  in_use: { tone: 'none', word: 'In use' },
  available: { tone: 'none', word: 'Available' },
  gone: { tone: 'off', word: 'Gone' },
  // a suggestion in the inbox or the review queue, a family's move
  open: { tone: 'none', word: 'Open' },
  applied: { tone: 'ok', word: 'Applied' },
  auto_applied: { tone: 'ok', word: 'Applied automatically' },
  accepted: { tone: 'ok', word: 'Accepted' },
  dismissed: { tone: 'off', word: 'Dismissed' },
  rejected: { tone: 'off', word: 'Rejected' },
  undone: { tone: 'off', word: 'Undone' },
  closed: { tone: 'off', word: 'Closed' },
  moved: { tone: 'ok', word: 'Moved' },
  reverted: { tone: 'off', word: 'Reverted' },
  waiting: { tone: 'warn', word: 'Waiting' },
  // a key or an agent: stale made no call for a while, blocked is at its quota, idle and unused ask nothing
  active: { tone: 'ok', word: 'Active' },
  idle: { tone: 'none', word: 'Idle' },
  stale: { tone: 'warn', word: 'Stale' },
  blocked: { tone: 'fail', word: 'Blocked' },
  unused: { tone: 'none', word: 'Unused' },
  verified: { tone: 'ok', word: 'Verified' },
  unverified: { tone: 'none', word: 'Unverified' },
  // an alert, a message it sent. One whose filter is bad judges nothing until a person fixes it: failing.
  bad_filter: { tone: 'fail', word: 'Bad filter' },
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

// StatusKind is what a status is the status of, where a word reads differently there than for a call. An
// alert that is not firing and a budget inside its limit are "OK", not "Success", and an alert with no
// series to judge has "No data". A budget that is over still lets its calls through, and says so: "Over, not
// blocking" (one that blocks is "Blocking"). The review queue closes an item itself: "Closed by bobr". An
// experiment's split check that passed is "Split as planned", and a comparison of an arm with the control that is
// undecided is no warning, where an eval gate that could not decide is: most comparisons are undecided for most
// of a run.
export type StatusKind = 'alert' | 'budget' | 'review' | 'split' | 'comparison';

const READ_OF: Record<StatusKind, Record<string, StatusRead>> = {
  alert: { ok: { tone: 'ok', word: 'OK' }, none: { tone: 'none', word: 'No data' } },
  budget: { ok: { tone: 'ok', word: 'OK' }, over: { tone: 'warn', word: 'Over, not blocking' } },
  review: { closed: { tone: 'off', word: 'Closed by bobr' } },
  split: { ok: { tone: 'ok', word: 'Split as planned' } },
  comparison: { undecided: { tone: 'none', word: 'Undecided' } },
};

// The values that say no status was set: a span's "unset", an empty string, nothing.
const UNSET = new Set(['', 'unset', 'none', 'unknown']);

// sentence is a word the table does not know, as a person reads it: "half_open" is "Half open".
function sentence(value: string): string {
  const words = value.replace(/[_-]+/g, ' ');
  return words[0].toUpperCase() + words.slice(1);
}

// statusOf reads value in any case. A status that was set wins. One that was not ("unset", "", undefined)
// is read from ended: an ended step that set no status passed (Success), one still going is Running, and
// with ended left out nothing is known (No status). A word this file does not list keeps its own text
// with the neutral ring, so nothing the API says is hidden. of says what the status belongs to, for the
// few words that read differently there: statusOf(alert.state, { of: 'alert' }) reads ok as "OK".
export function statusOf(value: string | undefined, opts?: { ended?: boolean; of?: StatusKind }): StatusRead {
  const key = (value ?? '').trim().toLowerCase();
  const known = (opts?.of && Object.hasOwn(READ_OF[opts.of], key) ? READ_OF[opts.of][key] : undefined) ?? (Object.hasOwn(READ, key) ? READ[key] : undefined);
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
