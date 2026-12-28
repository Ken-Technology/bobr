// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// RouteView draws a route as bobr runs it: a sentence first, then each tier with its vendors, their share, limits,
// timeouts, own price and claims, and each rule that differs from bobr's defaults, in words. A vendor is a record:
// its row names it with the kit's tag, which opens its page. Under a row one quiet line says how long a try may
// take, and the entry's other rules are in the tooltip of the words after it. It is the one drawing
// of a route: the model page, an operation's Route tab, a call's panel and the history all use it. Tiers count from
// 0, as the ledger, the call filter, the CLI and the API count them; a sentence names a tier by its place instead.
import { Fragment, type ReactElement, type ReactNode } from 'react';
import type { RouteVendor, Tier } from '../api/types';
import { breakerWords, useBreakerRules } from '../lib/breaker';
import { howMany } from '../lib/changeSets';
import { andList, code, FAILURE_WORDS, ordinal, timeSpan } from '../lib/describeChange';
import { count, percent } from '../lib/format';
import { lookup } from '../lib/lookup';
import { href } from '../shell/route';
import { type Price, priced, ratesText } from '../screens/registry/price';
import { claimBadges } from '../screens/registry/registry';
import { ChangeLine } from './ChangeLine';
import { type EntityKind, EntityLink } from './EntityLink';
import { Term } from './form';
import { Icon, Pill, Status } from './kit';
import '../styles/route.css';

type Limits = NonNullable<RouteVendor['limits']>;
type Capabilities = NonNullable<RouteVendor['capabilities']>;
type PoolSpec = NonNullable<Tier['pool']>;
type Lane = 'sync' | 'flex' | 'batch';
const laneOf = (v: RouteVendor): Lane => v.lane || 'sync';
const weight = (v: RouteVendor) => v.weight || 1;

// laneRoute is the route a call on lane walks, as the server builds it (EffectiveRoute in internal/core/registry.go,
// LaneRoute in internal/batch): the lane's entries, tiers left empty dropped; with vendors, those vendors in that
// order, one per tier, each its own entry of the lane, with no pool. missing is the first name the lane lacks.
function laneRoute(route: Tier[], lane: Lane, vendors?: string[]): { tiers: Tier[]; missing?: string } {
  const live = route.map((t) => ({ ...t, vendors: (t.vendors ?? []).filter((v) => laneOf(v) === lane) })).filter((t) => t.vendors.length > 0);
  if (!vendors?.length) return { tiers: live };
  const all = live.flatMap((t) => t.vendors);
  const tiers: Tier[] = [];
  for (const name of vendors) {
    const v = all.find((x) => x.vendor === name);
    if (!v) return { tiers: [], missing: name };
    tiers.push({ vendors: [v] });
  }
  return { tiers };
}

// RouteNames is a route as routeText words it ("fake-a, fake-b → fake-c"), each vendor a link to its page: the Models
// list's Route column and the Operations list's Vendors column. A vendor's name is a name, so it is in the text's
// font (only an id is in the code font), and the arrow stays with the name after it, so no line ends on an arrow.
export function RouteNames({ route }: { route: Tier[] | undefined }) {
  const tiers = (route ?? []).map((t) => [...new Set((t.vendors ?? []).map((v) => v.vendor))]).filter((t) => t.length > 0);
  if (!tiers.length) return <span className="faint">No route</span>;
  return (
    <span className="rg-route">
      {tiers.map((t, i) => {
        const link = (v: string) => <a className="ent" href={href('vendors', v)}>{v}</a>;
        return (
          <Fragment key={i}>
            {i > 0 && ' '}
            {i > 0 ? <span className="rv-keep">→ {link(t[0])}</span> : link(t[0])}
            {t.slice(1).map((v) => <Fragment key={v}>, {link(v)}</Fragment>)}
          </Fragment>
        );
      })}
    </span>
  );
}

// RouteTags is a route on a list, as tags: each vendor the kit's tag, which opens its page, tier by tier, with the
// kit's arrow, on the tags' middle line, before each tier after the first. The Models list's Route column and the
// Operations list's Vendors column are this one drawing. The arrow belongs to the tier after it, so a long route
// breaks before an arrow and never after one. tiers is a route's tiers, or any list of them: a vendor named twice in
// a tier is drawn once, a tier with no vendor is left out, and a route with none says "No route".
export function RouteTags({ tiers }: { tiers: { vendors?: { vendor: string }[] }[] | undefined }) {
  const names = (tiers ?? []).map((t) => [...new Set((t.vendors ?? []).map((v) => v.vendor))]).filter((t) => t.length > 0);
  if (!names.length) return <span className="faint">No route</span>;
  return (
    <span className="rv-tags">
      {names.map((t, i) => (
        <span key={i} className="rv-tier">
          {i > 0 && <span className="rv-then" role="img" aria-label="then"><Icon name="arrow" size={12} /></span>}
          {t.map((v) => <EntityLink key={v} kind="vendor" name={v} variant="tag" />)}
        </span>
      ))}
    </span>
  );
}

// takenOrder is the vendors a call went to, by tier, when its tries do not fit route on lane as it is now: a try at
// tier i whose vendor is not in the route's tier i was sent there by a vendor order, which makes the route one vendor
// per tier (EffectiveRoute in internal/core/registry.go), or the route has changed since. It leaves out a vendor the
// route no longer has, which RouteView lists under the route. undefined when every try with a vendor and a tier fits,
// and when the call tried two vendors in one tier: no vendor order sent it, so the route changed since, and the route
// as it is now, with the tries matched by vendor, is the truer drawing.
export function takenOrder(route: Tier[], lane: 'sync' | 'flex' | 'batch', tries: { vendor: string; tier?: number }[]): string[] | undefined {
  const { tiers } = laneRoute(route, lane);
  const placed = tries.filter((t) => t.vendor && typeof t.tier === 'number').sort((a, b) => a.tier! - b.tier!);
  if (placed.every((t) => tiers[t.tier!]?.vendors.some((v) => v.vendor === t.vendor))) return undefined;
  const byTier = new Map<number, string>();
  for (const t of placed) {
    if (byTier.has(t.tier!) && byTier.get(t.tier!) !== t.vendor) return undefined;
    byTier.set(t.tier!, t.vendor);
  }
  const known = new Set(tiers.flatMap((t) => t.vendors.map((v) => v.vendor)));
  const order = [...new Set(placed.map((t) => t.vendor))].filter((v) => known.has(v));
  return order.length ? order : undefined;
}

// routeLanes are the lanes a route has entries on, sync first.
export function routeLanes(route: Tier[]): Lane[] {
  return (['sync', 'flex', 'batch'] as const).filter((l) => l === 'sync' || route.some((t) => (t.vendors ?? []).some((v) => laneOf(v) === l)));
}

// STOPS are the failure kinds after which bobr stops a call when an entry's on sets nothing (DefaultActions in
// internal/core/registry.go); after every other kind it tries another vendor of the tier, then the next tier.
const STOPS = new Set(['refused', 'bad_request', 'canceled']);
const defaultAction = (kind: string) => (STOPS.has(kind) ? 'stop' : 'next_vendor');
const ownRules = (v: RouteVendor) => Object.entries(v.on ?? {}).filter(([k, a]) => a && a !== defaultAction(k));
const orList = (items: string[]) => andList(items).replace(/ and ([^,]*)$/, ' or $1');

// tierNames says who a tier sends calls to: "`fake-a`", "`fake-a` (75%) and `fake-b` (25%)", or a pool's vendors
// "shared by the limits bobr learns".
function tierNames(t: Tier): string {
  const vs = t.vendors;
  if (vs.length === 1) return code(vs[0].vendor);
  if (t.pool) return `${andList(vs.map((v) => code(v.vendor)))}, shared by the limits bobr learns`;
  const total = vs.reduce((n, v) => n + weight(v), 0);
  return andList(vs.map((v) => `${code(v.vendor)} (${percent(weight(v) / total)})`));
}
const failed = (t: Tier) => (t.vendors.length === 1 ? 'it fails or is at its limit'
  : t.vendors.length === 2 ? 'both fail or are at their limits' : `all ${count(t.vendors.length)} fail or are at their limits`);

// routeSentence says a route in one breath, names in backticks for ChangeLine: "Calls go to `fake-a`. If it fails or
// is at its limit, they go to `fake-b`." lane picks the lane's entries (sync by default) and vendors an operation's
// vendor order, which makes the route those vendors, one per tier.
export function routeSentence(route: Tier[], opts: { lane?: string; vendors?: string[] } = {}): string {
  const lane: Lane = opts.lane === 'flex' || opts.lane === 'batch' ? opts.lane : 'sync';
  const { tiers, missing } = laneRoute(route, lane, opts.vendors);
  if (missing) return `Calls fail: the vendor order names ${code(missing)}, which is not in this route.`;
  if (!tiers.length) return lane === 'sync' ? 'This model has no route for live calls.' : `This model has no ${lane} lane.`;
  const all = tiers.flatMap((t) => t.vendors);
  if (lane === 'batch') return `Batch jobs can send their rows to ${andList(all.map((v) => code(v.vendor)))}.`;
  const out = [`${lane === 'flex' ? 'On the flex lane, calls go to' : 'Calls go to'} ${tierNames(tiers[0])}.`];
  for (let i = 1; i < tiers.length; i++) out.push(`If ${failed(tiers[i - 1])}, they go to ${tierNames(tiers[i])}.`);
  const own = [...new Set(all.filter((v) => ownRules(v).length).map((v) => code(v.vendor)))];
  if (own.length) out.push(`${andList(own)} ${own.length === 1 ? 'has its' : 'have their'} own rules for some failures.`);
  return out.join(' ');
}

// hopWords is the line between tier i-1 and tier i.
function hopWords(tiers: Tier[], i: number): string {
  const before = tiers[i - 1].vendors;
  const who = before.length === 1 ? `${code(before[0].vendor)} fails or is at its limit` : `every vendor of the ${ordinal(i - 1)} tier fails or is at its limit`;
  return `If ${who}, the ${ordinal(i)} tier`;
}

// limitsWords is "32 at once, 1,200 a minute, 90,000 tokens a minute", or "No limits".
export function limitsWords(l: Limits | undefined): string {
  return limitParts(l).join(', ') || 'No limits';
}

// limitParts are an entry's limits, each with its unit: "32 at once", "1,200 a minute".
function limitParts(l: Limits | undefined): string[] {
  const parts: string[] = [];
  if (l?.concurrency) parts.push(`${count(l.concurrency)} at once`);
  if (l?.rpm) parts.push(`${count(l.rpm)} a minute`);
  if (l?.tpm) parts.push(`${count(l.tpm)} tokens a minute`);
  return parts;
}

// LimitsLine is limitsWords on a line that may be too narrow for it: it breaks between two limits, never between a
// number and its unit.
function LimitsLine({ of: l }: { of: Limits | undefined }) {
  const parts = limitParts(l);
  if (!parts.length) return <>No limits</>;
  return <>{parts.map((p, i) => <Fragment key={p}>{i > 0 && ' '}<span className="rv-keep">{p}{i < parts.length - 1 && ','}</span></Fragment>)}</>;
}

// limitsText is limitsWords under the name the live-load table and the vendor page import.
export const limitsText = limitsWords;

// entryNotes are the sentences of an entry's row: its timeout, which is the line under the row, then a stream's
// bounds, what makes a call skip it, what it changes in a call, and its own rules after a failure, grouped by
// what they do, which the line's tooltip holds.
function entryNotes(v: RouteVendor): string[] {
  const out = [v.timeout_ms
    ? `Each try may take up to ${timeSpan(v.timeout_ms)} (a stream, up to its first chunk), then counts as failed.`
    : "Each try may take as long as the call's own deadline."];
  const stream: string[] = [];
  if (v.first_token_ms) stream.push(`its first output takes over ${timeSpan(v.first_token_ms)}`);
  if (v.first_answer_ms) stream.push(`its first answer text takes over ${timeSpan(v.first_answer_ms)}`);
  if (v.idle_ms) stream.push(`a gap between chunks passes ${timeSpan(v.idle_ms)}`);
  if (stream.length) out.push(`A stream counts as failed when ${orList(stream)}.`);
  if (v.max_input_tokens) out.push(`A call with more than about ${count(v.max_input_tokens)} input tokens skips it.`);
  if (v.rate_limit) out.push(`Each try counts toward the rate limit ${code(v.rate_limit)}: when its minute is full, the call skips it.`);
  if (v.reasoning) out.push(`It gets thinking level ${v.reasoning}, whatever the call asks for.`);
  if (v.max_tokens) out.push(`It gets at most ${count(v.max_tokens)} max tokens.`);
  const body = Object.keys(v.body ?? {}).sort();
  if (body.length) out.push(`Each request to it sends the body ${body.length === 1 ? 'field' : 'fields'} ${body.map(code).join(', ')} as set here.`);
  const by = new Map<string, string[]>();
  for (const [k, a] of ownRules(v)) by.set(a, [...(by.get(a) ?? []), lookup(FAILURE_WORDS, k) ?? code(k)]);
  for (const [a, kinds] of by) out.push(`On ${orList(kinds)}, ${actionWords(a, v)}.`);
  return out;
}

function actionWords(a: string, v: RouteVendor): string {
  if (a === 'retry') {
    return v.retry_ms ? `bobr retries it for up to ${timeSpan(v.retry_ms)}, then tries another vendor`
      : 'bobr retries it up to 2 times, then tries another vendor';
  }
  if (a === 'next_tier') return 'the call goes straight to the next tier';
  if (a === 'stop') return 'the call stops with that error';
  return 'bobr tries another vendor of the tier, then the next tier';
}

// poolWords says how a pool tier shares its load. A pool's wait applies on the route's first tier only
// (internal/pool/router.go reads the first tier's queue_ms).
function poolWords(p: PoolSpec, first: boolean): string {
  const out = ['Its vendors share the load by the limits bobr learns.'];
  if (p.initial || p.min) {
    out.push(`A new vendor starts at ${p.initial ? `${count(p.initial)} at once` : 'the default limit'}${p.min ? `, never below ${count(p.min)} at once` : ''}.`);
  }
  if (p.queue_ms) {
    out.push(first ? `When every vendor is full, a call waits up to ${timeSpan(p.queue_ms)} for a free slot.`
      : 'Its wait for a free slot applies only on the first tier.');
  }
  return out.join(' ');
}

// limitRule is the route's "When a vendor is at its limit" line, or undefined when no entry has a limit and no
// tier is a pool. A full entry rate limit or a declined field moves on whatever the entry's rules say (MovesOn in
// internal/route); the gate's refusal at an entry's own limits is the failure kind limited, which an entry's on
// may set otherwise, so such an entry's row says its rule.
function limitRule(tiers: Tier[]): string | undefined {
  const entries = tiers.flatMap((t) => t.vendors);
  const limited = tiers.some((t) => t.pool) || entries.some((v) => v.limits?.concurrency || v.limits?.rpm || v.limits?.tpm || v.rate_limit);
  if (!limited) return undefined;
  const wait = tiers[0]?.pool?.queue_ms;
  let skip = 'A vendor at its limit is skipped at once: the call goes to the next vendor, as after a failure.';
  if (entries.some((v) => ownRules(v).some(([k]) => k === 'limited'))) skip += ' A vendor with its own rule for bobr\'s own limit follows that rule when its limits are full.';
  return wait ? `When every vendor of the first tier is full, a call waits up to ${timeSpan(wait)} for a free slot. ${skip}` : skip;
}

const sentence = (words: string[]) => (words.length ? words.join(', ').replace(/^./, (c) => c.toUpperCase()) + '.' : '');

// capabilitiesText is "Thinking: low, high. Tools, streaming. Up to 32,000 output tokens."
function capabilitiesText(c: Capabilities): string {
  const levels = c.thinking_levels ?? [];
  const parts = [levels.length ? `Thinking: ${levels.join(', ')}.` : 'No thinking control.'];
  const features: string[] = [];
  if (c.tools) features.push('tools');
  if (c.json_schema) features.push('JSON schema');
  if (c.streaming) features.push('streaming');
  if (c.prompt_cache) features.push('prompt cache');
  if (features.length) parts.push(sentence(features));
  if (c.max_output_tokens) parts.push(`Up to ${count(c.max_output_tokens)} output tokens.`);
  return parts.join(' ');
}

// vendorNames says which names of a route's sentences are vendors, for ChangeLine: a vendor's name is a name, in
// the text face, where a rate limit, a body field or a vendor's own id for the model stays in the code font.
function vendorNames(route: Tier[], more: string[] = []): ReadonlyMap<string, EntityKind> {
  return new Map([...route.flatMap((t) => (t.vendors ?? []).map((v) => v.vendor)), ...more].map((v) => [v, 'vendor' as const]));
}

type Attempt = NonNullable<RouteViewProps['attempts']>[number];

// tryWords says what a call's tries at one vendor came to: "Answered", "Answered on try 3", "Failed: Timeout",
// "Failed 3 times: Server error", or "Refused: Over bobr's limit" when bobr sent none of them, as the call's
// attempts say it. tryTone is its dot: amber for a vendor bobr only refused, as the attempts draw a refusal.
function tryWords(tries: Attempt[]): string {
  const last = tries[tries.length - 1];
  if (last.ok) return tries.length === 1 ? 'Answered' : `Answered on try ${count(tries.length)}`;
  const word = tries.every((t) => t.refused) ? 'Refused' : 'Failed';
  const times = tries.length === 1 ? word : `${word} ${count(tries.length)} times`;
  return last.error ? `${times}: ${last.error}` : times;
}
const tryTone = (tries: Attempt[]) => (tries[tries.length - 1].ok ? 'ok' : tries.every((t) => t.refused) ? 'warn' : 'fail');

export interface RouteViewProps {
  route: Tier[];
  model?: string;
  lane?: 'sync' | 'flex' | 'batch';
  vendors?: string[];
  // refused: bobr did not send the try (a limit, an open circuit, a budget), as a call row's status refused says.
  attempts?: { vendor: string; vendor_model?: string; tier?: number; ok: boolean; error?: string; refused?: boolean }[];
  load?: (entry: RouteVendor, at: { tier: number; lane: string }) => ReactNode;
  compact?: boolean;
  modelPrice?: Price; // the model's own price: a row with no price of its own bills at it
}

// tierPlace is a tier's place in words, over its stored number: "First choice", "Fallback", "Second fallback".
function tierPlace(i: number): string {
  if (i === 0) return 'First choice';
  if (i === 1) return 'Fallback';
  const w = ordinal(i - 1); // ordinal(1) is "second"
  return `${w.charAt(0).toUpperCase()}${w.slice(1)} fallback`;
}

// Entry is one vendor's row: who (the vendor's tag) and as what, its pills, limits, share and the price its calls
// bill at, then one line of its notes, the rest in the tooltip of "2 more rules" (the kit's Term: a pointer, the
// keyboard's focus and a press show it, and a screen reader reads it as the words' description), and with attempts
// what this call's tries there came to. A tooltip is plain text: a name in it has no backticks around it.
function Entry({ v, tier, lane, share, p, names }: { v: RouteVendor; tier: number; lane: Lane; share: number; p: RouteViewProps; names: ReadonlyMap<string, EntityKind> }) {
  const own = v.price != null;
  const price = own ? v.price : p.modelPrice;
  const tries = (p.attempts ?? []).filter((a) => a.vendor === v.vendor);
  const notes = lane === 'batch' ? [] : entryNotes(v);
  return (
    <div className="vrow">
      <span className="n"><EntityLink kind="vendor" name={v.vendor} variant="tag" /></span>
      <span className="vm">
        <span className="mono">{v.vendor_model}</span>
        {v.capabilities && <Pill tone="neutral" title={capabilitiesText(v.capabilities)}>Own capabilities</Pill>}
        {own && <Pill tone="neutral" title="This vendor's price replaces the model's">Own price</Pill>}
        {claimBadges(v.privacy).map((b, i) => <Pill key={`${i}-${b.text}`} tone="neutral" title={b.title}>{b.text}</Pill>)}
        {p.attempts && (tries.length
          ? <Status tone={tryTone(tries)}>{tryWords(tries)}</Status>
          : <span className="rv-untried">Not tried</span>)}
      </span>
      <span className="lim"><LimitsLine of={v.limits} /></span>
      <span className="w">{percent(share)}</span>
      <span className={priced(price) ? 'pr' : 'pr faint'} title={!own && priced(price) ? "The model's price" : undefined}>{ratesText(price)}</span>
      {p.load && <span className="ld">{p.load(v, { tier, lane })}</span>}
      {notes.length > 0 && (
        <div className="rv-notes">
          <p>
            <span className="rv-note"><ChangeLine text={notes[0]} names={names} links={false} /></span>
            {notes.length > 1 && <>{' '}<Term className="rv-more" help={notes.slice(1).join(' ').replaceAll('`', '')}>{howMany(notes.length - 1, 'more rule')}</Term></>}
          </p>
        </div>
      )}
    </div>
  );
}

// RouteView draws route for one lane (sync unless lane says), or with vendors an operation's vendor order. compact
// draws the sentence only. attempts marks each vendor with what a call's tries there came to; load, when given,
// draws each vendor's live load in its row. Under the tiers it says the route's rules, with when bobr stops sending
// to a vendor that keeps failing once the server's status tells it.
export function RouteView(p: RouteViewProps): ReactElement {
  const breaker = useBreakerRules();
  const lane: Lane = p.lane ?? 'sync';
  const { tiers, missing } = laneRoute(p.route, lane, p.vendors);
  const label = p.model ? `Route of ${p.model}` : 'Route';
  // The sentences name vendors the rows under them link, so here a name is the name alone.
  const names = vendorNames(p.route, [...(p.vendors ?? []), ...(p.attempts ?? []).map((a) => a.vendor)]);
  const say = <p className={missing ? 'rv-say rv-warn' : 'rv-say'}><ChangeLine text={routeSentence(p.route, { lane, vendors: p.vendors })} names={names} links={false} /></p>;
  if (p.compact || missing || !tiers.length) return <div className="rv" role="group" aria-label={label}>{say}</div>;
  const drawn = new Set(tiers.flatMap((t) => t.vendors.map((v) => v.vendor)));
  // A try with no vendor was refused before the route (a budget, a privacy need): it names no vendor to list.
  const elsewhere = [...new Set((p.attempts ?? []).map((a) => a.vendor).filter((v) => v && !drawn.has(v)))];
  const atLimit = lane === 'batch' ? undefined : limitRule(tiers);
  const anyOwn = tiers.some((t) => t.vendors.some((v) => ownRules(v).length > 0));
  return (
    <div className="rv" role="group" aria-label={label}>
      {say}
      {tiers.map((t, i) => {
        const total = t.vendors.reduce((n, v) => n + weight(v), 0);
        return (
          <Fragment key={i}>
            {i > 0 && (
              <div className="hop">
                <Icon name="fallback" size={14} />
                <span><ChangeLine text={hopWords(tiers, i)} names={names} links={false} /></span>
              </div>
            )}
            <div className="tier" role="group" aria-label={`Tier ${i}`}>
              <div className="tl">
                <b>{tierPlace(i)}</b>
                <small>Tier {i}</small>
              </div>
              <div>
                {t.pool && <p className="rv-pool">{poolWords(t.pool, i === 0)}</p>}
                <div className="rbar">
                  {t.vendors.map((v, j) => (
                    <div key={j} className={i === 0 ? 'rseg first' : 'rseg fb'} style={{ flex: weight(v) }} title={`${v.vendor} ${percent(weight(v) / total)}`}>
                      <span>{v.vendor}</span>
                      <span className="w">{percent(weight(v) / total)}</span>
                    </div>
                  ))}
                </div>
                <div className="vrows">
                  {t.vendors.map((v, j) => <Entry key={j} v={v} tier={i} lane={lane} share={weight(v) / total} p={p} names={names} />)}
                </div>
              </div>
            </div>
          </Fragment>
        );
      })}
      {lane !== 'batch' && (
        <dl className="rv-rules">
          <dt>When a try fails</dt>
          <dd>
            bobr tries another vendor of the tier, then the next tier. A refusal, a bad request or a canceled call stops the call.
            {anyOwn && ' Rules a vendor sets for itself are under its row.'}
          </dd>
          {breaker && (
            <>
              <dt>When a vendor keeps failing</dt>
              <dd>{breakerWords(breaker)}</dd>
            </>
          )}
          {atLimit && (
            <>
              <dt>When a vendor is at its limit</dt>
              <dd>{atLimit}</dd>
            </>
          )}
        </dl>
      )}
      {elsewhere.length > 0 && (
        <p className="rv-gone">
          <ChangeLine names={names} links={false} text={`This call also tried ${andList(elsewhere.map(code))}, which ${elsewhere.length === 1 ? 'is' : 'are'} not in this route now.`} />
        </p>
      )}
    </div>
  );
}

const LANE_TITLES: Record<Lane, string> = { sync: 'Live calls', flex: 'Flex lane', batch: 'Batch lane' };

// RouteLanes draws every lane a model's route has, each under its title, sync first; a route with live entries
// only is one RouteView with no title. The model page and a model change in the history draw a route this way.
export function RouteLanes({ route, model, modelPrice }: { route: Tier[]; model?: string; modelPrice?: Price }): ReactElement {
  const lanes = routeLanes(route);
  if (lanes.length === 1) return <RouteView route={route} model={model} modelPrice={modelPrice} />;
  return (
    <>
      {lanes.map((l) => (
        <section key={l} className="rv-lane" aria-label={LANE_TITLES[l]}>
          <h3 className="rv-lane-h">{LANE_TITLES[l]}</h3>
          <RouteView route={route} model={model} lane={l} modelPrice={modelPrice} />
        </section>
      ))}
    </>
  );
}
