// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Sheet is the full-height panel a create or an edit of more than three fields opens in. It is kit's
// modal Panel (a dialog over a scrim, the page behind it inert, the focus moved in and given back, Escape
// and a press on the scrim closing it) drawn wide, with Cancel and the caller's filled button in its
// title bar. A form Section inside it is two columns: its title and hint at the left, its fields at the
// right. Its CSS class is sht: kit's .sheet is the phone's More sheet.
import { type HTMLAttributes, type ReactElement, type ReactNode, useId } from 'react';
import { Button, Panel } from './kit';
import '../styles/sheet.css';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// primary is the one filled button (Create, Save), drawn last in the title bar; cancelLabel names the
// button before it, which calls onClose. preview splits the sheet: what the form builds, drawn at the
// right (under the form on a phone). footer is a bar under the body, for a status line. size md is 880px,
// wide 1120px; a sheet with a preview is 1120px. initialFocus is Panel's: the first field, or the title.
// Tab goes the way a form is filled: the fields, then Cancel, the filled button and Close, which come
// after the form in the page and are drawn in the title bar (Close at its left). A title that is more
// than text names the dialog too, through aria-labelledby.
export function Sheet({ title, onClose, primary, cancelLabel = 'Cancel', preview, footer, initialFocus = 'field', size = 'md', children, className, ...rest }: {
  title: ReactNode;
  onClose(): void;
  primary?: ReactNode;
  cancelLabel?: string;
  preview?: ReactNode;
  footer?: ReactNode;
  initialFocus?: 'field' | 'title';
  size?: 'md' | 'wide';
  children: ReactNode;
} & Omit<HTMLAttributes<HTMLElement>, 'title'>): ReactElement {
  const titleId = useId();
  const split = preview !== undefined && preview !== null && preview !== false;
  return (
    <Panel
      {...rest}
      aria-labelledby={rest['aria-labelledby'] ?? titleId}
      modal
      actionsLast
      title={<span id={titleId} className="sht-t">{title}</span>}
      onClose={onClose}
      initialFocus={initialFocus}
      size={size}
      className={cx('sht', split && 'split', className)}
      actions={
        <>
          <Button variant="ghost" onClick={() => onClose()}>{cancelLabel}</Button>
          {primary}
        </>
      }
    >
      <div className="sht-body">
        <div className="sht-scroll">{children}</div>
        {split && <aside className="sht-aside" aria-label="Preview">{preview}</aside>}
      </div>
      {footer && <div className="sht-foot">{footer}</div>}
    </Panel>
  );
}
