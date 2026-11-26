// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"cache", "predict"},
		Summary: "Predict how much of a run's prompt tokens the vendor's prompt cache would serve, per lane",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Required: true, Help: "the operation"},
			{Name: "variant", Kind: ArgString, Help: "the variant; the stable one when not given"},
			{Name: "requests", Kind: ArgString, Required: true, File: true,
				Help: "a JSON Lines file: one request per line, as the Request schema of the OpenAPI file, or - for standard input"},
			{Name: "lanes", Kind: ArgString, Default: "sync,flex,batch", Help: "the lanes to predict, comma separated: sync, flex, batch"},
		},
		Build: func(v Values) (Request, error) {
			reqs, err := cachePredictLines(v.String("requests"))
			if err != nil {
				return Request{}, err
			}
			lanes := []string{}
			for _, s := range strings.Split(v.String("lanes"), ",") {
				if s = strings.TrimSpace(s); s != "" {
					lanes = append(lanes, s)
				}
			}
			body := cachePredictBody{Operation: v.String("op"), Variant: v.String("variant"), Requests: reqs, Lanes: lanes}
			return Request{Method: "POST", Path: "/admin/v1/cache/predict", Body: body}, nil
		},
		Print: printCachePredict,
	})
}

// cachePredictBody is the body of POST /admin/v1/cache/predict.
type cachePredictBody struct {
	Operation string            `json:"operation"`
	Variant   string            `json:"variant,omitempty"`
	Requests  []json.RawMessage `json:"requests"`
	Lanes     []string          `json:"lanes"`
}

// cachePredictLines is each line of a JSON Lines file, as given; blank lines are skipped. A line that is not a
// JSON object, or a file with no line, is an error.
func cachePredictLines(content string) ([]json.RawMessage, error) {
	var out []json.RawMessage
	for i, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &obj); err != nil || obj == nil {
			return nil, fmt.Errorf("--requests line %d is not a JSON object", i+1)
		}
		out = append(out, json.RawMessage(line))
	}
	if len(out) == 0 {
		return nil, errors.New("--requests holds no request")
	}
	return out, nil
}

// printCachePredict prints the lanes as a text/tabwriter table: the shares as percentages with one decimal,
// the input cost in USD with four decimals or "-" when the lane has no price, then a note for each lane whose
// batch factor is the default.
func printCachePredict(w io.Writer, body []byte) error {
	var ans struct {
		Lanes []core.LanePrediction `json:"lanes"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "LANE\tCALLS\tREAD\tWRITE\tPROMPT TOKENS\tREAD TOKENS\tWRITE TOKENS\tINPUT USD")
	for _, r := range ans.Lanes {
		cost := "-"
		if r.InputCostUSD != nil {
			cost = fmt.Sprintf("%.4f", *r.InputCostUSD)
		}
		fmt.Fprintf(tw, "%s\t%d\t%.1f%%\t%.1f%%\t%d\t%d\t%d\t%s\n", r.Lane, r.Calls, r.ReadShare*100, r.WriteShare*100,
			r.PromptTokens, r.ReadTokens, r.WriteTokens, cost)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, r := range ans.Lanes {
		if r.Estimate {
			if _, err := fmt.Fprintf(w, "%s: the batch factor is the 0.5 default until 200 batch calls are recorded\n", r.Lane); err != nil {
				return err
			}
		}
	}
	return nil
}
