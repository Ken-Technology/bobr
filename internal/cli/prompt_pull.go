// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptfile"
)

// promptPull is `bobr prompt pull`: it reads GET /admin/v1/prompts?full=true and writes each prompt as a
// .prompt.md file inside one folder, never outside it.
var promptPull localCommand

func init() {
	promptPull = localCommand{path: []string{"prompt", "pull"}, usage: "prompt pull --dir D [--label L] [--prefix P] [--json]",
		summary: "Write prompts into a folder as .prompt.md files, never outside it", run: runPromptPull}
	registerLocal(promptPull)
}

// pulledFile is one file pull wrote, as --json prints it.
type pulledFile struct {
	Name    string `json:"name"`
	Version int64  `json:"version"`
	Path    string `json:"path"`
}

func runPromptPull(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("bobr prompt pull", flag.ContinueOnError)
	dir := fs.String("dir", "", "the folder to write into; made when missing")
	label := fs.String("label", "", "write the version this label names, and only prompts that have it (default: the newest version)")
	prefix := fs.String("prefix", "", "only prompts whose name starts with this, like support/")
	jsonOut := fs.Bool("json", false, "print the files written as JSON")
	pos, code, ok := localParse(env, promptPull, fs, args)
	if !ok {
		return code
	}
	switch {
	case len(pos) > 0:
		return localUsageError(env, promptPull, fs, fmt.Sprintf("unexpected %q", strings.Join(pos, " ")))
	case *dir == "":
		return localUsageError(env, promptPull, fs, "--dir is required")
	case *label != "" && *label != core.LatestLabel && !core.ValidPromptLabel(*label):
		return localUsageError(env, promptPull, fs, fmt.Sprintf("%q is not a label name", *label))
	}
	local := func(msg string) int { return fail(env, *jsonOut, ExitError, CodeLocal, msg, "") }

	q := url.Values{"full": {"true"}}
	if *label != "" {
		q.Set("label", *label)
	}
	if *prefix != "" {
		q.Set("prefix", *prefix)
	}
	status, answer, err := localSend(ctx, env, localRequest{Method: "GET", Path: "/admin/v1/prompts", Query: q})
	if err != nil {
		return localUnreachable(env, err)
	}
	if status != 200 {
		return localFail(env, *jsonOut, status, answer)
	}
	var list struct {
		Prompts []struct {
			Name    string           `json:"name"`
			Labels  map[string]int64 `json:"labels"`
			Version int64            `json:"version"`
			Spec    json.RawMessage  `json:"spec"`
		} `json:"prompts"`
	}
	if err := json.Unmarshal(answer, &list); err != nil {
		return local(fmt.Sprintf("cannot read the answer from bobr: %v", err))
	}

	// Build every file before writing the first, so a prompt that cannot be written stops the pull with no file written.
	type file struct {
		name    string
		version int64
		data    []byte
	}
	var files []file
	for _, p := range list.Prompts {
		if !core.ValidObjectName(core.KindPrompt, p.Name) {
			return local(fmt.Sprintf("bobr sent a prompt named %q, which is not a valid prompt name; no file was written", p.Name))
		}
		var spec core.PromptSpec
		if p.Version < 1 || len(p.Spec) == 0 || json.Unmarshal(p.Spec, &spec) != nil {
			return local(fmt.Sprintf("prompt %s: the answer holds no spec to write; no file was written", p.Name))
		}
		var labels []string
		for _, l := range slices.Sorted(maps.Keys(p.Labels)) {
			if p.Labels[l] == p.Version {
				labels = append(labels, l)
			}
		}
		data, err := promptfile.Format(promptfile.File{Name: p.Name, Version: p.Version, Labels: labels, Spec: spec})
		if err != nil {
			return local(fmt.Sprintf("prompt %s: %v; no file was written", p.Name, err))
		}
		files = append(files, file{p.Name, p.Version, data})
	}

	if err := os.MkdirAll(*dir, 0o755); err != nil {
		return local(err.Error())
	}
	written := []pulledFile{}
	for _, f := range files {
		path, err := promptfile.WriteFile(*dir, f.name, f.data)
		if err != nil {
			msg := fmt.Sprintf("prompt %s: %v", f.name, err)
			if len(written) > 0 {
				var paths []string
				for _, w := range written {
					paths = append(paths, w.Path)
				}
				msg += "; written before it: " + strings.Join(paths, ", ")
			}
			return local(msg)
		}
		written = append(written, pulledFile{f.name, f.version, path})
	}
	if *jsonOut {
		localWriteJSON(env.Stdout, map[string]any{"files": written})
		return ExitOK
	}
	if len(written) == 0 {
		fmt.Fprintln(env.Stdout, "no prompts")
	}
	for _, w := range written {
		fmt.Fprintf(env.Stdout, "wrote %s (v%d)\n", w.Path, w.Version)
	}
	return ExitOK
}
