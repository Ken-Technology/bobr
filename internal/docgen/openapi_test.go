// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// registered returns the registered generator name.
func registered(t *testing.T, name string) Generator {
	t.Helper()
	for _, g := range generators {
		if g.Name == name {
			return g
		}
	}
	t.Fatalf("no generator %s", name)
	return Generator{}
}

// apiFixture returns a repo root with testdata/openapi/openapi.yaml, changed by edit when it is not nil, as
// api/openapi.yaml, and a docs/nav.yaml.
func apiFixture(t *testing.T, edit func(string) string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "openapi", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	if edit != nil {
		src = edit(src)
	}
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"api/openapi.yaml": src,
		"docs/nav.yaml":    "sections: [Reference]\npages:\n  - {path: reference/api/things.md, section: Reference, title: Things, owner: t}\n",
	})
	return root
}

// apiFixturePages runs the openapi generator alone on the fixture, and returns its pages by path.
func apiFixturePages(t *testing.T) map[string]string {
	t.Helper()
	files, err := generate([]Generator{registered(t, "openapi")}, Input{Root: apiFixture(t, nil)})
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{}
	for _, f := range files {
		pages[f.Path] = string(f.Content)
	}
	return pages
}

// headingSection returns the part of page from the line heading to the next heading of its level or higher.
func headingSection(t *testing.T, page, heading string) string {
	t.Helper()
	start := strings.Index(page, "\n"+heading+"\n")
	if start < 0 {
		t.Fatalf("no %q in\n%s", heading, page)
	}
	level := strings.Index(heading, " ") // the number of #
	rest := page[start+1+len(heading):]
	for l := 1; l <= level; l++ {
		if i := strings.Index(rest, "\n"+strings.Repeat("#", l)+" "); i >= 0 {
			rest = rest[:i+1]
		}
	}
	return heading + rest
}

func TestOpenAPIPagePerTag(t *testing.T) {
	pages := apiFixturePages(t)
	var got []string
	for p := range pages {
		if strings.HasPrefix(p, "reference/") {
			got = append(got, p)
		}
	}
	slices.Sort(got)
	want := []string{"reference/api/plain.md", "reference/api/things.md", "reference/api/unused.md"}
	if !slices.Equal(got, want) {
		t.Fatalf("pages %v, want %v", got, want)
	}
	things := pages["reference/api/things.md"]
	if !strings.HasPrefix(things, "---\ntest: none\n---\n# HTTP API: things\n\nThings and their parts. From api/openapi.yaml.\n") {
		t.Errorf("things page starts\n%s", things[:200])
	}
	if !strings.Contains(pages["reference/api/plain.md"], "\nThe plain routes. From api/openapi.yaml.\n") {
		t.Errorf("plain page has no default summary:\n%s", pages["reference/api/plain.md"])
	}
	unused := pages["reference/api/unused.md"]
	if !strings.Contains(unused, "No route uses this tag. From api/openapi.yaml.") || !strings.Contains(unused, "This tag has no routes.") ||
		strings.Contains(unused, "## ") {
		t.Errorf("unused page:\n%s", unused)
	}
	// An operation is on the page of its first tag only, routes in file order.
	if strings.Contains(pages["reference/api/plain.md"], "deleteThing") {
		t.Error("deleteThing, tagged things first, is on the plain page")
	}
	var headings []string
	for _, line := range strings.Split(things, "\n") {
		if strings.HasPrefix(line, "## ") {
			headings = append(headings, line)
		}
	}
	wantHeadings := []string{"## POST /things/{id}", "## DELETE /things/{id}", "## GET /things", "## Webhook thingChanged: POST", "## Schemas"}
	if !slices.Equal(headings, wantHeadings) {
		t.Errorf("things headings %q, want %q", headings, wantHeadings)
	}
	plain := pages["reference/api/plain.md"]
	for _, want := range []string{
		"Role: `none` - no key needed.\n\nNo authentication.",
		"Role: `bootstrap` - the bootstrap token, or the first-project rule the description gives.",
		"| `204` | Pong. | none |  |",
		"Request body (application/json): object, optional. Fields: `name`: string.",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("plain page has no %q:\n%s", want, plain)
		}
	}
}

func TestOpenAPIRouteSection(t *testing.T) {
	got := headingSection(t, apiFixturePages(t)["reference/api/things.md"], "## POST /things/{id}")
	for _, want := range []string{
		"\n`updateThing`\n\nUpdate one thing.\n\nWrites one thing. The `id` is its **name**.\n\nRole: `change` - a key with that role or higher.\n",
		"| `id` | path | `ThingID` | yes | The thing's id. |",
		"| `view` | query | one of `short`, `full` | yes | How much of the thing to answer. |",
		"Request body (application/json): `ThingInput`, required.",
		"| `200` | The thing. | `Thing` | `X-Fixture-Trace` |",
		"| `403` | The role is too low. Code `forbidden`. | `Error` |  |",
	} {
		if strings.Count(got, want) != 1 {
			t.Errorf("the section does not hold %q once:\n%s", want, got)
		}
	}
	if strings.Count(got, "| `view` |") != 1 || strings.Contains(got, "The path-level view.") {
		t.Errorf("the query parameter view does not replace the path item's:\n%s", got)
	}
	if strings.Contains(got, "No authentication.") {
		t.Errorf("a route with security says no authentication:\n%s", got)
	}
	list := headingSection(t, apiFixturePages(t)["reference/api/things.md"], "## GET /things")
	for _, want := range []string{"| `limit` | query | integer (int32) | no |  |", "| `200` | The things. Fields: `things`: list of `Thing`, `next`: string or null. | object |  |"} {
		if !strings.Contains(list, want) {
			t.Errorf("GET /things has no %q:\n%s", want, list)
		}
	}
}

func TestOpenAPIWebhook(t *testing.T) {
	things := apiFixturePages(t)["reference/api/things.md"]
	got := headingSection(t, things, "## Webhook thingChanged: POST")
	for _, want := range []string{
		"bobr sends this request to the receiver, which serves it.",
		"`thingWebhook`",
		"No authentication.",
		"| `X-Fixture-Delivery` | header | string | yes | The delivery id. |",
		"Request body (application/json): `Event`, required.",
		"| `2XX` | Received. | none |  |",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the webhook has no %q:\n%s", want, got)
		}
	}
	if strings.Index(things, "## Webhook") < strings.Index(things, "## GET /things\n") {
		t.Error("the webhook comes before the routes")
	}
}

func TestOpenAPISchemas(t *testing.T) {
	pages := apiFixturePages(t)
	got := headingSection(t, pages["reference/api/things.md"], "## Schemas")
	var names []string
	for _, line := range strings.Split(got, "\n") {
		if name, ok := strings.CutPrefix(line, "### "); ok {
			names = append(names, name)
		}
	}
	want := []string{"Base", "Error", "Event", "Label", "Part", "Shape", "Thing", "ThingID", "ThingInput"}
	if !slices.Equal(names, want) {
		t.Errorf("schemas %v, want %v", names, want)
	}
	for _, want := range []string{
		"### Thing\n\nOne thing.\n\n| Field | Type | Required | Description |",
		"| `id` | `ThingID` | yes |  |",
		"| `parts` | list of `Part` | yes |  |",
		"| `owner` | object or null | no | Who owns it. Fields: `name`: string. |",
		"| `size` | integer (int64) | no |  |",
		"| `color` | one of `red`, `green`, `\"\"` | no |  |",
		"No other fields.",
		"### Part\n\nA part of a thing.\n\nAll of `Base`, object.",
		"### ThingID\n\nA lowercase id.\n\nType: string.",
		"| `kind` | one of `created`, `deleted` | no |  |",
		"| `shape` | `Shape` | no |  |",
		"### Shape\n\nA shape, by name or by parts.\n\nOne of string, `Part`.\n",
		"### Label\n\nAny of string, integer.\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("schemas have no %q:\n%s", want, got)
		}
	}
	for path, page := range pages {
		if strings.Contains(page, "\n\n\n") {
			t.Errorf("%s has two blank lines in a row:\n%s", path, page)
		}
	}
	if strings.Count(got, "No other fields.") != 1 {
		t.Errorf("No other fields. is not on Thing alone:\n%s", got)
	}
	plain := headingSection(t, pages["reference/api/plain.md"], "## Schemas")
	if plain != "## Schemas\n\n### Error\n\n| Field | Type | Required | Description |\n| -- | -- | -- | -- |\n| `code` | string | no |  |\n" {
		t.Errorf("the plain page's schemas:\n%q", plain)
	}
}

func TestOpenAPINoSchemas(t *testing.T) {
	// Without its 400, no route of the plain page reaches a schema.
	root := apiFixture(t, func(src string) string {
		return strings.Replace(src, "        \"400\":\n          $ref: \"#/components/responses/Invalid\"\n", "", 1)
	})
	files, err := generate([]Generator{registered(t, "openapi")}, Input{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	plain := fileContent(t, files, "reference/api/plain.md")
	if strings.Contains(plain, "Invalid") || strings.Contains(plain, "## Schemas") {
		t.Errorf("a page whose routes reach no schema has a ## Schemas:\n%s", plain)
	}
}

func TestOpenAPIPathItemRef(t *testing.T) {
	ref := func(target string) func(string) string {
		return func(src string) string {
			src = strings.Replace(src, "\nwebhooks:\n", "\n  /parts:\n    $ref: \""+target+"\"\nwebhooks:\n", 1)
			return strings.Replace(src, "\ncomponents:\n", "\ncomponents:\n  pathItems:\n    Parts:\n      get:\n"+
				"        operationId: listParts\n        tags: [plain]\n        x-bobr-role: read\n"+
				"        responses:\n          \"204\":\n            description: None.\n", 1)
		}
	}
	files, err := generate([]Generator{registered(t, "openapi")}, Input{Root: apiFixture(t, ref("#/components/pathItems/Parts"))})
	if err != nil {
		t.Fatal(err)
	}
	got := headingSection(t, fileContent(t, files, "reference/api/plain.md"), "## GET /parts")
	if !strings.Contains(got, "\n`listParts`\n") {
		t.Errorf("the path item's $ref is not followed:\n%s", got)
	}
	_, err = generate([]Generator{registered(t, "openapi")}, Input{Root: apiFixture(t, ref("#/components/pathItems/Nope"))})
	if want := `/parts: unknown $ref "#/components/pathItems/Nope"`; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error %v, want one with %q", err, want)
	}
}

func TestOpenAPIErrors(t *testing.T) {
	for name, c := range map[string]struct{ old, new, want string }{
		"tag not in tags": {"      tags: [plain]\n      summary: Answer pong", "      tags: [nope]\n      summary: Answer pong", `GET /ping: tag "nope" is not in tags:`},
		"no tags":         {"      tags: [plain]\n      summary: Make", "      summary: Make", "POST /setup: the operation has no tags"},
		"missing schema": {`$ref: "#/components/schemas/ThingInput"`, `$ref: "#/components/schemas/Missing"`,
			`POST /things/{id}: unknown $ref "#/components/schemas/Missing"`},
		"missing header": {`$ref: "#/components/headers/Trace"`, `$ref: "#/components/headers/Nope"`, `unknown $ref "#/components/headers/Nope"`},
		"ref outside components": {`$ref: "#/components/schemas/Base"`, `$ref: "other.yaml#/Base"`,
			`schema Part: $ref "other.yaml#/Base" is not #/components/<section>/<name>`},
		"no responses": {"      responses:\n        \"204\":\n          description: Pong.\n", "", "GET /ping: the operation has no responses"},
	} {
		root := apiFixture(t, func(src string) string {
			if !strings.Contains(src, c.old) {
				t.Fatalf("%s: the fixture has no %q", name, c.old)
			}
			return strings.Replace(src, c.old, c.new, 1)
		})
		_, err := generate([]Generator{registered(t, "openapi")}, Input{Root: root})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one with %q", name, err, c.want)
		}
	}
	// A file with no tags or no paths makes no pages, and says why.
	for name, c := range map[string]struct{ src, want string }{
		"empty":           {"", "not a mapping"},
		"a list":          {"[]", "not a mapping"},
		"tags not a list": {"tags: 5\npaths: {/a: {}}\n", "tags: is not a list"},
		"no tags":         {"paths: {/a: {}}\n", "tags: is not a list"},
		"no paths":        {"tags: [{name: a}]\n", "paths: is not a mapping"},
		"empty paths":     {"tags: [{name: a}]\npaths: {}\n", "paths: is not a mapping"},
	} {
		files, err := apiPages([]byte(c.src))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %d files and error %v, want one with %q", name, len(files), err, c.want)
		}
	}
}

func TestOpenAPIRealFile(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot, "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := apiPages(data)
	if err != nil {
		t.Fatal(err)
	}
	again, err := apiPages(data)
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Tags     []struct{ Name string }         `yaml:"tags"`
		Paths    map[string]map[string]yaml.Node `yaml:"paths"`
		Webhooks map[string]map[string]struct {
			OperationID string `yaml:"operationId"`
		} `yaml:"webhooks"`
	}
	if err := yaml.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	if len(files) != len(spec.Tags) {
		t.Fatalf("%d pages for %d tags", len(files), len(spec.Tags))
	}
	for i, tag := range spec.Tags {
		if files[i].Path != "reference/api/"+tag.Name+".md" {
			t.Errorf("page %d is %s, want the page of tag %s", i, files[i].Path, tag.Name)
		}
		if !bytes.Equal(files[i].Content, again[i].Content) {
			t.Errorf("%s differs between two runs", files[i].Path)
		}
		inFence := ""
		for _, line := range strings.Split(string(files[i].Content), "\n") {
			trimmed := strings.TrimLeft(line, " \t")
			if f := fenceOf(trimmed); f != "" && (inFence == "" || strings.HasPrefix(trimmed, inFence)) {
				if inFence == "" {
					inFence = f
				} else {
					inFence = ""
				}
				continue
			}
			if inFence != "" && strings.HasPrefix(trimmed, "bobr") {
				t.Errorf("%s: a fenced block holds the command line %q", files[i].Path, line)
			}
		}
	}
	var ids []string
	for _, item := range spec.Paths {
		for method, op := range item {
			if slices.Contains(httpMethods, method) {
				var o struct {
					OperationID string `yaml:"operationId"`
				}
				if err := op.Decode(&o); err != nil {
					t.Fatal(err)
				}
				ids = append(ids, o.OperationID)
			}
		}
	}
	for _, item := range spec.Webhooks {
		for _, op := range item {
			ids = append(ids, op.OperationID)
		}
	}
	if len(ids) < 100 {
		t.Fatalf("only %d operationIds in api/openapi.yaml", len(ids))
	}
	for _, id := range ids {
		n := 0
		for _, f := range files {
			n += strings.Count(string(f.Content), "\n`"+id+"`\n")
		}
		if n != 1 {
			t.Errorf("operationId %s is on %d pages, want 1", id, n)
		}
	}
}

func TestOneWordPlaceholders(t *testing.T) {
	for in, want := range map[string]string{
		"(`bobr member set <email or @domain> --role admin`).": "(`bobr member set <email-or-@domain> --role admin`).",
		"`bobr get <kind> <name>` and `<not a command>`":       "`bobr get <kind> <name>` and `<not a command>`",
		"a <b c> outside code":                                 "a <b c> outside code",
	} {
		if got := oneWordPlaceholders(in); got != want {
			t.Errorf("oneWordPlaceholders(%q) = %q, want %q", in, got, want)
		}
	}
}
