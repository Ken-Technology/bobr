// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

func init() {
	register(Generator{Name: "openapi", Run: func(in Input) ([]File, error) {
		data, err := os.ReadFile(filepath.Join(in.Root, "api", "openapi.yaml"))
		if err != nil {
			return nil, err
		}
		return apiPages(data)
	}})
}

// httpMethods are the keys of a path item that are operations.
var httpMethods = []string{"get", "put", "post", "delete", "patch", "head", "options", "trace"}

// roleMeaning says who may call a route of each x-bobr-role.
var roleMeaning = map[string]string{
	"none":      "no key needed",
	"bootstrap": "the bootstrap token, or the first-project rule the description gives",
	"call":      "a key with that role or higher",
	"read":      "a key with that role or higher",
	"change":    "a key with that role or higher",
	"admin":     "a key with that role or higher",
}

// apiGen makes the HTTP API pages from api/openapi.yaml read into yaml nodes, so the file's order is kept. It keeps
// the first error it meets, so the code that writes a page needs no error at every step.
type apiGen struct {
	comps *yaml.Node // components
	err   error
}

// apiPage is the page of one tag while it is made.
type apiPage struct {
	tag      string
	sections []string
	schemas  map[string]bool // the component schemas its sections reach
}

// apiPages returns one page per tag of the OpenAPI file data, in the order of its tags.
func apiPages(data []byte) ([]File, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("api/openapi.yaml: %w", err)
	}
	var top *yaml.Node
	if len(doc.Content) == 1 {
		top = yamlUnalias(doc.Content[0])
	}
	switch {
	case top == nil || top.Kind != yaml.MappingNode:
		return nil, fmt.Errorf("api/openapi.yaml: not a mapping of OpenAPI's top-level keys")
	case len(yamlItems(yamlGet(top, "tags"))) == 0:
		return nil, fmt.Errorf("api/openapi.yaml: tags: is not a list with at least one tag")
	case len(yamlPairs(yamlGet(top, "paths"))) == 0:
		return nil, fmt.Errorf("api/openapi.yaml: paths: is not a mapping with at least one path")
	}
	g := &apiGen{comps: yamlGet(top, "components")}
	var pages []*apiPage
	byTag := map[string]*apiPage{}
	summaries := map[string]string{}
	for _, t := range yamlItems(yamlGet(top, "tags")) {
		name := yamlStr(t, "name")
		if name == "" || byTag[name] != nil {
			return nil, fmt.Errorf("api/openapi.yaml line %d: a tag needs a name of its own", t.Line)
		}
		summary := sentence(yamlStr(t, "description"))
		if summary == "" {
			summary = "The " + name + " routes."
		}
		summaries[name] = summary + " From api/openapi.yaml."
		p := &apiPage{tag: name, schemas: map[string]bool{}}
		byTag[name] = p
		pages = append(pages, p)
	}

	// pageOf returns the page of an operation's first tag.
	pageOf := func(op *yaml.Node, where string) *apiPage {
		tags := yamlItems(yamlGet(op, "tags"))
		if len(tags) == 0 {
			g.fail(op, where, "the operation has no tags")
			return nil
		}
		for _, t := range tags {
			if byTag[t.Value] == nil {
				g.fail(t, where, "tag %q is not in tags:", t.Value)
				return nil
			}
		}
		return byTag[tags[0].Value]
	}
	for _, kv := range yamlPairs(yamlGet(top, "paths")) {
		route := kv[0].Value
		item, _ := g.deref(kv[1], route) // a path item may be a $ref to components/pathItems
		for _, m := range yamlPairs(item) {
			if !slices.Contains(httpMethods, m[0].Value) {
				continue
			}
			method := strings.ToUpper(m[0].Value)
			where := method + " " + route
			if p := pageOf(m[1], where); p != nil {
				p.sections = append(p.sections, g.operation(p, "## "+where, where, item, m[1], ""))
			}
		}
	}
	for _, kv := range yamlPairs(yamlGet(top, "webhooks")) {
		name := kv[0].Value
		item, _ := g.deref(kv[1], "webhook "+name)
		for _, m := range yamlPairs(item) {
			if !slices.Contains(httpMethods, m[0].Value) {
				continue
			}
			method := strings.ToUpper(m[0].Value)
			where := "webhook " + name + " " + method
			lead := "bobr sends this request to the receiver, which serves it."
			if p := pageOf(m[1], where); p != nil {
				p.sections = append(p.sections, g.operation(p, "## Webhook "+name+": "+method, where, item, m[1], lead))
			}
		}
	}

	var files []File
	for _, p := range pages {
		body := "This tag has no routes."
		if len(p.sections) > 0 {
			body = strings.Join(p.sections, "\n")
			if len(p.schemas) > 0 {
				body += "\n" + g.schemaSection(p)
			}
		}
		files = append(files, File{
			Path:    "reference/api/" + p.tag + ".md",
			Content: Page("HTTP API: "+p.tag, summaries[p.tag], oneWordPlaceholders(body)),
		})
	}
	if g.err != nil {
		return nil, g.err
	}
	return files, nil
}

// commandSpan matches a code span that holds a bobr command line, and spacedPlaceholder a <...> placeholder with
// spaces in it.
var (
	commandSpan       = regexp.MustCompile("`bobr [^`]*`")
	spacedPlaceholder = regexp.MustCompile(`<[^<>]*\s[^<>]*>`)
)

// oneWordPlaceholders joins with "-" the words of each placeholder of a bobr command in a code span of md: a
// placeholder is one argument, as the docs lint reads it ("<email or @domain>" becomes "<email-or-@domain>").
func oneWordPlaceholders(md string) string {
	return commandSpan.ReplaceAllStringFunc(md, func(span string) string {
		return spacedPlaceholder.ReplaceAllStringFunc(span, func(p string) string { return strings.Join(strings.Fields(p), "-") })
	})
}

// fail keeps the first error: where it is in the file, and what is wrong.
func (g *apiGen) fail(n *yaml.Node, where, format string, args ...any) {
	if g.err == nil {
		g.err = fmt.Errorf("api/openapi.yaml line %d, %s: %s", n.Line, where, fmt.Sprintf(format, args...))
	}
}

// deref returns n, or what its $ref names, followed to the end, and the name of the last component it named ("" when
// n has no $ref). It returns nil after an error.
func (g *apiGen) deref(n *yaml.Node, where string) (*yaml.Node, string) {
	name := ""
	for hops := 0; n != nil; hops++ {
		ref := yamlGet(n, "$ref")
		if ref == nil {
			return n, name
		}
		section, target, ok := strings.Cut(strings.TrimPrefix(ref.Value, "#/components/"), "/")
		switch {
		case !strings.HasPrefix(ref.Value, "#/components/") || !ok || strings.Contains(target, "/"):
			g.fail(ref, where, "$ref %q is not #/components/<section>/<name>", ref.Value)
			return nil, ""
		case hops > 32:
			g.fail(ref, where, "$ref %q is a loop", ref.Value)
			return nil, ""
		}
		next := yamlGet(yamlGet(g.comps, section), target)
		if next == nil {
			g.fail(ref, where, "unknown $ref %q", ref.Value)
			return nil, ""
		}
		n, name = next, target
	}
	return nil, ""
}

// operation writes one route or webhook: heading, then the operation's id, summary, description, role,
// parameters, request body and responses. lead is a sentence that follows the heading, or "".
func (g *apiGen) operation(p *apiPage, heading, where string, item, op *yaml.Node, lead string) string {
	var b strings.Builder
	b.WriteString(heading + "\n\n")
	if lead != "" {
		b.WriteString(lead + "\n\n")
	}
	if id := yamlStr(op, "operationId"); id != "" {
		b.WriteString(code(id) + "\n\n")
	}
	if s := sentence(yamlStr(op, "summary")); s != "" {
		b.WriteString(s + "\n\n")
	}
	if d := strings.TrimSpace(yamlStr(op, "description")); d != "" {
		b.WriteString(d + "\n\n")
	}
	if role := yamlStr(op, "x-bobr-role"); role != "" {
		line := "Role: " + code(role)
		if m := roleMeaning[role]; m != "" {
			line += " - " + m
		}
		b.WriteString(line + ".\n\n")
	}
	if sec := yamlGet(op, "security"); sec != nil && sec.Kind == yaml.SequenceNode && len(sec.Content) == 0 {
		b.WriteString("No authentication.\n\n")
	}

	// Parameters: the path item's, then the operation's; one of the operation replaces a path item's of the
	// same name and in.
	type param struct {
		name, in string
		n        *yaml.Node
	}
	var params []param
	for i, list := range []*yaml.Node{yamlGet(item, "parameters"), yamlGet(op, "parameters")} {
		for _, raw := range yamlItems(list) {
			n, _ := g.deref(raw, where)
			if n == nil {
				continue
			}
			pr := param{yamlStr(n, "name"), yamlStr(n, "in"), n}
			at := slices.IndexFunc(params, func(q param) bool { return q.name == pr.name && q.in == pr.in })
			if i == 1 && at >= 0 {
				params[at] = pr
			} else {
				params = append(params, pr)
			}
		}
	}
	if len(params) > 0 {
		var rows [][]string
		for _, pr := range params {
			s := yamlGet(pr.n, "schema")
			p.reach(g, s, where)
			req := "no"
			if yamlStr(pr.n, "required") == "true" {
				req = "yes"
			}
			rows = append(rows, []string{code(pr.name), pr.in, g.cellType(s, where), req, g.describe(pr.n, s, where)})
		}
		b.WriteString("Parameters:\n\n" + table([]string{"Name", "In", "Type", "Required", "Description"}, rows) + "\n")
	}

	if rb := yamlGet(op, "requestBody"); rb != nil {
		if body, _ := g.deref(rb, where); body != nil {
			req := "optional"
			if yamlStr(body, "required") == "true" {
				req = "required"
			}
			for _, c := range yamlPairs(yamlGet(body, "content")) {
				s := yamlGet(c[1], "schema")
				p.reach(g, s, where)
				line := "Request body (" + c[0].Value + "): " + g.cellType(s, where) + ", " + req + "."
				if fields := g.describe(nil, s, where); fields != "" {
					line += " " + fields
				}
				b.WriteString(line + "\n\n")
			}
			if d := strings.TrimSpace(yamlStr(body, "description")); d != "" {
				b.WriteString(d + "\n\n")
			}
		}
	}

	responses := yamlGet(op, "responses")
	if responses == nil {
		g.fail(op, where, "the operation has no responses")
		return b.String()
	}
	var rows [][]string
	for _, kv := range yamlPairs(responses) {
		status := kv[0].Value
		resp, _ := g.deref(kv[1], where+" "+status)
		if resp == nil {
			continue
		}
		bodyType, desc := "none", Cell(yamlStr(resp, "description"))
		if content := yamlPairs(yamlGet(resp, "content")); len(content) > 0 {
			s := yamlGet(content[0][1], "schema")
			bodyType = g.cellType(s, where+" "+status)
			if fields := g.describe(nil, s, where+" "+status); fields != "" {
				desc = strings.TrimSpace(sentence(desc) + " " + fields)
			}
			for _, c := range content {
				p.reach(g, yamlGet(c[1], "schema"), where+" "+status)
			}
		}
		var headers []string
		for _, h := range yamlPairs(yamlGet(resp, "headers")) {
			if hn, _ := g.deref(h[1], where+" "+status); hn != nil {
				p.reach(g, yamlGet(hn, "schema"), where+" "+status)
			}
			headers = append(headers, code(h[0].Value))
		}
		rows = append(rows, []string{code(status), desc, bodyType, strings.Join(headers, ", ")})
	}
	b.WriteString("Responses:\n\n" + table([]string{"Status", "Description", "Body", "Headers"}, rows))
	return b.String()
}

// reach adds to the page every component schema s names, directly or through other schemas.
func (p *apiPage) reach(g *apiGen, s *yaml.Node, where string) {
	if s == nil {
		return
	}
	if yamlGet(s, "$ref") != nil {
		target, name := g.deref(s, where)
		if target == nil || p.schemas[name] {
			return
		}
		p.schemas[name] = true
		p.reach(g, target, "schema "+name)
		return
	}
	for _, key := range []string{"items", "additionalProperties"} {
		if n := yamlGet(s, key); n != nil && n.Kind == yaml.MappingNode {
			p.reach(g, n, where)
		}
	}
	for _, kv := range yamlPairs(yamlGet(s, "properties")) {
		p.reach(g, kv[1], where)
	}
	for _, key := range []string{"allOf", "oneOf", "anyOf"} {
		for _, n := range yamlItems(yamlGet(s, key)) {
			p.reach(g, n, where)
		}
	}
}

// schemaSection is the page's ## Schemas: one ### per schema its sections reach, by name.
func (g *apiGen) schemaSection(p *apiPage) string {
	names := make([]string, 0, len(p.schemas))
	for name := range p.schemas {
		names = append(names, name)
	}
	slices.Sort(names)
	var b strings.Builder
	b.WriteString("## Schemas\n")
	for _, name := range names {
		s := yamlGet(yamlGet(g.comps, "schemas"), name)
		where := "schema " + name
		var blocks []string // each a paragraph or a table, with no line break at its end
		if d := strings.TrimSpace(yamlStr(s, "description")); d != "" {
			blocks = append(blocks, d)
		}
		wrote := false
		if props := yamlPairs(yamlGet(s, "properties")); len(props) > 0 {
			required := map[string]bool{}
			for _, r := range yamlItems(yamlGet(s, "required")) {
				required[r.Value] = true
			}
			var rows [][]string
			for _, kv := range props {
				req := "no"
				if required[kv[0].Value] {
					req = "yes"
				}
				rows = append(rows, []string{code(kv[0].Value), g.cellType(kv[1], where), req, g.describe(kv[1], kv[1], where)})
			}
			blocks = append(blocks, strings.TrimSuffix(table([]string{"Field", "Type", "Required", "Description"}, rows), "\n"))
			if ap := yamlGet(s, "additionalProperties"); ap != nil && ap.Value == "false" {
				blocks = append(blocks, "No other fields.")
			}
			wrote = true
		}
		if e := yamlGet(s, "enum"); e != nil {
			blocks = append(blocks, "One of "+enumValues(e)+".")
			wrote = true
		}
		for _, c := range []struct{ key, word string }{{"allOf", "All of"}, {"oneOf", "One of"}, {"anyOf", "Any of"}} {
			if parts := yamlItems(yamlGet(s, c.key)); len(parts) > 0 {
				var types []string
				for _, part := range parts {
					types = append(types, g.cellType(part, where))
				}
				blocks = append(blocks, c.word+" "+strings.Join(types, ", ")+".")
				wrote = true
			}
		}
		if !wrote {
			blocks = append(blocks, "Type: "+g.cellType(s, where)+".")
		}
		b.WriteString("\n### " + name + "\n\n" + strings.Join(blocks, "\n\n") + "\n")
	}
	return b.String()
}

// cellType writes schema s for a table cell: a $ref as its name, a type as its word, a list of types joined with
// "or", an array as "list of" its items, a format in parentheses, an enum as its values, an inline object as object.
func (g *apiGen) cellType(s *yaml.Node, where string) string {
	if s == nil {
		return "any"
	}
	if yamlGet(s, "$ref") != nil {
		_, name := g.deref(s, where)
		return code(name)
	}
	if c := yamlGet(s, "const"); c != nil {
		return "always " + code(scalar(c))
	}
	if e := yamlGet(s, "enum"); e != nil {
		return "one of " + enumValues(e)
	}
	for _, c := range []struct{ key, word string }{{"allOf", "all of"}, {"oneOf", "one of"}, {"anyOf", "any of"}} {
		if parts := yamlItems(yamlGet(s, c.key)); len(parts) > 0 {
			var types []string
			for _, part := range parts {
				types = append(types, g.cellType(part, where))
			}
			return c.word + " " + strings.Join(types, ", ")
		}
	}
	var words []string
	if t := yamlGet(s, "type"); t != nil && t.Kind == yaml.SequenceNode {
		for _, n := range t.Content {
			words = append(words, n.Value)
		}
	} else if t != nil {
		words = []string{t.Value}
	}
	if len(words) == 0 {
		if yamlGet(s, "properties") == nil {
			return "any"
		}
		words = []string{"object"}
	}
	for i, w := range words {
		switch ap := yamlGet(s, "additionalProperties"); {
		case w == "array":
			words[i] = "list of " + g.cellType(yamlGet(s, "items"), where)
		case w == "object" && yamlGet(s, "properties") == nil && ap != nil && ap.Kind == yaml.MappingNode:
			words[i] = "map of string to " + g.cellType(ap, where)
		}
	}
	out := strings.Join(words, " or ")
	if f := yamlStr(s, "format"); f != "" {
		out += " (" + f + ")"
	}
	return out
}

// describe is the Description cell of a parameter or a field: n's description, then the fields of its schema s when s
// is an inline object of three fields or fewer.
func (g *apiGen) describe(n, s *yaml.Node, where string) string {
	d := strings.TrimSpace(yamlStr(n, "description"))
	if s != nil && yamlGet(s, "$ref") == nil {
		if props := yamlPairs(yamlGet(s, "properties")); len(props) > 0 && len(props) <= 3 {
			var fields []string
			for _, kv := range props {
				fields = append(fields, code(kv[0].Value)+": "+g.cellType(kv[1], where))
			}
			if d != "" {
				d = sentence(d) + " "
			}
			d += "Fields: " + strings.Join(fields, ", ") + "."
		}
	}
	return Cell(d)
}

// enumValues writes an enum's values in inline code, comma separated.
func enumValues(e *yaml.Node) string {
	var vals []string
	for _, v := range yamlItems(e) {
		vals = append(vals, code(scalar(v)))
	}
	return strings.Join(vals, ", ")
}

// scalar is a YAML value as JSON writes it: "" for the empty string, null for null.
func scalar(n *yaml.Node) string {
	switch {
	case n.Tag == "!!null":
		return "null"
	case n.Kind == yaml.ScalarNode && n.Value == "":
		return `""`
	}
	return n.Value
}

// sentence is s on one line, with its first letter upper case and a period when it does not end a sentence, or "".
func sentence(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(s)
	s = string(unicode.ToUpper(r)) + s[size:]
	if !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, "!") && !strings.HasSuffix(s, "?") {
		s += "."
	}
	return s
}

// yamlGet returns the value of key in the mapping m, or nil.
func yamlGet(m *yaml.Node, key string) *yaml.Node {
	for _, kv := range yamlPairs(m) {
		if kv[0].Value == key {
			return kv[1]
		}
	}
	return nil
}

// yamlStr is the scalar value of key in m, or "".
func yamlStr(m *yaml.Node, key string) string {
	if n := yamlGet(m, key); n != nil && n.Kind == yaml.ScalarNode {
		return n.Value
	}
	return ""
}

// yamlPairs returns the key and value nodes of the mapping m, in file order.
func yamlPairs(m *yaml.Node) [][2]*yaml.Node {
	m = yamlUnalias(m)
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	out := make([][2]*yaml.Node, 0, len(m.Content)/2)
	for i := 0; i+1 < len(m.Content); i += 2 {
		out = append(out, [2]*yaml.Node{m.Content[i], yamlUnalias(m.Content[i+1])})
	}
	return out
}

// yamlItems returns the entries of the sequence n.
func yamlItems(n *yaml.Node) []*yaml.Node {
	n = yamlUnalias(n)
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	out := make([]*yaml.Node, len(n.Content))
	for i, c := range n.Content {
		out[i] = yamlUnalias(c)
	}
	return out
}

// yamlUnalias follows a YAML alias to its anchor.
func yamlUnalias(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}
