// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The call list's columns: one row per call (a CallGroup), drawn as the trace list draws a trace. The status mark
// first, the operation as a plain link, one call's measures as the kit's chips at the right of their columns, the
// model as a tag, the vendor and the caller as plain links, and a call's attempts for the row under it. A call
// that fell back or tried again says so in a small chip beside its vendor, so the tier and the attempt start
// hidden: on most rows they say 0 and 1. That chip is the button that shows the call's attempts, where a list
// has them. Another page that lists calls (a chart's peek) draws the same cells from here.
import type { ReactElement } from 'react';
import type { CallRow } from '../../api/types';
import { duration, utcStamp, utcTime } from '../../lib/format';
import { Chip, DurationChip, TokensChip } from '../../ui/Chip';
import type { Column } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { Flag } from '../../ui/Flag';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { dayOf } from '../traces/list';
import { CallerLink } from './CallerLink';
import { CallCost, CostCell, costDigits, hasCost } from './CallCost';
import { type CallGroup, compareCalls, errorWords, pickOf, span, zeroRetention } from './calls';

// A call slower than this draws its duration as slow.
export const SLOW_MS = 5000;
// The heads that are not plain words say what they mean: the kit's help mark after the header (Column.help).
const TIER_NOTE = 'The route tier that answered: 0 is the first choice, 1 the first fallback. Filters, the CLI and the API count it the same way.';
const ATTEMPT_NOTE = 'How many tries the call took. More than 1 means a try failed and bobr tried again or moved on to the next vendor.';
const TTFT_NOTE = 'Time to first token: how long until the first part of the answer arrived. Only a streamed call has one.';
const staleTitle = (r: CallRow) => `Picked ${r.picked}; ${r.model} ran`;

// StaleChip marks a call whose pick did not run: the model that ran is not the one picked, as the pick is no
// longer allowed. The list and the call's own detail draw this one mark, the kit's Flag in amber: its word is
// text (a phone draws it beside the icon, a screen reader reads it), and its sentence, on hover, focus and a
// press, says which model was picked and which ran.
export function StaleChip({ row }: { row: CallRow }): ReactElement {
  return <Flag icon="clock" tone="warn" label="Stale pick" help={staleTitle(row)} />;
}

// lockNote is why a call's text is not stored. It starts with the lock's own word, "Not stored", as a step's does
// (traces/StepDetail.tsx).
export const lockNote = (r: CallRow): string => (zeroRetention(r)
  ? 'Not stored: the call required zero retention, so bobr keeps no text of it'
  : 'Not stored: its operation is sensitive, so bobr keeps no text of the call');

export const callId = (g: CallGroup): string => g.latest.call_id || g.latest.id || '';
// The tier counted from 0, as the ledger, a filter, the CLI and the API count it; the response cache's word, off
// as "-"; the time to the first chunk, "-" without one.
export const tierOf = (r: CallRow): number => r.tier ?? 0;
export const cacheOf = (r: CallRow): string => (!r.cache_status || r.cache_status === 'off' ? '-' : r.cache_status);
export const ttftOf = (r: CallRow): string => (r.ttft_ms ? duration(r.ttft_ms) : '-');
// callTokens is an attempt's tokens, its six counts summed, as the tokens filter key counts them.
export function callTokens(r: CallRow): number {
  const u = r.usage;
  if (!u) return 0;
  return (u.input_tokens ?? 0) + (u.cache_read_tokens ?? 0) + (u.cache_write_tokens ?? 0) + (u.cache_write_long_tokens ?? 0)
    + (u.reasoning_tokens ?? 0) + (u.output_tokens ?? 0);
}

// whyOf is why an attempt did not answer, for the chip beside its vendor: the error kind in words, red for an
// error and amber for a refusal, as the status mark is. Undefined for an answer. The status itself is the mark's.
export function whyOf(r: CallRow): { tone: 'fail' | 'warn'; text: string } | undefined {
  const st = statusOf(r.status);
  if (st.tone === 'ok') return undefined;
  return { tone: st.tone === 'warn' ? 'warn' : 'fail', text: r.error_kind ? errorWords(r.error_kind) : st.word };
}

// nth is a count in figures: 2nd, 3rd, 11th.
function nth(n: number): string {
  const tens = n % 100;
  const end = tens > 10 && tens < 14 ? 'th' : ['th', 'st', 'nd', 'rd'][n % 10] ?? 'th';
  return `${n}${end}`;
}

// triesOf is what beside its vendor says that a call did not end where it started: Fallback when a later tier of the
// route answered, else which attempt it was. Undefined for a call whose first attempt was its last.
export function triesOf(r: CallRow): { text: string; title: string } | undefined {
  const tries = r.attempt ?? 1;
  const tier = tierOf(r);
  if (tier > 0) return { text: 'Fallback', title: `Fell back to tier ${tier}${tries > 1 ? ` on its ${nth(tries)} attempt` : ''}` };
  return tries > 1 ? { text: `${nth(tries)} attempt`, title: `Tried ${tries} times in the first tier` } : undefined;
}

// callDay is the day a call sits under in the list, for DataTable's groupBy: "Today, Nov 23".
export const callDay = (g: CallGroup, now: Date): string => (g.latest.started_at ? dayOf(g.latest.started_at, now) : '');

// digitsOf is the digits after the point of the Cost column of a table of these calls (CallCost.tsx's costDigits). A
// call the column draws a dash for is no amount.
export const digitsOf = (groups: readonly CallGroup[]): number => costDigits(groups.map((g) => (hasCost(g.cost, g.latest.status) ? g.cost : undefined)));

export interface CallColumnsOptions {
  now: Date;                       // today, for callDay and a dated cell
  href(id: string): string;        // the address that opens a call
  days?: boolean;                  // the rows sit under their day (groupBy={callDay}): Started is the time alone. Without it, the date and the time
  sortable?: boolean;              // Started, Duration and Cost have a header that sorts, highest or newest on the first press
  open?: ReadonlySet<string>;      // the calls whose attempts show, by callId
  onToggle?(id: string): void;     // with it the chip beside the vendor of a call with more than one loaded row is the button that shows its attempts, and Vendor cannot be hidden
  nowrap?: boolean;                // every column keeps its cells on one line (the kit's Column.nowrap): the call list, which scrolls sideways. Without it a cell's chips wrap, for a table in a narrow card
  costDigits?: number;             // the digits after the point of every cost in the column (digitsOf the rows shown). Without it each cost has its own
  phone?: boolean;                 // the list is drawn on a phone: a card is two lines, the operation with how the call ended and who called, then the model, the duration, the cost and the vendor, none with a label
  beside?: boolean;                // the window has the room for two more columns beside an open call: Duration and Cost stay there too
  oneLine?: boolean;               // a table in a narrow card whose rows are one line each: the vendor stands whole and the chips beside it give way, cut with an ellipsis and whole in their tooltips (calls.css's calls-one)
  fit?: boolean;                   // the call list, which has the sidebar beside it: a window under 1280px leaves out Tokens and one under 1152px the Caller too (the kit's Column.from), so the list does not scroll sideways. The call's panel says both
}

// Cut is a chip's words where the chip can be narrower than they are (calls.css's calls-cut).
const Cut = ({ text }: { text: string }) => <span className="calls-cut">{text}</span>;

// Ended is how a call ended, in chips: why it did not answer, and that it fell back or tried again. Beside the
// vendor on a wide screen and after the call's name on a phone's card. With onToggle and more than one loaded row the
// second chip is a button: it shows the call's attempts in the row under it. A call with rows and no such chip
// (the latest row is a first attempt) says how many attempts are loaded, so the button is always a word. cut is for a
// cell of one line (oneLine): a chip's words can be cut there, so its tooltip holds them.
function Ended({ g, open, onToggle, cut }: { g: CallGroup; open?: ReadonlySet<string>; onToggle?(id: string): void; cut?: boolean }): ReactElement | null {
  const r = g.latest;
  const why = whyOf(r);
  const tries = triesOf(r);
  const id = callId(g);
  const more = !!onToggle && g.rows.length > 1;
  const shown = !!open?.has(id);
  const text = tries?.text ?? `${g.rows.length} attempts`;
  if (!why && !tries && !more) return null;
  const triesTitle = cut && tries ? `${tries.text}: ${tries.title}` : tries?.title;
  return (
    <>
      {why && <Chip size="sm" tone={why.tone} title={cut ? why.text : undefined}>{cut ? <Cut text={why.text} /> : why.text}</Chip>}
      {more ? (
        <button type="button" className="calls-tg" aria-expanded={shown} aria-label={`${text}: ${shown ? 'hide' : 'show'} attempts`} onClick={() => onToggle(id)}>
          <Chip size="sm" outline icon="fallback" title={triesTitle}>{cut ? <Cut text={text} /> : text}</Chip>
        </button>
      ) : tries && <Chip size="sm" outline icon="fallback" title={triesTitle}>{cut ? <Cut text={tries.text} /> : tries.text}</Chip>}
    </>
  );
}

// ended says whether Ended draws anything for a call.
const ended = (g: CallGroup, onToggle?: unknown): boolean => !!whyOf(g.latest) || !!triesOf(g.latest) || (!!onToggle && g.rows.length > 1);

export function callColumns({ href, days, sortable, open, onToggle, nowrap, costDigits, phone, beside, oneLine, fit }: CallColumnsOptions): Column<CallGroup>[] {
  const sorts = (key: 'started' | 'duration' | 'cost'): Pick<Column<CallGroup>, 'sort' | 'sortFirst'> => (sortable ? { sort: compareCalls(key), sortFirst: 'desc' } : {});
  // On a phone a card's second line holds every cell without its label; a cell that takes a label there keeps it
  // on every other page that draws these columns.
  const bare: Pick<Column<CallGroup>, 'phoneLabel'> = phone ? { phoneLabel: false } : {};
  const status: Column<CallGroup> = {
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, keep: true, hideable: false,
    cell: (g) => <StatusMark value={g.latest.status} />,
  };
  const operation: Column<CallGroup> = {
    key: 'operation', header: 'Operation', keep: true, hideable: false,
    cell: (g) => {
      const r = g.latest;
      const id = callId(g);
      const name = r.operation || id;
      return (
        <span className="calls-name">
          {id ? <a className="ent" href={href(id)} title={name}>{name}</a> : <span title={name}>{name}</span>}
          {/* The lock is the kit's Flag: its word is text, and its sentence says why. On a phone's card the icon
              alone, so how the call ended and who called have the line's room. */}
          {r.sensitive && <Flag icon="lock" label="Not stored" help={lockNote(r)} className="calls-lk" compact={phone} />}
          {phone && <Ended g={g} open={open} onToggle={onToggle} />}
        </span>
      );
    },
  };
  const started: Column<CallGroup> = {
    key: 'started', header: 'Started (UTC)', label: 'Started', keep: true, phone: 'end', ...sorts('started'),
    cell: (g) => {
      const at = g.latest.started_at;
      return at ? <span className="calls-muted" title={`${utcStamp(at, true)} UTC`}>{days ? utcTime(at) : utcStamp(at, true)}</span> : null;
    },
  };
  // One call's measures are the kit's chips at the right of their columns, so a column's numbers end at one edge.
  const duration: Column<CallGroup> = {
    key: 'duration', header: 'Duration', align: 'right', keep: beside, phone: 'line', phoneLabel: false, ...sorts('duration'),
    cell: (g) => <DurationChip ms={span(g.first, g.latest)} slowMs={SLOW_MS} />,
  };
  const tokens: Column<CallGroup> = {
    key: 'tokens', header: 'Tokens', align: 'right', ...(fit ? { from: 1280 } : {}), phone: 'hide', phoneLabel: false, cell: (g) => (callTokens(g.latest) ? <TokensChip n={callTokens(g.latest)} /> : null),
  };
  const cost: Column<CallGroup> = {
    key: 'cost', header: 'Cost', align: 'right', keep: beside, phone: 'line', phoneLabel: false, ...sorts('cost'),
    cell: (g) => (hasCost(g.cost, g.latest.status) ? <CostCell usd={g.cost} digits={costDigits} /> : null),
  };
  const model: Column<CallGroup> = {
    key: 'model', header: 'Model', phone: 'line', phoneLabel: false,
    cell: (g) => (g.latest.model ? (
      <span className="calls-cell">
        <EntityLink kind="model" name={g.latest.model} variant="tag" />
        {pickOf(g.latest)?.stale && <StaleChip row={g.latest} />}
      </span>
    ) : null),
  };
  // The vendor is a plain link, as the caller is, not a tag: the cell holds up to three chips beside it. On another
  // page's phone row its label shows before it, in the line of chips ("Vendor fake-b", phoneInline), as a name alone
  // does not say what it is; the call list's card has it last on its second line, after the chips and not between
  // two of them. The chip that shows a call's attempts is here, and not in the title, which holds a link: so with it
  // the column cannot be hidden. A phone's card has how the call ended after its name, where the line has the room.
  const vendor: Column<CallGroup> = {
    key: 'vendor', header: 'Vendor', phone: 'line', phoneInline: true, ...bare, ...(onToggle ? { hideable: false } : {}),
    cell: (g) => {
      const r = g.latest;
      const says = !phone && ended(g, onToggle);
      if (!r.vendor && !says && r.payer !== 'tenant') return null;
      return (
        <span className={oneLine ? 'calls-cell calls-one' : 'calls-cell'}>
          {r.vendor && <EntityLink kind="vendor" name={r.vendor} mono={false} />}
          {says && <Ended g={g} open={open} onToggle={onToggle} cut={oneLine} />}
          {r.payer === 'tenant' && (
            <Chip size="sm" outline title={oneLine ? "Tenant key: Paid by the tenant's own key" : "Paid by the tenant's own key"}>{oneLine ? <Cut text="Tenant key" /> : 'Tenant key'}</Chip>
          )}
        </span>
      );
    },
  };
  // A caller can be a person's address: a long one is cut at 200px, with all of it in its tooltip. On the call
  // list's phone card it is on the first line, after the call's name, where the room is (the kit's phone
  // 'first'): the part of the line that gives way, cut with an ellipsis. Another page's phone row leaves it off.
  const caller: Column<CallGroup> = {
    key: 'caller', header: 'Caller', ...(fit ? { from: 1152 } : {}), phone: phone ? 'first' : 'hide',
    cell: (g) => (g.latest.caller ? <span className="calls-who"><CallerLink name={g.latest.caller} /></span> : null),
  };
  const rest: Column<CallGroup>[] = [
    // Tier and Attempt start hidden: the chip beside the vendor says them on the rows where they are not 0 and 1.
    { key: 'tier', header: 'Tier', help: TIER_NOTE, align: 'right', phone: 'hide', hidden: true, cell: (g) => tierOf(g.latest) },
    { key: 'attempt', header: 'Attempt', help: ATTEMPT_NOTE, align: 'right', phone: 'hide', hidden: true, cell: (g) => g.latest.attempt ?? 1 },
    // Cache and TTFT start hidden (the columns menu turns them on): only a project with the response cache on has
    // the first and only a streamed call the second, and without them the list fits a 1280px window.
    { key: 'cache', header: 'Cache', phone: 'hide', hidden: true, cell: (g) => cacheOf(g.latest) },
    { key: 'ttft', header: 'TTFT', help: TTFT_NOTE, align: 'right', phone: 'hide', hidden: true, cell: (g) => ttftOf(g.latest) },
  ];
  // A phone's card reads who called after the name, then on its second line the chips, the model and what the call
  // took, and the vendor's plain name after them.
  const columns = phone
    ? [status, operation, caller, started, model, duration, tokens, cost, vendor, ...rest]
    : [status, operation, started, duration, tokens, cost, model, vendor, caller, ...rest];
  return nowrap ? columns.map((c) => ({ ...c, nowrap: true })) : columns;
}

// CallAttempts are a call's loaded attempts, in attempt order, for the row under the call: each line opens the call.
// A line starts where the call's row starts, its mark under the row's status icon and its words under the row's
// name: the list the call is in says where those two are (--row-icon and --row-name, styles/listbody.css), on a page,
// beside an open call and on a phone, and calls.css reads them. costDigits is the Cost column's (digitsOf), so an
// attempt's cost reads as the call's over it.
export function CallAttempts({ g, href, costDigits: digits }: { g: CallGroup; href: string; costDigits?: number }): ReactElement {
  return (
    <ul className="calls-atts" aria-label="Attempts">
      {g.rows.map((a, i) => {
        const why = whyOf(a);
        return (
          <li key={a.id || i}>
            <a className="calls-att" href={href}>
              <StatusMark value={a.status} size={14} />
              <span className="calls-att-n">Attempt {a.attempt ?? 1}</span>
              <Chip size="sm" outline icon="model" mono>{a.model}</Chip>
              <span>{a.vendor}</span>
              <span>Tier {tierOf(a)}</span>
              {cacheOf(a) !== '-' && <span>Cache {cacheOf(a)}</span>}
              {a.ttft_ms ? <span>TTFT {ttftOf(a)}</span> : null}
              <DurationChip size="sm" ms={a.latency_ms ?? 0} slowMs={SLOW_MS} />
              <CallCost size="sm" usd={a.cost_usd} status={a.status} digits={digits} />
              {why && <Chip size="sm" tone={why.tone}>{why.text}</Chip>}
            </a>
          </li>
        );
      })}
    </ul>
  );
}
