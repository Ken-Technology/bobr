// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/cli"
)

// contractArgs holds the arguments TestCLIContract runs a command with, keyed by its words, when the
// sample values contractLine makes do not build. Add an entry when a new command needs one.
var contractArgs = map[string][]string{
	// The change id must be a positive number.
	"audit revert": {"7"},
	// The change set id must be a positive number too.
	"audit set": {"7"},
	// So must the id of the set audit undo-set undoes.
	"audit undo-set": {"7"},
	// op set needs at least one setting to change.
	"op set": {"support.reply", "--model", "small-2", "--reason", "test"},
	// The generic object commands need a kind, and set needs a JSON object.
	"get":    {"model", "small-1"},
	"list":   {"model"},
	"set":    {"model", "small-1", "--patch", `{"price":{"input":2}}`, "--reason", "test"},
	"delete": {"group", "billing", "--reason", "test"},
	"revert": {"model", "small-1"},
	"refs":   {"model", "small-1"},
	// catalog show needs an identity, <lab>/<model>.
	"catalog show": {"acme/swift-2"},
	// upstream set needs a known kind and rule.
	"upstream set": {"price_change", "auto"},
	// model import needs a <lab>/<model> identity and plain vendor names.
	"model import": {"swift-1", "acme/swift-1", "--tier", "fake-a", "--reason", "test"},
	// The trace link must hold {trace_id}.
	"otel trace-url": {"http://localhost:16686/trace/{trace_id}", "--reason", "test"},
	// ab ramp needs weights as name=weight pairs.
	"ab ramp": {"draft-concise", "--weights", "default=50,concise=50"},
	// variant set needs a weight or a setting to change.
	"variant set": {"support.reply", "concise", "--weight", "10"},
	// The notice id must be a positive number.
	"notice show": {"7"},
	// query needs a measure (or a view).
	"query": {"--measure", "calls"},
	// view save needs a measure.
	"view save": {"errs", "--measure", "calls"},
	// alert mute needs a duration from 1m to 30d.
	"alert mute": {"support-errors", "--for", "1h", "--reason", "test"},
	// batch add's --rows is JSONL, which contractFile, a registry file, is not.
	"batch add": {"sample-1", "--rows", "testdata/batch-rows.jsonl"},
	// batch plan's --rows is JSONL too.
	"batch plan": {"--rows", "testdata/batch-rows.jsonl", "--op", "support.summarize", "--within", "24h"},
	// channel set needs a valid type, and a webhook needs a URL.
	"channel set": {"hook", "--type", "webhook", "--url", "http://127.0.0.1:9/hook", "--reason", "test"},
	// otel replay's --since must be a time or a duration.
	"otel replay": {"local", "--since", "1h"},
	// prompts: prompt set needs one of --text and --file. The name has no / so the --curl check finds the path.
	"prompt set": {"support-a", "--text", "Hi {{name}}"},
	// prompt check takes a version number as its second word. The name has no / so the --curl check finds the path.
	"prompt check": {"support-a", "3"},
	// outcome add needs exactly one subject.
	"outcome add": {"--name", "reply", "--unit", "u0001"},
	// adapters: vendor add needs --adapter and --base-url, or a --preset.
	"vendor add": {"sample-1", "--preset", "groq"},
	// cache purge needs exactly one of --op, --tenant and --all.
	"cache purge": {"--all", "--reason", "test"},
	// traces settings needs at least one setting to change.
	"traces settings": {"--sample", "0.5", "--reason", "test"},
	// traces send's --since must be a time or a duration; traces delete needs a trace id or a filter.
	"traces send":   {"local", "--since", "1h"},
	"traces delete": {"0af7651916cd43dd8448eb211c80319c", "--reason", "test"},

	"cache simulate": {"--op", "support.reply", "--lever", "ttl=long"},
	// rename-many needs a kind and OLD=NEW pairs.
	"rename-many": {"operation", "--pair", "support.reply=support.answer", "--reason", "test"},
}

// contractFile is a registry file TestCLIContract writes, which contractLine passes for a File argument
// (apply's), since the sample value names no file.
var contractFile string

// contractNotAudited names each command that sends a request other than GET without being a Write
// command (so it has no --dry-run), with the reason. Add one only for a request that changes no config,
// like posting ledger rows.
var contractNotAudited = map[string]string{
	"otel test":   "sends one test span to the exporter; changes nothing",
	"query":       "runs a read-only analytics query; changes nothing",
	"outcome add": "posts a business outcome, which is data like a ledger row; changes no config",
	// prompts
	"prompt check": "runs the promotion checks and writes nothing",

	"explain cost":   "runs a read-only query: it changes no config",
	"explain cache":  "runs a read-only query: it changes no config",
	"explain errors": "runs a read-only query: it changes no config",

	// batch: the job commands.
	"batch create": "a batch job is not registry config: the job routes have no dry run",
	"batch add":    "a batch job is not registry config: the job routes have no dry run",
	"batch start":  "a batch job is not registry config: the job routes have no dry run",
	"batch close":  "a batch job is not registry config: the job routes have no dry run",
	"batch cancel": "a batch job is not registry config: the job routes have no dry run",
	"batch plan":   "a plan changes nothing: the route has no dry run",

	"otel replay": "exports stored calls again: it changes no config",
	"traces send": "exports stored traces again: it changes no config",

	// observability: the channels.
	"channel test": "sends a test notification to the channel: it changes no config",

	// observability: saved views.
	"view save":   "a saved view is not config: it changes no call and has no audit row",
	"view delete": "a saved view is not config: it changes no call and has no audit row",

	// prompts task 10
	"prompt render": "renders a prompt and writes nothing",

	// adapters task 07
	"vendor test": "runs a mapped vendor's samples; changes nothing and calls no vendor",

	"cache predict":  "predicts from recorded calls and changes nothing",
	"cache refresh":  "computes prediction rows, which are derived state: no change row and no dry run",
	"cache simulate": "simulates plans on recorded calls and changes nothing",

	"cache plan compute": "runs the planner now: a plan is derived state, with no change row and no dry run",
}

// budgets 07: budget preview needs a JSON spec and budget recount a reason; both post without being Write commands.
func init() {
	contractArgs["budget preview"] = []string{"--spec", `{"limit":1}`}
	contractArgs["budget recount"] = []string{"b1", "--reason", "test"}
	contractNotAudited["budget recount"] = "recounts a budget's counter from the ledger; it changes no config and writes no change row"
	contractNotAudited["budget preview"] = "posts a spec to replay over the ledger; it reads only"
}

// quota set needs a caller or a tenant.
func init() {
	contractArgs["quota set"] = []string{"--caller", "ci-bot", "--limit-usd", "50", "--at-limit", "block"}
}

// observability 13: analytics rebuild posts without being a Write command, and its --since must be a time or a duration.
func init() {
	contractArgs["analytics rebuild"] = []string{"--since", "1h"}
	contractNotAudited["analytics rebuild"] = "recomputes the rollups from the ledger: it changes no config"
}

// evals 14: label enqueue needs exactly one source, and it posts without being a Write command.
func init() {
	contractArgs["label enqueue"] = []string{"--rubric", "helpful", "--from-run", "sample-1"}
	contractNotAudited["label enqueue"] = "adds label queue items; changes no config"
}

// evals 15: judge calibrate posts without being a Write command.
func init() {
	contractNotAudited["judge calibrate"] = "starts a calibration run; changes no config"
}

// evals 22: score add posts a score on a call without being a Write command.
func init() {
	contractNotAudited["score add"] = "posts a score on a call, which is data like an outcome: it changes no config"
	contractNotAudited["score delete"] = "withdraws a score an app posted, which is data: it changes no config"
}

// evals 13: eval backfill's --since must be a time ago or a time, and it posts without being a Write command.
func init() {
	contractArgs["eval backfill"] = []string{"--suite", "sample-1", "--since", "1h"}
	contractNotAudited["eval backfill"] = "starts a run; changes no config"
}

// observability 51: a comment command needs one target, and add and delete send without being Write commands.
func init() {
	contractArgs["comment add"] = []string{"--trace", "0af7651916cd43dd8448eb211c80319c", "--text", "sample-1"}
	contractArgs["comment list"] = []string{"--trace", "0af7651916cd43dd8448eb211c80319c"}
	contractNotAudited["comment add"] = "a comment is a note on a trace, not config: it has no change row and no dry run"
	contractNotAudited["comment delete"] = "a comment is a note on a trace, not config: it has no change row and no dry run"
}

// prompts 14: prompt run needs --op or --model, and it posts without being a Write command. The name has no /
// so the --curl check finds the path.
func init() {
	contractArgs["prompt run"] = []string{"support-a", "--op", "support.reply"}
	contractNotAudited["prompt run"] = "makes calls through the gateway as test spend and writes no registry object"
}

// audit origin needs a positive change id and an RFC 3339 time, and it patches without being a Write command.
func init() {
	contractArgs["audit origin"] = []string{"7", "--at", "2025-03-01T10:00:00Z"}
	contractNotAudited["audit origin"] = "stamps when and by whom a change's version was first made, once: it changes " +
		"no config, so it has no dry run, and the route writes its origin change with a set reason"
}

type contractRequest struct {
	Method string
	Path   string
	Query  url.Values
}

// contractServer answers every request with one status and body, and records each request.
type contractServer struct {
	URL    string
	mu     sync.Mutex
	seen   []contractRequest
	status int
	body   string
}

func contractStartServer(t *testing.T) *contractServer {
	s := &contractServer{status: http.StatusOK, body: `{"ok": true}`}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = append(s.seen, contractRequest{r.Method, r.URL.Path, r.URL.Query()})
		status, body := s.status, s.body
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(hs.Close)
	s.URL = hs.URL
	return s
}

// answer sets the answer to every later request and forgets the requests seen so far.
func (s *contractServer) answer(status int, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.body, s.seen = status, body, nil
}

func (s *contractServer) requests() []contractRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.seen)
}

// contractStdin fails the test when the CLI reads standard input: bobr never prompts.
type contractStdin struct {
	t    *testing.T
	line string
}

func (s contractStdin) Read([]byte) (int, error) {
	s.t.Errorf("bobr %s read standard input; only an argument given as - may", s.line)
	return 0, io.EOF
}

// contractRun runs bobr in-process against url, with a key, an empty home and a stdin that must not be read.
func contractRun(t *testing.T, url string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	env := map[string]string{"BOBR_URL": url, "BOBR_KEY": "bobr_contract", "HOME": t.TempDir()}
	var out, errOut bytes.Buffer
	code = cli.Main(context.Background(), cli.Env{
		Args: args, Getenv: func(k string) string { return env[k] },
		Stdin: contractStdin{t, strings.Join(args, " ")}, Stdout: &out, Stderr: &errOut, Version: "test",
	})
	return out.String(), errOut.String(), code
}

// contractJSON fails unless stdout is exactly one JSON object, and returns it.
func contractJSON(t *testing.T, what, stdout string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("%s: stdout is not one JSON object: %v\nstdout: %q", what, err, stdout)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		t.Fatalf("%s: stdout holds more than one JSON value: %q", what, stdout)
	}
	return v
}

// contractErrorCode is error.code of a JSON answer, or "".
func contractErrorCode(v map[string]any) string {
	e, _ := v["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

// observability 50: score add and score list name exactly one target, so no flag of theirs is required.
func init() {
	contractArgs["score add"] = []string{"--call", "sample-1", "--name", "sample-1"}
	contractArgs["score list"] = []string{"--call", "sample-1"}
	contractArgs["score delete"] = []string{"sample-1"} // its id is optional, given --external-id
}

// contractWith returns line with more words after it, without touching line.
func contractWith(line []string, more ...string) []string {
	return append(slices.Clone(line), more...)
}

// contractLine is a command line for c: its words, a positional value, and every required flag with
// a sample value of its kind. skip leaves out the required flag of that name.
func contractLine(c catalog.Command, skip string) []string {
	if a, ok := contractArgs[strings.Join(c.Path, " ")]; ok && skip == "" {
		return contractWith(c.Path, a...)
	}
	line := slices.Clone(c.Path)
	var flags []string
	for _, a := range c.AllArgs() {
		if !a.Required || a.Name == skip {
			continue
		}
		sample := "sample-1"
		if a.File {
			sample = contractFile
		}
		if a.Positional {
			line = append(line, sample)
			continue
		}
		switch a.Kind {
		case catalog.ArgBool:
			flags = append(flags, "--"+a.Name)
		case catalog.ArgInt:
			flags = append(flags, "--"+a.Name, "3")
		case catalog.ArgFloat:
			flags = append(flags, "--"+a.Name, "1.5")
		case catalog.ArgList:
			flags = append(flags, "--"+a.Name, "a=b")
		default:
			flags = append(flags, "--"+a.Name, sample)
		}
	}
	return append(line, flags...)
}

// contractHasStdin reports whether c takes an argument from standard input: --curl refuses such a command.
func contractHasStdin(c catalog.Command) bool {
	return slices.ContainsFunc(c.AllArgs(), func(a catalog.Arg) bool { return a.Stdin })
}

// contractDeadURL is a URL where nothing listens.
func contractDeadURL(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return "http://" + addr
}

// TestCLIContract holds every command in the catalog to four promises: --json prints exactly one JSON
// value on stdout whatever happens, every write has a dry run, nothing reads standard input unasked,
// and the exit codes are the documented ones. It also checks --curl.
func TestCLIContract(t *testing.T) {
	contractFile = filepath.Join(t.TempDir(), "registry.yaml")
	if err := os.WriteFile(contractFile, []byte("kind: group\nname: billing\nspec:\n  owners: [team-a]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// cache predict's --requests is JSON Lines: one request per line.
	predictFile := filepath.Join(t.TempDir(), "run.jsonl")
	if err := os.WriteFile(predictFile, []byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	contractArgs["cache predict"] = []string{"--op", "support.reply", "--requests", predictFile}
	billsFile := filepath.Join(filepath.Dir(contractFile), "bills.csv")
	if err := os.WriteFile(billsFile, []byte("vendor,day,amount_usd\nfake-a,2026-11-01,1.5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	contractArgs["bills import"] = []string{billsFile, "--reason", "test"}
	// audit write-set reads a JSON body, which contractFile, a YAML registry file, is not.
	setFile := filepath.Join(filepath.Dir(contractFile), "writes.json")
	if err := os.WriteFile(setFile, []byte(`{"writes": [{"kind": "group", "name": "billing", "spec": {}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	contractArgs["audit write-set"] = []string{setFile}
	srv := contractStartServer(t)
	dead := contractDeadURL(t)
	for _, c := range catalog.All() {
		words := strings.Join(c.Path, " ")
		// okExit is the exit code of a 2xx answer: the command's Exit picks it, so a check may answer 8 for a
		// body it cannot read, such as {"ok": true}, instead of passing on it.
		okExit := func(body string) int {
			if c.Exit == nil {
				return cli.ExitOK
			}
			return c.Exit([]byte(body))
		}
		t.Run(catalog.ToolName(c), func(t *testing.T) {
			line := contractLine(c, "")

			out, _, code := contractRun(t, srv.URL, contractWith(c.Path, "--help")...)
			if code != cli.ExitOK || !strings.Contains(out, "--json") || !strings.Contains(out, "--curl") || (c.Write && !strings.Contains(out, "--dry-run")) {
				t.Errorf("bobr %s --help: exit %d, stdout %q; want exit 0 naming --json and --curl (and --dry-run on a write)", words, code, out)
			}

			srv.answer(http.StatusOK, `{"ok": true}`)
			out, errOut, code := contractRun(t, srv.URL, contractWith(line, "--json")...)
			if code != okExit(`{"ok": true}`) {
				t.Fatalf("bobr %s --json: exit %d, want %d, stderr %q; if the sample values do not build, add %q to contractArgs",
					strings.Join(line, " "), code, okExit(`{"ok": true}`), errOut, words)
			}
			contractJSON(t, words+" --json", out)
			reqs := srv.requests()
			if len(reqs) != 1 {
				t.Fatalf("bobr %s sent %d requests, want 1", words, len(reqs))
			}

			if reqs[0].Method != http.MethodGet && !c.Write {
				if _, ok := contractNotAudited[words]; !ok {
					t.Errorf("bobr %s sends %s %s but is not a Write command, so it has no --dry-run: mark it Write, or add it to contractNotAudited with the reason",
						words, reqs[0].Method, reqs[0].Path)
				}
			}
			if c.Write {
				srv.answer(http.StatusOK, `{"ok": true}`)
				out, _, code = contractRun(t, srv.URL, contractWith(line, "--dry-run", "--json")...)
				contractJSON(t, words+" --dry-run --json", out)
				reqs = srv.requests()
				if code != okExit(`{"ok": true}`) || len(reqs) != 1 || reqs[0].Query.Get("dry_run") != "true" {
					t.Errorf("bobr %s --dry-run: exit %d, requests %+v; want exit %d and one request with dry_run=true",
						words, code, reqs, okExit(`{"ok": true}`))
				}
			}

			srv.answer(http.StatusOK, `{"changed": false}`)
			if out, _, code = contractRun(t, srv.URL, contractWith(line, "--json")...); code != okExit(`{"changed": false}`) {
				t.Errorf("bobr %s on a no_change answer: exit %d, want %d", words, code, okExit(`{"changed": false}`))
			}
			contractJSON(t, words+" on a no_change answer", out)

			for _, a := range []struct {
				status int
				code   string
				exit   int
			}{
				{http.StatusBadRequest, "invalid", cli.ExitAPI},
				{http.StatusUnauthorized, "unauthorized", cli.ExitConfig},
				{http.StatusNotFound, "not_found", cli.ExitAPI},
				{http.StatusTooManyRequests, "limited", cli.ExitAPIRetry},
				{http.StatusInternalServerError, "internal", cli.ExitAPIRetry},
			} {
				srv.answer(a.status, `{"error": {"code": "`+a.code+`", "message": "boom"}}`)
				out, _, code = contractRun(t, srv.URL, contractWith(line, "--json")...)
				if got := contractErrorCode(contractJSON(t, fmt.Sprintf("%s on a %d", words, a.status), out)); code != a.exit || got != a.code {
					t.Errorf("bobr %s on a %d: exit %d, error code %q; want %d and %s", words, a.status, code, got, a.exit, a.code)
				}
			}

			out, _, code = contractRun(t, dead, contractWith(line, "--json")...)
			if got := contractErrorCode(contractJSON(t, words+" with no server", out)); code != cli.ExitNetwork || got != cli.CodeUnreachable {
				t.Errorf("bobr %s with no server: exit %d, error code %q; want 4 and unreachable", words, code, got)
			}

			srv.answer(http.StatusOK, `{"ok": true}`)
			out, _, code = contractRun(t, srv.URL, contractWith(line, "--curl", "--json")...)
			if contractHasStdin(c) {
				if got := contractErrorCode(contractJSON(t, words+" --curl", out)); code != cli.ExitUsage || got != cli.CodeUsage {
					t.Errorf("bobr %s --curl: exit %d, error code %q; want 2 and usage, since it takes a secret", words, code, got)
				}
			} else {
				curl, _ := contractJSON(t, words+" --curl", out)["curl"].(string)
				if code != cli.ExitOK || !strings.HasPrefix(curl, "curl ") || !strings.Contains(curl, reqs[0].Path) || strings.Contains(curl, "bobr_contract") {
					t.Errorf("bobr %s --curl: exit %d, curl %q; want 0 and a curl line for %s without the key", words, code, curl, reqs[0].Path)
				}
			}
			if n := len(srv.requests()); n != 0 {
				t.Errorf("bobr %s --curl sent %d requests, want 0", words, n)
			}

			srv.answer(http.StatusOK, `{"ok": true}`)
			out, _, code = contractRun(t, srv.URL, contractWith(line, "--no-such-flag", "--json")...)
			if got := contractErrorCode(contractJSON(t, words+" with an unknown flag", out)); code != cli.ExitUsage || got != cli.CodeUsage {
				t.Errorf("bobr %s with an unknown flag: exit %d, error code %q; want 2 and usage", words, code, got)
			}
			for _, a := range c.AllArgs() {
				if !a.Required || a.Positional || a.Default != "" {
					continue
				}
				out, _, code = contractRun(t, srv.URL, contractWith(contractLine(c, a.Name), "--json")...)
				if got := contractErrorCode(contractJSON(t, words+" without --"+a.Name, out)); code != cli.ExitUsage || got != cli.CodeUsage {
					t.Errorf("bobr %s without --%s: exit %d, error code %q; want 2 and usage", words, a.Name, code, got)
				}
			}
			if n := len(srv.requests()); n != 0 {
				t.Errorf("bobr %s sent %d requests on usage errors, want 0", words, n)
			}
		})
	}
}

// TestCLIContractLocalCommands checks that help --json lists every command, and holds every local
// command it lists to the same promises.
func TestCLIContractLocalCommands(t *testing.T) {
	srv := contractStartServer(t)

	out, _, code := contractRun(t, srv.URL, "help", "--json")
	doc := contractJSON(t, "help --json", out)
	if codes, _ := doc["exit_codes"].([]any); code != cli.ExitOK || len(codes) != 9 {
		t.Errorf("help --json: exit %d, exit_codes %v; want 0 and nine codes", code, doc["exit_codes"])
	}
	mcp := map[string]bool{} // listed command -> its "mcp" value
	var local []string
	cmds, _ := doc["commands"].([]any)
	for _, c := range cmds {
		m, _ := c.(map[string]any)
		ws, _ := m["words"].([]any)
		var words []string
		for _, w := range ws {
			s, _ := w.(string)
			words = append(words, s)
		}
		isTool, _ := m["mcp"].(bool)
		mcp[strings.Join(words, " ")] = isTool
		if !isTool {
			local = append(local, strings.Join(words, " "))
		}
	}
	for _, c := range catalog.All() {
		if isTool, ok := mcp[strings.Join(c.Path, " ")]; !ok || isTool != !c.CLIOnly {
			t.Errorf("help --json: catalog command %q listed %v, mcp %v; want listed with mcp %v", strings.Join(c.Path, " "), ok, isTool, !c.CLIOnly)
		}
	}
	for _, w := range []string{"help", "init", "schema", "serve", "version"} {
		if isTool, ok := mcp[w]; !ok || isTool {
			t.Errorf("help --json: local command %q listed %v, mcp %v; want listed with mcp false", w, ok, isTool)
		}
	}

	out, _, code = contractRun(t, srv.URL, "schema", "--json")
	if code != cli.ExitOK || !reflect.DeepEqual(contractJSON(t, "schema --json", out), doc) {
		t.Errorf("schema --json: exit %d; want 0 and the same object as help --json", code)
	}

	// Every local command: help on stdout, and a usage error in JSON.
	for _, w := range local {
		line := strings.Fields(w)
		if out, _, code = contractRun(t, srv.URL, contractWith(line, "--help")...); code != cli.ExitOK || out == "" {
			t.Errorf("bobr %s --help: exit %d, stdout %q; want 0 and help on stdout", w, code, out)
		}
		out, _, code = contractRun(t, srv.URL, contractWith(line, "--no-such-flag", "--json")...)
		if got := contractErrorCode(contractJSON(t, w+" with an unknown flag", out)); code != cli.ExitUsage || got != cli.CodeUsage {
			t.Errorf("bobr %s with an unknown flag: exit %d, error code %q; want 2 and usage", w, code, got)
		}
	}
	if n := len(srv.requests()); n != 0 {
		t.Errorf("local commands sent %d requests on --help and usage errors, want 0", n)
	}

	out, _, code = contractRun(t, srv.URL, "version", "--json")
	if code != cli.ExitOK || contractJSON(t, "version --json", out)["version"] != "test" {
		t.Errorf("version --json: exit %d, stdout %q", code, out)
	}

	srv.answer(http.StatusCreated, `{"project": "demo", "key": "bobr_contract"}`)
	out, _, code = contractRun(t, srv.URL, "init", "--project", "demo", "--json")
	if code != cli.ExitOK || contractJSON(t, "init --json", out)["key"] != "bobr_contract" {
		t.Errorf("init --json: exit %d, stdout %q", code, out)
	}

	for _, line := range [][]string{{"init", "--json"}, {"nope", "--json"}, {"version", "extra", "--json"}} {
		out, _, code = contractRun(t, srv.URL, line...)
		if got := contractErrorCode(contractJSON(t, strings.Join(line, " "), out)); code != cli.ExitUsage || got != cli.CodeUsage {
			t.Errorf("bobr %s: exit %d, error code %q; want 2 and usage", strings.Join(line, " "), code, got)
		}
	}

	_, errOut, code := contractRun(t, srv.URL)
	if code != cli.ExitUsage || !strings.Contains(errOut, "Exit codes") {
		t.Errorf("bobr with no arguments: exit %d; want 2 and the exit codes in the usage", code)
	}
}

// contractRunWith runs bobr in-process with exactly env as its environment and a stdin that must not be read.
func contractRunWith(t *testing.T, env map[string]string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = cli.Main(context.Background(), cli.Env{
		Args: args, Getenv: func(k string) string { return env[k] },
		Stdin: contractStdin{t, strings.Join(args, " ")}, Stdout: &out, Stderr: &errOut, Version: "test",
	})
	return out.String(), errOut.String(), code
}

// TestCLIContractDetails checks the cases the per-command loop does not reach: the spellings of --json,
// answers that are not JSON, the quoting of --curl, a config that names another server, a key init cannot
// save, serve and -h under --json.
func TestCLIContractDetails(t *testing.T) {
	srv := contractStartServer(t)

	// Every spelling the flag package takes for a bool, and --json=false, which asks for text.
	for _, w := range []string{"-json", "--json", "-json=true", "--json=true"} {
		out, _, code := contractRun(t, srv.URL, "group", "add", "support", "--no-such-flag", w)
		if got := contractErrorCode(contractJSON(t, "group add "+w, out)); code != cli.ExitUsage || got != cli.CodeUsage {
			t.Errorf("group add --no-such-flag %s: exit %d, error code %q", w, code, got)
		}
	}
	out, errOut, code := contractRun(t, srv.URL, "group", "add", "support", "--no-such-flag", "--json=false")
	if code != cli.ExitUsage || out != "" || !strings.HasPrefix(errOut, "bobr group add: flag provided but not defined: -no-such-flag\n\nUsage: ") {
		t.Errorf("--json=false: exit %d, stdout %q, stderr %q; want the text usage error", code, out, errOut)
	}
	// A --json after an unexpected word still counts, though the flag parser stops at the word.
	out, _, code = contractRun(t, srv.URL, "op", "show", "support.reply", "extra", "--json")
	if got := contractErrorCode(contractJSON(t, "op show with an extra word", out)); code != cli.ExitUsage || got != cli.CodeUsage {
		t.Errorf("op show support.reply extra --json: exit %d, error code %q", code, got)
	}

	// An error answer that is not JSON, like a proxy's page: one JSON value, the exit code of its status.
	srv.answer(http.StatusBadGateway, "<html>Bad Gateway</html>")
	out, errOut, code = contractRun(t, srv.URL, "status", "--json")
	v := contractJSON(t, "status on an HTML 502", out)
	if msg, _ := v["error"].(map[string]any)["message"].(string); code != cli.ExitAPIRetry || contractErrorCode(v) != cli.CodeHTTP ||
		msg != "HTTP 502: <html>Bad Gateway</html>" || errOut != "" {
		t.Errorf("status --json on an HTML 502: exit %d, %v, stderr %q", code, v, errOut)
	}
	if out, errOut, code = contractRun(t, srv.URL, "status"); code != cli.ExitAPIRetry || out != "" || errOut != "error: HTTP 502: <html>Bad Gateway</html>\n" {
		t.Errorf("status on an HTML 502: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	// A success whose body is not JSON cannot be printed as JSON: a local error.
	srv.answer(http.StatusOK, "not json")
	out, _, code = contractRun(t, srv.URL, "op", "show", "support.reply", "--json")
	if got := contractErrorCode(contractJSON(t, "op show on a body that is not JSON", out)); code != cli.ExitError || got != cli.CodeLocal {
		t.Errorf("op show --json on a body that is not JSON: exit %d, error code %q", code, got)
	}

	// --curl quotes every value for the shell and names the key only as $BOBR_KEY.
	srv.answer(http.StatusOK, `{"ok": true}`)
	out, _, code = contractRun(t, srv.URL, "group", "add", "it's", "--owner", "a b", "--on-behalf-of", "QX-1", "--note", "it's new", "--curl")
	want := `curl -sS -X PUT '` + srv.URL + `/admin/v1/objects/group/it%27s' -H "Authorization: Bearer $BOBR_KEY" ` +
		`-H 'X-Bobr-On-Behalf-Of: QX-1' -H 'X-Bobr-Reason: it'\''s new' ` +
		`-H 'Content-Type: application/json' --data-binary '{"expected_version":0,"spec":{"owners":["a b"]}}'` + "\n"
	if code != cli.ExitOK || out != want {
		t.Errorf("group add --curl: exit %d\n got %q\nwant %q", code, out, want)
	}
	if n := len(srv.requests()); n != 0 {
		t.Errorf("--curl sent %d requests, want 0", n)
	}

	// A saved key for another server and no BOBR_KEY: no usable config, exit 3, nothing sent.
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".config", "bobr"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "bobr", "config.json"), []byte(`{"url": "http://saved.example.com", "key": "bobr_saved"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	srv.answer(http.StatusOK, `{"ok": true}`)
	out, errOut, code = contractRunWith(t, map[string]string{"BOBR_URL": srv.URL, "HOME": home}, "status", "--json")
	if got := contractErrorCode(contractJSON(t, "status with a key for another server", out)); code != cli.ExitConfig || got != cli.CodeConfig || errOut != "" {
		t.Errorf("status --json with a key for another server: exit %d, error code %q, stderr %q", code, got, errOut)
	}
	if n := len(srv.requests()); n != 0 {
		t.Errorf("a config error sent %d requests", n)
	}

	// init that cannot save the key still shows it, in the one JSON value, with the error.
	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, ".config"), nil, 0o600); err != nil { // a file where the folder goes
		t.Fatal(err)
	}
	srv.answer(http.StatusCreated, `{"project": "demo", "key": "bobr_new"}`)
	out, errOut, code = contractRunWith(t, map[string]string{"BOBR_URL": srv.URL, "HOME": bad}, "init", "--project", "demo", "--json")
	v = contractJSON(t, "init that cannot save", out)
	if code != cli.ExitError || v["key"] != "bobr_new" || v["config_path"] != "" || contractErrorCode(v) != cli.CodeLocal || errOut != "" {
		t.Errorf("init --json that cannot save: exit %d, %v, stderr %q", code, v, errOut)
	}
	// init without HOME has no config file to write: a config error.
	out, _, code = contractRunWith(t, map[string]string{"BOBR_URL": srv.URL}, "init", "--project", "demo", "--json")
	if got := contractErrorCode(contractJSON(t, "init without HOME", out)); code != cli.ExitConfig || got != cli.CodeConfig {
		t.Errorf("init --json without HOME: exit %d, error code %q", code, got)
	}

	// serve takes --json; a settings error under it is a usage error in JSON.
	out, _, code = contractRunWith(t, map[string]string{}, "serve", "--json")
	if got := contractErrorCode(contractJSON(t, "serve --json without settings", out)); code != cli.ExitUsage || got != cli.CodeUsage {
		t.Errorf("serve --json without settings: exit %d, error code %q", code, got)
	}

	// -h --json is help --json.
	out, _, code = contractRun(t, srv.URL, "-h", "--json")
	if _, ok := contractJSON(t, "-h --json", out)["commands"]; code != cli.ExitOK || !ok {
		t.Errorf("-h --json: exit %d, %q", code, out)
	}
	// help --help prints the usage, as help does.
	usageOut, _, _ := contractRun(t, srv.URL, "help")
	if out, _, code = contractRun(t, srv.URL, "help", "--help"); code != cli.ExitOK || out != usageOut || !strings.Contains(out, "Exit codes") {
		t.Errorf("help --help: exit %d, stdout %q; want 0 and the usage", code, out)
	}

	// A file argument that cannot be read is a local error.
	out, errOut, code = contractRun(t, srv.URL, "apply", filepath.Join(t.TempDir(), "missing.yaml"), "--json")
	if got := contractErrorCode(contractJSON(t, "apply of a missing file", out)); code != cli.ExitError || got != cli.CodeLocal || errOut != "" {
		t.Errorf("apply --json of a missing file: exit %d, error code %q, stderr %q; want 1 and local", code, got, errOut)
	}

	// A request HTTP cannot carry is never a reason to retry. A reason of two lines is a usage error...
	srv.answer(http.StatusOK, `{"ok": true}`)
	out, _, code = contractRun(t, srv.URL, "group", "add", "support", "--reason", "switch model\nbecause of cost", "--json")
	if got := contractErrorCode(contractJSON(t, "group add with a reason of two lines", out)); code != cli.ExitUsage || got != cli.CodeUsage {
		t.Errorf("group add --reason of two lines: exit %d, error code %q; want 2 and usage", code, got)
	}
	if n := len(srv.requests()); n != 0 {
		t.Errorf("a reason of two lines sent %d requests, want 0", n)
	}
	// ...and a bobr URL that is not http:// or https:// is a config error, for a catalog command and for init.
	for _, u := range []string{"localhost:8080", "http://local host:8080"} {
		for _, line := range [][]string{{"status", "--json"}, {"init", "--project", "demo", "--json"}} {
			out, _, code = contractRunWith(t, map[string]string{"BOBR_URL": u, "BOBR_KEY": "bobr_contract", "HOME": t.TempDir()}, line...)
			if got := contractErrorCode(contractJSON(t, line[0]+" with BOBR_URL "+u, out)); code != cli.ExitConfig || got != cli.CodeConfig {
				t.Errorf("%s with BOBR_URL %q: exit %d, error code %q; want 3 and config", strings.Join(line, " "), u, code, got)
			}
		}
	}

	// A key or a bootstrap token HTTP cannot carry is the config's fault: exit 3, never a retry, and nothing sent.
	srv.answer(http.StatusOK, `{"ok": true}`)
	out, _, code = contractRunWith(t, map[string]string{"BOBR_URL": srv.URL, "BOBR_KEY": "bobr_k\x01x", "HOME": t.TempDir()}, "status", "--json")
	v = contractJSON(t, "status with a control character in BOBR_KEY", out)
	if msg, _ := v["error"].(map[string]any)["message"].(string); code != cli.ExitConfig || contractErrorCode(v) != cli.CodeConfig || !strings.Contains(msg, "BOBR_KEY") {
		t.Errorf("status --json with a control character in BOBR_KEY: exit %d, %v; want 3 and config", code, v)
	}
	keyHome := t.TempDir()
	if err := os.MkdirAll(filepath.Join(keyHome, ".config", "bobr"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keyHome, ".config", "bobr", "config.json"), []byte(`{"url": "`+srv.URL+`", "key": "bobr_k\nx"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, code = contractRunWith(t, map[string]string{"HOME": keyHome}, "status", "--json")
	if got := contractErrorCode(contractJSON(t, "status with a line break in the saved key", out)); code != cli.ExitConfig || got != cli.CodeConfig {
		t.Errorf("status --json with a line break in the saved key: exit %d, error code %q; want 3 and config", code, got)
	}
	out, _, code = contractRunWith(t, map[string]string{"BOBR_URL": srv.URL, "BOBR_BOOTSTRAP_TOKEN": "a\nb", "HOME": t.TempDir()}, "init", "--project", "demo", "--json")
	if got := contractErrorCode(contractJSON(t, "init with a line break in BOBR_BOOTSTRAP_TOKEN", out)); code != cli.ExitConfig || got != cli.CodeConfig {
		t.Errorf("init --json with a line break in BOBR_BOOTSTRAP_TOKEN: exit %d, error code %q; want 3 and config", code, got)
	}
	if n := len(srv.requests()); n != 0 {
		t.Errorf("a key or token with a control character sent %d requests, want 0", n)
	}
}

// observability 74: dataset create needs --op for a call dataset, the default subject.
func init() {
	contractArgs["dataset create"] = []string{"sample-1", "--op", "support.reply"}
}

// The inbox: dismiss posts without being a Write command.
func init() {
	contractNotAudited["inbox dismiss"] = "a dismissal hides an inbox item, which is not config: it writes no change row and has no dry run"
}
