// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"time"
)

// The A/B archive: experiments run before bobr, or in another tool, imported to read. Nothing on the call path, the
// registry or its snapshot reads it, so an archived experiment never assigns a unit or routes a call.

// ABArchiveArm is one arm of an archived experiment.
type ABArchiveArm struct {
	Name        string          `json:"name"`
	Control     bool            `json:"control,omitempty"`
	Description string          `json:"description,omitempty"`
	Config      json.RawMessage `json:"config,omitempty"`
}

// ABArchiveExperiment is one archived experiment as an import line gives it. Line is the line of the import it
// came from, for an error the store finds while writing; it is not stored.
type ABArchiveExperiment struct {
	Name          string          `json:"name"`
	Tenant        string          `json:"tenant,omitempty"`
	Kind          string          `json:"kind,omitempty"`
	Title         string          `json:"title,omitempty"`
	Hypothesis    string          `json:"hypothesis,omitempty"`
	PrimaryMetric string          `json:"primary_metric,omitempty"`
	Arms          []ABArchiveArm  `json:"arms"`
	Status        string          `json:"status,omitempty"`
	Decision      json.RawMessage `json:"decision,omitempty"`
	StartedAt     *time.Time      `json:"started_at,omitempty"`
	EndedAt       *time.Time      `json:"ended_at,omitempty"`
	OriginAt      time.Time       `json:"origin_at"`
	OriginBy      string          `json:"origin_by,omitempty"`
	Meta          json.RawMessage `json:"meta,omitempty"`
	ExternalID    string          `json:"external_id"`
	Line          int             `json:"-"`
}

// ABArchiveReadout is one result an archived experiment's tool recorded at a time, kept as the tool wrote it.
type ABArchiveReadout struct {
	Experiment string          `json:"experiment"`
	At         time.Time       `json:"at"`
	Payload    json.RawMessage `json:"payload"`
	ExternalID string          `json:"external_id"`
}

// ABArchiveAssignment is the arm one unit got in an archived experiment.
type ABArchiveAssignment struct {
	Experiment string          `json:"experiment"`
	UnitKey    string          `json:"unit_key"`
	Arm        string          `json:"arm"`
	At         time.Time       `json:"at"`
	Meta       json.RawMessage `json:"meta,omitempty"`
	ExternalID string          `json:"external_id"`
}

// ABArchiveImport is one import body, each list in body order.
type ABArchiveImport struct {
	Experiments []ABArchiveExperiment
	Readouts    []ABArchiveReadout
	Assignments []ABArchiveAssignment
}

// ABArchiveExperimentCounts is what an import did to experiments: an experiment is matched by external_id.
type ABArchiveExperimentCounts struct {
	Inserted  int64 `json:"inserted"`
	Updated   int64 `json:"updated"`
	Unchanged int64 `json:"unchanged"`
}

// ABArchiveRowCounts is what an import did to readouts or assignments: a stored external_id is skipped.
type ABArchiveRowCounts struct {
	Inserted int64 `json:"inserted"`
	Skipped  int64 `json:"skipped"`
}

// ABArchiveResult is the answer of an import, or with DryRun what it would do. UnknownExperiments, on a dry run
// only, names each experiment a readout or an assignment names that neither the archive nor the body holds.
// Renamed maps each archived name an experiment line renames, matched by external_id, to the line's name.
type ABArchiveResult struct {
	Experiments        ABArchiveExperimentCounts `json:"experiments"`
	Readouts           ABArchiveRowCounts        `json:"readouts"`
	Assignments        ABArchiveRowCounts        `json:"assignments"`
	DryRun             bool                      `json:"dry_run"`
	UnknownExperiments []string                  `json:"unknown_experiments,omitempty"`
	Renamed            map[string]string         `json:"renamed,omitempty"`
}

// ABArchiveFilter narrows a list of the A/B archive. "" filters nothing.
type ABArchiveFilter struct {
	Tenant string
	Kind   string
	Limit  int // 1 to 500; 0 is 50
	Cursor string
}

// ABArchiveSummary is one archived experiment in a list.
type ABArchiveSummary struct {
	Name          string     `json:"name"`
	Tenant        string     `json:"tenant"`
	Kind          string     `json:"kind"`
	Title         string     `json:"title"`
	Status        string     `json:"status"`
	PrimaryMetric string     `json:"primary_metric"`
	Arms          int        `json:"arms"`
	StartedAt     *time.Time `json:"started_at"`
	EndedAt       *time.Time `json:"ended_at"`
	OriginAt      time.Time  `json:"origin_at"`
	OriginBy      string     `json:"origin_by"`
	Readouts      int64      `json:"readouts"`
	Assignments   int64      `json:"assignments"`
	ReadOnly      bool       `json:"read_only"`
}

// ABArchivePage is one page of the A/B archive: Total counts every experiment the filter matches.
type ABArchivePage struct {
	Experiments []ABArchiveSummary `json:"experiments"`
	Total       int64              `json:"total"`
	NextCursor  string             `json:"next_cursor"`
}

// ABArchiveDetail is one archived experiment with a page of its readouts, oldest first, and its assignments per arm.
// NextAfter, set when more readouts are stored, is the cursor of the next page.
type ABArchiveDetail struct {
	ABArchiveExperiment
	ImportedAt        time.Time          `json:"imported_at"`
	ImportedBy        string             `json:"imported_by"`
	ReadOnly          bool               `json:"read_only"`
	Readouts          []ABArchiveReadout `json:"readouts"`
	ReadoutsTruncated bool               `json:"readouts_truncated"`
	NextAfter         string             `json:"next_after,omitempty"`
	AssignmentsByArm  map[string]int64   `json:"assignments_by_arm"`
}

// ABArchiveReadoutKey is where a readout sorts: by at, then by external_id. A read of readouts after one starts past
// its key.
type ABArchiveReadoutKey struct {
	At         time.Time
	ExternalID string
}
