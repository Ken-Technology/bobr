// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What a chart knows of the frame it sits in.
import { createContext } from 'react';
import type { Rest } from './fold';

// ChartFrame is true inside a ChartCard. A chart there has the hidden table of its values without being
// asked; a chart on its own has it when its screen passes table, as a screen may draw that table itself.
export const ChartFrame = createContext(false);

// ChartRest is what the maker of a page's charts knows of the rest each of them folds, by the chart's label: a
// chart it answers for writes "5 others" (foldRest). A chart it has no answer for, and a chart with no maker that
// says, keeps the names it was given.
export const ChartRest = createContext<(label: string) => Rest | undefined>(() => undefined);
