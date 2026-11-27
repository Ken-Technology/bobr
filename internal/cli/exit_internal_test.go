// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// exitTestServer answers GET /check/<verdict> with 200 and {"verdict": "<verdict>"}, and GET /check/refused
// with 400 and an error body, as bobr answers a bad request.
func exitTestServer(t *testing.T) string {
	t.Helper()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		verdict := strings.TrimPrefix(r.URL.Path, "/check/")
		if verdict == "refused" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error": {"code": "invalid", "message": "no such check"}}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"verdict": %q}`, verdict)
	}))
	t.Cleanup(hs.Close)
	return hs.URL
}

// readVerdict is the verdict of an answer body, or "".
func readVerdict(body []byte) string {
	var a struct {
		Verdict string `json:"verdict"`
	}
	_ = json.Unmarshal(body, &a)
	return a.Verdict
}

// exitTestCommand is a check command the test passes to runCommand and never registers, so the catalog
// stays as the other tests see it. "check <verdict>" gets /check/<verdict>. Its Exit reads "fail" as
// ExitCheckFailed, "undecided" as ExitUndecided and "config" as ExitConfig, which Exit may not answer, and
// counts its calls in *calls. Print fails on the verdict "unprintable".
func exitTestCommand(calls *int) catalog.Command {
	return catalog.Command{
		Path:    []string{"check"},
		Summary: "run a check",
		Args:    []catalog.Arg{{Name: "verdict", Kind: catalog.ArgString, Positional: true, Required: true}},
		Build: func(v catalog.Values) (catalog.Request, error) {
			return catalog.Request{Method: http.MethodGet, Path: "/check/" + v.String("verdict")}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			v := readVerdict(body)
			if v == "unprintable" {
				return errors.New("no way to print this verdict")
			}
			_, err := fmt.Fprintf(w, "verdict: %s\n", v)
			return err
		},
		Exit: func(body []byte) int {
			*calls++
			switch readVerdict(body) {
			case "fail":
				return ExitCheckFailed
			case "undecided":
				return ExitUndecided
			case "config":
				return ExitConfig // a code Exit may not answer
			}
			return ExitOK
		},
	}
}

// TestCatalogCommandExit checks that a catalog command's Exit picks the exit code of a 2xx answer once the
// answer is printed, with --json and without, that a command without Exit exits 0, and that an error
// answer, --curl and a failure to print keep their own codes and never call Exit.
func TestCatalogCommandExit(t *testing.T) {
	url := exitTestServer(t)
	for _, c := range []struct {
		args    []string
		noExit  bool // the command's Exit is nil
		noPrint bool // the command's Print is nil
		code    int
		stdout  string // a substring stdout must hold; "" means stdout must be empty
		calls   int    // how many times Exit must be called
	}{
		{args: []string{"pass"}, code: ExitOK, stdout: "verdict: pass\n", calls: 1},
		{args: []string{"fail"}, code: ExitCheckFailed, stdout: "verdict: fail\n", calls: 1},
		{args: []string{"undecided"}, code: ExitUndecided, stdout: "verdict: undecided\n", calls: 1},
		{args: []string{"fail", "--json"}, code: ExitCheckFailed, stdout: `"verdict": "fail"`, calls: 1},
		{args: []string{"undecided", "--json"}, code: ExitUndecided, stdout: `"verdict": "undecided"`, calls: 1},
		// A code Exit may not answer, such as 3, which says to fix the config, is a bug in the command: exit 1.
		{args: []string{"config"}, code: ExitError, stdout: "verdict: config\n", calls: 1},
		// Without Print, the body is printed as JSON, and Exit still picks the code.
		{args: []string{"fail"}, noPrint: true, code: ExitCheckFailed, stdout: `"verdict": "fail"`, calls: 1},
		// Without Exit, every 2xx answer exits 0, as before.
		{args: []string{"fail"}, noExit: true, code: ExitOK, stdout: "verdict: fail\n"},
		{args: []string{"undecided", "--json"}, noExit: true, code: ExitOK, stdout: `"verdict": "undecided"`},
		// An error answer exits by its status.
		{args: []string{"refused"}, code: ExitAPI},
		{args: []string{"refused", "--json"}, code: ExitAPI, stdout: `"code": "invalid"`},
		// --curl sends nothing, and a failure to print is a local error.
		{args: []string{"fail", "--curl"}, code: ExitOK, stdout: "curl -sS -X GET"},
		{args: []string{"unprintable"}, code: ExitError},
	} {
		calls := 0
		cmd := exitTestCommand(&calls)
		if c.noExit {
			cmd.Exit = nil
		}
		if c.noPrint {
			cmd.Print = nil
		}
		var out, errOut strings.Builder
		env := map[string]string{"BOBR_URL": url, "BOBR_KEY": "bobr_test", "HOME": t.TempDir()}
		code := runCommand(context.Background(), Env{Args: c.args, Getenv: func(k string) string { return env[k] },
			Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut}, cmd, c.args)
		what := fmt.Sprintf("check %q (Exit nil %v, Print nil %v)", c.args, c.noExit, c.noPrint)
		if code != c.code {
			t.Errorf("%s: exit %d, want %d\nstdout: %s\nstderr: %s", what, code, c.code, out.String(), errOut.String())
		}
		if c.stdout == "" && out.Len() > 0 || !strings.Contains(out.String(), c.stdout) {
			t.Errorf("%s: stdout %q, want %q", what, out.String(), c.stdout)
		}
		if calls != c.calls {
			t.Errorf("%s: Exit called %d times, want %d", what, calls, c.calls)
		}
		if (code == ExitOK || code == ExitCheckFailed || code == ExitUndecided) && errOut.Len() > 0 {
			t.Errorf("%s: stderr %q, want it empty", what, errOut.String())
		}
	}
}
