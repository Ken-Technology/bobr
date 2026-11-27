// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/langfuse"
	"github.com/Ken-Technology/bobr/internal/otel"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The trace acceptance, part 2 (observability task 79): steps 25 to 41 on one in-process server after the Setup
// below, which runs task 59's setup and its steps 1 and 5 to 8, posts agent-loop.json and applies the eval files.
// The fake vendors answer by examples/traces/judge-rules.json, then examples/evals/fake-rules.json. Step 42 (the
// app) is proved by the web tests named at the end of the test.

// The traces of examples/traces this part adds.
const (
	L     = "4bf92f3577b34da6a3ce929d0e0e4736" // agent-loop.json: loop-bot, twelve rounds of chat and lookup_order
	LRoot = "a3ce929d0e0e4736"                 // its root, invoke_agent loop-bot
	R     = "7a1b2c3d4e5f60718293a4b5c6d7e8f9" // agent-run-3.json: support-bot, tag vip, session sess-70
	V     = "8b9cadbecfd0e1f2031425364758697a" // agent-secret-vip.json: support.secret, tag vip

	// lfMoved is the trace id langfuse-agent.json is posted under here. Finding: task 59's langfuse-agent.json and
	// task 74's agent-loop.json carry the same trace id, L, so posting both as the steps say makes one trace of the
	// two. The Setup moves the Langfuse SDK trace to this id; every step reads it only by its session sess-50.
	lfMoved = "5bf92f3577b34da6a3ce929d0e0e4736"
)

// extraJobs runs every eval and observability job at most a second apart, as evals 28's shorten does for the eval
// loops, so the online loop, the search indexer and the summaries move within the steps' waits.
func extraJobs(p *api.Parts) {
	for i := range p.Jobs {
		if (strings.HasPrefix(p.Jobs[i].Name, "eval.") || strings.HasPrefix(p.Jobs[i].Name, "observability.")) && p.Jobs[i].Every > time.Second {
			p.Jobs[i].Every = time.Second
		}
	}
}

// putRules gives a fake vendor the judge rules of examples/traces/judge-rules.json, then the rules of
// examples/evals/fake-rules.json, in one PUT /_fake/rules (a PUT replaces the rules; the first match wins).
func putRules(t *testing.T, v *fakevendor.Vendor) {
	t.Helper()
	var all []json.RawMessage
	for _, file := range []string{"traces/judge-rules.json", "evals/fake-rules.json"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "examples", file))
		if err != nil {
			t.Fatal(err)
		}
		var list []json.RawMessage
		if err := json.Unmarshal(raw, &list); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		all = append(all, list...)
	}
	body, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest("PUT", v.URL+"/_fake/rules", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Rules int `json:"rules"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK || out.Rules != len(all) {
		t.Fatalf("PUT /_fake/rules: %d %+v %v; want 200 and %d rules", resp.StatusCode, out, err, len(all))
	}
}

// cliError runs a command with --json that must fail with exit 5 (a 4xx), and answers its error code and message.
func cliError(t *testing.T, srv *servertest.Server, key string, args ...string) (code, message string) {
	t.Helper()
	out, exit := cli(t, srv, key, append(args, "--json")...)
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if exit != 5 || json.Unmarshal([]byte(out), &e) != nil {
		t.Fatalf("bobr %s: exit %d %s, want 5 and an error", strings.Join(args, " "), exit, out)
	}
	return e.Error.Code, e.Error.Message
}

// cliGraph answers bobr traces graph id --json with args, and what it printed.
func cliGraph(t *testing.T, srv *servertest.Server, key, id string, args ...string) (core.TraceGraph, string) {
	t.Helper()
	out := mustCLI(t, srv, key, append([]string{"traces", "graph", id, "--json"}, args...)...)
	var g core.TraceGraph
	decodeJSON(t, "traces graph", out, &g)
	return g, out
}

// nodeNamed answers the graph's node of a type and name.
func nodeNamed(g core.TraceGraph, typ, name string) (core.GraphNode, bool) {
	i := slices.IndexFunc(g.Nodes, func(n core.GraphNode) bool { return n.Type == typ && n.Name == name })
	if i < 0 {
		return core.GraphNode{}, false
	}
	return g.Nodes[i], true
}

// textList answers the ids of bobr traces list --since 1h --where q, sorted, and the list.
func textList(t *testing.T, srv *servertest.Server, key, q string) ([]string, []core.TraceSummary) {
	t.Helper()
	list := traceList(t, srv, key, "--since", "1h", "--where", q)
	return traceIDs(list), list
}

func sorted(ids ...string) []string {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}

// rowCount runs one count(*) query through the store's pool.
func rowCount(t *testing.T, srv *servertest.Server, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := srv.Store.Pool().QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// waitRunDone polls bobr eval show until the run is not running, and answers it.
func waitRunDone(t *testing.T, srv *servertest.Server, id string) core.EvalRun {
	t.Helper()
	var run core.EvalRun
	waitFor(t, 2*time.Minute, "run "+id+" still running", func() bool {
		decodeJSON(t, "eval show", srv.MustCLI(t, "eval", "show", id, "--json"), &run)
		return run.Status != core.RunRunning
	})
	if run.Status != core.RunDone {
		t.Fatalf("run %s: %s (%s), want done", id, run.Status, run.StopReason)
	}
	return run
}

// runResults answers bobr eval results run --json.
func runResults(t *testing.T, srv *servertest.Server, id string) []core.EvalResult {
	t.Helper()
	var out struct {
		Results []core.EvalResult `json:"results"`
	}
	decodeJSON(t, "eval results", srv.MustCLI(t, "eval", "results", id, "--json"), &out)
	return out.Results
}

// byTrace answers the results by trace id.
func byTrace(results []core.EvalResult) map[string]core.EvalResult {
	out := map[string]core.EvalResult{}
	for _, r := range results {
		out[r.TraceID] = r
	}
	return out
}

// codeValues answers the code scores of a list by name.
func codeValues(list []core.Score) map[string]float64 {
	out := map[string]float64{}
	for _, s := range list {
		if s.Source == core.ScoreSourceCode && s.Value != nil {
			out[s.Name] = *s.Value
		}
	}
	return out
}

// ofRuns answers the scores of a list that one of the runs wrote.
func ofRuns(list []core.Score, runs ...string) []core.Score {
	return slices.DeleteFunc(slices.Clone(list), func(s core.Score) bool { return !slices.Contains(runs, s.RunID) })
}

// judgeChoices answers the judge scores of a list by criterion.
func judgeChoices(list []core.Score) map[string]string {
	out := map[string]string{}
	for _, s := range list {
		if s.Source == core.ScoreSourceJudge && s.State == core.StateScored {
			out[cmpOr(s.Criterion, s.Name)] = s.Choice
		}
	}
	return out
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// scoreList answers bobr score list with args --json, as core scores.
func scoreList(t *testing.T, srv *servertest.Server, args ...string) []core.Score {
	t.Helper()
	var out struct {
		Scores []core.Score `json:"scores"`
	}
	decodeJSON(t, "score list", srv.MustCLI(t, append(append([]string{"score", "list"}, args...), "--json")...), &out)
	return out.Scores
}

// judgeTexts answers the text of every judge-1 request the vendor got: the strings of its messages, one per line.
func judgeTexts(t *testing.T, v *fakevendor.Vendor) []string {
	t.Helper()
	var out []string
	for _, req := range v.Requests() {
		var body map[string]any
		if json.Unmarshal(req.Body, &body) != nil || body["model"] != "judge-1" {
			continue
		}
		var b strings.Builder
		var walk func(x any)
		walk = func(x any) {
			switch x := x.(type) {
			case string:
				b.WriteString(x + "\n")
			case []any:
				for _, e := range x {
					walk(e)
				}
			case map[string]any:
				for _, k := range slices.Sorted(maps.Keys(x)) {
					walk(x[k])
				}
			}
		}
		walk(body["messages"])
		out = append(out, b.String())
	}
	return out
}

// stepsFence is the judge prompt's numbered steps inside the nonce fence.
var stepsFence = regexp.MustCompile(`\[BEGIN STEPS ([0-9a-f]{8})\]\n((?s).*?)\n\[END STEPS ([0-9a-f]{8})\]`)

// lf sends a GET as a Langfuse client does, Basic auth with the key ("" sends none), and decodes a 200 into v.
func lf(t *testing.T, srv *servertest.Server, key, path string, v any) {
	t.Helper()
	resp, body := lfGet(t, srv, key, path)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
	}
	reflect.ValueOf(v).Elem().SetZero() // a reused v keeps no field of an earlier answer, such as a last page's cursor
	decodeJSON(t, path, string(body), v)
}

func lfGet(t *testing.T, srv *servertest.Server, key, path string) (*http.Response, []byte) {
	t.Helper()
	auth := ""
	if key != "" {
		auth = basic(key)
	}
	return srv.Do(t, "GET", path, "", "Authorization", auth)
}

// lfRefused checks a Langfuse error answer: status, the shape {message, error}, and a message holding want.
func lfRefused(t *testing.T, srv *servertest.Server, key, path string, status int, want string) {
	t.Helper()
	resp, body := lfGet(t, srv, key, path)
	var e map[string]any
	if resp.StatusCode != status || json.Unmarshal(body, &e) != nil || len(e) != 2 || e["error"] == nil ||
		!strings.Contains(fmt.Sprint(e["message"]), want) {
		t.Errorf("GET %s: %d %s, want %d in Langfuse's shape with %q", path, resp.StatusCode, body, status, want)
	}
}

// lfScore is a score of a Langfuse score list or a trace's scores, as the steps read it.
type lfScore struct {
	Name     string         `json:"name"`
	Source   string         `json:"source"`
	Metadata map[string]any `json:"metadata"`
}

// label is a score's name, and its criterion when it has one.
func (s lfScore) label() string {
	if c, ok := s.Metadata["criterion"].(string); ok && c != "" {
		return c
	}
	return s.Name
}

func TestTraceAcceptanceExtra(t *testing.T) {
	began := time.Now()
	defer func() { t.Logf("the trace acceptance, part 2, took %s", time.Since(began).Round(time.Millisecond)) }()

	// Setup: the server, the vendors with the judge rules first, the slice, three keys and the gateway host, as task
	// 59's Setup makes them.
	srv := servertest.Start(t, fastJobs, extraJobs)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	putRules(t, fakeA)
	putRules(t, fakeB)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeB.Key = "sk-fake-b"
	keys := map[string]string{}
	for _, role := range []string{"call", "read", "change"} {
		var k struct {
			Key string `json:"key"`
		}
		decodeJSON(t, "key create", srv.MustCLI(t, "key", "create", role, "--role", role, "--json"), &k)
		if k.Key == "" {
			t.Fatalf("key create %s printed no key", role)
		}
		keys[role] = k.Key
	}
	callKey, readKey := keys["call"], keys["read"]
	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"observability":{"ingest":{"gateway_hosts":["bobr.test"]}}}`, "--reason", "test")
	call := postOpts{Key: callKey}
	secretTrace := fixtureSpans(t, "agent-secret.json")[0].TraceID
	run2Trace := fixtureSpans(t, "agent-run-2.json")[0].TraceID

	// Task 59's step 1: agent-run.json, then a chat call inside S6 that falls back from fake-a to fake-b.
	fakeA.Script(fakevendor.Reply{Status: http.StatusTooManyRequests})
	mustPost(t, srv, "agent-run.json", call)
	resp, body := chat(t, srv, callKey, "support.reply", chatBody, core.HeaderSession, "sess-42", core.HeaderTraceParent, "00-"+T+"-"+S6+"-01")
	gatewayCall := resp.Header.Get(core.HeaderCallID)
	if resp.StatusCode != http.StatusOK || gatewayCall == "" {
		t.Fatalf("step 1's chat: %d %s", resp.StatusCode, body)
	}
	waitFor(t, 10*time.Second, "traces show T has no six spans and one call node", func() bool {
		tr, ok := show(t, srv, T)
		return ok && len(tr.Spans) == 6 && len(tr.Calls) == 1
	})
	// Step 5: a sensitive operation and agent-secret.json ($S).
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--sensitive", "--reason", "test")
	mustPost(t, srv, "agent-secret.json", call)
	// Step 6: agent-run-2.json with capture off.
	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"defaults":{"capture":false}}`, "--reason", "test")
	mustPost(t, srv, "agent-run-2.json", call)
	waitFor(t, 10*time.Second, "agent-run-2's trace has no three spans", func() bool {
		tr, ok := show(t, srv, run2Trace)
		return ok && len(tr.Spans) == 3
	})
	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"defaults":{"capture":null}}`, "--reason", "test")
	// Step 7: the Langfuse SDK trace, under its own trace id (see lfMoved).
	raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "traces", "langfuse-agent.json"))
	if err != nil {
		t.Fatal(err)
	}
	lfBody, err := shiftTimes(bytes.ReplaceAll(raw, []byte(L), []byte(lfMoved)), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := srv.Do(t, "POST", "/api/public/otel/v1/traces", string(lfBody), "Authorization", basic(callKey)); resp.StatusCode != http.StatusOK {
		t.Fatalf("post langfuse-agent.json: %d %s", resp.StatusCode, body)
	}
	// Step 8: a call in sess-99 outside any trace.
	if resp, body := chat(t, srv, callKey, "support.reply", chatBody, core.HeaderSession, "sess-99"); resp.StatusCode != http.StatusOK {
		t.Fatalf("step 8's chat: %d %s", resp.StatusCode, body)
	}
	// The loop: go run ./examples/traces/post examples/traces/agent-loop.json, with --shift 30s. Its spans last 13
	// seconds from the post, and a trace backfill (step 34) takes the traces that ended in its window: in the Docker
	// run minutes pass before step 34, here seconds do.
	mustPost(t, srv, "agent-loop.json", postOpts{Key: callKey, Shift: 30 * time.Second})

	// Every trace stored and summarized, and $T ended, before the eval files: the online loop must not take $T.
	var tSum core.TraceSummary
	waitFor(t, 30*time.Second, "no stored summaries of T (6 spans), L (25), S, agent-run-2 and the Langfuse trace", func() bool {
		ok := true
		for id, spans := range map[string]int{T: 6, L: 25, secretTrace: 4, run2Trace: 3, lfMoved: 4} {
			tr, found := show(t, srv, id)
			ok = ok && found && len(tr.Spans) == spans && !tr.Trace.Stale
			if id == T {
				tSum = tr.Trace
			}
		}
		return ok
	})
	if wait := time.Until(tSum.EndedAt); wait > 0 {
		time.Sleep(wait + 100*time.Millisecond)
	}
	srv.MustCLI(t, "apply", "../../examples/evals/demo.yaml", "--reason", "test")
	srv.MustCLI(t, "apply", "../../examples/traces/agent-evals.yaml", "--reason", "test")

	var (
		gatewayRows []core.CallRow // the rows of step 1's gateway call, inside S6
		traceCost   float64        // $T's ledger cost
		loopGraph   string         // step 26's JSON
		quokkaCall  string         // step 29's gateway call, inside $L
		labelled    string         // the trace step 37 labels
	)
	all := rows(t, srv, "--trace", T)
	for _, r := range all {
		if r.CallID == gatewayCall {
			gatewayRows = append(gatewayRows, r)
		}
	}
	traceCost = costOf(all)
	if len(gatewayRows) != 2 || traceCost <= 0 {
		t.Fatalf("the gateway call has %d rows, $T costs %v: want 2 rows and a cost", len(gatewayRows), traceCost)
	}
	nodeID := hex.EncodeToString(otel.CallSpanID(gatewayCall, 1))

	// 25. "Graph of a trace. bobr traces graph $T --json. Expect 6 nodes: agent invoke_agent support-bot; generation
	// chat (S2); tool execute_tool lookup_order; retriever retrieval; tool execute_tool refund, with errors 1;
	// generation support.reply: S6 and its call node as one node, with cost_usd equal to the gateway call's cost to
	// the nano-dollar. Also expect: 5 calls edges from the root; the one to execute_tool refund has failing true and
	// the others false; 4 next edges joining S2 to S6 in their start order, none of them back; no node with loop; the
	// root's subtree_cost_usd equal to the trace's cost_usd."
	if !t.Run("25 graph of a trace", func(t *testing.T) {
		g, _ := cliGraph(t, srv, readKey, T)
		want := [][2]string{{"agent", "invoke_agent support-bot"}, {"generation", "chat"}, {"tool", "execute_tool lookup_order"},
			{"retriever", "retrieval"}, {"tool", "execute_tool refund"}, {"generation", "support.reply"}}
		if len(g.Nodes) != 6 {
			t.Errorf("%d nodes, want 6: %+v", len(g.Nodes), g.Nodes)
		}
		ids := map[string]string{} // name -> node id
		for _, w := range want {
			n, ok := nodeNamed(g, w[0], w[1])
			if !ok {
				t.Errorf("no node %s %s", w[0], w[1])
				continue
			}
			ids[w[1]] = n.ID
			if n.Loop {
				t.Errorf("node %s has loop", n.Name)
			}
		}
		if n, _ := nodeNamed(g, "tool", "execute_tool refund"); n.Errors != 1 {
			t.Errorf("execute_tool refund: errors %d, want 1", n.Errors)
		}
		if n, _ := nodeNamed(g, "generation", "support.reply"); n.Count != 1 || !near(n.CostUSD, costOf(gatewayRows)) {
			t.Errorf("support.reply: %d runs, cost %v; want S6 and its call node as one run costing the call's %v", n.Count, n.CostUSD,
				costOf(gatewayRows))
		}
		if n, _ := nodeNamed(g, "agent", "invoke_agent support-bot"); !near(n.SubtreeCostUSD, traceCost) || !near(n.SubtreeCostUSD, tSum.CostUSD) {
			t.Errorf("the root's subtree_cost_usd %v, want the trace's cost_usd %v (rows %v)", n.SubtreeCostUSD, tSum.CostUSD, traceCost)
		}
		root := ids["invoke_agent support-bot"]
		calls := edgesOf(g, core.GraphEdgeCalls)
		if len(calls) != 5 {
			t.Errorf("%d calls edges, want 5: %+v", len(calls), calls)
		}
		for _, e := range calls {
			if e.From != root || e.Failing != (e.To == ids["execute_tool refund"]) {
				t.Errorf("calls edge %+v: want from the root, failing only to execute_tool refund", e)
			}
		}
		var next []string
		for _, e := range edgesOf(g, core.GraphEdgeNext) {
			if e.Back {
				t.Errorf("next edge %+v is back", e)
			}
			next = append(next, e.From+" -> "+e.To)
		}
		chain := []string{"chat", "execute_tool lookup_order", "retrieval", "execute_tool refund", "support.reply"}
		var wantNext []string
		for i := range 4 {
			wantNext = append(wantNext, ids[chain[i]]+" -> "+ids[chain[i+1]])
		}
		if !slices.Equal(sorted(next...), sorted(wantNext...)) {
			t.Errorf("next edges %v, want %v", next, wantNext)
		}
	}) {
		return
	}

	// 26. "A loop. bobr traces graph $L --json. Expect 3 nodes: chat and execute_tool lookup_order each have count 12,
	// max_in_parent 12 and loop true; edge chat -> execute_tool lookup_order is next with count 12; edge
	// execute_tool lookup_order -> chat is next with count 11 and back true. --mode expanded gives 25 nodes, 24 calls
	// edges and 23 next edges, none of them back. The human output of bobr traces graph $L shows the loop mark on
	// both steps."
	if !t.Run("26 a loop", func(t *testing.T) {
		g, out := cliGraph(t, srv, readKey, L)
		loopGraph = out
		chatNode, ok1 := nodeNamed(g, "generation", "chat")
		tool, ok2 := nodeNamed(g, "tool", "execute_tool lookup_order")
		if len(g.Nodes) != 3 || !ok1 || !ok2 {
			t.Fatalf("nodes %+v, want 3 with chat and execute_tool lookup_order", g.Nodes)
		}
		for _, n := range []core.GraphNode{chatNode, tool} {
			if n.Count != 12 || n.MaxInParent != 12 || !n.Loop {
				t.Errorf("%s: count %d, max_in_parent %d, loop %v; want 12, 12, true", n.Name, n.Count, n.MaxInParent, n.Loop)
			}
		}
		next := edgesOf(g, core.GraphEdgeNext)
		find := func(from, to string) (core.GraphEdge, bool) {
			i := slices.IndexFunc(next, func(e core.GraphEdge) bool { return e.From == from && e.To == to })
			if i < 0 {
				return core.GraphEdge{}, false
			}
			return next[i], true
		}
		fwd, ok1 := find(chatNode.ID, tool.ID)
		back, ok2 := find(tool.ID, chatNode.ID)
		if len(next) != 2 || !ok1 || !ok2 || fwd.Count != 12 || fwd.Back || back.Count != 11 || !back.Back {
			t.Errorf("next edges %+v: want chat -> lookup_order 12, and lookup_order -> chat 11 back", next)
		}

		x, _ := cliGraph(t, srv, readKey, L, "--mode", "expanded")
		if len(x.Nodes) != 25 || len(edgesOf(x, core.GraphEdgeCalls)) != 24 || len(edgesOf(x, core.GraphEdgeNext)) != 23 {
			t.Errorf("expanded: %d nodes, %d calls, %d next; want 25, 24, 23", len(x.Nodes), len(edgesOf(x, core.GraphEdgeCalls)),
				len(edgesOf(x, core.GraphEdgeNext)))
		}
		for _, e := range x.Edges {
			if e.Back {
				t.Errorf("expanded: edge %+v is back", e)
			}
		}

		human := mustCLI(t, srv, readKey, "traces", "graph", L)
		marked := map[string]bool{}
		for line := range strings.Lines(human) {
			line = strings.TrimRight(line, " \n")
			for _, name := range []string{"chat", "execute_tool lookup_order"} {
				if strings.Contains(line, " "+name+" ") && strings.HasSuffix(line, "loop") {
					marked[name] = true
				}
			}
		}
		if !marked["chat"] || !marked["execute_tool lookup_order"] {
			t.Errorf("the human output marks the loop on %v, want both steps:\n%s", marked, human)
		}
	}) {
		return
	}

	// 27. "Graph over MCP, and on a sensitive trace. The MCP tool for traces graph on $L answers step 26's JSON. bobr
	// traces graph $S --json answers its nodes by name with no text. bobr traces graph ffffffffffffffffffffffffffffffff
	// answers 404."
	if !t.Run("27 graph over MCP and on a sensitive trace", func(t *testing.T) {
		if got := mcpCall(t, srv, readKey, "traces_graph", map[string]any{"trace-id": L}); !sameJSON(got, loopGraph) {
			t.Errorf("traces_graph on L:\n%v\nwant step 26's\n%s", got, loopGraph)
		}
		g, out := cliGraph(t, srv, readKey, secretTrace)
		var names []string
		for _, n := range g.Nodes {
			names = append(names, n.Name)
		}
		if !slices.Equal(sorted(names...), sorted("invoke_agent secret-bot", "execute_tool lookup_secret", "retrieval", "chat")) {
			t.Errorf("the sensitive trace's nodes %v", names)
		}
		if strings.Contains(out, "7731") {
			t.Errorf("the sensitive trace's graph holds its text: %s", out)
		}
		const none = "ffffffffffffffffffffffffffffffff"
		if code, _ := cliError(t, srv, readKey, "traces", "graph", none); code != "not_found" {
			t.Errorf("traces graph %s: %s, want not_found", none, code)
		}
		if resp, body := srv.Do(t, "GET", "/admin/v1/traces/"+none+"/graph", ""); resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET /admin/v1/traces/%s/graph: %d %s, want 404", none, resp.StatusCode, body)
		}
	}) {
		return
	}

	// 28. "Search off. bobr traces list --where 'text:shipped' --since 1h answers 400 with "full-text search is off
	// for project demo". bobr query --measure traces --where 'text:shipped' --since 1h answers 400 listing the keys."
	if !t.Run("28 search off", func(t *testing.T) {
		code, msg := cliError(t, srv, readKey, "traces", "list", "--where", "text:shipped", "--since", "1h")
		if code != "invalid" || !strings.Contains(msg, "full-text search is off for project demo") {
			t.Errorf("traces list text:shipped: %s %q", code, msg)
		}
		code, msg = cliError(t, srv, readKey, "query", "--measure", "traces", "--where", "text:shipped", "--since", "1h")
		if code != "invalid" || !strings.Contains(msg, "text") {
			t.Errorf("query text:shipped: %s %q, want a 400 naming the key", code, msg)
		}
		for _, k := range core.TraceFilterKeys {
			if !strings.Contains(msg, k) {
				t.Errorf("query text:shipped: the message %q does not list the key %s", msg, k)
			}
		}
	}) {
		return
	}

	// 29. "Search on. Run bobr traces settings --search-text on --reason test. Then send one chat request through the
	// OpenAI route with X-Bobr-Operation: support.reply, traceparent: 00-$L-a3ce929d0e0e4736-01 and the user message
	// "Which carrier has parcel quokka?". Within 30 seconds, all of these hold: ..."
	if !t.Run("29 search on", func(t *testing.T) {
		srv.MustCLI(t, "traces", "settings", "--search-text", "on", "--reason", "test")
		resp, body := chat(t, srv, callKey, "support.reply", `{"model":"small-1","messages":[{"role":"user","content":"Which carrier has parcel quokka?"}]}`,
			core.HeaderTraceParent, "00-"+L+"-"+LRoot+"-01")
		quokkaCall = resp.Header.Get(core.HeaderCallID)
		if resp.StatusCode != http.StatusOK || quokkaCall == "" {
			t.Fatalf("chat in L: %d %s", resp.StatusCode, body)
		}
		waitFor(t, 30*time.Second, "text:shipped does not answer T, or input:quokka does not answer L", func() bool {
			a, _ := textList(t, srv, readKey, "text:shipped")
			b, _ := textList(t, srv, readKey, "input:quokka")
			return slices.Equal(a, []string{T}) && slices.Equal(b, []string{L})
		})
		_, list := textList(t, srv, readKey, "text:shipped")
		if len(list) != 1 || !sameJSON(list[0].Matches, `[{"span_id":"00f067aa0ba90202","name":"execute_tool lookup_order","side":"output"}]`) {
			t.Errorf("text:shipped: %+v", list)
		}
		for q, want := range map[string][]string{
			"input:shipped":                  {},
			`output:"ships today"`:           {T},
			`text:"today ships"`:             {},
			"text:ship*":                     {T},
			"text:5678,1234":                 sorted(T, L),
			"text:5678,1234 -output:shipped": {L},
			"input:quokka":                   {L},
		} {
			if got, _ := textList(t, srv, readKey, q); !slices.Equal(got, want) {
				t.Errorf("%s: %v, want %v", q, got, want)
			}
		}
		if code, msg := cliError(t, srv, readKey, "traces", "list", "--since", "1h", "--where", "text:sh*"); code != "invalid" {
			t.Errorf("text:sh*: %s %q, want a 400", code, msg)
		}
		_, list = textList(t, srv, readKey, "input:quokka")
		if len(list) != 1 || !slices.ContainsFunc(list[0].Matches, func(m core.TraceTextMatch) bool {
			return m.CallID == quokkaCall && m.Side == core.TextSideInput
		}) {
			t.Errorf("input:quokka: %+v, want a match with call_id %s", list, quokkaCall)
		}
	}) {
		return
	}

	// 30. "Never the sensitive. --where 'text:7731' returns nothing. The Go test finds no trace_text_index row with
	// trace_id $S, and no row whose input or output matches to_tsquery('simple', '7731')."
	if !t.Run("30 never the sensitive", func(t *testing.T) {
		if got, _ := textList(t, srv, readKey, "text:7731"); len(got) != 0 {
			t.Errorf("text:7731: %v, want none", got)
		}
		if n := rowCount(t, srv, `SELECT count(*) FROM trace_text_index WHERE trace_id = $1`, secretTrace); n != 0 {
			t.Errorf("%d index rows of the sensitive trace", n)
		}
		if n := rowCount(t, srv, `SELECT count(*) FROM trace_text_index
			WHERE input @@ to_tsquery('simple', '7731') OR output @@ to_tsquery('simple', '7731')`); n != 0 {
			t.Errorf("%d index rows hold 7731", n)
		}
		if n := rowCount(t, srv, `SELECT count(*) FROM trace_text_index WHERE project = $1`, srv.Project); n == 0 {
			t.Errorf("the index is empty: the checks above prove nothing")
		}
	}) {
		return
	}

	// 31. "The index follows the text. --where 'text:policy' returns $T (S4's input). The Go test moves the expires_at
	// of S4's capture to an hour ago. At once, --where 'text:policy' returns nothing. After the capture purge runs,
	// trace_text_index holds no row for that capture. bobr traces settings --search-text off --reason test. At once,
	// text: answers 400 again. Within 30 seconds, trace_text_index holds no row of project demo."
	if !t.Run("31 the index follows the text", func(t *testing.T) {
		if got, _ := textList(t, srv, readKey, "text:policy"); !slices.Equal(got, []string{T}) {
			t.Fatalf("text:policy: %v, want [%s]", got, T)
		}
		var s4 string // S4's capture: the span's id
		if err := srv.Store.Pool().QueryRow(t.Context(), `SELECT id::text FROM spans WHERE project = $1 AND trace_id = $2 AND span_id = $3`,
			srv.Project, T, S4).Scan(&s4); err != nil {
			t.Fatal(err)
		}
		if n := rowCount(t, srv, `SELECT count(*) FROM trace_text_index WHERE capture_id = $1`, s4); n != 1 {
			t.Fatalf("%d index rows of S4's capture, want 1", n)
		}
		tag, err := srv.Store.Pool().Exec(t.Context(), `UPDATE captures SET expires_at = now() - interval '1 hour' WHERE call_id = $1`, s4)
		if err != nil || tag.RowsAffected() != 1 {
			t.Fatalf("moving S4's capture: %v, %d rows", err, tag.RowsAffected())
		}
		if got, _ := textList(t, srv, readKey, "text:policy"); len(got) != 0 {
			t.Errorf("text:policy after S4's capture expired: %v, want none", got)
		}
		w, ok := srv.Parts.Capturer.(*capture.Writer)
		if !ok {
			t.Fatalf("the server's capturer is a %T, want *capture.Writer", srv.Parts.Capturer)
		}
		// The writer's own sweep may have removed it first: what counts is that the capture is gone.
		if _, err := w.Sweep(t.Context()); err != nil {
			t.Fatalf("the capture purge: %v", err)
		}
		if n := rowCount(t, srv, `SELECT count(*) FROM captures WHERE call_id = $1`, s4); n != 0 {
			t.Fatalf("%d captures of S4 after the purge, want 0", n)
		}
		if n := rowCount(t, srv, `SELECT count(*) FROM trace_text_index WHERE capture_id = $1`, s4); n != 0 {
			t.Errorf("%d index rows of S4's capture after the purge, want 0", n)
		}

		srv.MustCLI(t, "traces", "settings", "--search-text", "off", "--reason", "test")
		if code, msg := cliError(t, srv, readKey, "traces", "list", "--since", "1h", "--where", "text:shipped"); code != "invalid" ||
			!strings.Contains(msg, "full-text search is off") {
			t.Errorf("text:shipped with search off: %s %q", code, msg)
		}
		waitFor(t, 30*time.Second, "index rows of project demo are left", func() bool {
			return rowCount(t, srv, `SELECT count(*) FROM trace_text_index WHERE project = $1`, srv.Project) == 0
		})
	}) {
		return
	}

	// 32. "A trace dataset. bobr dataset create agent-gold --subject trace, then bobr dataset add agent-gold
	// --from-traces --where 'tag:vip,loop' --since 1h --json. Expect {"added": 2, "changed": 0, "unchanged": 0,
	// "skipped": {}}. ..."
	if !t.Run("32 a trace dataset", func(t *testing.T) {
		srv.MustCLI(t, "dataset", "create", "agent-gold", "--subject", "trace")
		add := []string{"dataset", "add", "agent-gold", "--from-traces", "--where", "tag:vip,loop", "--since", "1h", "--json"}
		if out := srv.MustCLI(t, add...); !sameJSON(out, `{"added": 2, "changed": 0, "unchanged": 0, "skipped": {}}`) {
			t.Errorf("dataset add --from-traces: %s", out)
		}
		resp, body := srv.Do(t, "GET", "/admin/v1/eval/datasets/agent-gold/cases?include_holdout=true", "")
		var cases struct {
			Cases []core.Case `json:"cases"`
		}
		decodeJSON(t, "cases", string(body), &cases)
		i := slices.IndexFunc(cases.Cases, func(c core.Case) bool { return c.ID == "t-"+T })
		if resp.StatusCode != http.StatusOK || i < 0 {
			t.Fatalf("GET agent-gold's cases: %d %s, want case t-%s", resp.StatusCode, body, T)
		}
		c := cases.Cases[i]
		text := func(parts []core.ContentPart) string {
			var b strings.Builder
			for _, p := range parts {
				b.WriteString(p.Text)
			}
			return b.String()
		}
		var in, rec string
		if len(c.Input.Messages) == 1 {
			in = text(c.Input.Messages[0].Content)
		}
		if c.Recorded != nil {
			rec = text(c.Recorded.Content)
		}
		if in != "Where is order 1234?" || rec != "Order 1234 ships today." || c.Meta.TraceID != T || c.Trace == nil {
			t.Fatalf("case t-%s: input %q, recorded %q, meta %+v, trace %v", T, in, rec, c.Meta, c.Trace != nil)
		}
		var refund, s3 bool
		for _, s := range c.Trace.Steps {
			refund = refund || s.Name == "execute_tool refund" && s.Status == "error"
			s3 = s3 || s.SpanID == S3 && strings.Contains(s.Input, `"order_id":"1234"`) && strings.Contains(s.Output, `"status":"shipped"`)
		}
		if len(c.Trace.Steps) != 5 || !refund || !s3 {
			t.Errorf("case t-%s: %d steps (want 5), execute_tool refund in error %v, S3 with its input and output %v: %+v", T,
				len(c.Trace.Steps), refund, s3, c.Trace.Steps)
		}
		if out := srv.MustCLI(t, add...); !sameJSON(out, `{"added": 0, "changed": 0, "unchanged": 2, "skipped": {}}`) {
			t.Errorf("the same add again: %s", out)
		}
		for trace, skip := range map[string]string{secretTrace: `{"trace_sensitive": 1}`, run2Trace: `{"no_text": 1}`} {
			var got struct {
				Added   int             `json:"added"`
				Skipped json.RawMessage `json:"skipped"`
			}
			decodeJSON(t, "dataset add --trace", srv.MustCLI(t, "dataset", "add", "agent-gold", "--from-traces", "--trace", trace, "--json"), &got)
			if got.Added != 0 || !sameJSON(string(got.Skipped), skip) {
				t.Errorf("dataset add --from-traces --trace %s: %+v, want skipped %s", trace, got, skip)
			}
		}
		if code, msg := cliError(t, srv, srv.AdminKey, "dataset", "add", "agent-gold", "--file", "../../examples/evals/support-gold.jsonl"); code != "invalid" {
			t.Errorf("dataset add agent-gold --file support-gold.jsonl: %s %q, want a 400", code, msg)
		}
	}) {
		return
	}

	// 33. "Trajectory checks. bobr eval run --suite agent-checks --candidate recorded --json. Expect 2 results, each
	// with its trace_id: t-$T: trace_tools 1, order 1, trace_loops 1, trace_limits 0; t-$L: trace_tools 0, order 0,
	// trace_loops 0, trace_limits 1. bobr score list --trace $T --json lists the four, each with source code."
	if !t.Run("33 trajectory checks", func(t *testing.T) {
		var run core.EvalRun
		decodeJSON(t, "eval run", srv.MustCLI(t, "eval", "run", "--suite", "agent-checks", "--candidate", "recorded", "--json"), &run)
		if run.Status != core.RunDone {
			t.Fatalf("eval run: %s (%s), want done", run.Status, run.StopReason)
		}
		results := runResults(t, srv, run.ID)
		got := byTrace(results)
		want := map[string]map[string]float64{
			T: {"trace_tools": 1, "order": 1, "trace_loops": 1, "trace_limits": 0},
			L: {"trace_tools": 0, "order": 0, "trace_loops": 0, "trace_limits": 1},
		}
		if len(results) != 2 {
			t.Fatalf("%d results, want 2: %+v", len(results), results)
		}
		// bobr eval results lists results without their scores: score list --trace answers them, with their run.
		for id, w := range want {
			list := ofRuns(scoreList(t, srv, "--trace", id), run.ID)
			if r, ok := got[id]; !ok || r.CaseID != "t-"+id || !maps.Equal(codeValues(list), w) || len(list) != 4 {
				t.Errorf("the result of %s: case %s; score list --trace: %d scores of the run, %v; want the four %v", id, r.CaseID,
					len(list), codeValues(list), w)
			}
		}
	}) {
		return
	}

	// 34. "A trace judge. bobr eval backfill --suite agent-quality --since 1h --sample 1 --json. Expect a
	// trace_backfill run with 2 results: $T scores yes on all three criteria. $L scores no on no_loops, by the fake
	// vendor's rule for a judge request that holds not_found. The judge's request holds the numbered steps inside the
	// nonce fence, including "refund not allowed for order 1234". bobr score list --trace $L --json shows no_loops with
	// source judge. bobr judge status agent-judge --json is not gate."
	if !t.Run("34 a trace judge", func(t *testing.T) {
		var started core.EvalRun
		decodeJSON(t, "eval backfill", srv.MustCLI(t, "eval", "backfill", "--suite", "agent-quality", "--since", "1h", "--sample", "1", "--json"), &started)
		if started.Kind != core.RunKindTraceBackfill {
			t.Fatalf("eval backfill started a %s run, want trace_backfill", started.Kind)
		}
		waitRunDone(t, srv, started.ID)
		results := runResults(t, srv, started.ID)
		got := byTrace(results)
		if len(results) != 2 || len(got) != 2 {
			t.Fatalf("%d results of %d traces, want 2 of 2: %+v", len(results), len(got), results)
		}
		if c := judgeChoices(ofRuns(scoreList(t, srv, "--trace", T), started.ID)); !maps.Equal(c, map[string]string{"right_tools": "yes",
			"no_loops": "yes", "grounded": "yes"}) {
			t.Errorf("$T: %v, want yes on all three", c)
		}
		if c := judgeChoices(ofRuns(scoreList(t, srv, "--trace", L), started.ID)); c["no_loops"] != "no" {
			t.Errorf("$L: %v, want no_loops no", c)
		}
		fenced := false
		for _, text := range judgeTexts(t, fakeA) {
			if !strings.Contains(text, "Where is order 1234?") || !strings.Contains(text, "right_tools") {
				continue
			}
			m := stepsFence.FindStringSubmatch(text)
			fenced = m != nil && m[1] == m[3] && strings.Contains(m[2], "refund not allowed for order 1234") &&
				len(regexp.MustCompile(`(?m)^\d+\. `).FindAllString(m[2], -1)) == 5
			if !fenced {
				t.Errorf("$T's judge request has no five numbered steps fenced by one nonce:\n%s", text)
			}
		}
		if !fenced {
			t.Errorf("no judge request of $T")
		}
		noLoops := slices.ContainsFunc(scoreList(t, srv, "--trace", L), func(s core.Score) bool {
			return cmpOr(s.Criterion, s.Name) == "no_loops" && s.Source == core.ScoreSourceJudge
		})
		if !noLoops {
			t.Errorf("score list --trace L shows no no_loops with source judge")
		}
		var st struct {
			Status string `json:"status"`
		}
		decodeJSON(t, "judge status", srv.MustCLI(t, "judge", "status", "agent-judge", "--json"), &st)
		if st.Status == core.JudgeGate || st.Status == "" {
			t.Errorf("judge status agent-judge: %q, want a status that is not gate", st.Status)
		}
	}) {
		return
	}

	// 35. "Online. Post examples/traces/agent-run-3.json and examples/traces/agent-secret-vip.json. Within 3 minutes,
	// expect trace_online runs of agent-online (one or two, as rounds fall): together they hold one result, for $R,
	// and three judge scores on $R; their summaries count trace_sensitive 1 in context.skipped and 1 in
	// funnel.skipped_no_capture; they do not score $T or $L. Two minutes later, $R still has one result."
	if !t.Run("35 online", func(t *testing.T) {
		mustPost(t, srv, "agent-run-3.json", call)
		mustPost(t, srv, "agent-secret-vip.json", call)
		// online answers every trace_online run of agent-online once none is running, and their results.
		online := func() ([]core.EvalRun, []core.EvalResult, bool) {
			var list struct {
				Runs []core.EvalRun `json:"runs"`
			}
			decodeJSON(t, "eval list", srv.MustCLI(t, "eval", "list", "--suite", "agent-online", "--json"), &list)
			var runs []core.EvalRun
			var results []core.EvalResult
			for _, r := range list.Runs {
				if r.Kind != core.RunKindTraceOnline {
					continue
				}
				if r.Status == core.RunRunning {
					return nil, nil, false
				}
				runs = append(runs, r)
				results = append(results, runResults(t, srv, r.ID)...)
			}
			return runs, results, true
		}
		var runs []core.EvalRun
		var results []core.EvalResult
		waitFor(t, 3*time.Minute, "no done trace_online run of agent-online holds a result for R", func() bool {
			var ok bool
			runs, results, ok = online()
			return ok && slices.ContainsFunc(results, func(r core.EvalResult) bool { return r.TraceID == R })
		})
		if len(runs) < 1 || len(runs) > 2 || len(results) != 1 || results[0].TraceID != R {
			t.Errorf("%d trace_online runs with results %+v, want one or two runs and one result, for R", len(runs), results)
		}
		var ids []string
		for _, r := range runs {
			ids = append(ids, r.ID)
		}
		judged := 0
		for _, s := range ofRuns(scoreList(t, srv, "--trace", R), ids...) {
			if s.Source == core.ScoreSourceJudge && s.TraceID == R && s.State == core.StateScored {
				judged++
			}
		}
		if judged != 3 {
			t.Errorf("%d judge scores of the runs on R, want 3", judged)
		}
		sensitive, noCapture := 0, 0
		for _, r := range runs {
			var c struct {
				Skipped map[string]int `json:"skipped"`
			}
			if len(r.Context) > 0 {
				decodeJSON(t, "run context", string(r.Context), &c)
			}
			sensitive += c.Skipped[core.SkipTraceSensitive]
			if r.Summary != nil && r.Summary.Funnel != nil {
				noCapture += r.Summary.Funnel.SkippedNoCapture
			}
		}
		if sensitive != 1 || noCapture != 1 {
			t.Errorf("the runs count trace_sensitive %d and skipped_no_capture %d, want 1 and 1", sensitive, noCapture)
		}
		time.Sleep(2 * time.Minute) // the loop runs each second and the suite every minute: two more rounds at least
		var ok bool
		waitFor(t, time.Minute, "a trace_online run is still running", func() bool {
			runs, results, ok = online()
			return ok
		})
		if len(results) != 1 || results[0].TraceID != R {
			t.Errorf("two minutes later: %d runs with results %+v, want R's one result", len(runs), results)
		}
	}) {
		return
	}

	// 36. "A session judge. bobr eval backfill --suite session-quality --since 1h --sample 1 --json. Expect one result
	// with session_id sess-42. The judge's request holds two turns: the first with "Where is order 1234?", the second
	// with no text. bobr score list --session sess-42 --json shows resolved with source judge."
	if !t.Run("36 a session judge", func(t *testing.T) {
		before := len(judgeTexts(t, fakeA))
		var started core.EvalRun
		decodeJSON(t, "eval backfill", srv.MustCLI(t, "eval", "backfill", "--suite", "session-quality", "--since", "1h", "--sample", "1", "--json"), &started)
		if started.Kind != core.RunKindTraceBackfill {
			t.Fatalf("eval backfill started a %s run, want trace_backfill", started.Kind)
		}
		waitRunDone(t, srv, started.ID)
		results := runResults(t, srv, started.ID)
		if len(results) != 1 || results[0].SessionID != "sess-42" {
			t.Fatalf("results %+v, want one on sess-42", results)
		}
		var turns string
		for _, text := range judgeTexts(t, fakeA)[before:] {
			if strings.Contains(text, "resolved") {
				turns = text
			}
		}
		if !strings.Contains(turns, "Turn 1 - user: Where is order 1234?") || !strings.Contains(turns, "Turn 2 - user: (no text)") ||
			strings.Contains(turns, "Turn 3") {
			t.Errorf("the session judge's request holds no two turns, the second with no text:\n%s", turns)
		}
		if c := judgeChoices(scoreList(t, srv, "--session", "sess-42")); c["resolved"] == "" {
			t.Errorf("score list --session sess-42: judge choices %v, want resolved", c)
		}
	}) {
		return
	}

	// 37. "Labels on whole traces. bobr label enqueue --rubric agent-quality --from-traces --where 'tag:vip' --since 1h
	// --json answers {"added": 2, "duplicates": 0, "skipped": 1}. With the admin key, POST /admin/v1/eval/labels/next
	// with {"rubric": "agent-quality"} answers a task with trace.steps, input and output, and no judge choice.
	// Submitting the three yes answers with the judge's choices. bobr dataset show labels.agent-quality --json shows
	// subject trace and 1 case, whose meta.source_case is trace:<that trace id>. bobr score list --trace <that trace
	// id> --json shows the three human scores. bobr judge calibrate agent-judge --json answers that labels are short."
	if !t.Run("37 labels on whole traces", func(t *testing.T) {
		out := srv.MustCLI(t, "label", "enqueue", "--rubric", "agent-quality", "--from-traces", "--where", "tag:vip", "--since", "1h", "--json")
		if !sameJSON(out, `{"added": 2, "duplicates": 0, "skipped": 1}`) {
			t.Errorf("label enqueue --from-traces: %s", out)
		}
		resp, body := srv.Do(t, "POST", "/admin/v1/eval/labels/next", `{"rubric": "agent-quality"}`)
		var next struct {
			Item map[string]json.RawMessage `json:"item"`
		}
		decodeJSON(t, "labels/next", string(body), &next)
		var task core.LabelTask
		if resp.StatusCode != http.StatusOK || next.Item == nil {
			t.Fatalf("labels/next: %d %s", resp.StatusCode, body)
		}
		raw, _ := json.Marshal(next.Item) // raw messages always marshal
		decodeJSON(t, "the label task", string(raw), &task)
		if _, ok := next.Item["judge"]; ok || task.Trace == nil || len(task.Trace.Steps) == 0 || task.Trace.TraceID == "" ||
			len(task.Input.Messages) == 0 || task.Output == "" {
			t.Fatalf("the label task %s: want trace.steps, input and output, and no judge", raw)
		}
		labelled = task.Trace.TraceID
		if labelled != T && labelled != R {
			t.Fatalf("the label task is on %s, want T or R", labelled)
		}
		resp, body = srv.Do(t, "POST", "/admin/v1/eval/labels/"+task.ID+"/submit",
			`{"choices": {"right_tools": "yes", "no_loops": "yes", "grounded": "yes"}}`)
		var submitted struct {
			Judge *struct {
				Judge   string            `json:"judge"`
				Choices map[string]string `json:"choices"`
			} `json:"judge"`
		}
		decodeJSON(t, "labels submit", string(body), &submitted)
		judged := judgeChoices(scoreList(t, srv, "--trace", labelled))
		if resp.StatusCode != http.StatusOK || submitted.Judge == nil || submitted.Judge.Judge != "agent-judge" ||
			!maps.Equal(submitted.Judge.Choices, judged) || len(judged) != 3 {
			t.Errorf("labels submit: %d %s, want the judge's choices %v", resp.StatusCode, body, judged)
		}
		var ds core.Dataset
		decodeJSON(t, "dataset show", srv.MustCLI(t, "dataset", "show", "labels.agent-quality", "--json"), &ds)
		resp, body = srv.Do(t, "GET", "/admin/v1/eval/datasets/labels.agent-quality/cases?include_holdout=true", "")
		var cases struct {
			Cases []core.Case `json:"cases"`
		}
		decodeJSON(t, "label cases", string(body), &cases)
		if ds.Subject != core.SubjectTrace || ds.Cases != 1 || len(cases.Cases) != 1 || cases.Cases[0].Meta.SourceCase != "trace:"+labelled {
			t.Errorf("labels.agent-quality: %+v, cases %s; want subject trace and one case from trace:%s", ds, body, labelled)
		}
		human := map[string]string{}
		for _, s := range scoreList(t, srv, "--trace", labelled) {
			if s.Source == core.ScoreSourceHuman {
				human[cmpOr(s.Criterion, s.Name)] = s.Choice
			}
		}
		if !maps.Equal(human, map[string]string{"right_tools": "yes", "no_loops": "yes", "grounded": "yes"}) {
			t.Errorf("score list --trace %s: human scores %v, want the three yes", labelled, human)
		}
		var cal struct {
			Status string `json:"status"`
			Reason string `json:"reason"`
		}
		decodeJSON(t, "judge calibrate", srv.MustCLI(t, "judge", "calibrate", "agent-judge", "--json"), &cal)
		if cal.Status == core.JudgeGate || !strings.Contains(cal.Reason, "held-out labels") {
			t.Errorf("judge calibrate agent-judge: %+v, want labels short", cal)
		}
	}) {
		return
	}

	// 38. "Langfuse traces and sessions."
	if !t.Run("38 Langfuse traces and sessions", func(t *testing.T) {
		var list struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			Meta langfuse.Meta `json:"meta"`
		}
		lf(t, srv, readKey, "/api/public/traces?userId=user-7&limit=2", &list)
		if len(list.Data) != 2 || list.Data[0].ID != R || list.Data[1].ID != run2Trace ||
			list.Meta != (langfuse.Meta{Page: 1, Limit: 2, TotalItems: 3, TotalPages: 2}) {
			t.Errorf("userId=user-7&limit=2: %+v, want R then agent-run-2's trace, meta 1, 2, 3, 2", list)
		}
		var tr struct {
			Name         string            `json:"name"`
			UserID       string            `json:"userId"`
			SessionID    string            `json:"sessionId"`
			Tags         []string          `json:"tags"`
			Metadata     map[string]any    `json:"metadata"`
			Environment  string            `json:"environment"`
			Release      string            `json:"release"`
			Input        json.RawMessage   `json:"input"`
			Output       json.RawMessage   `json:"output"`
			TotalCost    float64           `json:"totalCost"`
			HTMLPath     string            `json:"htmlPath"`
			Observations []json.RawMessage `json:"observations"`
			Scores       []lfScore         `json:"scores"`
		}
		lf(t, srv, readKey, "/api/public/traces/"+T, &tr)
		if tr.Name != "invoke_agent support-bot" || tr.UserID != "user-7" || tr.SessionID != "sess-42" ||
			!slices.Equal(tr.Tags, []string{"beta", "vip"}) || !sameJSON(tr.Metadata, `{"plan":"pro"}`) || tr.Environment != "staging" ||
			tr.Release != "1.4.0" || string(tr.Input) != `"Where is order 1234?"` || string(tr.Output) != `"Order 1234 ships today."` ||
			!near(tr.TotalCost, traceCost) || tr.HTMLPath != "/#/traces/t/"+T || len(tr.Observations) != 7 {
			t.Errorf("GET /api/public/traces/T: %+v", tr)
		}
		got := map[string]string{}
		for _, s := range tr.Scores {
			got[s.label()+"/"+s.Source] = s.Name
		}
		for _, k := range []string{"helpfulness/API", "trace_tools/EVAL", "order/EVAL", "trace_loops/EVAL", "trace_limits/EVAL",
			"right_tools/EVAL", "no_loops/EVAL", "grounded/EVAL"} {
			if _, ok := got[k]; !ok {
				t.Errorf("T's scores hold no %s: %v", k, slices.Sorted(maps.Keys(got)))
			}
		}
		var sec struct {
			Input  json.RawMessage `json:"input"`
			Output json.RawMessage `json:"output"`
		}
		lf(t, srv, readKey, "/api/public/traces/"+secretTrace, &sec)
		if string(sec.Input) != "null" || string(sec.Output) != "null" {
			t.Errorf("GET /api/public/traces/S: input %s, output %s, want null", sec.Input, sec.Output)
		}
		var sessions struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		lf(t, srv, readKey, "/api/public/sessions?limit=50", &sessions)
		ids := map[string]bool{}
		for _, s := range sessions.Data {
			ids[s.ID] = true
		}
		for _, id := range []string{"sess-42", "sess-50", "sess-60", "sess-70", "sess-99"} {
			if !ids[id] {
				t.Errorf("GET /api/public/sessions holds no %s: %v", id, slices.Sorted(maps.Keys(ids)))
			}
		}
		var sess struct {
			Traces []json.RawMessage `json:"traces"`
		}
		lf(t, srv, readKey, "/api/public/sessions/sess-42", &sess)
		if len(sess.Traces) != 2 {
			t.Errorf("GET /api/public/sessions/sess-42: %d traces, want 2", len(sess.Traces))
		}
	}) {
		return
	}

	// 39. "Langfuse observations."
	if !t.Run("39 Langfuse observations", func(t *testing.T) {
		var tools struct {
			Data []langfuse.Observation `json:"data"`
		}
		lf(t, srv, readKey, "/api/public/observations?traceId="+T+"&type=TOOL", &tools)
		levels := map[string]string{}
		for _, o := range tools.Data {
			levels[o.ID] = o.Level
		}
		if len(levels) != 2 || levels[S3] == "" || levels[S5] != "ERROR" {
			t.Errorf("type=TOOL: %v, want S3 and S5, S5 at ERROR", levels)
		}
		var node langfuse.Observation
		lf(t, srv, readKey, "/api/public/observations/"+nodeID, &node)
		var attempts []struct {
			Vendor string `json:"vendor"`
		}
		b, _ := json.Marshal(node.Metadata["bobr.attempts"]) // decoded JSON always marshals
		_ = json.Unmarshal(b, &attempts)
		if node.Type != "GENERATION" || node.Name == nil || *node.Name != "support.reply" || node.ParentObservationID == nil ||
			*node.ParentObservationID != S6 || node.CalculatedTotalCost == nil || !near(*node.CalculatedTotalCost, costOf(gatewayRows)) ||
			len(attempts) != 2 || attempts[0].Vendor != "fake-a" || attempts[1].Vendor != "fake-b" {
			t.Errorf("GET /api/public/observations/%s: %+v, attempts %s", nodeID, node, b)
		}
		var page struct {
			Data []json.RawMessage `json:"data"`
			Meta langfuse.Meta     `json:"meta"`
		}
		lf(t, srv, readKey, "/api/public/observations?traceId="+T+"&limit=3", &page)
		if len(page.Data) != 3 || page.Meta.TotalItems != 7 || page.Meta.TotalPages != 3 {
			t.Errorf("traceId=T&limit=3: %d items, meta %+v; want 3, totalItems 7, totalPages 3", len(page.Data), page.Meta)
		}
	}) {
		return
	}

	// 40. "Langfuse's current reads."
	if !t.Run("40 Langfuse current reads", func(t *testing.T) {
		type v2page struct {
			Data []map[string]json.RawMessage `json:"data"`
			Meta struct {
				Cursor string `json:"cursor"`
			} `json:"meta"`
		}
		var p v2page
		lf(t, srv, readKey, "/api/public/v2/observations?traceId="+T+"&limit=3", &p)
		if len(p.Data) != 3 || p.Meta.Cursor == "" {
			t.Fatalf("v2 observations limit=3: %d items, cursor %q", len(p.Data), p.Meta.Cursor)
		}
		items := len(p.Data)
		for _, o := range p.Data {
			if _, ok := o["input"]; ok {
				t.Errorf("v2 observation %s has input without fields=io", o["id"])
			}
		}
		for n := 0; p.Meta.Cursor != "" && n < 10; n++ {
			lf(t, srv, readKey, "/api/public/v2/observations?traceId="+T+"&limit=3&cursor="+url.QueryEscape(p.Meta.Cursor), &p)
			items += len(p.Data)
		}
		if items != 7 {
			t.Errorf("following the cursors: %d items, want 7", items)
		}
		lf(t, srv, readKey, "/api/public/v2/observations?traceId="+T+"&fields=core,io", &p)
		for _, o := range p.Data {
			_, in := o["input"]
			_, out := o["output"]
			if !in || !out {
				t.Errorf("fields=core,io: observation %s has no input or output", o["id"])
			}
		}

		filter := "/api/public/v2/observations?filter=" +
			url.QueryEscape(`[{"type":"string","column":"output","operator":"matches","value":"shipped"}]`)
		srv.MustCLI(t, "traces", "settings", "--search-text", "on", "--reason", "test")
		waitFor(t, 30*time.Second, "the output filter does not answer S3", func() bool {
			resp, body := lfGet(t, srv, readKey, filter)
			var q v2page
			return resp.StatusCode == http.StatusOK && json.Unmarshal(body, &q) == nil && len(q.Data) == 1 && string(q.Data[0]["id"]) == `"`+S3+`"`
		})
		srv.MustCLI(t, "traces", "settings", "--search-text", "off", "--reason", "test")
		lfRefused(t, srv, readKey, filter, http.StatusBadRequest, "")

		var v2 struct {
			Data []lfScore `json:"data"`
		}
		lf(t, srv, readKey, "/api/public/v2/scores?traceId="+T, &v2)
		sources := map[string]string{}
		for _, s := range v2.Data {
			sources[s.Name] = s.Source
		}
		if sources["helpfulness"] != "API" || sources["trace_limits"] != "EVAL" {
			t.Errorf("v2 scores of T: %v, want helpfulness API and trace_limits EVAL", sources)
		}

		var v3 struct {
			Data []map[string]json.RawMessage `json:"data"`
			Meta struct {
				Cursor string `json:"cursor"`
			} `json:"meta"`
		}
		lf(t, srv, readKey, "/api/public/v3/scores?traceId="+T+"&limit=1", &v3)
		if len(v3.Data) != 1 || v3.Meta.Cursor == "" {
			t.Errorf("v3 scores limit=1: %d scores, cursor %q", len(v3.Data), v3.Meta.Cursor)
		}
		subjects := map[string]string{}
		for cursor, n := "", 0; n < 20; n++ {
			path := "/api/public/v3/scores?traceId=" + T + "&fields=subject"
			if cursor != "" {
				path += "&cursor=" + url.QueryEscape(cursor)
			}
			lf(t, srv, readKey, path, &v3)
			for _, s := range v3.Data {
				var name string
				_ = json.Unmarshal(s["name"], &name)
				subjects[name] = string(s["subject"])
			}
			if cursor = v3.Meta.Cursor; cursor == "" {
				break
			}
		}
		if !sameJSON(subjects["trace_limits"], `{"kind":"trace","id":"`+T+`"}`) ||
			!sameJSON(subjects["helpfulness"], `{"kind":"observation","id":"`+S1+`","traceId":"`+T+`"}`) {
			t.Errorf("v3 subjects: trace_limits %s, helpfulness %s", subjects["trace_limits"], subjects["helpfulness"])
		}
	}) {
		return
	}

	// 41. "Langfuse errors. With no auth, the answer is 401 in Langfuse's shape. With $CALL_KEY, the answer is 403.
	// .../api/public/traces/ffffffffffffffffffffffffffffffff answers 404 with message "Trace
	// ffffffffffffffffffffffffffffffff not found within authorized project". .../api/public/traces?limit=101 answers
	// 400. .../api/public/traces?page=2001&limit=50 answers 400 naming the time range."
	if !t.Run("41 Langfuse errors", func(t *testing.T) {
		lfRefused(t, srv, "", "/api/public/traces", http.StatusUnauthorized, "")
		lfRefused(t, srv, callKey, "/api/public/traces", http.StatusForbidden, "")
		const none = "ffffffffffffffffffffffffffffffff"
		lfRefused(t, srv, readKey, "/api/public/traces/"+none, http.StatusNotFound, "Trace "+none+" not found within authorized project")
		lfRefused(t, srv, readKey, "/api/public/traces?limit=101", http.StatusBadRequest, "")
		lfRefused(t, srv, readKey, "/api/public/traces?page=2001&limit=50", http.StatusBadRequest, "time range")
	}) {
		return
	}

	// 42. App - not in this test. The web tests prove it, and a person looks in a browser in the Docker run:
	//   - task 72's Graph tests, web/src/screens/traces/Graph.test.tsx: $T's 6 nodes with execute_tool refund and its
	//     edge in the error color, $L's loop with the loop mark and the back arc, Expanded, and a node's run opening
	//     the Tree;
	//   - task 73's chip test in web/src/screens/traces/TraceList.test.tsx: a text match shows the chip
	//     "execute_tool lookup_order · output", which opens the trace at S3;
	//   - task 76's tests: web/src/screens/traces/evalActions.test.tsx ("Add trace to dataset" and "Send to labels",
	//     disabled on a sensitive trace), web/src/ui/Transcript.test.tsx, web/src/screens/labels/Labels.test.tsx (a
	//     trace task's steps) and the case panel's Steps section in web/src/screens/evals/Evals.test.tsx, with their
	//     390 px cases.
}
