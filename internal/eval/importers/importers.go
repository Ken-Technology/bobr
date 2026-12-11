// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package importers reads old eval results into runs, results, scores and labels. It writes nothing and
// imports neither internal/api nor internal/eval.
package importers

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Input is one file to import. Map is the mapping YAML of the json format; nil for the others.
type Input struct {
	File []byte
	Map  []byte
}

// Batch is what an importer read.
type Batch struct {
	Runs   []Run
	Labels []Label
}

// Run is one imported run: its source's own name, its candidates, cases and results (each result
// with its Output and Scores, Source core.ScoreSourceImported), and where it came from when the file says.
type Run struct {
	Name       string
	Candidates []string
	Cases      []core.Case
	Results    []core.EvalResult
	At         *time.Time // when the run was made, in the tool it came from; nil for none
	By         string     // who made it there; "" for none
	ExternalID string     // its id there; "" for none
	Tenant     string     // the tenant it belongs to; "" for none
}

// Label is one person's label from an old tool. Subject is a case id, call id or external id.
type Label struct {
	Subject, Rubric, Labeler string
	Dataset                  string // the dataset of a case subject; "" for a call id or an external id
	Choices                  map[string]string
	Codes                    []string
	At                       time.Time
	Input                    *core.Request
	Output                   *core.Response
}

// Importer reads one format.
type Importer interface {
	Read(ctx context.Context, in Input) (*Batch, error)
}

// importers holds each format's importer. Importers register from init(), so it takes no lock.
var importers = map[string]Importer{}

// Register makes im the importer of format. It panics on an empty format, a nil importer or a format
// registered twice.
func Register(format string, im Importer) {
	switch _, taken := importers[format]; {
	case format == "":
		panic("importers: an empty format registered")
	case im == nil:
		panic(fmt.Sprintf("importers: format %q registered with a nil importer", format))
	case taken:
		panic(fmt.Sprintf("importers: format %q registered twice", format))
	}
	importers[format] = im
}

// Get answers the importer of format.
func Get(format string) (Importer, bool) {
	im, ok := importers[format]
	return im, ok
}

// Formats answers every registered format, sorted.
func Formats() []string { return slices.Sorted(maps.Keys(importers)) }
