// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptfile"
)

func init() {
	register(Command{
		Path:    []string{"prompt", "list"},
		Summary: "List prompts with their newest version, labels and the operations that bind them",
		Args: []Arg{
			{Name: "prefix", Kind: ArgString, Help: "only prompts whose name starts with this, like support/"},
			{Name: "label", Kind: ArgString, Help: "only prompts with this label"},
			{Name: "tag", Kind: ArgString, Help: "only prompts whose newest version has this tag"},
			{Name: "archived", Kind: ArgBool, Help: "list the prompt archive instead: versions imported from before bobr, read only"},
			{Name: "tenant", Kind: ArgString, Help: `with --archived: only this tenant's prompts; "" is the prompts with no tenant`},
			{Name: "limit", Kind: ArgInt, Help: "with --archived: prompts per page, 1 to 500 (default 50)"},
			{Name: "cursor", Kind: ArgString, Help: "with --archived: the next page, from the more: line"},
		},
		Build: func(v Values) (Request, error) {
			if v.Bool("archived") || v.Has("tenant") || v.Has("limit") || v.Has("cursor") {
				return promptArchiveListRequest(v)
			}
			q := url.Values{}
			for _, k := range []string{"prefix", "label", "tag"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			return Request{Method: "GET", Path: "/admin/v1/prompts", Query: q}, nil
		},
		PrintArgs: printPromptListArgs,
	})
	register(Command{
		Path:    []string{"prompt", "show"},
		Summary: "Show one version of a prompt: the newest, a label's or a version, with who wrote it and why",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "prompt name, like support/reply-system"},
			{Name: "version", Kind: ArgInt, Help: "the version to show"},
			{Name: "label", Kind: ArgString, Help: "show the version this label names; latest is the newest"},
			{Name: "resolve", Kind: ArgBool, Help: "also show the template with its includes expanded"},
		},
		Build: func(v Values) (Request, error) {
			if v.Has("version") && v.Has("label") {
				return Request{}, errors.New("give --version or --label, not both")
			}
			q := url.Values{}
			if v.Has("version") {
				q.Set("version", strconv.Itoa(v.Int("version")))
			}
			if s := v.String("label"); s != "" {
				q.Set("label", s)
			}
			if v.Bool("resolve") {
				q.Set("resolve", "true")
			}
			return Request{Method: "GET", Path: promptPath(v.String("name")), Query: q}, nil
		},
		Print: printPromptShow,
	})
	register(Command{
		Path:    []string{"prompt", "set"},
		Summary: "Write a new version of a prompt from text or from a .prompt.md or text file",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "prompt name, like support/reply-system"},
			{Name: "text", Kind: ArgString, Help: "the template of a text prompt"},
			{Name: "file", Kind: ArgString, File: true, Help: "a .prompt.md file (its front matter is read; version and labels are ignored) or a plain text file (a .txt file is read byte for byte)"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			name := v.String("name")
			var spec core.PromptSpec
			switch {
			case v.Has("text") && v.Has("file"):
				return Request{}, errors.New("give --text or --file, not both")
			case v.Has("text"):
				spec = core.PromptSpec{Type: "text", Text: v.String("text")}
			case v.Has("file"):
				f, err := promptfile.Parse(v.FileName("file"), []byte(v.String("file")))
				if err != nil {
					return Request{}, err
				}
				if f.Name != "" && f.Name != name {
					return Request{}, fmt.Errorf("the file names prompt %s, not %s", f.Name, name)
				}
				spec = f.Spec
			default:
				return Request{}, errors.New("give --text or --file")
			}
			return Request{Method: "PUT", Path: objectPath(core.KindPrompt, name), Body: map[string]any{"spec": spec}}, nil
		},
		Print: printPromptSet,
	})
}

// promptPath is the path of one prompt's routes: /admin/v1/prompts/<name>, the name escaped, so its / is %2F.
func promptPath(name string) string {
	return "/admin/v1/prompts/" + url.PathEscape(name)
}

// writeAnswer is the answer of a registry write: WriteResult or NoChange.
type writeAnswer struct {
	Object  core.Object `json:"object"`
	Change  core.Change `json:"change"`
	Changed *bool       `json:"changed"`
	Error   struct {
		Message string `json:"message"`
	} `json:"error"`
}

// unchanged reports whether the answer is no_change.
func (a writeAnswer) unchanged() bool { return a.Changed != nil && !*a.Changed }

// absent reports whether a change's before or after holds no object: empty or null.
func absent(spec json.RawMessage) bool {
	s := bytes.TrimSpace(spec)
	return len(s) == 0 || string(s) == "null"
}

// printPromptSet prints a prompt write: "created <name> v<N>", "<name> is now v<N>", "<name> is unchanged (v<N>)",
// or "dry run: prompt <name> would be version N; nothing was written", as every other write's dry run.
func printPromptSet(w io.Writer, body []byte) error {
	var a writeAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		return err
	}
	o := a.Object
	var err error
	switch {
	case a.unchanged():
		_, err = fmt.Fprintf(w, "%s is unchanged (v%d)\n", o.Name, o.Version)
	case a.Change.ID == 0:
		_, err = fmt.Fprintf(w, "dry run: prompt %s would be version %d; nothing was written\n", o.Name, o.Version)
	case absent(a.Change.Before):
		_, err = fmt.Fprintf(w, "created %s v%d\n", o.Name, o.Version)
	default:
		_, err = fmt.Fprintf(w, "%s is now v%d\n", o.Name, o.Version)
	}
	return err
}

// promptListAnswer is the answer of GET /admin/v1/prompts.
type promptListAnswer struct {
	Prompts []struct {
		Name          string           `json:"name"`
		Type          string           `json:"type"`
		NewestVersion int64            `json:"newest_version"`
		Labels        map[string]int64 `json:"labels"`
		Bindings      []struct {
			Kind    string `json:"kind"`
			Name    string `json:"name"`
			Variant string `json:"variant"`
		} `json:"bindings"`
	} `json:"prompts"`
}

// printPromptList prints a table of NAME TYPE NEWEST LABELS BINDINGS, or "no prompts".
func printPromptList(w io.Writer, body []byte) error {
	var a promptListAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		return err
	}
	if len(a.Prompts) == 0 {
		_, err := fmt.Fprintln(w, "no prompts")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tTYPE\tNEWEST\tLABELS\tBINDINGS")
	for _, p := range a.Prompts {
		var bindings []string
		for _, b := range p.Bindings {
			s := b.Kind + " " + b.Name
			if b.Variant != "" {
				s += "/" + b.Variant
			}
			bindings = append(bindings, s)
		}
		fmt.Fprintf(tw, "%s\t%s\tv%d\t%s\t%s\n", p.Name, p.Type, p.NewestVersion, labelList(p.Labels, "-"),
			orDash(strings.Join(bindings, ", ")))
	}
	return tw.Flush()
}

// labelList is "production=1 staging=2", sorted by label, or none when there are no labels.
func labelList(labels map[string]int64, none string) string {
	if len(labels) == 0 {
		return none
	}
	var parts []string
	for _, l := range slices.Sorted(maps.Keys(labels)) {
		parts = append(parts, fmt.Sprintf("%s=%d", l, labels[l]))
	}
	return strings.Join(parts, " ")
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// printPromptShow prints one prompt version: a line naming it, who wrote it and why, its variables, a blank line,
// then its template (the resolved one when the answer has it).
func printPromptShow(w io.Writer, body []byte) error {
	var d struct {
		Name          string               `json:"name"`
		Version       int64                `json:"version"`
		NewestVersion int64                `json:"newest_version"`
		Spec          core.PromptSpec      `json:"spec"`
		Labels        []string             `json:"labels"`
		Reason        string               `json:"reason"`
		Actor         string               `json:"actor"`
		CreatedAt     time.Time            `json:"created_at"`
		Resolved      *core.ResolvedPrompt `json:"resolved"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return err
	}
	labels := "none"
	if len(d.Labels) > 0 {
		labels = strings.Join(d.Labels, ", ")
	}
	text, messages, vars := d.Spec.Text, d.Spec.Messages, d.Spec.Variables
	if len(vars) == 0 {
		for _, name := range d.Spec.UsedVariables() {
			vars = append(vars, core.PromptVariable{Name: name})
		}
	}
	if d.Resolved != nil {
		text, messages, vars = d.Resolved.Text, d.Resolved.Messages, d.Resolved.Variables
	}
	var names []string
	for _, v := range vars {
		switch {
		case v.IsRequired():
			names = append(names, v.Name)
		case v.Default != "":
			names = append(names, fmt.Sprintf("%s (optional, default %q)", v.Name, v.Default))
		default:
			names = append(names, v.Name+" (optional)")
		}
	}
	if len(names) == 0 {
		names = []string{"none"}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s v%d (%s), newest v%d, labels: %s\n", d.Name, d.Version, d.Spec.Type, d.NewestVersion, labels)
	fmt.Fprintf(&b, "written by %s at %s", d.Actor, d.CreatedAt.UTC().Format(time.RFC3339))
	if d.Reason != "" { // a version written without a note ends at the time
		b.WriteString(": " + d.Reason)
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "variables: %s\n\n", strings.Join(names, ", "))
	if d.Spec.Type == "chat" {
		for _, m := range messages {
			if m.Placeholder != "" {
				fmt.Fprintf(&b, "[placeholder: %s]\n", m.Placeholder)
				continue
			}
			fmt.Fprintf(&b, "[%s] %s\n", m.Role, promptText(m.Content))
		}
	} else {
		b.WriteString(promptText(text))
		if !strings.HasSuffix(text, "\n") {
			b.WriteString("\n")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// promptText is template text made safe to print: as printable, its control and format characters become U+FFFD,
// since anyone who can write a prompt can store escape codes that would drive the terminal of whoever shows it.
// Unlike printable, it keeps tabs, and a \r\n line end prints as \n.
func promptText(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)) {
			return unicode.ReplacementChar
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
}
