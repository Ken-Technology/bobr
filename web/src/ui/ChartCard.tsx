// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ChartCard is the frame every chart sits in: a card on the well with a title, a one-line subtitle, the
// caller's actions and an expand control; then the plot (children); then the legend under it. It also
// draws the three states a chart has before it has a plot: loading, a failed request, and nothing to draw.
import { type HTMLAttributes, type ReactElement, type ReactNode, useId } from 'react';
import { ErrorState, Icon, IconButton } from './kit';
import '../styles/cards.css';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// onExpand makes the expand control a button; expandHref makes it a link and wins over onExpand. actions
// sit before it, on its center line. The body is the first that applies: loading, error (the request's
// message, with Try again when onRetry is set), empty, the children. An empty that draws nothing ('', 0,
// false, null) is no empty state. The legend shows only with the children. span 2 takes both columns of a
// .cgrid.
export function ChartCard({ title, subtitle, onExpand, expandHref, legend, actions, loading, error, onRetry, empty, span = 1, children, className, ...rest }: {
  title: string;
  subtitle?: string;
  onExpand?(): void;
  expandHref?: string;
  legend?: ReactNode;
  actions?: ReactNode;
  loading?: boolean;
  error?: unknown;
  onRetry?(): void;
  empty?: ReactNode;
  span?: 1 | 2;
  children: ReactNode;
} & Omit<HTMLAttributes<HTMLElement>, 'title'>): ReactElement {
  const id = useId();
  const failed = error !== undefined && error !== null;
  const blank = Boolean(empty);
  const plot = !loading && !failed && !blank;
  return (
    <section {...rest} className={cx('cc', span === 2 && 'span2', className)} aria-labelledby={id}>
      <div className="cc-h">
        <div className="cc-t">
          <h3 id={id}>{title}</h3>
          {subtitle && <p>{subtitle}</p>}
        </div>
        <span className="cc-sp" />
        {actions ? <span className="cc-a">{actions}</span> : null}
        {expandHref ? (
          <a className="ibtn" href={expandHref} aria-label={`Expand ${title}`} title={`Expand ${title}`}>
            <Icon name="expand" />
          </a>
        ) : onExpand && <IconButton icon="expand" label={`Expand ${title}`} onClick={() => onExpand()} />}
      </div>
      <div className="cc-b">
        {loading ? <div className="cc-load" role="status" aria-label={`Loading ${title}`} />
          : failed ? <ErrorState className="cc-state sm" error={error} onRetry={onRetry} />
            : blank ? <div className="cc-state">{empty}</div>
              : children}
      </div>
      {plot && legend && <div className="cc-legend">{legend}</div>}
    </section>
  );
}
