// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ChartCard is the frame every chart sits in: a card on the well with a title, a one-line subtitle, the
// chart's total, the caller's actions and an expand control; then the chart (children), which draws its own
// legend under its plot. It also draws the three states a chart has before it has a plot: loading, a failed
// request, and nothing to draw. A chart in it has the hidden table of its values without being asked.
import { type HTMLAttributes, type ReactElement, type ReactNode, useId, useLayoutEffect, useRef, useState } from 'react';
import { ChartFrame } from './charts/frame';
import { ErrorState, Icon, IconButton } from './kit';
import '../styles/cards.css';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// onExpand makes the expand control a button; expandHref makes it a link and wins over onExpand. total is
// the number the chart adds up to, before the actions; totalHref links it to what is behind it (the calls).
// actions sit before the expand control, on its center line. The body is the first that applies: loading,
// error (the request's message, with Try again when onRetry is set), empty, the children. An empty that
// draws nothing ('', 0, false, null) is no empty state. emptyAction is what a person can do about it, under
// the empty state's sentence: one button or one link ("Send a call", "Clear the filter"). It is drawn with the
// empty state only. The total shows only with the children. span 2 takes both columns of a .cgrid.
//
// While loading, a card that has drawn a plot keeps it, dimmed, with its total, until the next one arrives: a
// change of range does not jump to the skeleton and back. The skeleton is for a card with no plot to keep: the
// first load, the load after a failed request or an empty range, and a card now drawn for another chart (its
// title changed).
//
// legend is deprecated: LineChart and BarChart draw their own legend, with swatches, in the card's body, and
// a card draws one legend only. With such a chart in it the card draws nothing from this slot; it is still
// drawn under a plot that has no legend of its own (a bar list, a chart with legend={false}).
//
// caption is a line under the chart that says how to read it ("Over 5.0% of the vendor's attempts failed", beside
// the swatch of the bars it speaks of). It is not a legend: it is drawn under any plot, also one with a legend of
// its own, and with the plot only, dimmed with it while the next one loads.
export function ChartCard({ title, subtitle, total, totalHref, onExpand, expandHref, legend, caption, actions, loading, error, onRetry, empty, emptyAction, span = 1, children, className, ...rest }: {
  title: string;
  subtitle?: string;
  total?: ReactNode;
  totalHref?: string;
  onExpand?(): void;
  expandHref?: string;
  /** @deprecated The chart draws its own legend; this slot draws nothing beside one. */
  legend?: ReactNode;
  caption?: ReactNode;
  actions?: ReactNode;
  loading?: boolean;
  error?: unknown;
  onRetry?(): void;
  empty?: ReactNode;
  emptyAction?: ReactNode;
  span?: 1 | 2;
  children: ReactNode;
} & Omit<HTMLAttributes<HTMLElement>, 'title'>): ReactElement {
  const id = useId();
  const failed = error !== undefined && error !== null;
  const blank = Boolean(empty);
  const plot = !loading && !failed && !blank;
  const body = useRef<HTMLDivElement>(null);
  // Whether the chart in the body drew a legend of its own: the slot's is then left out.
  const [own, setOwn] = useState(false);
  useLayoutEffect(() => {
    const has = Boolean(body.current?.querySelector('.ch-legend'));
    if (has !== own) setOwn(has);
  });
  // The plot drawn last, with its total, for the load that follows it.
  const last = useRef<{ title: string; children: ReactNode; total: ReactNode; totalHref?: string } | null>(null);
  useLayoutEffect(() => {
    if (plot) last.current = { title, children, total, totalHref };
    else if (!loading) last.current = null;
  });
  const kept = loading && last.current?.title === title ? last.current : null;
  const sum = kept ? kept.total : total;
  const sumHref = kept ? kept.totalHref : totalHref;
  const shown = (plot || kept) && sum !== undefined && sum !== null && sum !== false && sum !== '';
  return (
    <section {...rest} className={cx('cc', span === 2 && 'span2', className)} aria-labelledby={id}>
      <div className="cc-h">
        <div className="cc-t">
          <h3 id={id}>{title}</h3>
          {subtitle && <p>{subtitle}</p>}
        </div>
        <span className="cc-sp" />
        {shown && (sumHref ? <a className={cx('cc-v', kept !== null && 'cc-stale')} href={sumHref}>{sum}</a> : <span className={cx('cc-v', kept !== null && 'cc-stale')}>{sum}</span>)}
        {actions ? <span className="cc-a">{actions}</span> : null}
        {expandHref ? (
          <a className="ibtn" href={expandHref} aria-label={`Expand ${title}`} title={`Expand ${title}`}>
            <Icon name="expand" />
          </a>
        ) : onExpand && <IconButton icon="expand" label={`Expand ${title}`} onClick={() => onExpand()} />}
      </div>
      <div className={cx('cc-b', kept !== null && 'cc-stale')} ref={body} aria-busy={kept ? true : undefined}>
        {kept ? (
          <>
            <ChartFrame.Provider value>{kept.children}</ChartFrame.Provider>
            <span className="sr" role="status" aria-label={`Loading ${title}`} />
          </>
        ) : loading ? <div className="cc-load" role="status" aria-label={`Loading ${title}`} />
          : failed ? <ErrorState className="cc-state sm" error={error} onRetry={onRetry} />
            : blank ? <div className="cc-state">{empty}{emptyAction ? <div className="empty-a">{emptyAction}</div> : null}</div>
              : <ChartFrame.Provider value>{children}</ChartFrame.Provider>}
      </div>
      {(plot || kept) && legend && !own && <div className={cx('cc-legend', kept !== null && 'cc-stale')}>{legend}</div>}
      {(plot || kept) && caption ? <div className={cx('cc-cap', kept !== null && 'cc-stale')}>{caption}</div> : null}
    </section>
  );
}
