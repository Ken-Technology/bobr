// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// The exit codes beyond ExitOK, ExitError (now: a local or internal error) and ExitUsage, in cli.go.
// Only a command that runs a check exits ExitCheckFailed or ExitUndecided.
const (
	ExitConfig   = 3 // no usable config or key, or bobr rejected the key (401)
	ExitNetwork  = 4 // no answer from bobr: refused, reset, DNS, timeout; retry
	ExitAPI      = 5 // bobr answered a 4xx other than 401 and 429, or ignored an argument (CodeUnsupported); do not retry
	ExitAPIRetry = 6 // bobr answered 429 or a 5xx; retry later

	ExitCheckFailed = 7 // a check ran and failed, such as a regression: do not retry; fix what it found
	ExitUndecided   = 8 // a check could not decide: too few samples, or what it checks gave no answer; retry later
)

// Error codes the CLI writes itself, for failures that are not an answer from the server.
const (
	CodeUsage       = "usage"       // exit 2: unknown command, unknown or missing flag, bad value, unexpected word
	CodeConfig      = "config"      // exit 3: no usable connection (config file, BOBR_URL without BOBR_KEY, HOME)
	CodeUnreachable = "unreachable" // exit 4: no answer from bobr
	CodeLocal       = "local"       // exit 1: a local step failed (standard input, printing, saving)
	// CodeUnsupported is a 2xx answer that ignored an argument, as a server older than the argument gives (exit 5):
	// catalog.Command.Check refused it.
	CodeUnsupported = "unsupported"
	// CodeHTTP is an error answer whose body is not JSON, such as a proxy's error page: bobr itself always
	// answers JSON. The exit code follows the status, as for any error answer.
	CodeHTTP = "http"
)

// Help texts of the flags every catalog command has.
const (
	jsonFlagHelp = "print the answer as JSON"
	curlFlagHelp = "print the request as a curl line and send nothing"
)

// exitFor is the exit code of an error answer: 401 is ExitConfig, 429 and 5xx ExitAPIRetry, any other ExitAPI.
func exitFor(status int) int {
	switch {
	case status == http.StatusUnauthorized:
		return ExitConfig
	case status == http.StatusTooManyRequests || status >= 500:
		return ExitAPIRetry
	}
	return ExitAPI
}

// jsonWanted reports whether args ask for JSON (--json, -json, --json=true or -json=true), read before the
// flags are parsed, so a usage error can answer in JSON too. "--json=false" is false. As for the flag
// package, the last of several wins.
func jsonWanted(args []string) bool {
	want := false
	for _, a := range args {
		if on, ok := jsonFlagValue(a); ok {
			want = on
		}
	}
	return want
}

// jsonFlagValue reads one word as the json flag: ok is false when the word is another word, and on is
// the value it sets. A value the flag package refuses is false: that word is a usage error anyway.
func jsonFlagValue(word string) (on, ok bool) {
	name, value, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(word, "-"), "-"), "=")
	if !strings.HasPrefix(word, "-") || name != "json" {
		return false, false
	}
	if !hasValue {
		return true, true
	}
	on, _ = strconv.ParseBool(value)
	return on, true
}

// failBody is the one JSON value of a failure that is not an answer from the server.
type failBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// fail reports a failure that is not an answer from the server and returns exit. Under JSON it prints
// {"error": {"code": code, "message": message}} on stdout, and for a usage error help on stderr.
// Otherwise it prints what the CLI prints today: "error: <message>" on stderr, or for a usage error
// the message and help on stderr.
func fail(env Env, asJSON bool, exit int, code, message, help string) int {
	switch {
	case asJSON:
		writeJSONValue(env.Stdout, map[string]failBody{"error": {Code: code, Message: message}})
		if code == CodeUsage {
			fmt.Fprint(env.Stderr, help)
		}
	case code == CodeUsage:
		fmt.Fprintln(env.Stderr, message)
		if help != "" {
			fmt.Fprint(env.Stderr, "\n"+help)
		}
	default:
		fmt.Fprintf(env.Stderr, "error: %s\n", message)
	}
	return exit
}

// writeJSONValue prints a value the CLI makes itself as indented JSON, with <, > and & as they are,
// so a usage line like "<name>" reads as it does in the help.
func writeJSONValue(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// configError marks a connection failure (the config file, a saved key for another server), so localUnreachable
// can tell it from no answer. Its text is the wrapped error's, so no message moves.
type configError struct{ err error }

func (e configError) Error() string { return e.err.Error() }
func (e configError) Unwrap() error { return e.err }

// urlProblem says why u cannot be where bobr is, or "" when it can: bobr is reached over http:// or https://.
// Without the check a URL like "localhost:8080" fails only inside the HTTP client, as if bobr were down.
func urlProblem(u string) string {
	if p, err := url.Parse(u); err == nil && (p.Scheme == "http" || p.Scheme == "https") && p.Host != "" {
		return ""
	}
	return fmt.Sprintf("bobr URL %q (BOBR_URL or the config file) is not an http:// or https:// URL", u)
}

// headerProblem says which header HTTP cannot carry, or "": a value with a line break or another control
// character, such as a --reason of two lines. The headers are checked by name, so the answer is stable.
func headerProblem(h map[string]string) string {
	for _, name := range slices.Sorted(maps.Keys(h)) {
		if strings.ContainsFunc(h[name], func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }) {
			return name + " cannot hold a line break or another control character"
		}
	}
	return ""
}

// answerJSONError is nil when body is one JSON value or empty (printed as {}), else why it is not JSON.
func answerJSONError(body []byte) error {
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	var v any
	return json.Unmarshal(body, &v)
}

// httpAnswerText is an error answer that carries no error code, as one line: "HTTP 502: <body>", cut to 200 bytes.
func httpAnswerText(status int, body []byte) string {
	text := strings.TrimSpace(string(body))
	if len(text) > 200 {
		text = text[:200] + "..."
	}
	return fmt.Sprintf("HTTP %d: %s", status, text)
}

// curlLine is req as one shell line: curl -sS -X <method> '<url><path>?<query>', each header as -H '<name>: <value>',
// the key as -H "Authorization: Bearer $BOBR_KEY" (never the key itself), and the JSON body as --data-binary '<json>'
// with Content-Type: application/json. Like send, it names the key only when connection found one.
// A single quote inside a value is written as
//
//	'\''
func curlLine(c conn, req catalog.Request) string {
	u := c.url + req.Path
	if len(req.Query) > 0 {
		u += "?" + req.Query.Encode()
	}
	parts := []string{"curl", "-sS", "-X", req.Method, curlQuote(u)}
	if c.key != "" {
		parts = append(parts, "-H", `"Authorization: Bearer $BOBR_KEY"`)
	}
	names := make([]string, 0, len(req.Header))
	for k := range req.Header {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, k := range names {
		parts = append(parts, "-H", curlQuote(k+": "+req.Header[k]))
	}
	if req.Body != nil {
		b, _ := json.Marshal(req.Body) // as send marshals it; the catalog builds bodies Marshal takes
		parts = append(parts, "-H", curlQuote("Content-Type: application/json"), "--data-binary", curlQuote(string(b)))
	}
	return strings.Join(parts, " ")
}

// curlQuote puts s in single quotes for a POSIX shell.
func curlQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
