// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { type SVGProps, useId } from 'react';
import { type IconName, ICONS } from './icons';

export type { IconName } from './icons';

type SvgProps = Omit<SVGProps<SVGSVGElement>, 'dangerouslySetInnerHTML' | 'children'>;

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// Icon draws one icon in currentColor: 1.75px stroke at 16px and up, 2px at 12 and 14.
export function Icon({ name, size = 16, className, ...rest }: { name: IconName; size?: 12 | 14 | 16 | 18 | 20 } & SvgProps) {
  return (
    <svg
      {...rest}
      className={cx('i', `s${size}`, className)}
      width={size}
      height={size}
      viewBox="0 0 24 24"
      aria-hidden="true"
      dangerouslySetInnerHTML={{ __html: ICONS[name] }}
    />
  );
}

// Mark is bobr's mark in currentColor.
export function Mark({ size, className, ...rest }: { size: number } & SvgProps) {
  // The mask id must be unique on the page: useId's, with only letters, digits, - and _.
  const id = 'mk' + useId().replace(/[^A-Za-z0-9_-]/g, '');
  return (
    <svg {...rest} className={cx('mark', className)} width={size} height={size} viewBox="0 0 24 24" aria-hidden="true">
      <mask id={id}>
        <rect x="-2" y="-2" width="28" height="28" fill="#fff" />
        <circle cx="16.4" cy="10.2" r="3.5" fill="#000" />
      </mask>
      <g transform="translate(-.25 -.9)">
        <path
          mask={`url(#${id})`}
          fill="currentColor"
          d="M22.6 17.2 17 12.2C15.4 10.8 13.4 10 11.3 10 7.6 10 4.6 12.7 4.6 15.8 4.6 17.2 5.6 18 7 18h15.2c.7 0 .9-.4.4-.8Z"
        />
        <circle cx="16.4" cy="10.2" r="2.4" fill="currentColor" />
        <path d="M5.4 17.2C2.6 17.6 1.2 15.6 1.6 13.4 2 11.3 3.6 10.4 5 10.8" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" />
      </g>
    </svg>
  );
}
