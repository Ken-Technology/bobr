// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

const initUsage = `Usage: bobr init --project <name> [--force] [--json]

Create a project and its first admin key, print the key once and save it,
with the server's URL, to $HOME/.config/bobr/config.json (mode 0600).
Sends Authorization: Bearer $BOBR_BOOTSTRAP_TOKEN when that is set.

  --project string   the project name (required)
  --force            replace an existing config file
  --json             print the answer as JSON
`

// runInit is `bobr init`.
func runInit(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("bobr init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	project := fs.String("project", "", "")
	force := fs.Bool("force", false, "")
	jsonOut := fs.Bool("json", false, "")
	err := fs.Parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(env.Stdout, initUsage)
		return ExitOK
	case err == nil && fs.NArg() > 0:
		err = fmt.Errorf("unexpected %q", fs.Arg(0))
	case err == nil && *project == "":
		err = errors.New("--project is required")
	}
	if err != nil {
		fmt.Fprintf(env.Stderr, "bobr init: %v\n\n%s", err, initUsage)
		return ExitUsage
	}

	path := configPath(env.Getenv)
	if path == "" {
		fmt.Fprintln(env.Stderr, "error: HOME is not set, so there is no config file to write; set HOME")
		return ExitError
	}
	if _, err := os.Stat(path); err == nil && !*force {
		fmt.Fprintf(env.Stderr, "error: %s exists; pass --force to replace it, or set BOBR_KEY instead\n", path)
		return ExitError
	}
	c, err := connection(env.Getenv)
	if err != nil {
		// An existing config file that fails to read, or whose key is for
		// another URL: init sends no key, and --force replaces the file.
		c = conn{url: trimURL(env.Getenv("BOBR_URL"))}
	}
	if c.url == "" {
		c.url = defaultURL
	}
	req := catalog.Request{Method: "POST", Path: "/admin/v1/projects", Body: map[string]string{"name": *project}}
	if tok := env.Getenv("BOBR_BOOTSTRAP_TOKEN"); tok != "" {
		req.Header = map[string]string{"Authorization": "Bearer " + tok}
	}
	// No BOBR_KEY: creating a project takes no key, only the bootstrap token.
	status, body, err := send(ctx, conn{url: c.url}, req)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: cannot reach bobr at %s: %v\n", c.url, err)
		return ExitError
	}
	if status >= 400 {
		return answerError(env, *jsonOut, status, body)
	}
	var created struct {
		Project string `json:"project"`
		Key     string `json:"key"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.Key == "" {
		fmt.Fprintf(env.Stderr, "error: cannot read the answer: %s\n", body)
		return ExitError
	}

	saveErr := writeConfig(path, fileConfig{URL: c.url, Key: created.Key})
	saved := path
	if saveErr != nil {
		saved = ""
	}
	if *jsonOut {
		b, _ := json.Marshal(struct {
			Project    string `json:"project"`
			Key        string `json:"key"`
			ConfigPath string `json:"config_path"`
		}{created.Project, created.Key, saved})
		printJSON(env.Stdout, b)
	} else if saveErr == nil {
		fmt.Fprintf(env.Stdout, "Created project %s.\nAdmin key (shown once, saved to %s):\n%s\n", created.Project, path, created.Key)
	} else {
		fmt.Fprintf(env.Stdout, "Created project %s.\nAdmin key (shown once, and it could not be saved; keep it now):\n%s\n", created.Project, created.Key)
	}
	if saveErr != nil {
		fmt.Fprintf(env.Stderr, "error: save %s: %v\n", path, saveErr)
		return ExitError
	}
	return ExitOK
}

// writeConfig writes the config file through a temporary file and a rename: folder mode 0700, file mode 0600.
func writeConfig(path string, f fileConfig) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.json") // created with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // fails harmlessly after the rename
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
