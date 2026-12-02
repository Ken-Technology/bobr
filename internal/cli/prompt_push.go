// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptfile"
)

// promptPush is `bobr prompt push`: it reads a folder of prompt files, or one file, and sends them to
// POST /admin/v1/prompts/push, which writes them all in one transaction.
var promptPush localCommand

func init() {
	promptPush = localCommand{path: []string{"prompt", "push"},
		usage:   "prompt push (--file F | --dir D) [--prefix P] [--prune] [--force] [--reason R] [--on-behalf-of O] [--dry-run] [--json]",
		summary: "Push prompt files to bobr in one transaction", run: runPromptPush}
	registerLocal(promptPush)
}

// pushPromptBody is one prompt of the push body.
type pushPromptBody struct {
	Name        string          `json:"name"`
	Spec        core.PromptSpec `json:"spec"`
	BaseVersion int64           `json:"base_version,omitempty"`
	Labels      []string        `json:"labels,omitempty"`
}

func runPromptPush(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("bobr prompt push", flag.ContinueOnError)
	file := fs.String("file", "", "one .prompt.md or .txt file to push; its name is the front matter's, else the file name without its suffix")
	dir := fs.String("dir", "", "a folder of .prompt.md and .txt files; each name is the front matter's, else the path without its suffix")
	prefix := fs.String("prefix", "", "put this before every name, like app/; with --prune, also the scope of the prune")
	prune := fs.Bool("prune", false, "delete each prompt under --prefix that has no file")
	force := fs.Bool("force", false, "write over prompts that changed in bobr since their file was pulled (admin)")
	reason := fs.String("reason", "", "why: the audit reason (default: the command line)")
	onBehalf := fs.String("on-behalf-of", "", catalog.OnBehalfHelp)
	dryRun := fs.Bool("dry-run", false, "print each prompt's diff and write nothing")
	jsonOut := fs.Bool("json", false, "print the answer as JSON")
	pos, code, ok := localParse(env, promptPush, fs, args)
	if !ok {
		return code
	}
	given := localGiven(fs)
	switch {
	case len(pos) > 0:
		return localUsageError(env, promptPush, fs, fmt.Sprintf("unexpected %q", strings.Join(pos, " ")))
	case given["file"] && given["dir"]:
		return localUsageError(env, promptPush, fs, "give --file or --dir, not both")
	case *file == "" && *dir == "":
		return localUsageError(env, promptPush, fs, "give --file or --dir")
	case *prefix != "" && (!strings.HasSuffix(*prefix, "/") || !core.ValidPromptName(strings.TrimSuffix(*prefix, "/"))):
		return localUsageError(env, promptPush, fs, fmt.Sprintf("--prefix %q must be a prompt name followed by /, like app/", *prefix))
	case *prune && *prefix == "":
		return localUsageError(env, promptPush, fs, "--prune needs --prefix: the prefix is the scope of the prune")
	}
	local := func(msg string) int { return fail(env, *jsonOut, ExitError, CodeLocal, msg, "") }

	var entries []promptfile.Entry
	if *dir != "" {
		var err error
		if entries, err = promptfile.ReadDir(*dir); err != nil {
			return local(err.Error())
		}
	} else {
		data, err := os.ReadFile(*file)
		if err != nil {
			return local(err.Error())
		}
		base := filepath.Base(*file)
		name, ok := promptfile.NameOf(base)
		if !ok {
			name = strings.TrimSuffix(base, filepath.Ext(base))
		}
		entries = []promptfile.Entry{{Path: base, Name: name, Data: data}}
	}

	var body struct {
		Prompts     []pushPromptBody `json:"prompts"`
		PrunePrefix string           `json:"prune_prefix,omitempty"`
		Force       bool             `json:"force,omitempty"`
	}
	body.Prompts = []pushPromptBody{}
	from := map[string]string{} // name -> the file that gives it
	for _, e := range entries {
		f, err := promptfile.Parse(e.Path, e.Data)
		if err != nil {
			return local(err.Error())
		}
		name := e.Name
		if f.Name != "" {
			name = f.Name
		}
		name = *prefix + name
		if !core.ValidPromptName(name) {
			return local(fmt.Sprintf("%s gives the name %s, which is not a valid prompt name", e.Path, name))
		}
		if other, ok := from[name]; ok {
			return local(fmt.Sprintf("%s and %s both give the name %s", other, e.Path, name))
		}
		from[name] = e.Path
		body.Prompts = append(body.Prompts, pushPromptBody{Name: name, Spec: f.Spec, BaseVersion: f.Version, Labels: f.Labels})
	}
	if *prune {
		body.PrunePrefix = *prefix
	}
	body.Force = *force
	raw, err := json.Marshal(body)
	if err != nil {
		return local(err.Error())
	}

	header := map[string]string{core.HeaderReason: *reason}
	if *reason == "" {
		header[core.HeaderReason] = "bobr " + strings.Join(env.Args, " ")
	}
	if *onBehalf != "" {
		header[core.HeaderOnBehalf] = *onBehalf
	}
	var query url.Values
	if *dryRun {
		query = url.Values{"dry_run": {"true"}}
	}
	status, answer, err := localSend(ctx, env, localRequest{Method: "POST", Path: "/admin/v1/prompts/push", Query: query,
		Header: header, Body: raw})
	if err != nil {
		return localUnreachable(env, err)
	}
	if status != 200 {
		return localFail(env, *jsonOut, status, answer)
	}
	if *jsonOut {
		localPrintJSON(env.Stdout, answer)
		return ExitOK
	}
	var res struct {
		Results []struct {
			Name    string   `json:"name"`
			Status  string   `json:"status"`
			Version int64    `json:"version"`
			Labels  []string `json:"labels"`
			Diff    string   `json:"diff"`
		} `json:"results"`
	}
	if err := json.Unmarshal(answer, &res); err != nil {
		return local(fmt.Sprintf("cannot read the answer from bobr: %v", err))
	}
	var b strings.Builder
	for _, r := range res.Results {
		if *dryRun && r.Diff != "" {
			b.WriteString(r.Diff)
			if !strings.HasSuffix(r.Diff, "\n") {
				b.WriteString("\n")
			}
		}
		line := fmt.Sprintf("%s %s v%d", r.Status, r.Name, r.Version)
		if r.Status == "deleted" {
			line = "deleted " + r.Name
		}
		if *dryRun {
			line = "would be " + line
		}
		b.WriteString(line + "\n")
		for _, l := range r.Labels {
			fmt.Fprintf(&b, "  label %s -> v%d\n", l, r.Version)
		}
	}
	fmt.Fprint(env.Stdout, b.String())
	return ExitOK
}
