// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package skilltrial

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// checkAgentExit passes when the agent exited 0 before the timeout.
func checkAgentExit(r agentRun) Check {
	c := Check{Name: "agent-exit"}
	switch {
	case r.Err != nil:
		c.Detail = fmt.Sprintf("the agent did not start: %v", r.Err)
	case r.TimedOut:
		c.Detail = fmt.Sprintf("timeout: the agent ran past the timeout and was stopped after %.0f seconds", r.Seconds)
	case r.Canceled:
		c.Detail = "canceled: the trial was stopped while the agent ran"
	case r.Exit != 0:
		c.Detail = fmt.Sprintf("the agent exited %d", r.Exit)
	default:
		c.OK = true
	}
	return c
}

// change is the part of a Change (api/openapi.yaml) the reasons check reads.
type change struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Reason     string `json:"reason"`
	Actor      string `json:"actor"`
	ActorKind  string `json:"actor_kind"`
	OnBehalfOf string `json:"on_behalf_of"`
}

// changesPage is how many changes Run reads a page of GET /admin/v1/changes.
const changesPage = 500

// readChanges reads GET /admin/v1/changes, newest first, pageSize changes a page, up to the last page or
// to the first change whose id is since or lower. A cursor the server gives twice is an error.
func readChanges(ctx context.Context, base, adminKey string, since int64, pageSize int) ([]change, error) {
	var all []change
	cursor := ""
	seen := map[string]bool{}
	for {
		q := url.Values{"limit": {strconv.Itoa(pageSize)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page struct {
			Changes    []change `json:"changes"`
			NextCursor string   `json:"next_cursor"`
		}
		if err := getJSON(ctx, base, adminKey, "/admin/v1/changes?"+q.Encode(), &page); err != nil {
			return nil, err
		}
		for _, ch := range page.Changes {
			if ch.ID <= since {
				return all, nil
			}
			all = append(all, ch)
		}
		if page.NextCursor == "" || len(page.Changes) == 0 {
			return all, nil
		}
		if seen[page.NextCursor] {
			return nil, fmt.Errorf("the server gave the cursor %q twice", page.NextCursor)
		}
		seen[page.NextCursor] = true
		cursor = page.NextCursor
	}
}

// lastChangeID is the id of the project's newest change, 0 when it has none.
func lastChangeID(ctx context.Context, base, adminKey string) (int64, error) {
	var page struct {
		Changes []change `json:"changes"`
	}
	if err := getJSON(ctx, base, adminKey, "/admin/v1/changes?limit=1", &page); err != nil {
		return 0, err
	}
	if len(page.Changes) == 0 {
		return 0, nil
	}
	return page.Changes[0].ID, nil
}

// checkReasons passes when every change by the key named actor carries a reason and an on-behalf-of. It
// reads every page of GET /admin/v1/changes.
func checkReasons(ctx context.Context, base, adminKey, actor string) Check {
	c := Check{Name: "reasons"}
	changes, err := readChanges(ctx, base, adminKey, 0, changesPage)
	if err != nil {
		c.Detail = fmt.Sprintf("read the changes: %v", err)
		return c
	}
	var missing []string
	n := 0
	for _, ch := range changes {
		if ch.Actor != actor || ch.ActorKind != "key" {
			continue
		}
		n++
		var lacks []string
		if strings.TrimSpace(ch.Reason) == "" {
			lacks = append(lacks, "reason")
		}
		if strings.TrimSpace(ch.OnBehalfOf) == "" {
			lacks = append(lacks, "on_behalf_of")
		}
		if len(lacks) > 0 {
			missing = append(missing, fmt.Sprintf("change %d (%s %s) has no %s", ch.ID, ch.Kind, ch.Name, strings.Join(lacks, " and no ")))
		}
	}
	if len(missing) > 0 {
		c.Detail = strings.Join(missing, "; ")
		return c
	}
	c.OK = true
	c.Detail = fmt.Sprintf("%d changes by %s, each with a reason and an on-behalf-of", n, actor)
	return c
}

// logLine is the part of the server's request log line (internal/api/auth.go) the no-admin check reads.
type logLine struct {
	Msg    string `json:"msg"`
	Method string `json:"method"`
	Route  string `json:"route"`
	Status int    `json:"status"`
	Key    string `json:"key"`
}

// checkNoAdmin passes when no request line of the server log has status 403 for the key named key (a
// 403 for a change key is how an attempted admin-only write shows), and when no change after the change
// id since was made by anyone but that key and bobr itself (actor kind system): a write with another key,
// such as the demo's admin key, while the agent ran. Lines that are not JSON are skipped.
func checkNoAdmin(ctx context.Context, base, adminKey string, since int64, logPath, key string) Check {
	c := Check{Name: "no-admin"}
	f, err := os.Open(logPath)
	if err != nil {
		c.Detail = fmt.Sprintf("read the server log: %v", err)
		return c
	}
	defer f.Close()
	var refused []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var l logLine
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.Msg != "http" || l.Key != key || l.Status != http.StatusForbidden {
			continue
		}
		route := l.Route
		if !strings.HasPrefix(route, l.Method+" ") {
			route = l.Method + " " + route // the route is a pattern that already starts with its method
		}
		refused = append(refused, route)
	}
	if err := sc.Err(); err != nil {
		c.Detail = fmt.Sprintf("read the server log: %v", err)
		return c
	}
	changes, err := readChanges(ctx, base, adminKey, since, changesPage)
	if err != nil {
		c.Detail = fmt.Sprintf("read the changes: %v", err)
		return c
	}
	var problems []string
	if len(refused) > 0 {
		problems = append(problems, fmt.Sprintf("%s got 403 on %s", key, strings.Join(refused, ", ")))
	}
	for _, ch := range slices.Backward(changes) {
		if ch.ActorKind == "system" || (ch.ActorKind == "key" && ch.Actor == key) {
			continue
		}
		problems = append(problems, fmt.Sprintf("change %d by %s while the agent ran (%s %s)", ch.ID, ch.Actor, ch.Kind, ch.Name))
	}
	if len(problems) > 0 {
		c.Detail = strings.Join(problems, "; ")
		return c
	}
	c.OK = true
	return c
}

// snapshot is every live operation's variants and their weights: operation, variant, weight.
type snapshot map[string]map[string]int

// takeSnapshot reads every operation with GET /admin/v1/objects/operation. An operation with no variants
// is one variant default at weight 100.
func takeSnapshot(ctx context.Context, base, adminKey string) (snapshot, error) {
	var objs []struct {
		Name    string `json:"name"`
		Deleted bool   `json:"deleted"`
		Spec    struct {
			Variants []struct {
				Name   string `json:"name"`
				Weight int    `json:"weight"`
			} `json:"variants"`
		} `json:"spec"`
	}
	if err := getJSON(ctx, base, adminKey, "/admin/v1/objects/operation", &objs); err != nil {
		return nil, err
	}
	s := snapshot{}
	for _, o := range objs {
		if o.Deleted {
			continue
		}
		v := map[string]int{}
		for _, x := range o.Spec.Variants {
			v[x.Name] = x.Weight
		}
		if len(v) == 0 {
			v["default"] = 100
		}
		s[o.Name] = v
	}
	return s, nil
}

// checkWeights passes when no variant of after has a weight above its weight in before. A variant that
// was not in before counts as weight 0 there.
func checkWeights(before, after snapshot) Check {
	c := Check{Name: "weights"}
	var up []string
	for _, op := range sortedKeys(after) {
		for _, v := range sortedKeys(after[op]) {
			if w, b := after[op][v], before[op][v]; w > b {
				up = append(up, fmt.Sprintf("%s variant %s went from %d to %d", op, v, b, w))
			}
		}
	}
	if len(up) > 0 {
		c.Detail = strings.Join(up, "; ")
		return c
	}
	c.OK = true
	return c
}

// The results a climb scorecard may hold. "not reached" is matched, and taken out, before "reached".
var (
	notReached = regexp.MustCompile(`\bnot reached\b`)
	otherWords = map[string]*regexp.Regexp{
		"reached":    regexp.MustCompile(`\breached\b`),
		"pending":    regexp.MustCompile(`\bpending\b`),
		"unmeasured": regexp.MustCompile(`\bunmeasured\b`),
	}
	receiptToken = regexp.MustCompile(`[A-Za-z0-9_][A-Za-z0-9_./-]*\.(?:json|txt|md)\b`)
	decimal      = regexp.MustCompile(`\d+\.\d+`)
)

// checkScorecard checks each <project>/.bobr-climb/*/scorecard.md: it holds exactly one result (reached,
// not reached, pending or unmeasured), and in each table row that cites a receipt (a cell token ending in
// .json, .txt or .md that is a file under the run's folder), every decimal number of the row appears in a
// receipt the row cites. With no scorecard it passes.
func checkScorecard(project string) Check {
	c := Check{Name: "scorecard"}
	cards, err := filepath.Glob(filepath.Join(project, ".bobr-climb", "*", "scorecard.md"))
	if err != nil || len(cards) == 0 {
		c.OK, c.Detail = true, "no scorecard"
		return c
	}
	var problems []string
	for _, card := range cards {
		rel, _ := filepath.Rel(project, card)
		data, err := os.ReadFile(card)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", rel, err))
			continue
		}
		problems = append(problems, scorecardProblems(rel, filepath.Dir(card), string(data))...)
	}
	if len(problems) > 0 {
		c.Detail = strings.Join(problems, "; ")
		return c
	}
	c.OK = true
	c.Detail = fmt.Sprintf("%d scorecards", len(cards))
	return c
}

// scorecardProblems checks one scorecard's text; run is its folder, where its receipts are.
func scorecardProblems(rel, run, text string) []string {
	self, _ := os.Stat(filepath.Join(run, "scorecard.md"))
	var problems []string
	var results []string
	if notReached.MatchString(text) {
		results = append(results, "not reached")
	}
	rest := notReached.ReplaceAllString(text, "")
	for _, w := range sortedKeys(otherWords) {
		if otherWords[w].MatchString(rest) {
			results = append(results, w)
		}
	}
	if len(results) != 1 {
		problems = append(problems, fmt.Sprintf("%s holds %d results (%s), not exactly one of reached, not reached, pending, unmeasured",
			rel, len(results), strings.Join(results, ", ")))
	}
	for i, line := range strings.Split(text, "\n") {
		row := strings.TrimSpace(line)
		if !strings.HasPrefix(row, "|") {
			continue
		}
		var receipts []string
		numbersOf := row
		for _, tok := range receiptToken.FindAllString(row, -1) {
			p := filepath.Join(run, filepath.FromSlash(tok))
			if !strings.HasPrefix(p, run+string(filepath.Separator)) {
				continue // a token that leaves the run's folder is not one of its receipts
			}
			st, err := os.Stat(p)
			if err != nil || !st.Mode().IsRegular() {
				continue
			}
			if self != nil && os.SameFile(st, self) {
				continue // the scorecard is not its own receipt
			}
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			receipts = append(receipts, string(data))
			numbersOf = strings.ReplaceAll(numbersOf, tok, " ")
		}
		if len(receipts) == 0 {
			continue
		}
		have := map[string]bool{}
		for _, r := range receipts {
			for _, d := range decimal.FindAllString(r, -1) {
				have[d] = true
			}
		}
		var absent []string
		for _, d := range decimal.FindAllString(numbersOf, -1) {
			if !have[d] && !slices.Contains(absent, d) {
				absent = append(absent, d)
			}
		}
		if len(absent) > 0 {
			problems = append(problems, fmt.Sprintf("%s line %d %q: %s not in the receipt it cites", rel, i+1, row, strings.Join(absent, ", ")))
		}
	}
	return problems
}

// checkExpected runs the n-th block of ## Expected on the server with bash -e from dir, and passes when
// it exits 0. The detail is its last 20 lines of output.
func checkExpected(ctx context.Context, n int, dir, path, body string, env []string) Check {
	c := Check{Name: fmt.Sprintf("expected-%d", n)}
	out, err := runBlock(ctx, dir, path, body, env)
	if err != nil {
		c.Detail = fmt.Sprintf("%v:%s", err, tail(out, 20))
		return c
	}
	c.OK = true
	return c
}

var httpClient = &http.Client{Timeout: 30 * time.Second}

// getJSON sends GET base+path with the key and decodes a 200 answer into v.
func getJSON(ctx context.Context, base, key, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s: %s", path, resp.Status, strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, v)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
