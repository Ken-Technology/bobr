// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package importers_test

import (
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/importers"
)

func TestReadLabelsCSV(t *testing.T) {
	labels, err := importers.ReadLabels("csv", []byte(readFile(t, "../../../examples/evals/labels-old.csv")))
	if err != nil {
		t.Fatal(err)
	}
	if len(labels) != 12 {
		t.Fatalf("%d labels, want 12", len(labels))
	}
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	for i, l := range labels {
		choice, output := "yes", "GOOD reply"
		if i == 11 {
			choice, output = "no", "BAD reply"
		}
		if l.Dataset != "support-gold" || l.Rubric != "helpful" || l.Labeler != "reviewer-a" ||
			!l.At.Equal(at) || !maps.Equal(l.Choices, map[string]string{"helpful": choice}) || l.Input != nil ||
			l.Output == nil || l.Output.Content[0].Type != core.PartText || l.Output.Content[0].Text != output {
			t.Fatalf("label %d: %+v", i+1, l)
		}
	}
	if labels[0].Subject != "c01" || labels[11].Subject != "c12" {
		t.Fatalf("subjects %s .. %s, want c01 .. c12", labels[0].Subject, labels[11].Subject)
	}

	// codes split on ";", an empty criterion cell gives no choice, input is a user message, and a label
	// with no at is stamped with the import time.
	before := time.Now()
	labels, err = importers.ReadLabels("csv", []byte("\xef\xbb\xbfsubject,rubric,labeler,codes,helpful,tone,input\n"+
		"0193f1a0-0000-8000-8000-000000000001,helpful,ann,a; b,yes,,the question\n"))
	if err != nil {
		t.Fatal(err)
	}
	l := labels[0]
	if strings.Join(l.Codes, ",") != "a,b" || !maps.Equal(l.Choices, map[string]string{"helpful": "yes"}) || l.Output != nil ||
		l.Input == nil || l.Input.Messages[0].Role != core.RoleUser || l.Input.Messages[0].Content[0].Text != "the question" ||
		l.At.Before(before) || l.Dataset != "" {
		t.Fatalf("label %+v", l)
	}
}

func TestReadLabelsNDJSON(t *testing.T) {
	file := `{"subject": "old-1", "rubric": "helpful", "labeler": "ann", "at": "2026-10-01T11:00:00+02:00", "choices": {"helpful": "no"}, "codes": ["invented_fact"], "input": "q", "output": "a"}

{"subject": "c01", "dataset": "support-gold", "rubric": "helpful", "labeler": "bo", "choices": {"helpful": "yes"}}
`
	labels, err := importers.ReadLabels("ndjson", []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if len(labels) != 2 {
		t.Fatalf("%d labels, want 2", len(labels))
	}
	first, second := labels[0], labels[1]
	if first.Subject != "old-1" || first.Labeler != "ann" || !first.At.Equal(time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)) ||
		first.Choices["helpful"] != "no" || first.Codes[0] != "invented_fact" || first.Input.Messages[0].Content[0].Text != "q" ||
		first.Output.Content[0].Text != "a" {
		t.Fatalf("first label %+v", first)
	}
	if second.Dataset != "support-gold" || second.Input != nil || second.Output != nil || second.At.IsZero() {
		t.Fatalf("second label %+v", second)
	}
}

func TestReadLabelsErrors(t *testing.T) {
	for _, c := range []struct {
		name, format, file, want string
	}{
		{"no subject column", "csv", "rubric,labeler,helpful\nhelpful,ann,yes\n", "subject column"},
		{"a column twice", "csv", "subject,rubric,labeler,helpful,helpful\nc01,helpful,ann,yes,no\n", "column helpful appears twice"},
		{"a bad time", "csv", "subject,rubric,labeler,at,helpful\nc01,helpful,ann,2026-10-01T09:00:00Z,yes\nc02,helpful,ann,SECRET,yes\n", "label 2: at"},
		{"a short row", "csv", "subject,rubric,labeler,helpful\nc01,helpful,ann,yes\nc02,helpful\n", "label 2"},
		{"an unknown NDJSON field", "ndjson", `{"subject": "c01", "rubric": "helpful", "labeler": "ann"}` + "\n" + `{"subject": "c02", "SECRET": 1}`, "label 2: an unknown field"},
		{"a broken NDJSON line", "ndjson", `{"subject": "SECRET`, "label 1"},
		{"a bad NDJSON time", "ndjson", `{"subject": "c01", "at": "SECRET"}`, "label 1: at"},
		{"a choice of the wrong type", "ndjson", `{"subject": "c01", "choices": {"secretkey": 5}}`, "label 1: field choices has the wrong type"},
		{"an unknown format", "xlsx", "", "csv or ndjson"},
	} {
		_, err := importers.ReadLabels(c.format, []byte(c.file))
		if err == nil {
			t.Fatalf("%s: read with no error", c.name)
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: %v, want it to hold %q", c.name, err, c.want)
		}
		if strings.Contains(strings.ToLower(err.Error()), "secret") {
			t.Fatalf("%s: the error %q holds a value from the file", c.name, err)
		}
	}
}
