// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptimport"
)

// `bobr prompt import langfuse` reads every prompt, version and label of a Langfuse project through
// Langfuse's public API, then writes them into bobr through the admin API (internal/promptimport). The
// secret key comes from LANGFUSE_SECRET_KEY and goes only to Langfuse, in the Basic auth header.
func init() {
	registerLocal(localCommand{
		path:    []string{"prompt", "import", "langfuse"},
		usage:   "prompt import langfuse --url U --public-key P [--rename old=new]... [--reason R] [--on-behalf-of X] [--dry-run] [--json]",
		summary: "Import every prompt, version and label from a Langfuse project",
		run:     runPromptImportLangfuse,
	})
}

// maxOnBehalfOf is the most bytes bobr takes in X-Bobr-On-Behalf-Of.
const maxOnBehalfOf = 1000

// listFlag is a flag that may be given more than once.
type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

func runPromptImportLangfuse(ctx context.Context, env Env, args []string) int {
	c, _, _ := findLocal([]string{"prompt", "import", "langfuse"})
	fs := flag.NewFlagSet("bobr prompt import langfuse", flag.ContinueOnError)
	base := fs.String("url", "", "the address of Langfuse, like http://127.0.0.1:3100")
	publicKey := fs.String("public-key", "", "the Langfuse project's public key (the secret key is read from LANGFUSE_SECRET_KEY)")
	var renames listFlag
	fs.Var(&renames, "rename", "the bobr name of one Langfuse prompt, as `old=new`; give it once per prompt")
	reason := fs.String("reason", "", "why this import is made; it is added to the reason of each change")
	onBehalfOf := fs.String("on-behalf-of", "", catalog.OnBehalfHelp)
	dryRun := fs.Bool("dry-run", false, "read Langfuse and show what would be written, without writing anything")
	jsonOut := fs.Bool("json", false, "print the answer as JSON")
	pos, code, ok := localParse(env, c, fs, args)
	if !ok {
		return code
	}

	if len(pos) > 0 {
		return localUsageError(env, c, fs, fmt.Sprintf("takes no positional words, got %q", pos[0]))
	}
	if *base == "" {
		return localUsageError(env, c, fs, "--url is required: the address of Langfuse")
	}
	if u, err := url.Parse(*base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return localUsageError(env, c, fs, fmt.Sprintf("--url must be an http:// or https:// URL with a host, not %q", *base))
	}
	if *publicKey == "" {
		return localUsageError(env, c, fs, "--public-key is required")
	}
	// bobr's rule for X-Bobr-On-Behalf-Of, checked here so a bad value stops before Langfuse is read.
	who := strings.TrimSpace(*onBehalfOf)
	if len(who) > maxOnBehalfOf || !utf8.ValidString(who) || strings.ContainsFunc(who, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return localUsageError(env, c, fs, fmt.Sprintf("--on-behalf-of must be at most %d bytes of valid UTF-8, with no control characters", maxOnBehalfOf))
	}
	opts := promptimport.Options{Renames: map[string]string{}, Reason: strings.TrimSpace(*reason), DryRun: *dryRun}
	for _, r := range renames {
		i := strings.LastIndex(r, "=")
		if i <= 0 || i == len(r)-1 {
			return localUsageError(env, c, fs, fmt.Sprintf("--rename must be old=new, not %q", r))
		}
		opts.Renames[r[:i]] = r[i+1:]
	}
	secret := env.Getenv("LANGFUSE_SECRET_KEY")
	if secret == "" {
		return localUsageError(env, c, fs, "LANGFUSE_SECRET_KEY is not set: put the Langfuse secret key in it")
	}
	// A bobr connection that cannot work stops the import before Langfuse is read.
	if conn, err := connection(env.Getenv); err != nil {
		return localUnreachable(env, configError{err})
	} else if p := sendProblem(conn); p != "" {
		return localUnreachable(env, configError{errors.New(p)})
	}

	src := &promptimport.Client{BaseURL: *base, PublicKey: *publicKey, SecretKey: secret}
	dst := &bobrTarget{env: env, onBehalfOf: who}
	sum, err := promptimport.Import(ctx, src, dst, opts)
	var answer *bobrAnswer
	var send bobrSendError
	var unreadable bobrUnreadable
	switch {
	case err == nil:
		printImportSummary(env, *jsonOut, sum)
		return ExitOK
	case errors.As(err, &answer):
		if *jsonOut {
			printStoppedJSON(env, sum, answer.errorJSON())
			return exitFor(answer.status)
		}
		printStopped(env, sum)
		return localFail(env, false, answer.status, answer.body)
	case errors.As(err, &unreadable):
		if *jsonOut {
			raw, _ := json.Marshal(failBody{Code: CodeLocal, Message: err.Error()})
			printStoppedJSON(env, sum, raw)
			return ExitError
		}
		printStopped(env, sum)
		return fail(env, false, ExitError, CodeLocal, err.Error(), "")
	case errors.As(err, &send):
		if !*jsonOut {
			printStopped(env, sum)
		}
		return localUnreachable(env, send.error)
	}
	// Langfuse could not be read, or what it holds does not convert: nothing was written.
	return fail(env, *jsonOut, ExitError, CodeLocal, err.Error(), "")
}

// printStopped says what an import wrote before bobr stopped it: each stamp wrote a change too.
func printStopped(env Env, sum *promptimport.Summary) {
	fmt.Fprintf(env.Stdout, "stopped after %d versions imported and %d labels moved, %d origins stamped\n",
		sum.VersionsImported, sum.LabelsMoved, sum.OriginsStamped)
}

// printStoppedJSON prints the summary of an import bobr stopped, with the error in it: one JSON object.
func printStoppedJSON(env Env, sum *promptimport.Summary, errJSON json.RawMessage) {
	localWriteJSON(env.Stdout, struct {
		*promptimport.Summary
		Error json.RawMessage `json:"error"`
	}{sum, errJSON})
}

// printImportSummary prints a finished import: under --dry-run the plan first, then the counts, the renames
// and the warnings; under --json the summary.
func printImportSummary(env Env, jsonOut bool, sum *promptimport.Summary) {
	if jsonOut {
		localWriteJSON(env.Stdout, sum)
		return
	}
	prefix := ""
	if sum.DryRun {
		prefix = "dry run: "
		for _, p := range sum.Prompts {
			for _, v := range p.Versions {
				if v.Imported {
					fmt.Fprintf(env.Stdout, "would import %s v%d as %s v%d\n", p.Langfuse, v.Langfuse, p.Name, v.Bobr)
				}
			}
			for _, l := range p.Labels {
				fmt.Fprintf(env.Stdout, "would move %s label %s to v%d\n", p.Name, l.Label, l.Version)
			}
		}
	}
	fmt.Fprintf(env.Stdout, "%s%d prompts read, %d versions imported, %d labels moved, %d origins stamped\n",
		prefix, sum.PromptsRead, sum.VersionsImported, sum.LabelsMoved, sum.OriginsStamped)
	for _, r := range sum.Renames {
		fmt.Fprintf(env.Stdout, "renamed %s to %s\n", r.From, r.To)
	}
	for _, w := range sum.Warnings {
		fmt.Fprintf(env.Stdout, "warning: %s\n", w)
	}
}

// bobrAnswer is an error answer of bobr, outside 2xx.
type bobrAnswer struct {
	status int
	body   []byte
}

func (e *bobrAnswer) Error() string { return httpAnswerText(e.status, e.body) }

// errorJSON is the answer's error object, or an http error that holds the body when it has none.
func (e *bobrAnswer) errorJSON() json.RawMessage {
	var b struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(e.body, &b) == nil && len(b.Error) > 0 && b.Error[0] == '{' {
		return b.Error
	}
	raw, _ := json.Marshal(failBody{Code: CodeHTTP, Message: httpAnswerText(e.status, e.body)})
	return raw
}

// bobrUnreadable is a 2xx answer of bobr that is not the JSON the import expects. Writes may have been made
// before it, so the CLI says what was written.
type bobrUnreadable struct{ error }

func (e bobrUnreadable) Unwrap() error { return e.error }

// bobrSendError is a localSend error: bobr could not be reached, or the connection does not work.
type bobrSendError struct{ error }

func (e bobrSendError) Unwrap() error { return e.error }

// bobrTarget is promptimport.Target over bobr's admin API, with the CLI's connection.
type bobrTarget struct {
	env        Env
	onBehalfOf string
}

// send sends one request and reads a 2xx answer into v; any other answer is a *bobrAnswer.
func (b *bobrTarget) send(ctx context.Context, r localRequest, v any) error {
	status, body, err := localSend(ctx, b.env, r)
	if err != nil {
		return bobrSendError{err}
	}
	if status < 200 || status > 299 {
		return &bobrAnswer{status: status, body: body}
	}
	if err := json.Unmarshal(body, v); err != nil {
		return bobrUnreadable{fmt.Errorf("cannot read the answer of bobr to %s %s: %v", r.Method, r.Path, err)}
	}
	return nil
}

func objectsPath(kind core.Kind, name string) string {
	return "/admin/v1/objects/" + string(kind) + "/" + url.PathEscape(name)
}

func (b *bobrTarget) Changes(ctx context.Context, name string) ([]core.Change, error) {
	var out []core.Change
	cursor := ""
	for {
		q := url.Values{"kind": {string(core.KindPrompt)}, "name": {name}, "limit": {"500"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page struct {
			Changes    []core.Change `json:"changes"`
			NextCursor string        `json:"next_cursor"`
		}
		if err := b.send(ctx, localRequest{Method: "GET", Path: "/admin/v1/changes", Query: q}, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Changes...)
		if page.NextCursor == "" {
			return out, nil
		}
		cursor = page.NextCursor
	}
}

func (b *bobrTarget) Get(ctx context.Context, kind core.Kind, name string) (int64, json.RawMessage, bool, error) {
	var obj core.Object
	err := b.send(ctx, localRequest{Method: "GET", Path: objectsPath(kind, name)}, &obj)
	var answer *bobrAnswer
	if errors.As(err, &answer) && answer.status == 404 {
		return 0, nil, false, nil
	}
	if err != nil {
		return 0, nil, false, err
	}
	return obj.Version, obj.Spec, true, nil
}

func (b *bobrTarget) Put(ctx context.Context, kind core.Kind, name string, spec any, expected *int64, reason string, origin *promptimport.Origin) (int64, bool, bool, error) {
	body, err := json.Marshal(struct {
		Spec     any    `json:"spec"`
		Expected *int64 `json:"expected_version,omitempty"`
	}{spec, expected})
	if err != nil {
		return 0, false, false, err
	}
	header := map[string]string{core.HeaderReason: reason}
	if b.onBehalfOf != "" {
		header[core.HeaderOnBehalf] = b.onBehalfOf
	}
	if origin != nil {
		header[core.HeaderOriginAt] = origin.At.UTC().Format(time.RFC3339Nano)
		if origin.By != "" {
			header[core.HeaderOriginBy] = origin.By
		}
	}
	var answer struct {
		Object core.Object  `json:"object"`
		Change *core.Change `json:"change"`
		Error  struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	err = b.send(ctx, localRequest{Method: "PUT", Path: objectsPath(kind, name), Header: header, Body: body}, &answer)
	var refused *bobrAnswer
	if origin != nil && errors.As(err, &refused) && bytes.Contains(refused.body, []byte(core.HeaderOriginAt)) {
		switch refused.status {
		case http.StatusForbidden: // a key below admin
			return 0, false, false, promptimport.ErrOriginRefused
		case http.StatusBadRequest: // after bobr's now: a clock ahead of bobr's
			return 0, false, false, promptimport.ErrOriginTime
		}
	}
	if err != nil {
		return 0, false, false, err
	}
	// A bobr older than origins ignores the headers: its change comes back with no origin. bobr trims the author, so
	// only that both came back counts, not that the author is byte for byte the one sent.
	kept := origin != nil && answer.Change != nil && answer.Change.OriginAt != nil && answer.Change.OriginBy != ""
	return answer.Object.Version, answer.Error.Code != "no_change", kept, nil
}

// SetOrigin stamps a change written with no origin: PATCH /admin/v1/changes/{id}/origin, which needs an admin key.
func (b *bobrTarget) SetOrigin(ctx context.Context, changeID int64, o promptimport.Origin) error {
	body, err := json.Marshal(struct {
		At time.Time `json:"origin_at"`
		By string    `json:"origin_by,omitempty"`
	}{o.At.UTC(), o.By})
	if err != nil {
		return err
	}
	var ch core.Change
	err = b.send(ctx, localRequest{Method: "PATCH", Path: "/admin/v1/changes/" + strconv.FormatInt(changeID, 10) + "/origin", Body: body}, &ch)
	var answer *bobrAnswer
	if !errors.As(err, &answer) {
		return err
	}
	switch answer.status {
	case http.StatusForbidden:
		return promptimport.ErrOriginRefused
	case http.StatusBadRequest:
		if bytes.Contains(answer.body, []byte("origin_at")) { // after bobr's now: a clock ahead of bobr's
			return promptimport.ErrOriginTime
		}
	case http.StatusConflict: // another import stamped it first
		return promptimport.ErrOriginSet
	case http.StatusNotFound, http.StatusMethodNotAllowed: // a bobr older than origins, with no route for them
		return promptimport.ErrOriginUnsupported
	}
	return err
}
