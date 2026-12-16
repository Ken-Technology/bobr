// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func objectPath(kind core.Kind, name string) string {
	return "/admin/v1/objects/" + string(kind) + "/" + url.PathEscape(name)
}

// putObject is the PUT for one registry object. create sends expected_version 0, so it fails with 409 when the object exists.
func putObject(kind core.Kind, name string, spec any, create bool) Request {
	body := map[string]any{"spec": spec}
	if create {
		body["expected_version"] = 0
	}
	return Request{Method: "PUT", Path: objectPath(kind, name), Body: body}
}

// getObject is the GET for one registry object.
func getObject(kind core.Kind, name string) Request {
	return Request{Method: "GET", Path: objectPath(kind, name)}
}

// settingsArgs are --model, --thinking, --max-tokens and --temperature, the tenancy flags --privacy, --pick,
// --no-picks and --tenant-keys, and the cache flags (cacheArgs).
var settingsArgs = []Arg{
	{Name: "model", Kind: ArgString, Help: "the model to run"},
	{Name: "thinking", Kind: ArgString, Help: "how much the model reasons: none, minimal, low, medium, high or max, among the levels the model has; " +
		"on op set and variant set an empty value clears it"},
	{Name: "max-tokens", Kind: ArgInt, Help: "the most output tokens a call may use"},
	{Name: "temperature", Kind: ArgFloat, Help: "the sampling temperature"},
	{Name: "privacy", Kind: ArgString, Help: "what the vendor must offer: zdr, no-training, region=<label>, comma-separated; none clears it"},
	{Name: "pick", Kind: ArgList, Help: "a model callers may pick, MODEL or MODEL=own-key; repeat; replaces the list"},
	{Name: "no-picks", Kind: ArgBool, Help: "callers may pick no model at this level"},
	{Name: "tenant-keys", Kind: ArgString, Help: "whether the operation uses tenant keys: use, required or off"},
	// cache: the response cache and the vendor prompt-cache plan (cacheArgs).
	{Name: "cache-response", Kind: ArgString, Help: "bobr's response cache: on or off"},
	{Name: "cache-ttl", Kind: ArgString, Help: "how long a stored answer serves, like 90s, 1h or 7d; 0 means the default, 7 days"},
	{Name: "cache-scope", Kind: ArgString, Help: "who shares stored answers: tenant (each tenant its own, the default) or project (every tenant)"},
	{Name: "cache-sampling", Kind: ArgString, Help: "whether calls that sample (temperature above 0) may share one answer: on or off"},
	{Name: "cache-buckets", Kind: ArgInt, Help: "answers kept per request for calls that sample: 0, or 2 to 20"},
	{Name: "cache-ignore", Kind: ArgList, Help: "a request field left out of the cache key; repeat; one empty value clears the list"},
	{Name: "cache-plan", Kind: ArgString, Help: "whether bobr plans the vendor's prompt cache: auto or off"},
	{Name: "cache-hold", Kind: ArgString, Help: "warm first: the longest wait for an identical call in flight, like 500ms or 2s; 0 turns it off"},
	{Name: "cache-predict", Kind: ArgString, Help: "whether bobr records prompt fingerprints to predict the vendor's cache: on or off"},
}

// cacheArgs are the names of the cache flags of settingsArgs, in order.
var cacheArgs = []string{"cache-response", "cache-ttl", "cache-scope", "cache-sampling", "cache-buckets", "cache-ignore",
	"cache-plan", "cache-hold", "cache-predict"}

// settingsFrom reads settingsArgs into a core.Settings, setting only the fields that were given. A bad --privacy or
// --pick, or --pick with --no-picks, is an error before any request.
func settingsFrom(v Values) (core.Settings, error) {
	s := core.Settings{
		Model:      v.String("model"),
		Thinking:   core.ThinkingLevel(v.String("thinking")),
		MaxTokens:  v.Int("max-tokens"),
		TenantKeys: core.TenantKeyUse(v.String("tenant-keys")), // the server checks the value
	}
	if v.Has("temperature") {
		t := v.Float("temperature")
		s.Temperature = &t
	}
	p := strings.TrimSpace(v.String("privacy"))
	switch {
	case v.Has("privacy") && p == "":
		// An empty value must not clear a requirement by accident: none says so.
		return core.Settings{}, errors.New("--privacy needs items (zdr, no-training, region=<label>) or none")
	case p != "none":
		need, err := core.ParsePrivacy(p)
		if err != nil {
			return core.Settings{}, fmt.Errorf("--privacy: %s", strings.TrimPrefix(err.Error(), core.HeaderPrivacy+": "))
		}
		s.Privacy = need
	}
	patch, err := cachePatch(v)
	if err != nil {
		return core.Settings{}, err
	}
	if patch != nil {
		// A whole spec: the given flags, through the patch's JSON names.
		b, err := json.Marshal(patch)
		if err != nil {
			return core.Settings{}, err
		}
		s.Cache = &core.CachePolicy{}
		if err := json.Unmarshal(b, s.Cache); err != nil {
			return core.Settings{}, err
		}
	}
	picks := v.List("pick")
	switch {
	case len(picks) > 0 && v.Bool("no-picks"):
		return core.Settings{}, errors.New("--pick and --no-picks do not go together: --no-picks is an empty list")
	case v.Bool("no-picks"):
		s.Picks = &core.PickPolicy{Models: []core.PickModel{}}
	case len(picks) > 0:
		s.Picks = &core.PickPolicy{Models: []core.PickModel{}}
		for _, p := range picks {
			model, opt, own := strings.Cut(strings.TrimSpace(p), "=")
			if model = strings.TrimSpace(model); model == "" {
				return core.Settings{}, fmt.Errorf("--pick %q names no model", p)
			}
			if own && opt != "own-key" {
				return core.Settings{}, fmt.Errorf("--pick %q: only own-key may follow =, as in MODEL=own-key", p)
			}
			s.Picks.Models = append(s.Picks.Models, core.PickModel{Model: model, OwnKey: own})
		}
	}
	return s, nil
}

// cachePatch reads the cache flags into the settings' cache object, by its JSON names, holding exactly the flags
// given with their values written out: false, 0 and a cleared list (null) included, so op set's merge patch
// changes those and keeps every other key. nil when no cache flag is given. A bad on/off value or duration is
// an error naming the flag.
func cachePatch(v Values) (map[string]any, error) {
	if !slices.ContainsFunc(cacheArgs, v.Has) {
		return nil, nil
	}
	out := map[string]any{}
	onOff := func(flag, key string) error {
		if !v.Has(flag) {
			return nil
		}
		switch x := v.String(flag); x {
		case "on", "off":
			out[key] = x == "on"
			return nil
		default:
			return fmt.Errorf("--%s takes on or off, got %q", flag, x)
		}
	}
	for _, f := range []struct{ flag, key string }{{"cache-response", "response"}, {"cache-sampling", "sampling"}, {"cache-predict", "predict"}} {
		if err := onOff(f.flag, f.key); err != nil {
			return nil, err
		}
	}
	whole := func(flag, key string, unit time.Duration, unitName string) error {
		if !v.Has(flag) {
			return nil
		}
		d, err := cacheDuration(flag, v.String(flag))
		if err != nil {
			return err
		}
		if d%unit != 0 {
			return fmt.Errorf("--%s %q: give a whole number of %s", flag, v.String(flag), unitName)
		}
		out[key] = int64(d / unit)
		return nil
	}
	if err := whole("cache-ttl", "ttl_seconds", time.Second, "seconds"); err != nil {
		return nil, err
	}
	if err := whole("cache-hold", "hold_ms", time.Millisecond, "milliseconds"); err != nil {
		return nil, err
	}
	for _, f := range []struct{ flag, key string }{{"cache-scope", "scope"}, {"cache-plan", "plan"}} {
		if v.Has(f.flag) {
			out[f.key] = v.String(f.flag) // the server checks the value
		}
	}
	if v.Has("cache-buckets") {
		out["buckets"] = v.Int("cache-buckets")
	}
	if v.Has("cache-ignore") {
		names := v.List("cache-ignore")
		switch {
		case len(names) == 1 && names[0] == "":
			out["ignore_fields"] = nil // clears the list
		case slices.Contains(names, ""):
			return nil, errors.New("--cache-ignore: an empty value clears the list, so give it alone")
		default:
			out["ignore_fields"] = names
		}
	}
	return out, nil
}

// cacheDuration parses a --cache-ttl or --cache-hold value: a whole number of days with "d" (7d),
// else Go's duration syntax (90s, 1h30m). A negative value, or one that does not parse, is an error naming the flag.
func cacheDuration(flag, value string) (time.Duration, error) {
	bad := fmt.Errorf("--%s %q: give a duration like 90s, 1h or 7d", flag, value)
	var d time.Duration
	if days, ok := strings.CutSuffix(value, "d"); ok {
		n, err := strconv.ParseInt(days, 10, 64)
		if err != nil || n > int64(math.MaxInt64/(24*time.Hour)) || n < -int64(math.MaxInt64/(24*time.Hour)) {
			return 0, bad
		}
		d = time.Duration(n) * 24 * time.Hour
	} else {
		var err error
		if d, err = time.ParseDuration(value); err != nil {
			return 0, bad
		}
	}
	if d < 0 {
		return 0, fmt.Errorf("--%s %q: a duration must not be negative", flag, value)
	}
	return d, nil
}

// cacheTime turns a --since or --until value into RFC 3339: a duration back from now (10m, 7d, read by
// cacheDuration), a date (2026-10-01, midnight UTC) or an RFC 3339 time. Anything else is an error naming the flag.
func cacheTime(flag, value string, now time.Time) (string, error) {
	if d, err := cacheDuration(flag, value); err == nil {
		return now.Add(-d).UTC().Format(time.RFC3339), nil
	}
	if t, err := time.Parse(time.DateOnly, value); err == nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	if _, err := time.Parse(time.RFC3339, value); err == nil {
		return value, nil
	}
	return "", fmt.Errorf("--%s %q: give a duration back from now (10m, 7d), a date (2026-10-01) or an RFC 3339 time", flag, value)
}

// The warnings printSettingsWrite prints after the write line.
const (
	warnCacheSampling = "warning: the response cache is on, but this level sets neither temperature 0 nor cache sampling or buckets: " +
		"its calls skip the cache as sampled (reason sampling) unless a wider level sets temperature 0"
	warnCacheScope = "warning: cache scope project shares answers across every tenant of the project: " +
		"a hit tells one tenant that another sent the same text"
)

// printSettingsWrite is printWrite, then the warnings of the written object's own settings (an operation, group
// or override spec keeps them at spec.settings): the response cache on with no temperature 0, sampling or buckets,
// and a project-wide cache scope. --json and MCP show the body only, so never a warning.
func printSettingsWrite(w io.Writer, body []byte) error {
	if err := printWrite(w, body); err != nil {
		return err
	}
	var ans struct {
		Object struct {
			Spec struct {
				Settings struct {
					Temperature *float64          `json:"temperature"`
					Cache       *core.CachePolicy `json:"cache"`
				} `json:"settings"`
			} `json:"spec"`
		} `json:"object"`
	}
	if json.Unmarshal(body, &ans) != nil {
		return nil // printWrite read the answer; a spec without these settings has no warning
	}
	s := ans.Object.Spec.Settings
	c := s.Cache
	if c.ResponseOn() && (s.Temperature == nil || *s.Temperature != 0) && !c.Sampling && c.Buckets == 0 {
		if _, err := fmt.Fprintln(w, warnCacheSampling); err != nil {
			return err
		}
	}
	if c.ProjectScope() {
		if _, err := fmt.Fprintln(w, warnCacheScope); err != nil {
			return err
		}
	}
	return nil
}

// printWrite prints a write's answer: "<kind> <name> is now version N (change C)",
// "dry run: <kind> <name> would be version N; nothing was written", "<kind> <name> was deleted (change C)",
// or "<kind> <name> is unchanged" for a no_change answer.
func printWrite(w io.Writer, body []byte) error {
	var ans struct {
		Object  core.Object `json:"object"`
		Change  core.Change `json:"change"`
		Changed *bool       `json:"changed"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	o, c := ans.Object, ans.Change
	var err error
	switch {
	case ans.Changed != nil && !*ans.Changed:
		_, err = fmt.Fprintf(w, "%s %s is unchanged\n", o.Kind, o.Name)
	case c.ID == 0 && o.Deleted:
		_, err = fmt.Fprintf(w, "dry run: %s %s would be deleted; nothing was written\n", o.Kind, o.Name)
	case c.ID == 0:
		_, err = fmt.Fprintf(w, "dry run: %s %s would be version %d; nothing was written\n", o.Kind, o.Name, o.Version)
	case o.Deleted:
		_, err = fmt.Fprintf(w, "%s %s was deleted (change %d)\n", o.Kind, o.Name, c.ID)
	default:
		_, err = fmt.Fprintf(w, "%s %s is now version %d (change %d)\n", o.Kind, o.Name, o.Version, c.ID)
	}
	if err != nil {
		return err
	}
	return printWarnings(w, body)
}

// printWarnings prints one line "warn: <name>: <message>" per entry of the body's top-level warnings on a write
// that was applied, such as the failed checks of an advisory eval gate or a thinking_level; nothing when there is
// none.
func printWarnings(w io.Writer, body []byte) error {
	var ans struct {
		Warnings []core.CheckResult `json:"warnings"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	for _, c := range ans.Warnings {
		if _, err := fmt.Fprintf(w, "warn: %s: %s\n", c.Name, c.Message); err != nil {
			return err
		}
	}
	return nil
}

// printObject prints "<kind> <name>, version N, updated by X at T" and then the spec as indented JSON.
func printObject(w io.Writer, body []byte) error {
	var o core.Object
	if err := json.Unmarshal(body, &o); err != nil {
		return err
	}
	var spec bytes.Buffer
	if err := json.Indent(&spec, o.Spec, "", "  "); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "%s %s, version %d, updated by %s at %s\n%s\n",
		o.Kind, o.Name, o.Version, o.UpdatedBy, o.UpdatedAt.UTC().Format(time.RFC3339), spec.String())
	return err
}
