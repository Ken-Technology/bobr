// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package langfuse

import (
	"reflect"
	"testing"
)

func TestDependencyRoundTrip(t *testing.T) {
	for _, d := range []Dependency{
		{Name: "support/tone", Label: "production"},
		{Name: "support/tone", Version: 3},
	} {
		tag := FormatDependency(d)
		got := ParseDependencies(tag)
		want := []DependencyMatch{{Start: 0, End: len(tag), Dependency: d}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", tag, got, want)
		}
	}
	if got := FormatDependency(Dependency{Name: "a", Label: "staging"}); got != "@@@langfusePrompt:name=a|label=staging@@@" {
		t.Errorf("label tag %q", got)
	}
	if got := FormatDependency(Dependency{Name: "a", Version: 2}); got != "@@@langfusePrompt:name=a|version=2@@@" {
		t.Errorf("version tag %q", got)
	}

	a := FormatDependency(Dependency{Name: "a", Label: "production"})
	b := FormatDependency(Dependency{Name: "b/c", Version: 7})
	text := "Start. " + a + " middle " + b + " end."
	got := ParseDependencies(text)
	want := []DependencyMatch{
		{Start: 7, End: 7 + len(a), Dependency: Dependency{Name: "a", Label: "production"}},
		{Start: 7 + len(a) + 8, End: 7 + len(a) + 8 + len(b), Dependency: Dependency{Name: "b/c", Version: 7}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("two tags: got %+v, want %+v", got, want)
	}
	for _, m := range got {
		if text[m.Start:m.End] != FormatDependency(m.Dependency) {
			t.Errorf("match %+v covers %q", m, text[m.Start:m.End])
		}
	}

	for _, bad := range []string{
		"@@@langfusePrompt:label=production@@@",             // no name
		"@@@langfusePrompt:name=a|label=x|version=2@@@",     // label and version
		"@@@langfusePrompt:name=a|version=x@@@",             // version not a number
		"@@@langfusePrompt:name=a|version=0@@@",             // version 0
		"@@@langfusePrompt:name=a@@@",                       // neither label nor version
		"@@@langfusePrompt:name=a|label=x",                  // not closed
		"@@@langfusePrompt:name=a\n|label=x@@@",             // a line break inside
		"@@langfusePrompt:name=a|label=x@@@",                // two @ at the start
		"plain text with no tag, and @@@ alone in it @@@ x", // no tag
	} {
		if got := ParseDependencies(bad); len(got) != 0 {
			t.Errorf("%q: got %+v, want none", bad, got)
		}
	}
}
