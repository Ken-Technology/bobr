// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { STATUS_TONES, statusOf } from './status';

const read = (value: string | undefined, ended?: boolean) => {
  const s = statusOf(value, ended === undefined ? undefined : { ended });
  return `${s.tone}: ${s.word}`;
};

describe('statusOf', () => {
  it('reads a call, an attempt, a trace and a span one way', () => {
    expect(read('ok')).toBe('ok: Success');
    expect(read('error')).toBe('fail: Error');
    expect(read('refused')).toBe('warn: Refused');
  });

  it('reads a step that set no status from whether it ended: passed, still running, or not known', () => {
    // The failed trace's root step read "No status" with a hollow ring beside a red cross in the list.
    for (const unset of ['unset', '', undefined]) {
      expect(read(unset, true)).toBe('ok: Success');
      expect(read(unset, false)).toBe('run: Running');
      expect(read(unset)).toBe('none: No status');
    }
  });

  it('lets a status that was set win over ended', () => {
    expect(read('error', true)).toBe('fail: Error');
    expect(read('ok', false)).toBe('ok: Success');
  });

  it('reads a run, a batch job and an upstream check', () => {
    expect(['running', 'paused', 'done', 'stopped', 'failed'].map((s) => read(s)))
      .toEqual(['run: Running', 'off: Paused', 'ok: Done', 'warn: Stopped', 'fail: Failed']);
    expect(['validating', 'in_progress', 'finalizing', 'completed', 'expired', 'cancelling', 'cancelled'].map((s) => read(s)))
      .toEqual(['run: Validating', 'run: In progress', 'run: Finalizing', 'ok: Completed', 'warn: Expired', 'run: Cancelling', 'off: Cancelled']);
    expect(['guarded', 'not_modified'].map((s) => read(s))).toEqual(['warn: Guarded', 'ok: Not modified']);
  });

  it('reads an alert and what is switched off', () => {
    expect(['firing', 'pending', 'resolved', 'sent'].map((s) => read(s))).toEqual(['fail: Firing', 'warn: Pending', 'ok: Resolved', 'ok: Sent']);
    expect(['off', 'disabled', 'muted', 'revoked'].map((s) => read(s))).toEqual(['off: Off', 'off: Off', 'off: Muted', 'off: Revoked']);
  });

  it('reads any case, and keeps the text of a word it does not know', () => {
    expect(read(' ERROR ')).toBe('fail: Error');
    expect(read('Ok')).toBe('ok: Success');
    expect(read('half_open')).toBe('none: Half open');
    expect(read('half_open', true)).toBe('none: Half open');
  });

  it('reads a batch job in the spelling the API sends, with its chunks and rows', () => {
    // "canceling" read as an empty ring and "canceled" as one too, where "cancelled" was switched off.
    expect(['draft', 'running', 'canceling', 'completed', 'canceled'].map((s) => read(s)))
      .toEqual(['none: Draft', 'run: Running', 'run: Canceling', 'ok: Completed', 'off: Canceled']);
    expect(['planned', 'submitting', 'ended', 'abandoned', 'queued', 'succeeded'].map((s) => read(s)))
      .toEqual(['none: Planned', 'run: Submitting', 'ok: Ended', 'off: Abandoned', 'none: Queued', 'ok: Succeeded']);
  });

  it('reads the states the other screens map: an experiment, an eval result, a budget, a check, a suggestion', () => {
    expect(['draft', 'running', 'stopped', 'concluded'].map((s) => read(s))).toEqual(['none: Draft', 'run: Running', 'warn: Stopped', 'ok: Concluded']);
    expect(['passed', 'pass', 'regression', 'undecided', 'reused', 'skipped', 'grader_error'].map((s) => read(s)))
      .toEqual(['ok: Passed', 'ok: Passed', 'fail: Got worse', 'warn: Undecided', 'ok: Reused', 'off: Skipped', 'warn: Grader error']);
    expect(['blocking', 'over', 'exhausted', 'alert', 'counting'].map((s) => read(s)))
      .toEqual(['fail: Blocking', 'warn: Over', 'warn: Over', 'warn: Alert', 'run: Catching up']);
    expect(['dry_run', 'not_found', 'deprecated', 'retiring', 'retired'].map((s) => read(s)))
      .toEqual(['ok: Dry run', 'fail: Not found', 'warn: Deprecated', 'warn: Retiring', 'off: Retired']);
    expect(['open', 'applied', 'auto_applied', 'accepted', 'dismissed', 'rejected', 'undone', 'closed'].map((s) => read(s)))
      .toEqual(['none: Open', 'ok: Applied', 'ok: Applied automatically', 'ok: Accepted', 'off: Dismissed', 'off: Rejected', 'off: Undone', 'off: Closed']);
    expect(['active', 'verified', 'unverified', 'moved', 'reverted', 'waiting'].map((s) => read(s)))
      .toEqual(['ok: Active', 'ok: Verified', 'none: Unverified', 'ok: Moved', 'off: Reverted', 'warn: Waiting']);
  });

  it('reads the status of an alert or a budget in that screen\'s words: OK, and No data for an alert with none', () => {
    const of = (value: string | undefined, kind: 'alert' | 'budget') => {
      const s = statusOf(value, { of: kind });
      return `${s.tone}: ${s.word}`;
    };
    expect(['ok', 'pending', 'firing', 'resolved', 'none'].map((s) => of(s, 'alert'))).toEqual(['ok: OK', 'warn: Pending', 'fail: Firing', 'ok: Resolved', 'none: No data']);
    expect(of('OK', 'alert')).toBe('ok: OK');
    // A budget that is over still lets its calls through: the words say so, where a screen passed them by hand.
    expect(['ok', 'alert', 'over', 'blocking', 'counting'].map((s) => of(s, 'budget'))).toEqual(['ok: OK', 'warn: Alert', 'warn: Over, not blocking', 'fail: Blocking', 'run: Catching up']);
    expect(read('over')).toBe('warn: Over');
    // A call's ok is still Success, and a status with nothing set is still read from whether it ended.
    expect(read('ok')).toBe('ok: Success');
    expect(read('none')).toBe('none: No status');
    expect(of(undefined, 'budget')).toBe('none: No status');
  });

  it('reads the states the rebuilt pages draw, so none of them keeps a map of its own', () => {
    // An upstream model's state: only "up to date" asks nothing of anyone.
    expect(['up_to_date', 'newer_version', 'price_changed', 'retiring'].map((s) => read(s)))
      .toEqual(['ok: Up to date', 'warn: Newer version', 'warn: Price changed', 'warn: Retiring']);
    // A key's: stale is the amber one, a key at its quota is failing, one never used or quiet is neutral.
    expect(['active', 'idle', 'stale', 'blocked', 'unused', 'revoked'].map((s) => read(s)))
      .toEqual(['ok: Active', 'none: Idle', 'warn: Stale', 'fail: Blocked', 'none: Unused', 'off: Revoked']);
    // A catalog model's: ga is "Available".
    expect(['ga', 'preview', 'deprecated', 'retired'].map((s) => read(s)))
      .toEqual(['ok: Available', 'warn: Preview', 'warn: Deprecated', 'off: Retired']);
    // A budget's, as the home page says them.
    expect(['within', 'near', 'over', 'paused'].map((s) => read(s)))
      .toEqual(['ok: Within its limit', 'warn: Near its limit', 'warn: Over', 'off: Paused']);
    // An id a vendor lists.
    expect(['new', 'in_use', 'available', 'gone'].map((s) => read(s))).toEqual(['none: New', 'none: In use', 'none: Available', 'off: Gone']);
  });

  it('reads an alert whose filter is bad as failing: it judges nothing until the filter is fixed', () => {
    expect(read('bad_filter')).toBe('fail: Bad filter');
    expect(statusOf('bad_filter', { of: 'alert' })).toEqual({ tone: 'fail', word: 'Bad filter' });
  });

  it('reads a review item bobr closed in the queue\'s own words', () => {
    const of = (value: string) => {
      const s = statusOf(value, { of: 'review' });
      return `${s.tone}: ${s.word}`;
    };
    expect(['open', 'accepted', 'rejected', 'closed'].map(of)).toEqual(['none: Open', 'ok: Accepted', 'off: Rejected', 'off: Closed by bobr']);
    expect(read('closed')).toBe('off: Closed');
  });

  it('reads an experiment\'s result and its split check as the Experiments screen draws them', () => {
    // Each read as an empty ring, where the screen draws three of them red and one green.
    expect(['too_few', 'mismatch', 'leak'].map((s) => read(s))).toEqual(['none: Too few units yet', 'fail: Shares off plan', 'fail: Units leaked']);
    expect(['better', 'worse', 'equivalent', 'undecided'].map((s) => read(s))).toEqual(['ok: Better', 'fail: Worse', 'none: Equivalent', 'warn: Undecided']);
    // What overrules a verdict: a failed split check, a broken guardrail.
    expect(['untrustworthy', 'guardrail'].map((s) => read(s))).toEqual(['fail: Untrustworthy', 'fail: Guardrail broken']);
    // A split check that passed says so in its own words; a call's ok is still Success.
    expect(statusOf('ok', { of: 'split' })).toEqual({ tone: 'ok', word: 'Split as planned' });
    expect(statusOf('leak', { of: 'split' })).toEqual({ tone: 'fail', word: 'Units leaked' });
    // A comparison that is not decided yet is no warning while an experiment runs: the empty ring. An eval gate
    // that could not decide waits on a person, and stays amber.
    expect(statusOf('undecided', { of: 'comparison' })).toEqual({ tone: 'none', word: 'Undecided' });
    expect(['better', 'worse', 'equivalent', 'untrustworthy', 'guardrail'].map((s) => statusOf(s, { of: 'comparison' }).word)).toEqual(['Better', 'Worse', 'Equivalent', 'Untrustworthy', 'Guardrail broken']);
    expect(read('undecided')).toBe('warn: Undecided');
    expect(read('ok')).toBe('ok: Success');
  });

  it('reads a judge\'s status as its page says it: trusted, not trusted yet, not calibrated', () => {
    expect(['gate', 'advisory', 'uncalibrated'].map((s) => read(s))).toEqual(['ok: Trusted', 'warn: Not trusted yet', 'none: Not calibrated']);
    expect(read(' Gate ')).toBe('ok: Trusted');
  });

  it('lists every tone once with its word, for the kit', () => {
    expect(STATUS_TONES.map((s) => `${s.tone}: ${s.word}`))
      .toEqual(['ok: Success', 'fail: Error', 'warn: Warning', 'run: Running', 'off: Off', 'none: No status']);
  });
});
