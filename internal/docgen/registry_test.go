// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// registryFixture is the root of the fixture module, testdata/registry, and its package core.
const registryFixture = "testdata/registry"

// headings returns the lines of page that start with prefix, without it.
func headings(page, prefix string) []string {
	var out []string
	for _, line := range strings.Split(page, "\n") {
		if h, ok := strings.CutPrefix(line, prefix); ok {
			out = append(out, h)
		}
	}
	return out
}

func TestRegistryFixture(t *testing.T) {
	data, err := registryPage(registryFixture, "core")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	if got := headings(page, "## "); !slices.Equal(got, []string{"a", "b", "Types", "Change-only kinds"}) {
		t.Errorf("## headings %q", got)
	}
	if got := headings(page, "### "); !slices.Equal(got, []string{"Item", "other.Extra"}) {
		t.Errorf("### headings %q, want Item then other.Extra, each once", got)
	}
	if !strings.HasPrefix(page, "---\ntest: none\n---\n# Registry objects reference\n\nEvery field of every registry object's spec, from the types in `internal/core`.\n") {
		t.Errorf("the page starts\n%s", page[:200])
	}
	if !strings.Contains(page, "[the CLI page](../cli.md)") {
		t.Error("no link to ../cli.md")
	}
	a := section(t, page, "## a")
	for _, want := range []string{
		"Spec type `ASpec`.\n\nThe first kind.\n\nASpec is the spec of an a object.\n\n| Field | Type | Description |\n| -- | -- | -- |\n" +
			"| `owner` | string | who owns it |\n" +
			"| `name` | string | Name is the a's name. never empty |\n" +
			"| `Plain` | boolean |  |\n" +
			"| `items` | list of `Item` | the items, in order |\n" +
			"| `counts` | map of string to integer |  |\n" +
			"| `color` | string | One of `\"\"`, `red`, `blue`. |\n" +
			"| `when` | time (RFC 3339) |  |\n" +
			"| `raw` | JSON |  |\n" +
			"| `wait` | `time.Duration` |  |\n" +
			"| `extra` | `other.Extra` |  |\n" +
			"| `note` | string | the a's own note |\n" +
			"| `swaps` | map of string to string | What each color turns into. Keys: one of `\"\"`, `red`, `blue`. Values: one of `\"\"`, `red`, `blue`. |\n" +
			"| `tree` | map of string to `Tree` |  |\n",
	} {
		if !strings.Contains(a, want) {
			t.Errorf("## a has no\n%s\nin\n%s", want, a)
		}
	}
	if strings.Contains(a, "Secret") || strings.Contains(a, "| `-`") || strings.Contains(a, "hidden") {
		t.Errorf("## a lists a field json leaves out:\n%s", a)
	}
	if strings.Count(a, "| `note` |") != 1 {
		t.Errorf("## a lists note other than once, though its own note hides Base's:\n%s", a)
	}
	b := section(t, page, "## b")
	for _, want := range []string{"Spec type `BSpec`.\n\nBSpec is the spec of a b object.", "| `level` | integer |  |", "| `ratio` | number |  |", "| `item` | `Item` |  |"} {
		if !strings.Contains(b, want) {
			t.Errorf("## b has no %q:\n%s", want, b)
		}
	}
	types := section(t, page, "## Types")
	for _, want := range []string{
		"### Item\n\nItem is one item.\n\n| Field | Type | Description |\n| -- | -- | -- |\n| `id` | string |  |\n| `sub` | list of `Item` | items inside it |\n",
		"### other.Extra\n\nExtra lives in another package of the module.\n\n| Field | Type | Description |\n| -- | -- | -- |\n| `note` | string |  |\n",
	} {
		if !strings.Contains(types, want) {
			t.Errorf("## Types has no\n%s\nin\n%s", want, types)
		}
	}
	if !strings.HasSuffix(page, "\n## Change-only kinds\n\nChanges also use the kinds `key` and `secret`, which are not registry objects.\n") {
		t.Errorf("the page ends\n%s", page[len(page)-200:])
	}
}

// registryCopy copies the fixture module to a new root, with the files of edits replacing its own.
func registryCopy(t *testing.T, edits map[string]string) string {
	t.Helper()
	files := map[string]string{}
	for p, content := range readTree(t, registryFixture) {
		files[p] = content
	}
	for p, content := range edits {
		files[p] = content
	}
	root := t.TempDir()
	writeTree(t, root, files)
	return root
}

func TestRegistryErrors(t *testing.T) {
	kinds, err := os.ReadFile(filepath.Join(registryFixture, "core", "kinds.go"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(kinds)
	edit := func(old, new string) string {
		if !strings.Contains(src, old) {
			t.Fatalf("kinds.go has no %q", old)
		}
		return strings.Replace(src, old, new, 1)
	}
	for name, c := range map[string]struct{ kinds, want string }{
		"no case":       {edit("\tcase KindB:\n\t\tv = &BSpec{}\n", ""), "kind b: DecodeSpec has no case KindB"},
		"unknown form":  {edit("v = &BSpec{}", "v = makeB()"), "kind b: DecodeSpec's case is not"},
		"other module":  {edit("v = &BSpec{}", "v = new(json.Number)"), "kind b: json.Number is in package encoding/json, outside the module example.com/fixture"},
		"not a Kind":    {edit("\tKindB,\n}", "\tKindB,\n\tKindC,\n}"), "AllKinds holds KindC, not a Kind constant"},
		"no AllKinds":   {edit("var AllKinds", "var SomeKinds"), "no var AllKinds"},
		"no DecodeSpec": {edit("func DecodeSpec(", "func decode("), "no func DecodeSpec"},
	} {
		_, err := registryPage(registryCopy(t, map[string]string{"core/kinds.go": c.kinds}), "core")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one with %q", name, err, c.want)
		}
	}
}

func TestRegistryOtherPackageSpec(t *testing.T) {
	kinds, err := os.ReadFile(filepath.Join(registryFixture, "core", "kinds.go"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(kinds)
	for old, new := range map[string]string{
		`import "encoding/json"`: "import (\n\t\"encoding/json\"\n\n\t\"example.com/fixture/other\"\n)",
		"v = &BSpec{}":           "v = &other.Extra{}",
	} {
		if !strings.Contains(src, old) {
			t.Fatalf("kinds.go has no %q", old)
		}
		src = strings.Replace(src, old, new, 1)
	}
	data, err := registryPage(registryCopy(t, map[string]string{"core/kinds.go": src}), "core")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	b := section(t, page, "## b")
	want := "Spec type `other.Extra`.\n\nExtra lives in another package of the module.\n\n| Field | Type | Description |\n| -- | -- | -- |\n| `note` | string |  |\n"
	if !strings.Contains(b, want) {
		t.Errorf("## b has no\n%s\nin\n%s", want, b)
	}
	if got := headings(page, "### "); !slices.Equal(got, []string{"Item"}) {
		t.Errorf("### headings %q, want Item alone: a spec type is not under ## Types", got)
	}
}

func TestRegistryRealCore(t *testing.T) {
	data, err := registryPage(repoRoot, filepath.Join("internal", "core"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	var want []string
	for _, k := range core.AllKinds {
		want = append(want, string(k))
	}
	got := headings(page, "## ")
	if i := slices.Index(got, "Types"); i >= 0 {
		got = got[:i]
	}
	if !slices.Equal(got, want) {
		t.Errorf("kind sections %q, want core.AllKinds %q", got, want)
	}
	op := section(t, page, "## operation")
	for _, f := range []string{"group", "type", "sensitive", "settings", "variants"} {
		if !strings.Contains(op, "\n| `"+f+"` | ") {
			t.Errorf("## operation has no field %s:\n%s", f, op)
		}
	}
	thinking := "One of `\"\"`"
	for _, l := range []core.ThinkingLevel{core.ThinkingNone, core.ThinkingMinimal, core.ThinkingLow, core.ThinkingMedium, core.ThinkingHigh, core.ThinkingMax} {
		thinking += ", `" + string(l) + "`"
	}
	if !strings.Contains(page, "| `thinking` | string | "+thinking+". |") {
		t.Errorf("no thinking field with %s", thinking)
	}
	// RouteVendor.On is a map[ErrorKind]Action: its row names the values of both.
	on := "| `on` | map of string to string | "
	at := strings.Index(page, on)
	if at < 0 {
		t.Fatalf("no row %q", on)
	}
	row := page[at : at+strings.Index(page[at:], "\n")]
	for _, want := range []string{"Keys: one of `" + string(core.ErrRateLimit) + "`", "Values: one of `" + string(core.ActionRetry) + "`"} {
		if !strings.Contains(row, want) {
			t.Errorf("the on row has no %q:\n%s", want, row)
		}
	}
	last := page[strings.LastIndex(page, "\n## "):]
	for _, k := range core.ChangeOnlyKinds {
		if !strings.Contains(last, "`"+string(k)+"`") {
			t.Errorf("the closing sentence does not name %s:\n%s", k, last)
		}
	}
	if !strings.Contains(last, "Changes also use the kinds `key`, `secret`") {
		t.Errorf("the closing sentence does not start with key and secret:\n%s", last)
	}
	again, err := registryPage(repoRoot, filepath.Join("internal", "core"))
	if err != nil || string(again) != page {
		t.Errorf("a second run differs (error %v)", err)
	}
}

func TestGenerateHasBothNewPages(t *testing.T) {
	files, err := Generate(Input{Root: repoRoot, Schema: schemaFromCatalog()})
	if err != nil {
		t.Fatal(err)
	}
	got := paths(files)
	n, err := readNav(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	llms := fileContent(t, files, "llms.txt")
	for _, p := range []string{"reference/registry.md", "reference/api/admin.md"} {
		if !slices.Contains(got, p) {
			t.Errorf("Generate made no %s", p)
		}
		inNav := slices.ContainsFunc(n.Pages, func(np navPage) bool { return np.Path == p })
		if inNav != strings.Contains(llms, "]("+p+")") {
			t.Errorf("%s: in nav.yaml %v, but in llms.txt %v", p, inNav, !inNav)
		}
	}
}
