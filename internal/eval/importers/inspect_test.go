// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package importers

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// extZip answers a zip of entries, each a name and its content, in order.
func extZip(t *testing.T, entries ...[2]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range entries {
		f, err := w.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// inspectLogOf answers a log of task t and model m with samples.
func inspectLogOf(samples ...string) []byte {
	return []byte(`{"version": 2, "status": "success", "eval": {"task": "t", "model": "m"}, "samples": [` + strings.Join(samples, ",") + `]}`)
}

// extScores writes each score as name=value/choice/state/judge, value "-" when it has none.
func extScores(scores []core.Score) string {
	var out []string
	for _, s := range scores {
		v := "-"
		if s.Value != nil {
			v = fmt.Sprint(*s.Value)
		}
		if s.Source != core.ScoreSourceImported {
			v += "!source"
		}
		out = append(out, s.Name+"="+v+"/"+s.Choice+"/"+s.State+"/"+s.Judge)
	}
	return strings.Join(out, ",")
}

func TestInspectJSONExample(t *testing.T) {
	b, err := os.ReadFile("../../../examples/evals/inspect-log.json")
	if err != nil {
		t.Fatal(err)
	}
	run := extOneRun(t, extRead(t, "inspect", b))
	if run.Name != "support_reply" || strings.Join(run.Candidates, ",") != "bobr/small-1" || len(run.Results) != 6 || len(run.Cases) != 6 {
		t.Fatalf("run %q %v with %d results and %d cases", run.Name, run.Candidates, len(run.Results), len(run.Cases))
	}
	wrong := extResult(t, run, "q04", "bobr/small-1", 0)
	if extValue(wrong.Score) != 0 || wrong.State != core.StateScored || extScores(wrong.Scores) != "match=0/I/scored/imported:inspect:match" {
		t.Errorf("q04: %+v", wrong)
	}
	partial := extResult(t, run, "q05", "bobr/small-1", 0)
	if extValue(partial.Score) != 0.5 || extScores(partial.Scores) != "match=0.5/P/scored/imported:inspect:match" ||
		partial.Scores[0].Reason != "Has the opening but not the steps." {
		t.Errorf("q05: %+v", partial)
	}
	first := extResult(t, run, "q01", "bobr/small-1", 0)
	if extOutputText(first) != "GOOD: here is the answer to [q01]." || first.LatencyMS != 520 || first.CostUSD != 0 || first.Status != core.ResultOK {
		t.Errorf("q01: %+v", first)
	}
}

func TestInspectEvalZip(t *testing.T) {
	b, err := os.ReadFile("../../../examples/evals/inspect-log.json")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("the example as a zip reads the same", func(t *testing.T) {
		var log struct {
			Samples []json.RawMessage `json:"samples"`
		}
		var header map[string]json.RawMessage
		if err := json.Unmarshal(b, &log); err != nil || json.Unmarshal(b, &header) != nil {
			t.Fatal(err)
		}
		delete(header, "samples")
		h, _ := json.Marshal(header)
		entries := [][2]string{{"_journal/start.json", `{"version": 2, "eval": {"task": "other", "model": "other"}}`}}
		for i, s := range log.Samples {
			entries = append(entries, [2]string{fmt.Sprintf("samples/q0%d_epoch_1.json", i+1), string(s)})
		}
		entries = append(entries, [2]string{"summaries.json", `not json`}, [2]string{"header.json", string(h)})
		fromJSON := extOneRun(t, extRead(t, "inspect", b))
		fromZip := extOneRun(t, extRead(t, "inspect", extZip(t, entries...)))
		if !reflect.DeepEqual(fromJSON, fromZip) {
			t.Errorf("the zip read\n%+v\nthe JSON read\n%+v", fromZip, fromJSON)
		}
	})
	sample := func(epoch int, value string) string {
		return fmt.Sprintf(`{"id": 7, "epoch": %d, "output": {"completion": "e%d"}, "scores": {"match": {"value": %q}}, "total_time": 1.25}`, epoch, epoch, value)
	}
	t.Run("epochs give repeats", func(t *testing.T) {
		run := extOneRun(t, extRead(t, "inspect", extZip(t,
			[2]string{"header.json", `{"version": 2, "status": "success", "eval": {"task": "zip_task", "model": "vendor/m"}, "results": {}}`},
			[2]string{"samples/7_epoch_1.json", sample(1, "C")},
			[2]string{"samples/7_epoch_2.json", sample(2, "I")},
			[2]string{"summaries.json", `[]`},
			[2]string{"reductions.json", `not json`})))
		if run.Name != "zip_task" || run.Candidates[0] != "vendor/m" || len(run.Results) != 2 || len(run.Cases) != 1 {
			t.Fatalf("run %+v", run)
		}
		if r := extResult(t, run, "7", "vendor/m", 1); extOutputText(r) != "e2" || extValue(r.Score) != 0 || r.LatencyMS != 1250 {
			t.Errorf("epoch 2: %+v", r)
		}
		if r := extResult(t, run, "7", "vendor/m", 0); extValue(r.Score) != 1 {
			t.Errorf("epoch 1: %+v", r)
		}
	})
	t.Run("an unfinished log reads the journal's start", func(t *testing.T) {
		run := extOneRun(t, extRead(t, "inspect", extZip(t,
			[2]string{"_journal/start.json", `{"version": 2, "eval": {"task": "started_task", "model": "vendor/m"}, "plan": {}}`},
			[2]string{"samples/7_epoch_1.json", sample(1, "C")})))
		if run.Name != "started_task" || run.Candidates[0] != "vendor/m" || len(run.Results) != 1 {
			t.Errorf("run %+v", run)
		}
	})
	t.Run("a sample entry that is not a sample", func(t *testing.T) {
		im, _ := Get("inspect")
		_, err := im.Read(context.Background(), Input{File: extZip(t,
			[2]string{"header.json", `{"eval": {"task": "t", "model": "m"}}`},
			[2]string{"samples/12_epoch_1.json", `"secret text"`})})
		if err == nil || err.Error() != "samples/12_epoch_1.json: not a sample" {
			t.Errorf("got %v", err)
		}
		_, err = im.Read(context.Background(), Input{File: extZip(t, [2]string{"samples/12_epoch_1.json", sample(1, "C")})})
		if err == nil || err.Error() != "header.json: missing" {
			t.Errorf("without a header: got %v", err)
		}
	})
}

func TestInspectValues(t *testing.T) {
	const j = "/imported:inspect:match"
	long := strings.Repeat("x", 65)
	for _, tc := range []struct {
		value, scores string
		score         float64 // -1 when the result is unscored
	}{
		{`"C"`, "match=1/C/scored" + j, 1},
		{`"I"`, "match=0/I/scored" + j, 0},
		{`"P"`, "match=0.5/P/scored" + j, 0.5},
		{`"N"`, "match=0/N/scored" + j, 0},
		{`"Yes"`, "match=1/Yes/scored" + j, 1},
		{`"FALSE"`, "match=0/FALSE/scored" + j, 0},
		{`false`, "match=0//scored" + j, 0},
		{`"0.25"`, "match=0.25/0.25/scored" + j, 0.25},
		{`true`, "match=1//scored" + j, 1},
		{`3`, "match=3//scored" + j, 3},
		{`{"b": 0, "a": "C"}`, "match.a=1/C/scored" + j + ",match.b=0//scored" + j, 0.5},
		{`["C", "I"]`, "match.0=1/C/scored" + j + ",match.1=0/I/scored" + j, 0.5},
		{`{"a": null, "b": "P"}`, "match.a=-//unscored" + j + ",match.b=0.5/P/scored" + j, 0.5},
		{`"maybe"`, "match=-/maybe/unscored" + j, -1},
		{`"c"`, "match=-/c/unscored" + j, -1},
		{`NaN`, "match=-//unscored" + j, -1},
		{`"` + long + `"`, "match=-//unscored" + j, -1},
	} {
		run := extOneRun(t, extRead(t, "inspect", inspectLogOf(`{"id": "s1", "epoch": 1, "scores": {"match": {"value": `+tc.value+`}}}`)))
		r := run.Results[0]
		if got := extScores(r.Scores); got != tc.scores {
			t.Errorf("%s: scores %s, want %s", tc.value, got, tc.scores)
		}
		wantState := core.StateScored
		if tc.score < 0 {
			wantState = core.StateUnscored
		}
		if extValue(r.Score) != tc.score || r.State != wantState {
			t.Errorf("%s: score %v state %q, want %v", tc.value, extValue(r.Score), r.State, tc.score)
		}
	}
	t.Run("two scorers average, and a sample without scores is unscored", func(t *testing.T) {
		run := extOneRun(t, extRead(t, "inspect", inspectLogOf(
			`{"id": "s1", "epoch": 1, "scores": {"match": {"value": "C"}, "includes": {"value": 0.5, "explanation": "half"}}}`,
			`{"id": 2, "epoch": 1}`)))
		if r := run.Results[0]; extValue(r.Score) != 0.75 || extScores(r.Scores) != "includes=0.5//scored/imported:inspect:includes,match=1/C/scored"+j || r.Scores[0].Reason != "half" {
			t.Errorf("two scorers: %+v", r)
		}
		if r := run.Results[1]; r.CaseID != "2" || r.Score != nil || r.State != core.StateUnscored || r.Repeat != 0 {
			t.Errorf("no scores: %+v", r)
		}
	})
}

func TestInspectContentParts(t *testing.T) {
	run := extOneRun(t, extRead(t, "inspect", inspectLogOf(`{"id": "s1", "epoch": 1, "output": {"completion": "other",
		"choices": [{"message": {"role": "assistant", "content": [
			{"type": "reasoning", "reasoning": "thinking"}, {"type": "text", "text": "first"}, {"type": "text", "text": "second"}]}}]}}`,
		`{"id": "s2", "epoch": 1, "output": {"completion": "", "choices": [{"message": {"content": "plain"}}]}}`,
		`{"id": "s3", "epoch": 1, "output": {"completion": "fallback", "choices": []}}`)))
	for i, want := range []string{"first\nsecond", "plain", "fallback"} {
		if got := extOutputText(run.Results[i]); got != want {
			t.Errorf("sample %d: %q, want %q", i, got, want)
		}
	}
}

func TestInspectSampleError(t *testing.T) {
	run := extOneRun(t, extRead(t, "inspect", inspectLogOf(
		`{"id": "s1", "epoch": 2, "error": {"message": "boom", "traceback": ""}, "scores": {"match": {"value": "C"}}}`)))
	r := run.Results[0]
	if r.Status != core.ResultError || r.ErrorKind != "imported_error" || r.Score != nil || r.State != "" || len(r.Scores) != 0 || r.Repeat != 1 {
		t.Errorf("result %+v", r)
	}
}

func TestInspectArrayOfLogs(t *testing.T) {
	batch := extRead(t, "inspect", []byte(`[`+string(inspectLogOf(`{"id": "a", "epoch": 1}`))+`,
		{"eval": {"task": "second", "model": "m2"}, "samples": [{"id": "b", "epoch": 1}, {"id": "c", "epoch": 1}]}]`))
	if len(batch.Runs) != 2 || batch.Runs[0].Name != "t" || batch.Runs[1].Name != "second" || len(batch.Runs[1].Results) != 2 ||
		batch.Runs[1].Candidates[0] != "m2" {
		t.Errorf("batch %+v", batch)
	}
}

func TestInspectErrors(t *testing.T) {
	im, _ := Get("inspect")
	for _, tc := range []struct{ file, want string }{
		{`secret text`, "not an Inspect log"},
		{`PK` + "\x03\x04" + `secret text`, "not an Inspect log"},
		{`[]`, "the list holds no log"},
		{`{"samples": []}`, "eval: missing"},
		{`{"eval": {"task": "secret"}}`, "eval.model: missing"},
		{`{"eval": "secret"}`, "eval: wrong type"},
		{string(inspectLogOf(`"secret"`)), "samples[0]: not a sample"},
		{string(inspectLogOf(`{"epoch": 1}`)), "samples[0]: id: missing"},
		{string(inspectLogOf(`{"id": "a", "epoch": "secret"}`)), "samples[0]: epoch: wrong type"},
		{string(inspectLogOf(`{"id": "a", "epoch": 1, "scores": {"secret-scorer": {"value": "C", "explanation": 3}}}`)), "samples[0]: scores: wrong type"},
		{string(inspectLogOf(`{"id": "a", "epoch": 1, "scores": {"secret-scorer": "C"}}`)), "samples[0]: scores: wrong type"},
		{string(inspectLogOf(`{"id": "a", "epoch": 1, "total_time": -1}`)), "samples[0]: total_time: out of range"},
		{string(inspectLogOf(`{"id": "a", "epoch": 1, "total_time": 1e300}`)), "samples[0]: total_time: out of range"},
		{`[{"eval": {"task": "t", "model": "m"}}, {"eval": {}}]`, "log 1: eval.model: missing"},
	} {
		_, err := im.Read(context.Background(), Input{File: []byte(tc.file)})
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: got %v, want %q", tc.file, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: the error %q holds a value of the file", tc.file, err)
		}
	}
	if _, err := im.Read(context.Background(), Input{File: inspectLogOf(), Map: []byte("x: y")}); err == nil {
		t.Error("a map was taken")
	}
}

func TestInspectZipLimits(t *testing.T) {
	entries, entry, total := inspectMaxEntries, inspectMaxEntryBytes, inspectMaxTotalBytes
	t.Cleanup(func() { inspectMaxEntries, inspectMaxEntryBytes, inspectMaxTotalBytes = entries, entry, total })
	inspectMaxEntries, inspectMaxEntryBytes, inspectMaxTotalBytes = 4, 1<<10, 2<<10
	header := [2]string{"header.json", `{"eval": {"task": "t", "model": "m"}}`}
	pad := func(n int) string {
		return `{"id": "s", "epoch": 1, "metadata": {"pad": "` + strings.Repeat("x", n) + `"}}`
	}
	im, _ := Get("inspect")
	read := func(b []byte) error {
		_, err := im.Read(context.Background(), Input{File: b})
		return err
	}
	if err := read(extZip(t, header, [2]string{"samples/s_epoch_1.json", pad(900)})); err != nil {
		t.Fatalf("under the limits: %v", err)
	}
	err := read(extZip(t, header, [2]string{"samples/s_epoch_1.json", pad(1100)}))
	if err == nil || err.Error() != "samples/s_epoch_1.json: past the limit of 1024 bytes per entry" {
		t.Errorf("past the entry limit: %v", err)
	}
	err = read(extZip(t, header, [2]string{"samples/s_epoch_1.json", pad(900)}, [2]string{"samples/s_epoch_2.json", pad(900)},
		[2]string{"samples/s_epoch_3.json", pad(900)}))
	if err == nil || err.Error() != "past the limit of 2048 bytes in all" {
		t.Errorf("past the total limit: %v", err)
	}
	err = read(extZip(t, header, [2]string{"a", ""}, [2]string{"b", ""}, [2]string{"c", ""}, [2]string{"d", ""}))
	if err == nil || err.Error() != "past the limit of 4 entries" {
		t.Errorf("past the entries limit: %v", err)
	}

	// An entry that claims 16 bytes and inflates to 4 KiB is refused while it is read.
	big := [2]string{"samples/s_epoch_1.json", pad(4 << 10)}
	if err := read(extZipClaiming(t, 16, header, big)); err == nil || !strings.HasPrefix(err.Error(), "samples/s_epoch_1.json: ") {
		t.Errorf("a zip that lies about its size: %v", err)
	}
	// An entry that claims 1 TiB is read only up to the limit per entry.
	err = read(extZipClaiming(t, 1<<40, header, big))
	if err == nil || err.Error() != "samples/s_epoch_1.json: past the limit of 1024 bytes per entry" {
		t.Errorf("an entry that claims 1 TiB: %v", err)
	}
	// The total is counted while an entry is read: an entry under the limit per entry that crosses the
	// total stops at the total, before the limit per entry.
	err = read(extZipClaiming(t, 1<<40, header, [2]string{"samples/s_epoch_1.json", pad(900)}, [2]string{"samples/s_epoch_2.json", pad(900)},
		[2]string{"samples/s_epoch_3.json", pad(4 << 10)}))
	if err == nil || err.Error() != "past the limit of 2048 bytes in all" {
		t.Errorf("an entry that crosses the total: %v", err)
	}
}

// extZipClaiming answers a zip of entries whose last entry claims it inflates to claimed bytes.
func extZipClaiming(t *testing.T, claimed uint64, entries ...[2]string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for i, e := range entries {
		content := []byte(e[1])
		if i < len(entries)-1 {
			w, err := zw.Create(e[0])
			if err == nil {
				_, err = w.Write(content)
			}
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		var deflated bytes.Buffer
		fw, _ := flate.NewWriter(&deflated, flate.BestCompression)
		fw.Write(content)
		fw.Close()
		w, err := zw.CreateRaw(&zip.FileHeader{Name: e[0], Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(content),
			CompressedSize64: uint64(deflated.Len()), UncompressedSize64: claimed})
		if err == nil {
			_, err = w.Write(deflated.Bytes())
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
