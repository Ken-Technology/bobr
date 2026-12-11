// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Tool is one MCP tool: one catalog command that is not CLIOnly.
type Tool struct {
	Name        string          `json:"name"`        // catalog.ToolName of the command: "group_add"
	Title       string          `json:"title"`       // "bobr group add"
	Description string          `json:"description"` // the Summary, plus one sentence on a write
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations ToolAnnotations `json:"annotations"`
}

// ToolAnnotations are hints a client may show, set from the command's Write, Mutates and Destructive flags.
type ToolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`    // none of Write, Mutates and Destructive
	DestructiveHint bool `json:"destructiveHint"` // Write or Destructive
}

// toolName is what the tools page allows in a tool name.
var toolName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

// writeSentence ends the description of a Write command's tool.
const writeSentence = "An audited write: give reason (why); set dry-run to true to see the change without writing it."

// reasonHelp describes reason over MCP. The catalog's help says it defaults to the command line, which is
// true only on the CLI: over MCP reason is required.
const reasonHelp = "why this change is made; it is stored on the change"

// stdinHelp ends the description of a Stdin argument, whose help may suggest "-": a tool call never reads standard input.
const stdinHelp = "Give the value itself; - reads standard input only on the CLI."

// fileHelp ends the description of a File argument: the CLI reads the file it names, a tool call takes the content.
const fileHelp = "Give the file's content, not a path."

// flagWord is a CLI flag in a help or a message: "--trace".
var flagWord = regexp.MustCompile(`--[a-z0-9][a-z0-9-]*`)

// cliCommand matches text that ends with the words of a bobr command, as "the grammar of bobr traces list ": a flag
// right after them is that command's, not the tool's argument.
var cliCommand = regexp.MustCompile(`\bbobr(?: [a-z0-9<>-]+)* $`)

// argWords writes each flag of c's arguments in text as the argument's name, as a tool call gives it: "name one
// target: --trace or --session" is "name one target: trace or session". A flag c does not have, or one that follows
// a bobr command line, stays as written.
func argWords(c catalog.Command, text string) string {
	names := map[string]bool{}
	for _, a := range c.AllArgs() {
		names[a.Name] = true
	}
	var b strings.Builder
	last := 0
	for _, m := range flagWord.FindAllStringIndex(text, -1) {
		name := text[m[0]+2 : m[1]]
		if !names[name] || cliCommand.MatchString(text[:m[0]]) {
			continue
		}
		b.WriteString(text[last:m[0]])
		b.WriteString(name)
		last = m[1]
	}
	b.WriteString(text[last:])
	return b.String()
}

// headerArgs are the headers a command sends from one of its arguments, by header: an answer that names the
// header is about the argument.
var headerArgs = map[string]string{
	core.HeaderReason:         "reason",
	core.HeaderOnBehalf:       "on-behalf-of",
	core.HeaderIdempotencyKey: "idempotency-key",
}

// oneOfSentence says which arguments a call gives exactly one of: "Give exactly one of trace and session.".
func oneOfSentence(names []string) string {
	if len(names) < 2 {
		return ""
	}
	return "Give exactly one of " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1] + "."
}

// newTool builds the tool of one command. It panics on a Default its kind cannot parse.
func newTool(c catalog.Command) Tool {
	desc := argWords(c, c.Summary)
	if c.Write {
		desc = sentences(desc, writeSentence)
	}
	if s := oneOfSentence(c.OneOf); s != "" {
		desc = sentences(desc, s)
	}
	props := map[string]any{}
	var required []string
	for _, a := range c.AllArgs() {
		p := map[string]any{}
		switch a.Kind {
		case catalog.ArgInt:
			p["type"] = "integer"
		case catalog.ArgFloat:
			p["type"] = "number"
		case catalog.ArgBool:
			p["type"] = "boolean"
		case catalog.ArgList:
			p["type"], p["items"] = "array", map[string]any{"type": "string"}
		default:
			p["type"] = "string"
		}
		help := argWords(c, a.Help)
		switch {
		case c.Write && a.Name == "reason" && c.ReasonHelp != "":
			help = argWords(c, c.ReasonHelp)
		case c.Write && a.Name == "reason":
			help = reasonHelp
		case a.File:
			help = sentences(help, fileHelp)
		case a.Stdin:
			help = sentences(help, stdinHelp)
		}
		if help != "" {
			p["description"] = help
		}
		if a.Default != "" {
			def, err := catalog.ParseValue(a.Kind, a.Default)
			if err != nil {
				panic(fmt.Sprintf("mcp: bobr %s: the default of %s: %v", strings.Join(c.Path, " "), a.Name, err))
			}
			p["default"] = def
		}
		props[a.Name] = p
		if ((a.Required && a.Default == "") || (c.Write && a.Name == "reason")) && !slices.Contains(required, a.Name) {
			required = append(required, a.Name)
		}
	}
	schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return Tool{
		Name:        catalog.ToolName(c),
		Title:       "bobr " + strings.Join(c.Path, " "),
		Description: desc,
		InputSchema: schema,
		Annotations: ToolAnnotations{ReadOnlyHint: !c.Write && !c.Mutates && !c.Destructive, DestructiveHint: c.Write || c.Destructive},
	}
}

// sentences adds the sentence more to text, ending text with a full stop first when it has none.
func sentences(text, more string) string {
	if text != "" && !strings.HasSuffix(text, ".") {
		text += "."
	}
	return strings.TrimSpace(text + " " + more)
}

// callTool runs one tool call: the arguments to Values, Prepare, the Doer, and the result. A problem with the
// arguments is a usage error, and then no request is sent. Every message names arguments, not the CLI's flags or
// the headers they become.
func callTool(ctx context.Context, do Doer, c catalog.Command, args map[string]any) map[string]any {
	v, err := toolValues(c, args)
	if err != nil {
		return errorResult("usage", err.Error())
	}
	req, err := prepare(c, v)
	if err != nil {
		return errorResult("usage", argWords(c, err.Error()))
	}
	if err := plainHeaders(req.Header); err != nil {
		return errorResult("usage", err.Error())
	}
	status, body, err := do.Do(ctx, req)
	switch {
	case err != nil:
		return errorResult("unreachable", err.Error())
	case status >= 300 && status < 400:
		// No admin route answers with a redirect (only the browser's sign-in routes do): one comes from the
		// router's path cleaning (a name like ".."), before any route ran. The CLI follows it to an error
		// answer; here it is one at once, never a success.
		return errorResult("not_found", fmt.Sprintf("no such route: bobr redirected %s %s (HTTP %d)", req.Method, req.Path, status))
	case status >= 400:
		return textResult(indentBody(headerWords(c, body)), true)
	}
	if c.Check != nil {
		if err := c.Check(v, body); err != nil {
			return errorResult("unsupported", err.Error())
		}
	}
	if c.ToolAnswer != nil {
		answer, err := c.ToolAnswer(body)
		if err != nil {
			return errorResult("local", "cannot read the answer: "+err.Error())
		}
		return textResult(indentBody(answer), false)
	}
	return textResult(indentBody(body), failedInside(c, body))
}

// headerWords names, in an error answer's message, each header c sends from an argument as that argument: the
// admin API's "X-Bobr-On-Behalf-Of is required for a change key" is "on-behalf-of is required for a change key".
// An answer that names no such header comes back as it came.
func headerWords(c catalog.Command, body []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var ans map[string]any
	if dec.Decode(&ans) != nil {
		return body
	}
	e, _ := ans["error"].(map[string]any)
	msg, ok := e["message"].(string)
	if !ok {
		return body
	}
	has := map[string]bool{}
	for _, a := range c.AllArgs() {
		has[a.Name] = true
	}
	words := msg
	for _, header := range slices.Sorted(maps.Keys(headerArgs)) {
		if arg := headerArgs[header]; has[arg] {
			words = strings.ReplaceAll(words, header, arg)
		}
	}
	if words == msg {
		return body
	}
	e["message"] = words
	return marshal(ans)
}

// failedInside reports whether a 2xx answer says the call it made failed: Exit gives 5 or 6 (cli.ExitAPI and
// cli.ExitAPIRetry), as prompt run does for a column that failed inside its 200 answer. A check's 7 and 8 are
// its verdict, which the answer is, not a failed tool call.
func failedInside(c catalog.Command, body []byte) bool {
	if c.Exit == nil {
		return false
	}
	code := c.Exit(body)
	return code == 5 || code == 6
}

// plainHeaders refuses a header value with a control character other than tab, such as a line break inside
// reason, naming the argument it came from. net/http refuses to send one, which would read as bobr being unreachable.
func plainHeaders(h map[string]string) error {
	names := slices.Sorted(maps.Keys(h))
	for _, name := range names {
		if strings.ContainsFunc(h[name], func(r rune) bool { return (r < 0x20 && r != '\t') || r == 0x7f }) {
			return fmt.Errorf("%s must not hold control characters, such as a line break: write it on one line", cmp.Or(headerArgs[name], name))
		}
	}
	return nil
}

// toolValues reads a tool call's arguments into Values: each by its argument's kind, a null as absent.
// reason must hold more than spaces on a Write command, and every Required argument with no Default must be there.
func toolValues(c catalog.Command, args map[string]any) (catalog.Values, error) {
	all := map[string]catalog.Arg{}
	for _, a := range c.AllArgs() {
		all[a.Name] = a
	}
	names := make([]string, 0, len(args))
	for name := range args {
		names = append(names, name)
	}
	slices.Sort(names) // so the first problem named is the same every time
	v := catalog.Values{}
	for _, name := range names {
		a, ok := all[name]
		if !ok {
			return nil, fmt.Errorf("unknown argument %q; tools/list has the arguments of %s", name, catalog.ToolName(c))
		}
		if args[name] == nil {
			continue
		}
		x, err := argValue(a.Kind, args[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %v", name, err)
		}
		if (a.Stdin || a.File) && x == "-" {
			return nil, fmt.Errorf("%s: give the value itself; - reads standard input only on the CLI", name)
		}
		v[name] = x
	}
	for _, a := range c.AllArgs() {
		switch {
		case c.Write && a.Name == "reason" && strings.TrimSpace(v.String("reason")) == "":
			return nil, errors.New("reason is required: say why this change is made; it is stored on the change")
		case a.Required && a.Default == "" && !v.Has(a.Name):
			return nil, fmt.Errorf("%s is required", a.Name)
		}
	}
	return v, nil
}

// argValue converts one JSON value, decoded with UseNumber, to the Go type of kind k.
func argValue(k catalog.ArgKind, x any) (any, error) {
	switch k {
	case catalog.ArgInt:
		if n, ok := x.(json.Number); ok {
			if i, err := strconv.Atoi(n.String()); err == nil {
				return i, nil
			}
		}
		return nil, fmt.Errorf("want a whole number, got %s", jsonKind(x))
	case catalog.ArgFloat:
		if n, ok := x.(json.Number); ok {
			if f, err := n.Float64(); err == nil {
				return f, nil
			}
		}
		return nil, fmt.Errorf("want a number, got %s", jsonKind(x))
	case catalog.ArgBool:
		if b, ok := x.(bool); ok {
			return b, nil
		}
		return nil, fmt.Errorf("want true or false, got %s", jsonKind(x))
	case catalog.ArgList:
		items, ok := x.([]any)
		if !ok {
			return nil, fmt.Errorf("want an array of strings, got %s", jsonKind(x))
		}
		list := make([]string, 0, len(items))
		for _, item := range items {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("want an array of strings, got an item that is %s", jsonKind(item))
			}
			list = append(list, s)
		}
		return list, nil
	}
	if s, ok := x.(string); ok {
		return s, nil
	}
	return nil, fmt.Errorf("want a string, got %s", jsonKind(x))
}

// jsonKind names a decoded JSON value for an error message: a number as itself, anything else by its type.
func jsonKind(x any) string {
	switch x := x.(type) {
	case json.Number:
		return x.String()
	case string:
		return "a string"
	case bool:
		return "true or false"
	case []any:
		return "an array"
	case map[string]any:
		return "an object"
	}
	return "null"
}

// prepare is c.Prepare, with a panic in Build turned into an error.
func prepare(c catalog.Command, v catalog.Values) (req catalog.Request, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("bobr %s could not build its request: %v", strings.Join(c.Path, " "), p)
		}
	}()
	return c.Prepare(v)
}

// textResult is a tools/call result with one text block.
func textResult(text string, isError bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isError}
}

// errorResult is a tool error in the admin error format: {"error": {"code", "message"}}, as the CLI writes it under --json.
func errorResult(code, message string) map[string]any {
	body := marshal(map[string]any{"error": map[string]string{"code": code, "message": message}})
	return textResult(indentBody(body), true)
}

// indentBody is an answer body as indented JSON, {} when it is empty, or the body as it came when it is not JSON.
func indentBody(body []byte) string {
	b := bytes.TrimSpace(body)
	if len(b) == 0 {
		return "{}"
	}
	var out bytes.Buffer
	if err := json.Indent(&out, b, "", "  "); err != nil {
		return string(b)
	}
	return out.String()
}
