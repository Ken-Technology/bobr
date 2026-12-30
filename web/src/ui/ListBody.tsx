// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ListBody is the body of every list, styled by styles/listbody.css: the list itself (a DataTable, usually), or
// what stands in its place while it loads, when it failed, or when it holds nothing, and a footer that counts the
// rows and loads more. It is the box its list scrolls in.
import { Children, Fragment, isValidElement, type ReactElement, type ReactNode, type Ref, useCallback, useEffect, useRef, useState } from 'react';
import { ApiError } from '../api/client';
import { count as n } from '../lib/format';
import { DataTable, lowerLabel, PagedRows } from './DataTable';
import { Button, EmptyState, type IconName } from './kit';
import '../styles/listbody.css';

// ListEmpty is what a list with no rows says: an icon, a title, one sentence (body), one button (action) and at
// most one quiet link beside it; newTab opens the link in a new tab (the docs).
export interface ListEmpty {
  icon?: IconName;
  title: string;
  body?: ReactNode;
  action?: ReactNode;
  link?: { label: string; href: string; newTab?: boolean };
}

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// TITLES are the widths of a skeleton row's name, so the rows do not read as one block.
const TITLES = [150, 110, 170, 130, 190, 120, 160, 140];

// NETWORK is how each browser words a request that got no answer; PROGRAM is the page's own bug, by the error's
// kind or, when it was wrapped in a plain Error, by its words.
const NETWORK = /^(failed to fetch|networkerror|load failed|network request failed|the network connection was lost|the internet connection appears to be offline)/i;
const PROGRAM_KINDS = ['TypeError', 'ReferenceError', 'RangeError', 'SyntaxError', 'EvalError', 'URIError'];
const PROGRAM = /^cannot (read|set) propert|^cannot destructure|^cannot convert undefined|^can't access property|before initialization$|\bis not (a function|defined|iterable|a constructor)$|^(undefined|null) is not |^unexpected (token|end of)|^maximum call stack/i;

// messageOf is an error as a person reads it: the server's own message, text given as it is, and for another
// error what it could not do and the error's own words, "Could not load traces: socket hang up." A program
// error is never shown raw (a TypeError, a ReferenceError, "Cannot read properties of undefined"): the line
// says only what did not load, "Could not load traces.", and for a request that got no answer what to do,
// "Check your connection and try again." Words that end in a colon end in one full stop. With no words of
// its own (a thrown object) it is one plain line.
function messageOf(error: unknown, things: string): string {
  if (error instanceof ApiError) return error.message;
  if (typeof error === 'string' && error) return error;
  const own = error instanceof Error ? error.message.trim().replace(/[\s:;,]+$/, '') : '';
  if (!own) return 'Something went wrong.';
  const could = `Could not load ${things || 'the list'}`;
  if (NETWORK.test(own)) return `${could}. Check your connection and try again.`;
  if (PROGRAM_KINDS.includes((error as Error).name) || PROGRAM.test(own)) return `${could}.`;
  return `${could}: ${own}${/[.!?]$/.test(own) ? '' : '.'}`;
}

// The words oneOf needs a list for. SAME reads the same for one and many, or is no plural though it ends in s.
// ODD has its own word for one. PLAIN_S is a plural of a word that ends in u or i, which otherwise reads as
// "status" or "analysis" do. KEEPS_E ends in -ches, -ies or -oes and keeps the e: "caches" is "cache".
const SAME = new Set(['series', 'species', 'news', 'analytics', 'lens', 'alias', 'bias', 'canvas', 'gas', 'atlas', 'chaos', 'kudos', 'means', 'yes', 'logistics', 'headquarters']);
const ODD: Record<string, string> = {
  people: 'person', children: 'child', men: 'man', women: 'woman', feet: 'foot', teeth: 'tooth', mice: 'mouse', geese: 'goose',
  indices: 'index', matrices: 'matrix', vertices: 'vertex', appendices: 'appendix', criteria: 'criterion', phenomena: 'phenomenon', axes: 'axis',
  quizzes: 'quiz', shelves: 'shelf', halves: 'half', leaves: 'leaf', knives: 'knife', wolves: 'wolf', thieves: 'thief', selves: 'self',
};
const PLAIN_S = new Set(['menus', 'gurus', 'haikus', 'bureaus', 'plateaus', 'skis', 'taxis', 'emojis', 'wikis', 'kiwis', 'alibis']);
const KEEPS_E = /^(?:.*(?:cach|nich|avalanch|headach|quich|stach)|ach|cooki|movi|zombi|calori|selfi|rooki|hoodi|newbi|geni|browni|smoothi|freebi|indi|t|p|d|l)es$/;
// A word in -ses or -oes that loses "es": its own word for one ends in s or o.
const ENDS_S = /(?:ss|ias|status|virus|bonus|campus|census|focus|corpus|chorus|apparatus|surplus|consensus|syllabus|hiatus|prospectus|radius|terminus|sinus|cactus|octopus|canvas|gas|atlas|lens|iris)es$|^(?:bus|plus|minus|opus|locus|genus|yes)es$/;
const ENDS_O = /(?:hero|echo|potato|tomato|veto|torpedo|embargo|cargo|mosquito|volcano|tornado|domino|mango|zero)es$/;
// Where the row's own word ends in a label: before a preposition ("calls in the last 24 hours"), a comma or a
// colon, a bracket or a dash. TWO is a label that names two kinds of row, which no one word is one of.
const AFTER = /[,:;]\s|\s+(?:[([·|–—-]|(?:in|of|for|from|by|on|at|with|without|within|per|to|into|over|under|across|since|during|after|before|between|through|about|against|near|than|that|which|where|when|while|not)\s)/i;
const TWO = /\s(?:and|or|&)\s/i;

// oneWord is one plural word as the word for one of them, in the common English endings: "traces" is "trace",
// "batches" is "batch" and "caches" is "cache", "queries" is "query", "statuses" is "status", "analyses" is
// "analysis", "sizes" is "size", "URLs" is "URL". A word it cannot tell stays as given: one that is no plural
// ("status", "access", "analysis", "DNS") or reads the same for one and many ("series").
function oneWord(word: string): string {
  const w = word.toLowerCase();
  if (SAME.has(w)) return word;
  if (Object.hasOwn(ODD, w)) return word[0] === w[0] ? ODD[w] : ODD[w][0].toUpperCase() + ODD[w].slice(1);
  if (!word.endsWith('s')) return word;
  const less = (letters: number) => word.slice(0, -letters);
  // an acronym's s: URLs, IDs, CPUs
  if (/^[A-Z0-9]{2,}s$/.test(word) || PLAIN_S.has(w)) return less(1);
  if (/(?:ss|us|is)$/.test(w)) return word;
  if (/(?:lyses|theses|gnoses|crises|emphases|synopses)$/.test(w)) return `${less(2)}is`;
  if (KEEPS_E.test(w)) return less(1);
  if (/[^aeiou]ies$/.test(w)) return `${less(3)}y`;
  if (/(?:ch|sh|x|zz|tz)es$/.test(w) || ENDS_S.test(w) || ENDS_O.test(w)) return less(2);
  return less(1);
}

// oneOf is the word for one row, from the list's words in the plural: "traces" is "trace", "API keys" is "API
// key", "batch jobs" is "batch job". Only the row's own word changes, the last one before a preposition:
// "calls in the last 24 hours" is "call in the last 24 hours". In a word with a hyphen it is the last part
// ("sub-statuses" is "sub-status"). Words it cannot tell stay as given, and so does a label of two kinds of
// row ("keys and agents"): a list with such words passes noun as [one, many].
export function oneOf(many: string): string {
  const cut = AFTER.exec(many);
  const head = cut && cut.index > 0 ? many.slice(0, cut.index) : many;
  if (TWO.test(head)) return many;
  const at = Math.max(head.lastIndexOf(' '), head.lastIndexOf('-')) + 1;
  return head.slice(0, at) + oneWord(head.slice(at)) + many.slice(head.length);
}

// Lead is what leads a list's rows: a checkbox (box), a status icon (icon), both or neither.
export interface Lead { box?: boolean; icon?: boolean }

// leadOf reads what leads the rows from the list's own table, as the page handed it over: the first DataTable
// among the children (inside a fragment too), by its columns and whether it selects. A table some part of the
// page draws is not seen: undefined, and the page may say it (ListBody lead).
function leadOf(children: ReactNode): Lead | undefined {
  for (const child of Children.toArray(children)) {
    if (!isValidElement(child)) continue;
    const props = child.props as { children?: ReactNode; columns?: { icon?: boolean }[]; selected?: unknown; onSelect?: unknown };
    if (child.type === Fragment) {
      const inside = leadOf(props.children);
      if (inside) return inside;
    } else if (child.type === DataTable && Array.isArray(props.columns)) {
      return { box: !!(props.selected && props.onSelect), icon: props.columns.some((c) => c.icon) };
    }
  }
  return undefined;
}

// leadMark is a lead as the skeleton's data-lead, for styles/listbody.css.
const leadMark = (l: Lead): 'both' | 'box' | 'icon' | 'none' => (l.box && l.icon ? 'both' : l.box ? 'box' : l.icon ? 'icon' : 'none');

// focusable is what in a row takes the focus when the row itself does not: its link, as a rule.
const FOCUSABLE = 'a[href],button:not(:disabled),input:not(:disabled)';

// drawn is something a page gave to draw: not what `cond && <X />` leaves.
const drawn = (v: ReactNode): boolean => !(v === undefined || v === null || typeof v === 'boolean' || v === '');

// ListBody draws, in this order of precedence:
//   loading    skeleton rows shaped like a table's rows (rows of them, 8 unless said), while the first page loads;
//   error      with no row loaded: what went wrong, and "Try again" when onRetry is given;
//   count 0    filtered: "Nothing matches these filters." with "Clear filters" (onClear); else empty, when given;
//   otherwise  children, then a footer when count is given.
// With count 0 and neither filtered nor empty it draws children: a DataTable says "No traces" by itself.
//
// label names the list as its DataTable does ("Traces"): it words the states ("Traces did not load", "No traces
// match") and the count. errorTitle, filteredTitle and filteredHint replace those words for a list that has
// better ones ("No runs in this suite", "Pick another suite, or clear the filters."). The footer says "14 of 32
// traces" when total is known and "1 trace" for one; noun replaces the label's word there, as [one, many] or as
// one string, the word for many ("traces in the last 24 hours"), whose word for one is read from it as from a
// label. With more rows than the total (it was counted before the last rows came) it says the rows there
// are. Without a total it says the rows with their word, "9 runs", and "9 loaded" only while more can be loaded
// (onMore, or a later page that failed), or when the rows have no word at all. footer is the page's own part,
// drawn after the count: totals, a count per state ("2 firing, 1 paused"). onMore adds the "Load more" button
// (moreLabel renames it: "Load 18 more"); busy holds it while the next page loads, with the focus still on it.
// When the page it asked for has come, the focus goes to the first new row (the row itself when it takes the
// focus, else its link), unless the person moved it elsewhere meanwhile: the button may be gone by then, and
// the focus would fall to the page's body. An error with rows loaded (a later page failed) keeps the rows and
// says so in the footer, with "Try again". A list that was ever given onMore is one its page loads a page at a
// time: its DataTable draws every row it is given, not its own 200 at a time, also after the last page came and
// the button left.
//
// density matches the skeleton to a compact table. The skeleton starts its rows where the list's rows will start:
// it reads what leads them (a checkbox, a status icon) from the DataTable among its children, so the rows do not
// shift when they load. lead says it for a list whose table a part of the page draws; a list that says nothing
// and holds no table keeps the shape of a list with both. The list scrolls inside ListBody: on a wide screen the footer
// stays at its foot, and a sticky table header at its top; on a phone the footer ends the list. scrollRef is a ref
// to that box, in every state it draws: for a page that scrolls the list itself or watches it scroll.
export function ListBody(p: {
  children?: ReactNode; label?: string;
  loading?: boolean; rows?: number; density?: 'comfortable' | 'compact';
  error?: unknown; onRetry?(): void; errorTitle?: string;
  count?: number; total?: number; noun?: string | [one: string, many: string];
  empty?: ListEmpty; filtered?: boolean; onClear?(): void; filteredTitle?: string; filteredHint?: ReactNode;
  onMore?(): void; moreLabel?: string; busy?: boolean;
  footer?: ReactNode; lead?: Lead;
  className?: string; scrollRef?: Ref<HTMLDivElement>;
}): ReactElement {
  const things = p.label ? lowerLabel(p.label) : '';
  const failed = p.error !== undefined && p.error !== null && p.error !== false;
  const retry = p.onRetry && <Button size="sm" icon="sync" onClick={p.onRetry}>Try again</Button>;

  // paged stays true once the list had a "Load more": the rows of the last page are drawn like the ones before.
  const [paged, setPaged] = useState(!!p.onMore);
  if (p.onMore && !paged) setPaged(true);

  // from is how many rows there were when "Load more" was pressed: the first new row is the one at that place.
  const box = useRef<HTMLDivElement | null>(null);
  const { scrollRef } = p;
  // root is the box, kept here and handed to the page's ref.
  const root = useCallback((el: HTMLDivElement | null) => {
    box.current = el;
    if (typeof scrollRef === 'function') scrollRef(el);
    else if (scrollRef) scrollRef.current = el;
  }, [scrollRef]);
  const from = useRef<number | undefined>(undefined);
  const { count: rowsNow, busy } = p;
  useEffect(() => {
    const was = from.current;
    if (was === undefined || busy) return;
    // The page failed, or the list holds other rows now (a filter changed): the press is forgotten.
    if (failed || rowsNow === undefined || rowsNow < was) from.current = undefined;
    if (failed || rowsNow === undefined || rowsNow <= was) return;
    from.current = undefined;
    // Only a focus that is still on the button, or fell to the body when the button went, is moved.
    const at = document.activeElement;
    if (at && at !== document.body && !box.current?.querySelector('.lbody-foot')?.contains(at)) return;
    const row = box.current?.querySelectorAll<HTMLElement>('tr.dtbl-row')[was];
    if (!row) return;
    const to = row.hasAttribute('tabindex') ? row : row.querySelector<HTMLElement>(FOCUSABLE) ?? row;
    if (to === row && !row.hasAttribute('tabindex')) row.tabIndex = -1;
    to.focus();
  }, [rowsNow, busy, failed]);

  if (p.loading) {
    const lead = p.lead ?? leadOf(p.children);
    return (
      <div ref={root} className={cx('lbody', p.className)} aria-busy="true">
        <div className={cx('lbody-sk', p.density === 'compact' && 'compact')} data-lead={lead && leadMark(lead)} role="status" aria-label={things ? `Loading ${things}` : 'Loading'}>
          <div className="lbody-skh" />
          {Array.from({ length: p.rows ?? 8 }, (_, i) => (
            <div key={i} className="lbody-skr">
              {(!lead || lead.icon) && <i className="lbody-b dot" />}
              <span className="lbody-sk1">
                <i className="lbody-b" style={{ width: TITLES[i % TITLES.length] }} />
                <i className="lbody-b end" />
              </span>
              <span className="lbody-sk2">
                <i className="lbody-b chip" />
                <i className="lbody-b chip" />
                <i className="lbody-b chip" />
              </span>
            </div>
          ))}
        </div>
      </div>
    );
  }

  if (failed && !p.count) {
    return (
      <div ref={root} className={cx('lbody', p.className)}>
        <EmptyState className="lbody-err" icon="warn" title={p.errorTitle ?? (p.label ? `${p.label.trim()} did not load` : 'This did not load')} action={retry || undefined} role="alert">
          {messageOf(p.error, things)}
        </EmptyState>
      </div>
    );
  }

  if (p.count === 0 && p.filtered) {
    return (
      <div ref={root} className={cx('lbody', p.className)}>
        <EmptyState icon="filter" title={p.filteredTitle ?? (things ? `No ${things} match` : 'No matches')} action={p.onClear && <Button onClick={p.onClear}>Clear filters</Button>}>
          {p.filteredHint ?? 'Nothing matches these filters.'}
        </EmptyState>
      </div>
    );
  }

  if (p.count === 0 && p.empty) {
    const { icon, title, body, action, link } = p.empty;
    return (
      <div ref={root} className={cx('lbody', p.className)}>
        <EmptyState icon={icon} title={title} action={action} link={link}>{body}</EmptyState>
      </div>
    );
  }

  const [one, many] = typeof p.noun === 'string' ? [oneOf(p.noun), p.noun] : (p.noun ?? [oneOf(things), things]);
  const word = (of: number) => (of === 1 ? one : many);
  let said = '';
  if (p.count !== undefined) {
    // no total: the rows with their word, and "loaded" while these may not be all of them
    if (p.total === undefined) said = p.onMore || failed || !word(p.count) ? `${n(p.count)} loaded` : `${n(p.count)} ${word(p.count)}`;
    // every row is here; more than the total says the total is behind, and the rows are what there is
    else if (p.count >= p.total) said = `${n(p.count)} ${word(p.count)}`.trim();
    else said = `${n(p.count)} of ${n(p.total)} ${word(p.total)}`.trim();
  }
  return (
    <div ref={root} className={cx('lbody', p.className)}>
      <PagedRows.Provider value={paged}>{p.children}</PagedRows.Provider>
      {p.count !== undefined && p.count > 0 && (
        <div className="lbody-foot">
          <span role="status">{said}</span>
          {drawn(p.footer) && <span className="lbody-more">{p.footer}</span>}
          {failed ? (
            <>
              <span className="lbody-bad" role="alert">{messageOf(p.error, things)}</span>
              {retry}
            </>
          ) : p.onMore && (
            <Button size="sm" held={p.busy} aria-busy={p.busy || undefined} onClick={() => {
              from.current = p.count;
              p.onMore?.();
            }}>{p.busy ? 'Loading' : (p.moreLabel ?? 'Load more')}</Button>
          )}
        </div>
      )}
    </div>
  );
}
