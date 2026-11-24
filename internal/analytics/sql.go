// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package analytics builds the SQL of an analytics query from the catalog in internal/core and turns the
// rows it reads into a core.QueryResult. It runs no statement itself: the store gives it a Runner.
package analytics

import "strconv"

// The few pieces of Postgres SQL the builder writes in more than one place. Postgres is the only store, so
// these are plain functions: they only keep the text of each piece in one place.

// placeholder is the n-th parameter, 1-based: "$1".
func placeholder(n int) string {
	return "$" + strconv.Itoa(n)
}

// timeBucket is the start of column's hour, day or week, in UTC. A week starts on Monday. interval is always
// one of core.Intervals, never caller text.
func timeBucket(interval, column string) string {
	return "date_trunc('" + interval + "', " + column + ", 'UTC')"
}

// byteOrder is expr compared by bytes: expr COLLATE "C".
func byteOrder(expr string) string {
	return expr + ` COLLATE "C"`
}
