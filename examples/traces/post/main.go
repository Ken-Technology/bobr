// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Command post sends an OTLP JSON file of spans to bobr, with its times moved so the trace looks recent.
//
//	go run ./examples/traces/post FILE [--shift D] [--path P] [--basic]
//
// Every startTimeUnixNano, endTimeUnixNano and timeUnixNano moves by the same amount, so the earliest start
// becomes now minus D (a Go duration, or <n>d for days; default 0). It posts to $BOBR_URL (default
// http://127.0.0.1:8080) plus P (default /otlp/v1/traces) with Authorization: Bearer $CALL_KEY, or with
// --basic, Basic pk-any:$CALL_KEY (the Langfuse route's form). It prints the answer's status and body, and
// exits 0 on a 2xx, 1 on another answer or an error, and 2 on a usage error or a missing CALL_KEY.
package main

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const usage = "usage: post FILE [--shift D] [--path P] [--basic]"

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, time.Now(), &http.Client{Timeout: 30 * time.Second}, os.Stdout, os.Stderr))
}

func run(args []string, getenv func(string) string, now time.Time, client *http.Client, stdout, stderr io.Writer) int {
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(stderr, "post: "+format+"\n", a...)
		return code
	}
	fs := flag.NewFlagSet("post", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	shiftText, path, basic := fs.String("shift", "0s", ""), fs.String("path", "/otlp/v1/traces", ""), fs.Bool("basic", false, "")
	var files []string
	for { // flags may come before or after FILE
		if err := fs.Parse(args); err != nil {
			return fail(2, "%v\n%s", err, usage)
		}
		if args = fs.Args(); len(args) == 0 {
			break
		}
		files, args = append(files, args[0]), args[1:]
	}
	shift, err := parseShift(*shiftText)
	switch {
	case len(files) != 1:
		return fail(2, "give one FILE\n%s", usage)
	case err != nil:
		return fail(2, "%v\n%s", err, usage)
	case getenv("CALL_KEY") == "":
		return fail(2, "set CALL_KEY to a key with the call role")
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		return fail(1, "%v", err)
	}
	body, err := shiftTimes(raw, now.Add(-shift))
	if err != nil {
		return fail(1, "%s: %v", files[0], err)
	}
	url := strings.TrimSuffix(cmp.Or(getenv("BOBR_URL"), "http://127.0.0.1:8080"), "/") + *path
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fail(1, "%v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+getenv("CALL_KEY"))
	if *basic {
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("pk-any:"+getenv("CALL_KEY"))))
	}
	resp, err := client.Do(req)
	if err != nil {
		return fail(1, "%v", err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	fmt.Fprintf(stdout, "%s\n%s\n", resp.Status, answer)
	if resp.StatusCode/100 != 2 {
		return 1
	}
	return 0
}

// parseShift reads a Go duration, or <n>d for n days.
func parseShift(s string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n >= 0 && n <= 100_000 {
			return time.Duration(n) * 24 * time.Hour, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("--shift %q is not a duration like 90m, 36h or 100d", s)
	}
	return d, nil
}

// stamp is one time of an OTLP JSON body: the object that holds it, its key and its nanoseconds.
type stamp struct {
	obj map[string]any
	key string
	ns  int64
}

// shiftTimes moves every time of an OTLP JSON body by the same amount, so the earliest start is start.
// A time keeps its form: a string stays a string, a number a number.
func shiftTimes(raw []byte, start time.Time) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var stamps []stamp
	if err := collect(doc, &stamps); err != nil {
		return nil, err
	}
	var by int64 // the earliest start moves the most forward
	found := false
	for _, s := range stamps {
		if d := start.UnixNano() - s.ns; s.key == "startTimeUnixNano" && (!found || d > by) {
			by, found = d, true
		}
	}
	for _, s := range stamps {
		v := strconv.FormatInt(s.ns+by, 10)
		if _, isString := s.obj[s.key].(string); isString {
			s.obj[s.key] = v
		} else {
			s.obj[s.key] = json.Number(v)
		}
	}
	return json.Marshal(doc)
}

// collect adds every startTimeUnixNano, endTimeUnixNano and timeUnixNano of v to stamps.
func collect(v any, stamps *[]stamp) error {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if k != "startTimeUnixNano" && k != "endTimeUnixNano" && k != "timeUnixNano" {
				if err := collect(e, stamps); err != nil {
					return err
				}
				continue
			}
			ns, err := strconv.ParseInt(fmt.Sprint(e), 10, 64)
			if err != nil {
				return fmt.Errorf("%s %v is not a whole number of nanoseconds", k, e)
			}
			*stamps = append(*stamps, stamp{x, k, ns})
		}
	case []any:
		for _, e := range x {
			if err := collect(e, stamps); err != nil {
				return err
			}
		}
	}
	return nil
}
