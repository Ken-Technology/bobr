// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// BarChart is the app's bar plot: one bar per bucket, the series stacked in it from the first up, in the
// series colors, with the legend under it. It takes what LineChart takes and reads the same way: one tooltip
// for every series of the bar under the pointer (the other bars step back), pinned under the plot on a touch
// screen, moved by keyboard, with the same links (none with links false) and the same hidden table. A value
// under zero has no bar.
// A click calls onPoint with the part of the bar under the pointer.
import type { ReactElement } from 'react';
import { Plot, type PlotProps } from './Plot';

export function BarChart(props: PlotProps): ReactElement | null {
  return <Plot {...props} marks="bars" />;
}
