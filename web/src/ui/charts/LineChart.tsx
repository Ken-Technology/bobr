// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// LineChart is the app's line plot: one line per series over the buckets, in the series colors, with the
// legend under it (swatches, names and, when a series has one, its value). A missing value is a gap, and a
// value with a gap on both sides a dot. A threshold is a dashed red line across. A last bucket that still runs
// (today, this hour) is joined by a dashed segment, and the line's solid part and its area end at the bucket
// before it, so its part of a bucket does not read as a drop: by the caller's say (open), or by the chart's own
// where it is given the time its values were read at (now). The legend names the step ("Today so far"), alone with
// legend "running", and the reading says how far the bucket has run ("Today so far, 00:30"). A
// series with tone compare is dashed in the muted gray, and one with fill has a faint area under it.
// A click on a point calls onPoint with its series (the selected one, else the line nearest the pointer) and
// its bucket; on a touch screen the first tap shows the bucket and a second tap there clicks it.
// band is a baseline band: the room between two values in the neutral gray, with its label, behind the lines;
// the axis reaches it. marks flag points: an amber ring on the point of a bucket (x, as buckets names it), of
// the series named or of the first one with a value there, with its label in the tooltip and the keyboard
// reading. The hidden table has both: the band in its caption, the flags in a last column.
// A series may have a band of its own (its band: a low and a high per point), drawn in its color behind the
// lines, on an axis that reaches it: a vendor's daily value over its own baseline. bandsLabel says what those
// bands are, as a last line of the legend. A series that names its color (color, a place in the series colors)
// keeps it whatever its place in the chart.
// Plot has the rest: the reading of a bucket (tooltip, pinned on a touch screen, by keyboard), its links
// (tooltipHref, tooltipLabel and a series' href; links false draws none, for a preview in a form), and the
// hidden table of the values.
import type { ReactElement } from 'react';
import { type ChartBand, type ChartMark, Plot, type PlotProps } from './Plot';

export { type ChartBand, type ChartMark, type ChartPoint, type LineSeries, type SeriesPoint, seriesClass } from './Plot';

export function LineChart({ marks, ...props }: PlotProps & { band?: ChartBand; marks?: ChartMark[] }): ReactElement | null {
  return <Plot {...props} flags={marks} marks="lines" />;
}
