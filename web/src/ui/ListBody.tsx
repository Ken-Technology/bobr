// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ListBody is the body of every list, styled by styles/listbody.css: the list itself (a DataTable, usually), or
// what stands in its place while it loads, when it failed, or when it holds nothing, and a footer that counts the
// rows and loads more. It is the box its list scrolls in.
import type { ReactElement, ReactNode } from 'react';
import { ApiError } from '../api/client';
import { count as n } from '../lib/format';
import { lowerLabel } from './DataTable';
import { Button, EmptyState, type IconName } from './kit';
import '../styles/listbody.css';

// ListEmpty is what a list with no rows says: an icon, a title, one sentence (body), one button (action) and at
// most one quiet link beside it.
export interface ListEmpty {
  icon?: IconName;
  title: string;
  body?: ReactNode;
  action?: ReactNode;
  link?: { label: string; href: string };
}

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// TITLES are the widths of a skeleton row's name, so the rows do not read as one block.
const TITLES = [150, 110, 170, 130, 190, 120, 160, 140];

// messageOf is an error as a person reads it: the server's own message, text given as it is, and for another
// error what it could not do and the error's own words, "Could not load traces: socket hang up." With no words
// of its own (a thrown object) it is one plain line.
function messageOf(error: unknown, things: string): string {
  if (error instanceof ApiError) return error.message;
  if (typeof error === 'string' && error) return error;
  const own = error instanceof Error ? error.message.trim() : '';
  if (!own) return 'Something went wrong.';
  return `Could not load ${things || 'the list'}: ${own}${/[.!?]$/.test(own) ? '' : '.'}`;
}

// oneOf is the word for one row, from the list's label in the plural: "traces" is "trace", "API keys" is "API
// key", "batches" is "batch", "queries" is "query", "aliases" is "alias". A word it cannot tell is left as it
// is ("status"): a list with such a word passes noun as [one, many].
function oneOf(many: string): string {
  if (/[^aeiou]ies$/i.test(many)) return `${many.slice(0, -3)}y`;
  if (/(ch|sh|ss|x|z|ias)es$/i.test(many)) return many.slice(0, -2);
  return /[^siu]s$/i.test(many) ? many.slice(0, -1) : many;
}

// ListBody draws, in this order of precedence:
//   loading    skeleton rows shaped like a table's rows (rows of them, 8 unless said), while the first page loads;
//   error      with no row loaded: what went wrong, and "Try again" when onRetry is given;
//   count 0    filtered: "Nothing matches these filters." with "Clear filters" (onClear); else empty, when given;
//   otherwise  children, then a footer when count is given.
// With count 0 and neither filtered nor empty it draws children: a DataTable says "No traces" by itself.
//
// label names the list as its DataTable does ("Traces"): it words the states ("Traces did not load", "No traces
// match") and the count. The footer says "30 loaded", or "14 of 32 traces" when total is known, and "1 trace" for
// one; noun replaces the label's word there, as one string or as [one, many]. With more rows than the total (it
// was counted before the last rows came) it says the rows there are. onMore adds the "Load more" button
// (moreLabel renames it: "Load 18 more"); busy holds it while the next page loads, with the focus still on it. An
// error with rows loaded (a later page failed) keeps the rows and says so in the footer, with "Try again".
//
// density matches the skeleton to a compact table. The list scrolls inside ListBody: on a wide screen the footer
// stays at its foot, and a sticky table header at its top; on a phone the footer ends the list.
export function ListBody(p: {
  children?: ReactNode; label?: string;
  loading?: boolean; rows?: number; density?: 'comfortable' | 'compact';
  error?: unknown; onRetry?(): void;
  count?: number; total?: number; noun?: string | [one: string, many: string];
  empty?: ListEmpty; filtered?: boolean; onClear?(): void;
  onMore?(): void; moreLabel?: string; busy?: boolean;
  className?: string;
}): ReactElement {
  const things = p.label ? lowerLabel(p.label) : '';
  const failed = p.error !== undefined && p.error !== null && p.error !== false;
  const retry = p.onRetry && <Button size="sm" icon="sync" onClick={p.onRetry}>Try again</Button>;

  if (p.loading) {
    return (
      <div className={cx('lbody', p.className)} aria-busy="true">
        <div className={cx('lbody-sk', p.density === 'compact' && 'compact')} role="status" aria-label={things ? `Loading ${things}` : 'Loading'}>
          <div className="lbody-skh" />
          {Array.from({ length: p.rows ?? 8 }, (_, i) => (
            <div key={i} className="lbody-skr">
              <i className="lbody-b dot" />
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
      <div className={cx('lbody', p.className)}>
        <EmptyState className="lbody-err" icon="warn" title={p.label ? `${p.label.trim()} did not load` : 'This did not load'} action={retry || undefined} role="alert">
          {messageOf(p.error, things)}
        </EmptyState>
      </div>
    );
  }

  if (p.count === 0 && p.filtered) {
    return (
      <div className={cx('lbody', p.className)}>
        <EmptyState icon="filter" title={things ? `No ${things} match` : 'No matches'} action={p.onClear && <Button onClick={p.onClear}>Clear filters</Button>}>
          Nothing matches these filters.
        </EmptyState>
      </div>
    );
  }

  if (p.count === 0 && p.empty) {
    const { icon, title, body, action, link } = p.empty;
    return (
      <div className={cx('lbody', p.className)}>
        <EmptyState icon={icon} title={title} action={action} link={link}>{body}</EmptyState>
      </div>
    );
  }

  const [one, many] = typeof p.noun === 'string' ? [p.noun, p.noun] : (p.noun ?? [oneOf(things), things]);
  const word = (of: number) => (of === 1 ? one : many);
  let said = '';
  if (p.count !== undefined) {
    if (p.total === undefined) said = `${n(p.count)} loaded`;
    // every row is here; more than the total says the total is behind, and the rows are what there is
    else if (p.count >= p.total) said = `${n(p.count)} ${word(p.count)}`.trim();
    else said = `${n(p.count)} of ${n(p.total)} ${word(p.total)}`.trim();
  }
  return (
    <div className={cx('lbody', p.className)}>
      {p.children}
      {p.count !== undefined && p.count > 0 && (
        <div className="lbody-foot">
          <span role="status">{said}</span>
          {failed ? (
            <>
              <span className="lbody-bad" role="alert">{messageOf(p.error, things)}</span>
              {retry}
            </>
          ) : p.onMore && (
            <Button size="sm" held={p.busy} aria-busy={p.busy || undefined} onClick={p.onMore}>{p.busy ? 'Loading' : (p.moreLabel ?? 'Load more')}</Button>
          )}
        </div>
      )}
    </div>
  );
}
