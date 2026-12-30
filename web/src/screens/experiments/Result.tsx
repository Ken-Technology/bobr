// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The two cards that open an experiment's page, above its numbers. The result is the report's own sentence (the one
// bobr ab report prints first) as one line of the text face, with the numbers it reads under it: what the numbers
// say already, or what follows the result, is not in the line (headline). What each variant ran groups each arm's
// calls by the model, thinking level and prompt version they sent, with each group's share of the arm's calls. A
// report from a server older than the result has no sentence, and one stored before the groups were recorded has
// none of them: the page then shows what it showed before.
import type { ReactElement, ReactNode } from 'react';
import type { components } from '../../api/schema';
import { count, delta } from '../../lib/format';
import { Chip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { Card, CardHeader } from '../../ui/kit';
import { statusOf } from '../../ui/status';
import { StatusIcon } from '../../ui/StatusIcon';
import { LEVEL_WORDS } from '../../ui/ThinkingSelect';
import { places } from './places';
import { change, minusSigns, sig4Change } from './units';
import './result.css';

type S = components['schemas'];
type ExperimentResult = S['ExperimentResult'];
type Arm = S['ArmSummary'];
type Sent = S['ArmSent'];

// Report is what the two cards read of a report. Page.tsx's own Report, with its typed replay, fits it.
export type Report = Pick<S['Report'], 'control' | 'arms' | 'metrics' | 'result'>;

export type ResultTone = 'ok' | 'fail' | 'warn' | 'none';

// resultTone is how a result reads at a glance: better, or as good and cheaper, is good; worse, a broken guardrail
// or a split that cannot be trusted is bad. Undecided or no control yet is neither, and no warning, as the marks of
// the list and of the metrics say it (ui/status.ts); so is as good and not cheaper.
export function resultTone(res: Pick<ExperimentResult, 'status' | 'winner'>): ResultTone {
  switch (res.status) {
    case 'better':
      return 'ok';
    case 'equivalent':
      return res.winner ? 'ok' : 'none';
    case 'worse':
    case 'guardrail':
    case 'untrustworthy':
      return 'fail';
    default:
      return 'none';
  }
}

// markWord names the card's mark for a screen reader and a tooltip: the result's status in the kit's word.
const markWord = (res: Pick<ExperimentResult, 'status' | 'winner'>) => statusOf(res.status, { of: 'comparison' }).word;

export type Part = string | { name: string };

// withNames splits a sentence into its words and the names in it, so a hyphen in a name stays a hyphen while a
// number's becomes the minus sign the numbers have. A name matches only as a whole word: "default" is not found in
// "defaults", nor "low" in "low-thinking". The longest name is tried first. A name may end a sentence: the full stop
// after it is not part of it.
export function withNames(sentence: string, names: string[]): Part[] {
  const uniq = [...new Set(names.filter(Boolean))].sort((a, b) => b.length - a.length);
  if (!uniq.length) return [sentence];
  const alt = uniq.map((n) => n.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|');
  const re = new RegExp(`(?<![\\w.:-])(${alt})(?![\\w-]|\\.\\w)`, 'g');
  const out: Part[] = [];
  let at = 0;
  for (const m of sentence.matchAll(re)) {
    const i = m.index ?? 0;
    if (i > at) out.push(sentence.slice(at, i));
    out.push({ name: m[1] });
    at = i + m[1].length;
  }
  if (at < sentence.length) out.push(sentence.slice(at));
  return out;
}

// headline is a result's sentence as the card's one line, and what the card says under it. The change, its interval
// and the units to decide are among the numbers below: said there (shown), they are not said again. What
// follows the result, a guardrail's numbers against its limit, why it is undecided and the other arms' verdicts, is
// the second line. The sentences are internal/ab/report/result.go's; one this does not know stays whole.
export function headline(sentence: string, shown: { change?: boolean; interval?: boolean; units?: boolean } = {}): { line: string; rest?: string } {
  let line = sentence.trim();
  const rest: string[] = [];
  const take = (re: RegExp, say: (m: RegExpExecArray) => string | undefined, left = '.') => {
    const m = re.exec(line);
    if (!m) return;
    line = line.slice(0, m.index) + left;
    const said = say(m);
    if (said) rest.unshift(said);
  };
  take(/ (Other arms: .*\.)$/, (m) => m[1], '');
  take(/; ([^;]+)\.$/, (m) => (shown.units && m[1].startsWith('it needs about ') ? undefined : `${m[1].charAt(0).toUpperCase()}${m[1].slice(1)}.`));
  take(/: ([^:]+), limit ([^:]+)\.$/, (m) => (shown.change ? `Its limit is ${m[2]}.` : `Change ${m[1]}, limit ${m[2]}.`));
  take(/(?<=^No arm beats control \S+): (.+)$/, (m) => m[1]);
  take(/, so (no number on this report counts .+)\.$/, (m) => `N${m[1].slice(1)}.`);
  if (shown.interval) line = line.replace(/ \((?:[\d.]+% )?interval [^()]*\)/, '');
  return { line, rest: rest.length ? rest.join(' ') : undefined };
}

// intervalWords names the interval as the sentence does, "95% interval", for the numbers that show its two ends.
const intervalWords = (sentence: string) => /\(((?:[\d.]+% )?interval) /.exec(sentence)?.[1] ?? 'interval';

interface Num { k: ReactNode; v: string; s?: string }

// resultNums are the numbers under the sentence, those the result has, in reading order.
function resultNums(res: ExperimentResult): Num[] {
  const out: Num[] = [];
  const interval = intervalWords(res.sentence);
  if (res.change !== undefined) {
    // In the metric's unit, as the tables below write it: an error_rate change of 0.25 is "+25.0%".
    const dp = places([res.change, res.low, res.high]);
    const say = (v: number) => (res.metric ? change(res.metric, dp, v) : sig4Change(v));
    out.push({
      // The metric is a name, in the text face as the headline over it writes it.
      k: res.metric ? `Change on ${res.metric}` : 'Change',
      v: say(res.change),
      s: res.low !== undefined && res.high !== undefined ? `${interval} ${say(res.low)} to ${say(res.high)}` : undefined,
    });
  }
  if (res.relative !== undefined) {
    out.push({
      k: 'Against the control',
      v: delta(res.relative),
      s: res.relative_low !== undefined && res.relative_high !== undefined
        ? `${interval} ${delta(res.relative_low)} to ${delta(res.relative_high)}`
        : undefined,
    });
  }
  if (res.winner) out.push({ k: 'Winner', v: res.winner });
  // units_needed is the units per arm that would settle the arm, a total, not how many more.
  if (res.units_needed !== undefined) out.push({ k: 'To decide', v: `About ${count(res.units_needed)}`, s: 'units per arm' });
  return out;
}

// ExperimentResultCard is the report's result: its sentence with a tone, then the numbers it reads.
export function ExperimentResultCard({ r }: { r: Report }): ReactElement | null {
  const res = r.result;
  if (!res) return null;
  const tone = resultTone(res);
  const names = [r.control, ...r.arms.map((a) => a.variant), ...r.metrics.map((m) => m.metric), res.metric, res.arm, res.winner]
    .filter((n): n is string => !!n);
  const nums = resultNums(res);
  const { line, rest } = headline(res.sentence, {
    change: res.change !== undefined || res.relative !== undefined, interval: nums.some((n) => n.s?.includes('interval')), units: res.units_needed !== undefined,
  });
  const said = (text: string) => withNames(text, names).map((p) => (typeof p === 'string' ? minusSigns(p) : p.name)).join('');
  return (
    <section className="card xr-ban" aria-label="Result">
      <div className="xr-hl">
        {/* The card leads with the result's status mark, the kit's: the one the list's row and the metrics' table
            draw for it, and the one a run's result and a judge's trust lead with. */}
        <span className={`xr-ic ${tone}`}><StatusIcon tone={tone} label={markWord(res)} size={20} /></span>
        <div className="xr-said">
          <h2 className="xr-h">{said(line)}</h2>
          {rest && <p className="xr-rest">{said(rest)}</p>}
        </div>
      </div>
      {nums.length > 0 && (
        <dl className="xr-nums">
          {nums.map((n, i) => (
            <div key={i} className="xr-num">
              <dt>{n.k}</dt>
              <dd className="xr-v">{n.v}</dd>
              {n.s && <dd className="xr-s muted">{n.s}</dd>}
            </div>
          ))}
        </dl>
      )}
    </section>
  );
}

// sentShares are each group's share of the calls in whole percents that add up to 100: each share rounded down,
// then the points left over go to the largest remainders, the first group first on a tie.
export function sentShares(calls: number[]): number[] {
  const total = calls.reduce((s, n) => s + n, 0);
  if (!total) return calls.map(() => 0);
  const exact = calls.map((n) => (n * 100) / total);
  const out = exact.map((e) => Math.floor(e));
  let left = 100 - out.reduce((s, n) => s + n, 0);
  const order = exact.map((e, i) => ({ rest: e - Math.floor(e), i })).sort((a, b) => b.rest - a.rest || a.i - b.i);
  for (const { i } of order) {
    if (left <= 0) break;
    out[i] += 1;
    left -= 1;
  }
  return out;
}

// shareWords is a group's share as the card says it: "82% of calls"; a group with calls that rounds to 0 is
// "Under 1% of calls".
export function shareWords(pct: number, calls: number): string {
  return pct === 0 && calls > 0 ? 'Under 1% of calls' : `${count(pct)}% of calls`;
}

const callsWords = (n: number) => (n === 1 ? '1 call' : `${count(n)} calls`);

// PromptSent is the prompt a group sent, as its tag, with its version after the name: "v3", or "draft" for version
// 0. The server sends a draft's 0, and leaves the version out only with no prompt; a report an older server stored
// left a draft's 0 out too, so a prompt with no version is a draft as well.
function PromptSent({ s }: { s: Sent }) {
  if (!s.prompt) return <span className="muted">No prompt</span>;
  return <EntityLink kind="prompt" name={s.prompt} variant="tag" version={s.prompt_version ?? 0} />;
}

// ArmBlock is one arm of the card: its name and calls, then its calls by what they sent, in the kit's table.
function ArmBlock({ arm, control }: { arm: Arm; control: boolean }) {
  const sent = arm.sent ?? [];
  const shares = sentShares(sent.map((s) => s.calls));
  let body: ReactNode;
  if (arm.calls === 0) {
    body = <p className="muted xr-none">No calls yet</p>;
  } else if (!sent.length) {
    // The reason is text, not a tooltip: a phone and a keyboard read it too.
    body = <p className="muted xr-none">Not recorded. This report was stored before what each call sent was recorded.</p>;
  } else {
    const columns: Column<Sent>[] = [
      { key: 'model', header: 'Model', cell: (x) => <EntityLink kind="model" name={x.model} variant="tag" /> },
      {
        key: 'thinking', header: 'Thinking', phone: 'line', phoneLabel: true,
        cell: (x) => (x.thinking ? <span className="xr-think">{LEVEL_WORDS[x.thinking] ?? x.thinking}</span> : <span className="muted xr-think">Not sent</span>),
      },
      { key: 'prompt', header: 'Prompt', phone: 'line', phoneLabel: false, nowrap: true, cell: (x) => <PromptSent s={x} /> },
      {
        key: 'share', header: 'Share', align: 'right', phone: 'line', phoneLabel: false,
        cell: (x) => (
          <>
            <span className="xr-share">{shareWords(shares[sent.indexOf(x)], x.calls)}</span>{' '}
            <span className="muted xr-calls">{callsWords(x.calls)}</span>
          </>
        ),
      },
    ];
    body = <DataTable label={`What ${arm.variant} ran`} rows={sent} columns={columns} rowKey={(x) => String(sent.indexOf(x))} />;
  }
  return (
    <section className="xr-arm" aria-label={`Variant ${arm.variant}`}>
      <div className="xr-ah">
        <span className="xr-an">{arm.variant}</span>
        {control && <Chip outline>control</Chip>}
        <span className="sp" />
        <span className="muted">{callsWords(arm.calls)}</span>
      </div>
      {body}
    </section>
  );
}

// ArmsSentCard is what each variant ran: per arm, its calls grouped by what they sent, with each group's share.
export function ArmsSentCard({ r }: { r: Report }): ReactElement | null {
  if (!r.arms.length) return null;
  return (
    <Card className="exp-card xr-sent">
      <CardHeader title="What each variant ran" />
      <div className="xr-arms">
        {r.arms.map((a) => <ArmBlock key={a.variant} arm={a} control={!!a.control || a.variant === r.control} />)}
      </div>
    </Card>
  );
}
