---
test: none
---
# The A/B archive

The A/B archive keeps experiments you ran before bobr, or in another tool, so you can read them next to your live ones. It is history and nothing more: nothing on the call path, the registry or its snapshot reads it. An archived experiment never assigns a unit or routes a call, even one marked `running` or named like a live experiment.

## Import

`bobr ab archive import` reads an NDJSON file, one JSON object per line, and sends it to `POST /admin/v1/ab/archive/import` in batches of at most 10,000 lines. It needs an admin key. Running it again is safe: an experiment is matched by its `external_id` and updated only when a field differs, and a readout or an assignment whose `external_id` is stored is skipped.

```json
{"type":"experiment","name":"subject/short","tenant":"acme","kind":"subject_line","title":"Short subjects","hypothesis":"A shorter subject gets more replies","primary_metric":"reply_rate","arms":[{"name":"control","control":true},{"name":"short","config":{"max_words":4}}],"status":"concluded","decision":{"winner":"short"},"started_at":"2025-03-01T09:00:00Z","ended_at":"2025-03-20T09:00:00Z","origin_at":"2025-03-01T09:00:00Z","origin_by":"ana","external_id":"exp-118"}
{"type":"readout","experiment":"subject/short","at":"2025-03-10T00:00:00Z","payload":{"reply_rate":{"control":0.031,"short":0.044}},"external_id":"exp-118-r1"}
{"type":"assignment","experiment":"subject/short","unit_key":"contact-0001","arm":"short","at":"2025-03-02T10:00:00Z","external_id":"exp-118-a1"}
```

```sh
bobr ab archive import experiments.ndjson --dry-run
bobr ab archive import experiments.ndjson
```

Each batch prints a line on standard error, and the totals go to standard output:

```text
lines 1-10000: experiments 40 inserted, 0 updated, 0 unchanged; readouts 120 inserted, 0 skipped; assignments 9840 inserted, 0 skipped
10500 lines: experiments 40 inserted, 0 updated, 0 unchanged; readouts 120 inserted, 0 skipped; assignments 10340 inserted, 0 skipped
```

The rules:

- Every line has a `type` (`experiment`, `readout` or `assignment`) and an `external_id`. An experiment needs a `name`, `origin_at` (when it began in the old tool) and 1 to 100 `arms`; a readout needs `experiment` and `at`; an assignment needs `experiment`, `unit_key`, `arm` and `at`.
- `name` and `experiment` follow the prompt name rule: segments of `a-z`, `0-9`, `.`, `_` and `-`, joined by `/`, at most 256 bytes. A name is unique in the project.
- `title` and `hypothesis` are each at most 1,000 bytes of plain text, the limit of a change's `X-Bobr-Reason`: no control characters, so no line breaks. `tenant`, `kind`, `primary_metric`, `status`, `origin_by` and each `external_id`, `unit_key` and arm name are at most 256 bytes of plain text.
- Put each experiment's line before the readouts and assignments that name it. A line naming an experiment that is neither archived nor in the same batch is refused, and the error names its line in the file.
- The whole file follows the rules of one batch, in a dry run too: an experiment's `name` and `external_id` are each on one line only, and once a line renames an archived experiment (a new `name` for a stored `external_id`), no later line may use the old name. The CLI checks these across batches and stops at the first line that breaks one; in a real import, the batches before it stay imported.
- `decision`, `meta`, `config` and `payload` are JSON objects, kept as given.
- A line is refused when it holds what Postgres cannot store: `\u0000`, a lone UTF-16 surrogate (half of an emoji an export cut), or a number that is not a finite float64 written in at most 64 bytes, with an exponent from -9999 to 9999.
- `--dry-run` checks every line and counts what would change without writing. It also names each experiment a readout or an assignment refers to that no line up to the end of its batch holds, and then exits 1.
- `--json` prints the summed counts, `renamed` (each archived name the file renames, to its new name) and `lines`, and on an error the `error` too.

## Read

```sh
bobr ab archive list --tenant acme
bobr ab archive show subject/short
```

`bobr ab archive list` shows the newest first (by `origin_at`), with each experiment's readout and assignment counts, then how many of how many it showed, and `more: --cursor <c>` when there is another page. `--kind` filters by kind and `--limit` sets the page size, 1 to 500 (default 50). A page also stops at 16 MiB of JSON as the answer writes it, always at least one experiment, and `more: --cursor <c>` then starts after the last one shown.

`bobr ab archive show` prints every field, each arm with its assignments, and a page of the readouts, oldest first (by `at`, then `external_id`): at most 5,000, and at most 16 MiB of JSON as the answer writes it, always at least one. The answer escapes each `<`, `>` or `&` in a payload to six bytes, so one readout can take about 6 MB. When more are stored it says so and ends with `more: --after <c>`; `bobr ab archive show <name> --after <c>` prints the next page, so every readout can be read. `bobr ab list` ends with `<n> imported experiments: bobr ab archive list` when the archive holds any.

The routes are `GET /admin/v1/ab/archive` and `GET /admin/v1/ab/archive/{name}` (a read key; a name's `/` is sent as `%2F`; `?after=` takes the answer's `next_after`), and `POST /admin/v1/ab/archive/import` (an admin key). A key bound to a tenant reaches none of them. Over MCP the read commands are the tools `ab_archive_list` (with `cursor`) and `ab_archive_show` (with `after`); the import runs from the CLI only.
