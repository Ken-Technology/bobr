// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's result, the page's lead: the lead verdict's sentence as a banner in its result's tone (green for a
// pass, red for a fail, no color for an undecided one), what
// else kept it from passing, its numbers beside the baseline's, then one line for each other candidate.
// The sentence is the server's, so the page, the CLI and the MCP say the same; the lines under it are
// worded here from their codes. The card says each thing once: the score's tile holds the scores, the
// difference and the drop the gate allows, so the headline leaves the brackets that repeat them out and the
// line that words them again is not drawn (headlineOf, saidByTile). A run with no verdicts (an older server)
// draws nothing; a calibration run, which has none, says what it measures. A passed candidate that can be
// shipped gets Make it the default (MakeDefault.tsx).
import { Fragment, type ReactElement } from 'react';
import { count, duration, money, NONE } from '../../lib/format';
import { href } from '../../shell/route';
import { EntityLink } from '../../ui/EntityLink';
import { StatusMark } from '../../ui/StatusIcon';
import { type EvalRunDetail, fmtBetween, fmtDiff, fmtInterval, fmtScore, type RunVerdict, type VerdictReason } from './evals';
import { canMakeDefault, MakeDefaultButton } from './MakeDefault';
import { headlineVerdict, reasonWords, RESULT_WORDS, resultTone, sentenceReason, soFarWords } from './verdicts';
import './run-result.css';

// ResultMark is a verdict's result as a status mark, with the kit's word for it (Passed, Failed, Undecided);
// with word the word follows the mark. Passed is the kit's green check and Failed its red cross. Undecided is the
// kit's neutral mark, as an experiment's undecided comparison is: on its own the word reads as a warning, and amber
// is kept for a warning or something stale, which a result its interval leaves open is not. size 20 is the mark a
// card that says a verdict leads with (the run's result here, a judge's trust, an experiment's result).
export function ResultMark({ result, word, size }: { result: RunVerdict['result']; word?: boolean; size?: 14 | 16 | 20 }): ReactElement {
  return <StatusMark value={result} of={result === 'undecided' ? 'comparison' : undefined} word={word} size={size} />;
}

// ResultPill is a verdict's result as its mark and its word, and the faint dash of an empty cell with no verdict.
export function ResultPill({ verdict }: { verdict?: RunVerdict | null }): ReactElement {
  if (!verdict) return <span className="faint">{NONE}</span>;
  return <ResultMark result={verdict.result} word />;
}

const escapeRe = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

// sentenceParts splits a line into text and names: a name in backticks, and each of names where it
// stands on its own (the server's sentence names the candidate and the baseline bare). mono marks a part that is
// a name.
function sentenceParts(text: string, names: string[]): { text: string; mono: boolean }[] {
  const known = [...new Set(names.filter(Boolean))].sort((a, b) => b.length - a.length).map(escapeRe);
  const re = known.length ? new RegExp(`(?<![\\w:./-])(${known.join('|')})(?![\\w/-]|:\\w)`) : null;
  return text
    .split('`')
    .flatMap((seg, i) => {
      if (i % 2 === 1) return [{ text: seg, mono: true }];
      if (!re) return [{ text: seg, mono: false }];
      return seg.split(re).map((p, j) => ({ text: p, mono: j % 2 === 1 }));
    })
    .filter((p) => p.text !== '');
}

// Sentence draws a line with each name as a name, in the text face (the kit's nm: a variant, a model or a judge
// is a name, and the code font is for a raw id), and the judge named, when given, as a link to its page.
function Sentence({ text, names, judge, judgeVersion }: { text: string; names: string[]; judge?: string; judgeVersion?: number }) {
  // The judge's tag writes its version, so the " v2" the sentence has after the name is left out of the words.
  const version = judge && judgeVersion ? ` v${judgeVersion}` : undefined;
  const parts = sentenceParts(text, names);
  return (
    <>
      {parts.map((p, i) => {
        const before = parts[i - 1];
        if (!p.mono) return <Fragment key={i}>{version && before?.mono && before.text === judge && p.text.startsWith(version) ? p.text.slice(version.length) : p.text}</Fragment>;
        if (judge && p.text === judge) {
          const versioned = version !== undefined && parts[i + 1]?.text.startsWith(version);
          return <EntityLink key={i} kind="judge" name={judge} variant="tag" className="sm" version={versioned ? judgeVersion : undefined} preview={false} />;
        }
        return <span key={i} className="nm">{p.text}</span>;
      })}
    </>
  );
}

// Progress is a running run's cases with a result as a bar: near-black on the grey track, at most 320px wide.
function Progress({ done, total }: { done: number; total: number }) {
  return (
    <span className="rr-prog" role="progressbar" aria-label="Cases with a result" aria-valuemin={0} aria-valuemax={total}
      aria-valuenow={Math.min(done, total)} aria-valuetext={`${count(done)} of ${count(total)} cases`}>
      <i style={{ width: `${Math.min(1, done / total) * 100}%` }} />
    </span>
  );
}

// Line draws one reason in words. While the run is running or paused, "no numbers yet" says how many cases have a
// result so far, with a bar of them under it when total, the cases the run reads, is known. A judge whose scores
// do not count is named by its tag, a link to its page, then, once it has been calibrated, a link on its own line to where
// it disagreed with people on its page.
function Line({ r, names, going, cases, total }: { r: VerdictReason; names: string[]; going: boolean; cases?: number; total?: number }) {
  if (r.code === 'no_summary' && going && cases !== undefined) {
    return <>{soFarWords(cases)}{total !== undefined && <Progress done={cases} total={total} />}</>;
  }
  if (r.code !== 'judge_not_counted' || !r.judge) return <Sentence text={reasonWords(r)} names={names} />;
  return (
    <>
      <Sentence text={reasonWords(r)} names={names} judge={r.judge} judgeVersion={r.judge_version} />
      {r.judge_status !== 'uncalibrated' && (
        <>{' '}<a className="link rr-see" href={`${href('judges', r.judge)}?show=disagreements`}>See where it disagreed with people</a></>
      )}
    </>
  );
}

// said is a verdict's sentence, or its result in words from a server that writes none.
const said = (v: RunVerdict) => v.sentence || `${v.candidate}: ${RESULT_WORDS[v.result].toLowerCase()}.`;

// sub is the line under a tile's value; tip is the same in a report's own notation ("0.000 [0.000, 0.000]"), on hover.
interface Tile { label: string; value: string; versus?: string; sub?: string; tip?: string }

// DROP is how a sentence says the drop a gate allows, as the server words it (evalgate.Sentence).
const DROP = /a drop of at most \S+ is allowed|this suite's gate allows no drop/;
// NUMBERS is the brackets a passed or failed sentence closes its first clause with: the two scores, the
// difference and the allowed drop, "(1.000 vs 1.000, +0.000; a drop of at most 0.020 is allowed)".
const NUMBERS = new RegExp(` \\([^()]*; (?:${DROP.source})\\)`);

// vsBaseline says a verdict's score tile holds its numbers beside the baseline's: both scores, the difference
// and its interval, and the drop allowed.
const vsBaseline = (v: RunVerdict) => v.score !== null && v.against === 'baseline' && v.baseline_score !== undefined && v.diff !== undefined;

// headlineOf is the lead verdict's sentence as the card's headline. When the score's tile holds the numbers, the
// brackets that repeat them are left out, so the headline is one short line and the drop allowed is said once,
// beside the numbers it bounds. Any other sentence is whole.
function headlineOf(v: RunVerdict): string {
  const whole = said(v);
  return vsBaseline(v) ? whole.replace(NUMBERS, '') : whole;
}

// saidByTile says a line of the gate only words again what the tiles show: the difference against the baseline
// and the drop allowed, the score against the suite's minimum, and that the score is the code checks' when a
// line under it names the judge that does not count (the tile is then named "Code checks score").
function saidByTile(r: VerdictReason, v: RunVerdict, all: VerdictReason[]): boolean {
  if (v.score === null || r.effect !== 'info') return false;
  if (r.code === 'diff') return vsBaseline(v);
  if (r.code === 'score_vs_min') return v.against === 'min' && v.min !== undefined;
  return r.code === 'code_checks' && v.measure === 'code_score' && all.some((x) => x.code === 'judge_not_counted');
}

// costChange is how much less or more an answer costs than the baseline's, to a whole percent, as the
// result's sentence says it: under 1% either way is about the same, as the sentence then leaves it out.
function costChange(c: number, b: number, base: string | undefined): string {
  const d = (c / b - 1) * 100;
  const of = base ? `\`${base}\`` : 'the baseline';
  if (Math.abs(d) < 1) return `about the same as ${of}`;
  return `${count(Math.round(Math.abs(d)))}% ${d < 0 ? 'less' : 'more'} than ${of}`;
}

// tiles are the lead verdict's numbers: its score against its bar, the cases it read, its cost and
// latency, each beside the baseline's when it is judged against one. A number not measured is left out.
// drop is false when the headline above already says the drop the gate allows: the tile then leaves it out.
function tiles(v: RunVerdict, drop: boolean): Tile[] {
  const out: Tile[] = [];
  const what = v.measure === 'code_score' ? 'Code checks score' : 'Score';
  const vsBase = v.against === 'baseline';
  if (vsBase && v.baseline_score !== undefined) {
    // The difference with its interval as a range, then the drop allowed, each a sentence of its own:
    // "Difference 0.000 (range 0.000 to 0.000). The bar allows a drop of 0.020."
    const ends = v.diff_low !== undefined && v.diff_high !== undefined;
    const range = ends ? ` (range ${fmtScore(v.diff_low)} to ${fmtScore(v.diff_high)})` : '';
    const allowed = !drop ? '' : v.max_drop === 0 ? ' The bar allows no drop.' : ` The bar allows a drop of ${fmtScore(v.max_drop)}.`;
    out.push({
      label: `${what}, against the baseline`, value: fmtScore(v.score), versus: fmtScore(v.baseline_score),
      sub: v.diff === undefined ? undefined : `Difference ${fmtDiff(v.diff)}${range}.${allowed}`,
      tip: v.diff === undefined || !ends ? undefined : `${fmtDiff(v.diff)} ${fmtInterval(v.diff_low, v.diff_high)}`,
    });
  } else {
    const ends = v.low !== null && v.high !== null;
    const tile = { value: fmtScore(v.score), sub: ends ? fmtBetween(v.low, v.high) : undefined, tip: ends ? fmtInterval(v.low, v.high) : undefined };
    if (v.against === 'min' && v.min !== undefined) out.push({ ...tile, label: `${what}, against the suite's minimum`, versus: fmtScore(v.min) });
    else out.push({ ...tile, label: what });
  }
  if (v.n > 0) out.push({ label: 'Cases scored', value: count(v.n), sub: vsBase ? 'on both sides' : undefined });
  if (v.cost_per_item_usd !== undefined) {
    const b = vsBase ? v.baseline_cost_per_item_usd : undefined;
    out.push({
      label: 'Cost per answer', value: money(v.cost_per_item_usd), versus: b === undefined ? undefined : money(b),
      sub: b ? costChange(v.cost_per_item_usd, b, v.baseline) : undefined,
    });
  }
  if (v.latency_p95_ms !== undefined) {
    const b = vsBase ? v.baseline_latency_p95_ms : undefined;
    out.push({ label: 'Latency, p95', value: duration(v.latency_p95_ms), versus: b === undefined ? undefined : duration(b) });
  }
  return out;
}

export function RunResult({ run, total }: { run: EvalRunDetail; total?: number }): ReactElement | null {
  if (run.kind === 'calibration') {
    return (
      <p className="rr-cal muted">
        {"A calibration run measures a judge against people's labels. "}
        <a className="link" href={href('judges')}>See the judges</a>
      </p>
    );
  }
  const head = headlineVerdict(run.verdicts);
  if (!head) return null;
  const all = run.verdicts ?? [];
  const others = all.filter((v) => v !== head);
  const names = [...all.map((v) => v.candidate), head.baseline ?? ''];
  // The server's sentence already says one line (the first that kept the verdict from passing, or that
  // it has no bar); the lists under it say the rest. A verdict with no sentence lists every line.
  const told = head.sentence ? sentenceReason(head) : undefined;
  const rest = head.reasons.filter((r) => r !== told && !saidByTile(r, head, head.reasons));
  const going = run.status === 'running' || run.status === 'paused';
  const why = rest.filter((r) => r.effect !== 'info');
  const info = rest.filter((r) => r.effect === 'info');
  const headline = headlineOf(head);
  const numbers = head.score === null ? [] : tiles(head, !DROP.test(headline));
  return (
    <section className="card rr-ban" aria-label="Result">
      <div className={`rr-hl ${resultTone(head.result)}`}>
        {/* The card leads with the verdict's own status mark, the one a list's row draws for it. The headline
            says the result in words, so the mark is not read twice. */}
        <span className="rr-ic" aria-hidden="true"><ResultMark result={head.result} size={20} /></span>
        <div className="rr-tx">
          <h2 className="rr-title"><Sentence text={headline} names={names} /></h2>
          {why.length > 0 && <ul className="rr-why">{why.map((r, i) => <li key={i}><Line r={r} names={names} going={going} cases={run.tested?.cases} total={total} /></li>)}</ul>}
          {info.length > 0 && <ul className="rr-info">{info.map((r, i) => <li key={i}><Line r={r} names={names} going={going} cases={run.tested?.cases} total={total} /></li>)}</ul>}
          {canMakeDefault(run, head) && <MakeDefaultButton run={run} candidate={head.candidate} lead />}
        </div>
      </div>
      {numbers.length > 0 && (
        <div className="rr-nums">
          {numbers.map((t) => (
            <div key={t.label} className="rr-num">
              <span className="k">{t.label}</span>
              <span className="v">
                {t.value}
                {t.versus !== undefined && <>{' '}<span className="rr-vs">vs</span>{' '}{t.versus}</>}
              </span>
              {t.sub && <span className="s" title={t.tip}><Sentence text={t.sub} names={names} /></span>}
            </div>
          ))}
        </div>
      )}
      {others.length > 0 && (
        <ul className="rr-others">
          {others.map((v) =>
            v.role === 'baseline' && v.against === 'none' ? (
              <li key={v.candidate} className="rr-base"><span className="nm">{v.candidate}</span> is the baseline</li>
            ) : (
              <li key={v.candidate}>
                <ResultPill verdict={v} />
                <span className="rr-line"><Sentence text={said(v)} names={names} /></span>
                {canMakeDefault(run, v) && <MakeDefaultButton run={run} candidate={v.candidate} />}
              </li>
            ),
          )}
        </ul>
      )}
    </section>
  );
}
