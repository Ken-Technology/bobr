// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Test lookups for an inbox sentence. A name in a sentence is a link or a mono span and a date reads "Jan 16,
// 2027", so one sentence's words sit in several elements: these match the whole sentence by its text as drawn.
import { screen } from '@testing-library/react';
import { sentenceText } from './Sentence';

export type Words = string | RegExp;

// drawn matches the element of class cls ('ib-title' for an item's sentence, 'ib-meta' for one of its lines)
// whose text is raw as the row draws it.
export const drawn = (raw: Words, cls = 'ib-title') => (_: string, el: Element | null): boolean =>
  !!el && el.classList.contains(cls) && (typeof raw === 'string' ? el.textContent === sentenceText(raw) : raw.test(el.textContent ?? ''));

export const byTitle = (raw: Words): HTMLElement => screen.getByText(drawn(raw));
export const findTitle = (raw: Words): Promise<HTMLElement> => screen.findByText(drawn(raw));
export const queryTitle = (raw: Words): HTMLElement | null => screen.queryByText(drawn(raw));
