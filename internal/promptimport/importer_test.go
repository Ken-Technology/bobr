// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptimport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakelangfuse"
	"github.com/Ken-Technology/bobr/internal/langfuse"
)

// memPut is one Put a memTarget got.
type memPut struct {
	Kind     core.Kind
	Name     string
	Spec     json.RawMessage
	Expected *int64
	Reason   string
	Origin   *Origin
}

type memObject struct {
	version int64
	spec    json.RawMessage
}

// memTarget is bobr's admin API in memory: versions numbered as bobr numbers them, no_change for equal
// content, and every Put recorded with its reason. It accepts includes and runs no guard.
type memTarget struct {
	objects  map[string]*memObject    // kind/name -> the live object
	last     map[string]int64         // kind/name -> the newest version ever written
	changes  map[string][]core.Change // prompt name -> its change rows, oldest first
	puts     []memPut
	refuseAt int   // the Put number (1-based) to refuse; 0 for none
	nextID   int64 // the last change id given
	// refuseOrigins answers ErrOriginRefused to any origin, as bobr does for a key below admin.
	refuseOrigins bool
	// dropOrigins writes a version with no origin and answers the write's change without one, as a bobr older than
	// origins does: it ignores the origin headers.
	dropOrigins bool
}

var errRefused = errors.New("bobr refused the write")

func newTarget() *memTarget {
	return &memTarget{objects: map[string]*memObject{}, last: map[string]int64{}, changes: map[string][]core.Change{}}
}

func (m *memTarget) Changes(_ context.Context, name string) ([]core.Change, error) {
	cs := m.changes[name]
	out := make([]core.Change, 0, len(cs))
	for i := len(cs) - 1; i >= 0; i-- {
		out = append(out, cs[i])
	}
	return out, nil
}

func (m *memTarget) Get(_ context.Context, kind core.Kind, name string) (int64, json.RawMessage, bool, error) {
	o := m.objects[string(kind)+"/"+name]
	if o == nil {
		return 0, nil, false, nil
	}
	return o.version, o.spec, true, nil
}

func (m *memTarget) Put(_ context.Context, kind core.Kind, name string, spec any, expected *int64, reason string, origin *Origin) (int64, bool, bool, error) {
	raw, err := json.Marshal(spec)
	if err != nil {
		return 0, false, false, err
	}
	m.puts = append(m.puts, memPut{kind, name, raw, expected, reason, origin})
	if len(m.puts) == m.refuseAt {
		return 0, false, false, errRefused
	}
	if origin != nil && m.refuseOrigins {
		return 0, false, false, ErrOriginRefused
	}
	if m.dropOrigins {
		origin = nil
	}
	v, changed, err := m.write(kind, name, raw, expected, reason, origin)
	return v, changed, changed && origin != nil, err
}

func (m *memTarget) SetOrigin(_ context.Context, id int64, o Origin) error {
	if m.refuseOrigins {
		return ErrOriginRefused
	}
	for name, cs := range m.changes {
		for i := range cs {
			if cs[i].ID != id {
				continue
			}
			if cs[i].OriginAt != nil {
				return ErrOriginSet
			}
			at := o.At
			m.changes[name][i].OriginAt, m.changes[name][i].OriginBy = &at, o.By
			return nil
		}
	}
	return fmt.Errorf("change %d does not exist", id)
}

func (m *memTarget) write(kind core.Kind, name string, raw json.RawMessage, expected *int64, reason string, origin *Origin) (int64, bool, error) {
	key := string(kind) + "/" + name
	o := m.objects[key]
	if o != nil && bytes.Equal(o.spec, raw) {
		return o.version, false, nil
	}
	if expected != nil && (o == nil && *expected != 0 || o != nil && *expected != o.version) {
		return 0, false, fmt.Errorf("conflict: expected version %d", *expected)
	}
	m.last[key]++
	m.objects[key] = &memObject{version: m.last[key], spec: raw}
	if kind == core.KindPrompt {
		m.nextID++
		c := core.Change{ID: m.nextID, Kind: kind, Name: name, Version: m.last[key], After: raw, Reason: reason}
		if origin != nil {
			at := origin.At
			c.OriginAt, c.OriginBy = &at, origin.By
		}
		m.changes[name] = append(m.changes[name], c)
	}
	return m.last[key], true, nil
}

// remove deletes an object as another writer would: the delete takes a version number, and a prompt's
// delete is a change row with no after.
func (m *memTarget) remove(kind core.Kind, name, reason string) {
	key := string(kind) + "/" + name
	m.last[key]++
	delete(m.objects, key)
	if kind == core.KindPrompt {
		m.nextID++
		m.changes[name] = append(m.changes[name], core.Change{ID: m.nextID, Kind: kind, Name: name, Version: m.last[key], Reason: reason})
	}
}

// seed writes an object as another writer would, with no Put recorded.
func (m *memTarget) seed(t *testing.T, kind core.Kind, name, spec, reason string) {
	t.Helper()
	if _, _, err := m.write(kind, name, json.RawMessage(spec), nil, reason, nil); err != nil {
		t.Fatal(err)
	}
}

func (m *memTarget) labels(t *testing.T, name string) map[string]int64 {
	t.Helper()
	o := m.objects[string(core.KindPromptLabels)+"/"+name]
	if o == nil {
		return nil
	}
	var s core.PromptLabelsSpec
	if err := json.Unmarshal(o.spec, &s); err != nil {
		t.Fatal(err)
	}
	return s.Labels
}

func (m *memTarget) prompt(t *testing.T, name string) core.PromptSpec {
	t.Helper()
	o := m.objects[string(core.KindPrompt)+"/"+name]
	if o == nil {
		t.Fatalf("no prompt %s", name)
	}
	var s core.PromptSpec
	if err := json.Unmarshal(o.spec, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func clientFor(s *fakelangfuse.Server) *Client {
	return &Client{BaseURL: s.URL, PublicKey: s.PublicKey, SecretKey: s.SecretKey}
}

// fixtureVersion is a fixture version of a text prompt.
func fixtureVersion(text string, labels ...string) langfuse.Prompt {
	raw, _ := json.Marshal(text)
	return langfuse.Prompt{Type: "text", Prompt: raw, Labels: labels}
}

// putList is each put as "kind name", in order.
func putList(puts []memPut) []string {
	var out []string
	for _, p := range puts {
		out = append(out, string(p.Kind)+" "+p.Name)
	}
	return out
}

func TestImportWritesInOrder(t *testing.T) {
	dst := newTarget()
	sum, err := Import(context.Background(), clientFor(fakelangfuse.Start(t)), dst, Options{Reason: "import"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"prompt onboarding/footer", "prompt_labels onboarding/footer",
		"prompt onboarding/chat", "prompt_labels onboarding/chat",
		"prompt onboarding/welcome", "prompt onboarding/welcome", "prompt onboarding/welcome", "prompt_labels onboarding/welcome",
	}
	if got := putList(dst.puts); !reflect.DeepEqual(got, want) {
		t.Errorf("puts\n%v\nwant\n%v", got, want)
	}
	chat := dst.prompt(t, "onboarding/chat")
	if len(chat.Messages) != 3 || !strings.HasSuffix(chat.Messages[0].Content, "{{> onboarding/footer@v1}}") || chat.Messages[1].Placeholder != "history" {
		t.Errorf("chat %+v", chat)
	}
	if got := dst.labels(t, "onboarding/welcome"); !reflect.DeepEqual(got, map[string]int64{"production": 2, "staging": 3}) {
		t.Errorf("welcome labels %v", got)
	}
	if got := dst.prompt(t, "onboarding/welcome"); string(got.Config) != `{"temperature":0.2,"max_tokens":300}` || got.Text != "Hi {{name}}, welcome to {{product}}." {
		t.Errorf("welcome v3 %+v", got)
	}
	if r := dst.puts[4].Reason; r != "langfuse import Onboarding/Welcome v1: first draft (import)" {
		t.Errorf("welcome v1 reason %q", r)
	}
	if r := dst.puts[5].Reason; r != "langfuse import Onboarding/Welcome v2 (import)" {
		t.Errorf("welcome v2 reason %q", r)
	}
	if e := dst.puts[7].Expected; e == nil || *e != 0 || dst.puts[7].Reason != "langfuse import Onboarding/Welcome labels (import)" {
		t.Errorf("welcome labels put %+v", dst.puts[7])
	}
	if sum.PromptsRead != 3 || sum.VersionsImported != 5 || sum.LabelsMoved != 4 ||
		!reflect.DeepEqual(sum.Renames, []Rename{{From: "Onboarding/Welcome", To: "onboarding/welcome"}}) || len(sum.Warnings) != 0 {
		t.Errorf("summary %+v", sum)
	}
}

func TestImportPinnedVersion(t *testing.T) {
	f := fakelangfuse.DefaultFixture()
	f.Prompts[1].Versions = append(f.Prompts[1].Versions, fixtureVersion("A newer footer."))
	dst := newTarget()
	dst.seed(t, core.KindPrompt, "onboarding/footer", `{"type":"text","text":"Written by hand."}`, "by hand")
	dst.seed(t, core.KindPrompt, "onboarding/footer", `{"type":"text","text":"Written by hand again."}`, "by hand")
	if _, err := Import(context.Background(), clientFor(fakelangfuse.Start(t, fakelangfuse.WithFixture(f))), dst, Options{}); err != nil {
		t.Fatal(err)
	}
	chat := dst.prompt(t, "onboarding/chat")
	if !strings.HasSuffix(chat.Messages[0].Content, "{{> onboarding/footer@v3}}") {
		t.Errorf("chat system message %q, want the include of footer v3", chat.Messages[0].Content)
	}
	if got := dst.labels(t, "onboarding/footer"); got["production"] != 3 {
		t.Errorf("footer labels %v, want production on v3", got)
	}
}

func TestImportRerun(t *testing.T) {
	src := clientFor(fakelangfuse.Start(t))
	dst := newTarget()
	if _, err := Import(context.Background(), src, dst, Options{Reason: "import"}); err != nil {
		t.Fatal(err)
	}
	n := len(dst.puts)
	sum, err := Import(context.Background(), src, dst, Options{Reason: "another reason"})
	if err != nil {
		t.Fatal(err)
	}
	if len(dst.puts) != n || sum.VersionsImported != 0 || sum.LabelsMoved != 0 || sum.PromptsRead != 3 {
		t.Errorf("rerun: %d more puts, summary %+v", len(dst.puts)-n, sum)
	}
	var welcome PromptSummary
	for _, p := range sum.Prompts {
		if p.Name == "onboarding/welcome" {
			welcome = p
		}
	}
	if want := []VersionSummary{{1, 1, false}, {2, 2, false}, {3, 3, false}}; !reflect.DeepEqual(welcome.Versions, want) {
		t.Errorf("rerun maps welcome as %+v", welcome.Versions)
	}
}

func TestImportEqualVersion(t *testing.T) {
	f := fakelangfuse.Fixture{Prompts: []fakelangfuse.FixturePrompt{{Name: "same", Versions: []langfuse.Prompt{
		fixtureVersion("Same text."), fixtureVersion("Same text.", "production"), fixtureVersion("New text.", "staging"),
	}}}}
	src := clientFor(fakelangfuse.Start(t, fakelangfuse.WithFixture(f)))
	dst := newTarget()
	sum, err := Import(context.Background(), src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := putList(dst.puts); !reflect.DeepEqual(got, []string{"prompt same", "prompt same", "prompt_labels same"}) {
		t.Errorf("puts %v", got)
	}
	if got := dst.labels(t, "same"); !reflect.DeepEqual(got, map[string]int64{"production": 1, "staging": 2}) {
		t.Errorf("labels %v", got)
	}
	if sum.VersionsImported != 2 || !reflect.DeepEqual(sum.Prompts[0].Versions, []VersionSummary{{1, 1, true}, {2, 1, false}, {3, 2, true}}) {
		t.Errorf("summary %+v", sum)
	}
	n := len(dst.puts)
	if _, err := Import(context.Background(), src, dst, Options{}); err != nil || len(dst.puts) != n {
		t.Errorf("rerun: %v, %d more puts", err, len(dst.puts)-n)
	}
}

// TestImportRerunAfterNoChange: bobr already held Langfuse v1's content, so the first run's write of v1 was a
// no_change and left no marker. The rerun must not write v1 again on top of v2.
func TestImportRerunAfterNoChange(t *testing.T) {
	f := fakelangfuse.Fixture{Prompts: []fakelangfuse.FixturePrompt{{Name: "seeded/one", Versions: []langfuse.Prompt{
		fixtureVersion("Text A.", "production"), fixtureVersion("Text B.", "staging"),
	}}}}
	src := clientFor(fakelangfuse.Start(t, fakelangfuse.WithFixture(f)))
	dst := newTarget()
	dst.seed(t, core.KindPrompt, "seeded/one", `{"type":"text","text":"Text A."}`, "by hand")
	want := []VersionSummary{{1, 1, false}, {2, 2, true}}

	// The dry run plans what the write does: v1 is bobr's live content, so it makes no version.
	plan, err := Import(context.Background(), src, dst, Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if plan.VersionsImported != 1 || !reflect.DeepEqual(plan.Prompts[0].Versions, want) {
		t.Errorf("dry run %+v", plan.Prompts)
	}

	sum, err := Import(context.Background(), src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if sum.VersionsImported != 1 || !reflect.DeepEqual(sum.Prompts[0].Versions, want) {
		t.Errorf("import %+v", sum.Prompts)
	}
	if got := dst.labels(t, "seeded/one"); !reflect.DeepEqual(got, map[string]int64{"production": 1, "staging": 2}) {
		t.Errorf("labels %v", got)
	}

	n := len(dst.puts)
	for _, dry := range []bool{true, false} {
		sum, err = Import(context.Background(), src, dst, Options{DryRun: dry})
		if err != nil {
			t.Fatal(err)
		}
		if len(dst.puts) != n || sum.VersionsImported != 0 || sum.LabelsMoved != 0 ||
			!reflect.DeepEqual(sum.Prompts[0].Versions, []VersionSummary{{1, 1, false}, {2, 2, false}}) {
			t.Errorf("rerun (dry run %v): %d more puts, %+v", dry, len(dst.puts)-n, sum.Prompts)
		}
	}
	if got := dst.prompt(t, "seeded/one"); got.Text != "Text B." {
		t.Errorf("live text %q, want Langfuse's newest", got.Text)
	}
}

// TestImportAfterDelete: a prompt deleted in bobr after an import is imported again, numbered after the delete.
func TestImportAfterDelete(t *testing.T) {
	f := fakelangfuse.Fixture{Prompts: []fakelangfuse.FixturePrompt{{Name: "footer", Versions: []langfuse.Prompt{
		fixtureVersion("Bye.", "production"),
	}}}}
	src := clientFor(fakelangfuse.Start(t, fakelangfuse.WithFixture(f)))
	dst := newTarget()
	if _, err := Import(context.Background(), src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	dst.remove(core.KindPromptLabels, "footer", "by hand")
	dst.remove(core.KindPrompt, "footer", "by hand")

	sum, err := Import(context.Background(), src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if sum.VersionsImported != 1 || sum.LabelsMoved != 1 || !reflect.DeepEqual(sum.Prompts[0].Versions, []VersionSummary{{1, 3, true}}) {
		t.Errorf("summary %+v", sum)
	}
	if got := dst.prompt(t, "footer"); got.Text != "Bye." {
		t.Errorf("footer %+v", got)
	}
	if got := dst.labels(t, "footer"); !reflect.DeepEqual(got, map[string]int64{"production": 3}) {
		t.Errorf("labels %v", got)
	}
	n := len(dst.puts)
	if sum, err = Import(context.Background(), src, dst, Options{}); err != nil || len(dst.puts) != n || sum.VersionsImported != 0 {
		t.Errorf("rerun: %v, %d more puts", err, len(dst.puts)-n)
	}
}

// TestImportIncludeByLabel: a tag by label becomes an include of the label as Labels converts it; latest stays
// latest; a label bobr does not accept stops the import before any write.
func TestImportIncludeByLabel(t *testing.T) {
	parent := func(label string) fakelangfuse.FixturePrompt {
		return fakelangfuse.FixturePrompt{Name: "parent", Versions: []langfuse.Prompt{fixtureVersion(
			"Hi. @@@langfusePrompt:name=Shared/Footer|label=" + label + "@@@ @@@langfusePrompt:name=Shared/Footer|label=latest@@@")}}
	}
	footer := fakelangfuse.FixturePrompt{Name: "Shared/Footer", Versions: []langfuse.Prompt{fixtureVersion("Bye.", "Production")}}

	dst := newTarget()
	f := fakelangfuse.Fixture{Prompts: []fakelangfuse.FixturePrompt{parent("Production"), footer}}
	if _, err := Import(context.Background(), clientFor(fakelangfuse.Start(t, fakelangfuse.WithFixture(f))), dst, Options{}); err != nil {
		t.Fatal(err)
	}
	if got := putList(dst.puts); !reflect.DeepEqual(got, []string{"prompt shared/footer", "prompt_labels shared/footer", "prompt parent"}) {
		t.Errorf("puts %v", got)
	}
	if got := dst.prompt(t, "parent").Text; got != "Hi. {{> shared/footer@production}} {{> shared/footer@latest}}" {
		t.Errorf("parent text %q", got)
	}

	dst = newTarget()
	f = fakelangfuse.Fixture{Prompts: []fakelangfuse.FixturePrompt{parent("v2"), footer}}
	_, err := Import(context.Background(), clientFor(fakelangfuse.Start(t, fakelangfuse.WithFixture(f))), dst, Options{})
	if want := `Langfuse prompt parent v1 includes Shared/Footer with label "v2", which bobr does not accept`; err == nil || err.Error() != want || len(dst.puts) != 0 {
		t.Errorf("label v2: %v, %d puts\nwant %s", err, len(dst.puts), want)
	}
}

func TestMarkers(t *testing.T) {
	spec := json.RawMessage(`{"type":"text","text":"x"}`)
	changes := []core.Change{ // newest first
		{Version: 6, After: spec, Reason: "langfuse import x v10: ten"},
		{Version: 5, After: spec, Reason: "langfuse import x v1x"},
		{Version: 4, After: spec, Reason: "langfuse import x v01"},
		{Version: 3, After: spec, Reason: "langfuse import xy v1"},
		{Version: 2, After: spec, Reason: "langfuse import x v2 (import)"},
		{Version: 1, After: spec, Reason: "langfuse import x v1"},
	}
	if got := markers("x", changes); !reflect.DeepEqual(got, map[int64]int64{10: 6, 2: 2, 1: 1}) {
		t.Errorf("markers %v", got)
	}
	// Only the changes since the newest delete count.
	changes = append([]core.Change{{Version: 8, After: spec, Reason: "langfuse import x v3"}, {Version: 7, Reason: "deleted"}}, changes...)
	if got := markers("x", changes); !reflect.DeepEqual(got, map[int64]int64{3: 8}) {
		t.Errorf("markers after a delete %v", got)
	}
}

func TestImportLabelsMerge(t *testing.T) {
	dst := newTarget()
	dst.seed(t, core.KindPrompt, "onboarding/welcome", `{"type":"text","text":"Written by hand."}`, "by hand")
	dst.seed(t, core.KindPromptLabels, "onboarding/welcome", `{"labels":{"canary":1,"production":1}}`, "by hand")
	src := clientFor(fakelangfuse.Start(t))
	sum, err := Import(context.Background(), src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := dst.labels(t, "onboarding/welcome"); !reflect.DeepEqual(got, map[string]int64{"canary": 1, "production": 3, "staging": 4}) {
		t.Errorf("labels %v", got)
	}
	last := dst.puts[len(dst.puts)-1]
	if last.Kind != core.KindPromptLabels || last.Expected == nil || *last.Expected != 1 {
		t.Errorf("labels put %+v, want expected_version 1", last)
	}
	for _, p := range sum.Prompts {
		if p.Name == "onboarding/welcome" && !reflect.DeepEqual(p.Labels, []LabelMove{{"production", 3}, {"staging", 4}}) {
			t.Errorf("moves %+v", p.Labels)
		}
	}

	// Labels that already say what Langfuse says: no labels put.
	dst = newTarget()
	dst.seed(t, core.KindPromptLabels, "onboarding/welcome", `{"labels":{"production":2,"staging":3}}`, "by hand")
	if sum, err = Import(context.Background(), src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	for _, p := range dst.puts {
		if p.Kind == core.KindPromptLabels && p.Name == "onboarding/welcome" {
			t.Errorf("labels put %+v, want none", p)
		}
	}
	if sum.LabelsMoved != 2 { // footer and chat
		t.Errorf("labels moved %d, want 2", sum.LabelsMoved)
	}
}

func TestImportStopsAtFirstFailure(t *testing.T) {
	dst := newTarget()
	dst.refuseAt = 3
	sum, err := Import(context.Background(), clientFor(fakelangfuse.Start(t)), dst, Options{})
	if !errors.Is(err, errRefused) {
		t.Fatalf("error %v, want the target's refusal", err)
	}
	if len(dst.puts) != 3 || sum.VersionsImported != 1 || sum.LabelsMoved != 1 {
		t.Errorf("%d puts, summary %+v; want 3 puts, 1 version and 1 label", len(dst.puts), sum)
	}
}

func TestImportReadsEverythingFirst(t *testing.T) {
	dst := newTarget()
	_, err := Import(context.Background(), clientFor(fakelangfuse.Start(t, fakelangfuse.FailWith(500))), dst, Options{})
	var se *SourceError
	if !errors.As(err, &se) || len(dst.puts) != 0 {
		t.Errorf("FailWith(500): %v, %d puts", err, len(dst.puts))
	}

	h := fakelangfuse.Handler(fakelangfuse.DefaultFixture(), "pk-test", "sk-test")
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() == "/api/public/v2/prompts/onboarding%2Fchat" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"message":"Prompt not found","error":"LangfuseNotFoundError"}`))
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer hs.Close()
	_, err = Import(context.Background(), &Client{BaseURL: hs.URL, PublicKey: "pk-test", SecretKey: "sk-test"}, dst, Options{})
	want := "Langfuse at " + hs.URL + " answered 404 for prompt onboarding/chat version 1: Prompt not found"
	if !errors.As(err, &se) || err.Error() != want || len(dst.puts) != 0 {
		t.Errorf("chat 404: %v, %d puts\nwant %s", err, len(dst.puts), want)
	}

	// A version that does not convert stops the import before the first write, wherever it sits.
	f := fakelangfuse.DefaultFixture()
	f.Prompts = append(f.Prompts, fakelangfuse.FixturePrompt{Name: "zz/last", Versions: []langfuse.Prompt{
		fixtureVersion("fine"), fixtureVersion("broken @@@langfusePrompt:label=x@@@"),
	}})
	_, err = Import(context.Background(), clientFor(fakelangfuse.Start(t, fakelangfuse.WithFixture(f))), dst, Options{})
	if err == nil || !strings.Contains(err.Error(), "Langfuse prompt zz/last v2 has a dependency tag that is not well formed") || len(dst.puts) != 0 {
		t.Errorf("bad tag: %v, %d puts", err, len(dst.puts))
	}
	f.Prompts[len(f.Prompts)-1].Versions[1] = fixtureVersion("pinned @@@langfusePrompt:name=onboarding/footer|version=4@@@")
	_, err = Import(context.Background(), clientFor(fakelangfuse.Start(t, fakelangfuse.WithFixture(f))), dst, Options{})
	if err == nil || err.Error() != "Langfuse prompt zz/last v2 includes onboarding/footer version 4, which was not imported" || len(dst.puts) != 0 {
		t.Errorf("pin to a missing version: %v, %d puts", err, len(dst.puts))
	}
}

func TestImportDryRun(t *testing.T) {
	dst := newTarget()
	dst.seed(t, core.KindPrompt, "onboarding/footer", `{"type":"text","text":"Written by hand."}`, "by hand")
	sum, err := Import(context.Background(), clientFor(fakelangfuse.Start(t)), dst, Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(dst.puts) != 0 || !sum.DryRun || sum.VersionsImported != 5 || sum.LabelsMoved != 4 {
		t.Errorf("%d puts, summary %+v", len(dst.puts), sum)
	}
	want := []PromptSummary{
		{Langfuse: "onboarding/footer", Name: "onboarding/footer", Versions: []VersionSummary{{1, 2, true}}, Labels: []LabelMove{{"production", 2}}},
		{Langfuse: "onboarding/chat", Name: "onboarding/chat", Versions: []VersionSummary{{1, 1, true}}, Labels: []LabelMove{{"production", 1}}},
		{Langfuse: "Onboarding/Welcome", Name: "onboarding/welcome", Versions: []VersionSummary{{1, 1, true}, {2, 2, true}, {3, 3, true}},
			Labels: []LabelMove{{"production", 2}, {"staging", 3}}},
	}
	if !reflect.DeepEqual(sum.Prompts, want) {
		t.Errorf("plan\n%+v\nwant\n%+v", sum.Prompts, want)
	}
}

func TestClient(t *testing.T) {
	// More prompts than one page holds.
	f := fakelangfuse.Fixture{}
	for i := range 150 {
		f.Prompts = append(f.Prompts, fakelangfuse.FixturePrompt{Name: "p/" + strconv.Itoa(i), Versions: []langfuse.Prompt{fixtureVersion("x")}})
	}
	s := fakelangfuse.Start(t, fakelangfuse.WithFixture(f))
	all, err := clientFor(s).ReadAll(context.Background())
	if err != nil || len(all) != 150 {
		t.Fatalf("150 prompts: read %d, %v", len(all), err)
	}
	lists := 0
	for _, r := range s.Requests() {
		if r.RawPath == "/api/public/v2/prompts" {
			lists++
			if r.Query.Get("limit") != "100" {
				t.Errorf("list request %+v, want limit 100", r)
			}
		} else if r.Query.Get("resolve") != "false" || r.Query.Get("version") != "1" {
			t.Errorf("version request %+v, want version=1 and resolve=false", r)
		}
		if r.BasicUser != "pk-test" {
			t.Errorf("request %+v without the public key", r)
		}
	}
	if lists != 2 {
		t.Errorf("%d list requests, want 2", lists)
	}

	secret := "sk-only-for-langfuse-31337"
	c := &Client{BaseURL: s.URL, PublicKey: "pk-wrong", SecretKey: secret}
	_, err = c.ReadAll(context.Background())
	if want := "Langfuse at " + s.URL + " answered 401 for the prompt list, page 1: Invalid credentials"; err == nil || err.Error() != want {
		t.Errorf("wrong key: %v\nwant %s", err, want)
	}

	// An answer that echoes the secret key never carries it into the error.
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pass, _ := r.BasicAuth()
		w.WriteHeader(502)
		_, _ = w.Write([]byte("bad gateway for " + pass))
	}))
	defer echo.Close()
	_, err = (&Client{BaseURL: echo.URL + "/", PublicKey: "pk", SecretKey: secret}).ReadAll(context.Background())
	if err == nil || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "answered 502") || !strings.Contains(err.Error(), "Langfuse at "+echo.URL+" ") {
		t.Errorf("echo: %v", err)
	}

	// A redirect is an error answer: the Basic auth header goes nowhere else.
	var followed atomic.Bool
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/public/v2/prompts" {
			followed.Store(true)
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer redirect.Close()
	_, err = (&Client{BaseURL: redirect.URL, PublicKey: "pk", SecretKey: secret}).ReadAll(context.Background())
	if err == nil || !strings.Contains(err.Error(), "answered 302 for the prompt list, page 1") || followed.Load() {
		t.Errorf("redirect: %v, followed %v", err, followed.Load())
	}

	down := fakelangfuse.Start(t)
	down.Close()
	_, err = clientFor(down).ReadAll(context.Background())
	var se *SourceError
	if !errors.As(err, &se) || !strings.HasPrefix(err.Error(), "cannot reach Langfuse at "+down.URL+": ") {
		t.Errorf("down: %v", err)
	}
}

// originFixture is one prompt, greeting, with two versions Langfuse dated: v1 by alice, v2 by nobody named.
func originFixture() (fakelangfuse.Fixture, time.Time, time.Time) {
	t1 := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2025, 4, 2, 11, 30, 0, 0, time.UTC)
	v1, v2 := fixtureVersion("Hello."), fixtureVersion("Hello there.", "production")
	v1.CreatedAt, v1.CreatedBy = &t1, "alice"
	v2.CreatedAt = &t2
	return fakelangfuse.Fixture{Prompts: []fakelangfuse.FixturePrompt{{Name: "greeting", Versions: []langfuse.Prompt{v1, v2}}}}, t1, t2
}

func TestImportKeepsOrigins(t *testing.T) {
	f, t1, t2 := originFixture()
	dst := newTarget()
	sum, err := Import(context.Background(), clientFor(fakelangfuse.Start(t, fakelangfuse.WithFixture(f))), dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(dst.puts) < 2 || dst.puts[0].Origin == nil || !dst.puts[0].Origin.At.Equal(t1) || dst.puts[0].Origin.By != "langfuse:alice" ||
		dst.puts[1].Origin == nil || !dst.puts[1].Origin.At.Equal(t2) || dst.puts[1].Origin.By != "langfuse" {
		t.Fatalf("puts %+v, want v1 dated %s by langfuse:alice and v2 dated %s by langfuse", dst.puts, t1, t2)
	}
	for _, p := range dst.puts[2:] {
		if p.Origin != nil {
			t.Errorf("label put %+v carries an origin", p)
		}
	}
	if sum.VersionsImported != 2 || sum.OriginsStamped != 2 || len(sum.Warnings) != 0 {
		t.Errorf("summary %+v", sum)
	}
}

func TestImportStampsEarlierVersions(t *testing.T) {
	f, t1, t2 := originFixture()
	src := clientFor(fakelangfuse.Start(t, fakelangfuse.WithFixture(f)))
	ctx := context.Background()
	dst := newTarget()
	dst.refuseOrigins = true
	sum, err := Import(ctx, src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	refused := func(w string) bool { return strings.Contains(w, "origins not kept") }
	if sum.VersionsImported != 2 || sum.OriginsStamped != 0 || !slices.ContainsFunc(sum.Warnings, refused) ||
		len(slices.DeleteFunc(slices.Clone(sum.Warnings), func(w string) bool { return !refused(w) })) != 1 {
		t.Fatalf("refused run %+v", sum)
	}
	for _, c := range dst.changes["greeting"] {
		if c.OriginAt != nil {
			t.Fatalf("change %+v has an origin bobr refused", c)
		}
	}

	dst.refuseOrigins, dst.puts = false, nil
	if sum, err = Import(ctx, src, dst, Options{DryRun: true}); err != nil || sum.OriginsStamped != 2 || dst.changes["greeting"][0].OriginAt != nil {
		t.Fatalf("dry run %+v %v, want 2 counted and none stamped", sum, err)
	}
	if sum, err = Import(ctx, src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	cs := dst.changes["greeting"]
	if sum.VersionsImported != 0 || sum.OriginsStamped != 2 || len(dst.puts) != 0 ||
		cs[0].OriginAt == nil || !cs[0].OriginAt.Equal(t1) || cs[0].OriginBy != "langfuse:alice" ||
		cs[1].OriginAt == nil || !cs[1].OriginAt.Equal(t2) || cs[1].OriginBy != "langfuse" {
		t.Fatalf("stamping run %+v, changes %+v, puts %+v", sum, cs, dst.puts)
	}
	if sum, err = Import(ctx, src, dst, Options{}); err != nil || sum.OriginsStamped != 0 {
		t.Fatalf("third run %+v %v, want nothing stamped", sum, err)
	}
}

// TestImportOlderBobrDropsOrigins: a bobr older than origins writes each version with no origin and answers 200.
// The run counts no stamp, warns once and sends no more origins; once bobr takes them, a rerun stamps both versions.
func TestImportOlderBobrDropsOrigins(t *testing.T) {
	f, t1, t2 := originFixture()
	src := clientFor(fakelangfuse.Start(t, fakelangfuse.WithFixture(f)))
	ctx := context.Background()
	dst := newTarget()
	dst.dropOrigins = true
	sum, err := Import(ctx, src, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	older := func(w string) bool { return strings.Contains(w, "older than origins") }
	if sum.VersionsImported != 2 || sum.OriginsStamped != 0 || len(sum.Warnings) != 1 || !older(sum.Warnings[0]) {
		t.Fatalf("older bobr run %+v", sum)
	}
	if len(dst.puts) < 2 || dst.puts[0].Origin == nil || dst.puts[1].Origin != nil {
		t.Fatalf("puts %+v, want an origin on the first only", dst.puts)
	}

	dst.dropOrigins = false
	if sum, err = Import(ctx, src, dst, Options{}); err != nil {
		t.Fatal(err)
	}
	cs := dst.changes["greeting"]
	if sum.OriginsStamped != 2 || cs[0].OriginAt == nil || !cs[0].OriginAt.Equal(t1) || cs[1].OriginAt == nil || !cs[1].OriginAt.Equal(t2) {
		t.Fatalf("rerun %+v, changes %+v", sum, cs)
	}
}

// TestImportStampsOnlyTheSameContent: a rerun stamps a marked change only when it holds the content of the version
// it reads. A prompt recreated in Langfuse, or read from another project, has a v1 of other text: its origin would
// be wrong on the old change, and an origin cannot be changed once set.
func TestImportStampsOnlyTheSameContent(t *testing.T) {
	ctx := context.Background()
	old := fixtureVersion("Old text.")
	first := fakelangfuse.Fixture{Prompts: []fakelangfuse.FixturePrompt{{Name: "greeting", Versions: []langfuse.Prompt{old}}}}
	dst := newTarget()
	if _, err := Import(ctx, clientFor(fakelangfuse.Start(t, fakelangfuse.WithFixture(first))), dst, Options{}); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	recreated := fixtureVersion("New text.")
	recreated.CreatedAt, recreated.CreatedBy = &at, "bob"
	second := fakelangfuse.Fixture{Prompts: []fakelangfuse.FixturePrompt{{Name: "greeting", Versions: []langfuse.Prompt{recreated}}}}
	src := clientFor(fakelangfuse.Start(t, fakelangfuse.WithFixture(second)))
	for _, dry := range []bool{true, false} {
		sum, err := Import(ctx, src, dst, Options{DryRun: dry})
		if err != nil {
			t.Fatal(err)
		}
		if sum.OriginsStamped != 0 {
			t.Errorf("dry run %v: %d origins stamped, want 0", dry, sum.OriginsStamped)
		}
	}
	if c := dst.changes["greeting"][0]; c.OriginAt != nil || c.OriginBy != "" {
		t.Errorf("v1 %s got the origin %s %q of a version with other text", c.After, c.OriginAt, c.OriginBy)
	}
}

func TestVersionOrigin(t *testing.T) {
	ok := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	old := time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC)
	future := time.Now().Add(time.Hour)
	for _, c := range []struct {
		at   *time.Time
		by   string
		want string // "" for no origin
	}{
		{nil, "alice", ""},
		{&old, "alice", ""},
		{&future, "alice", ""},
		{&ok, "", "langfuse"},
		{&ok, "API", "langfuse:API"},
		{&ok, "a\tb\x00c", "langfuse:abc"},
	} {
		o := versionOrigin(&langfuse.Prompt{CreatedAt: c.at, CreatedBy: c.by})
		switch {
		case c.want == "" && o != nil:
			t.Errorf("%v %q: origin %+v, want none", c.at, c.by, o)
		case c.want != "" && (o == nil || o.By != c.want || !o.At.Equal(ok)):
			t.Errorf("%v %q: origin %+v, want %s at %s", c.at, c.by, o, c.want, ok)
		}
	}
	if o := versionOrigin(&langfuse.Prompt{CreatedAt: &ok, CreatedBy: strings.Repeat("é", 200)}); o == nil || len(o.By) > 256 || !utf8.ValidString(o.By) {
		t.Errorf("long author: %+v, want at most 256 bytes of valid UTF-8", o)
	}
}
