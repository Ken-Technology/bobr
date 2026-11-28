---
test: demo
---

# Run a batch job

Hand bobr a file of requests and a deadline, and it runs each row on the cheapest lane that still meets the deadline: here a vendor's batch API at half the price of a normal call. Every attempt lands in the ledger, and the job shows what it cost next to what the same rows would have cost as normal calls.

## You need

The demo stack of the [quickstart](../quickstart.md), and jq. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://localhost:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://localhost:9901
```

The rows are `examples/batch/rows-20.jsonl`: 20 chat requests, one per line, each with its own `custom_id`.

## 1. Tell bobr the vendor has a batch API

A vendor's `batch` block says it takes batches. `expected_minutes` is the turnaround bobr assumes until it has measured 10 of the vendor's batches. Without it, bobr assumes the whole 24-hour window and sends no batch work for a deadline under a day. The demo's fake vendor ends a batch at once, so one minute is honest here:

```sh test
bobr set vendor fake-a --patch '{"batch": {"expected_minutes": 1, "cancel_minutes": 1}}' --reason "fake-a takes batches"
```

```text output
vendor fake-a is now version <any> (change <any>)
```

## 2. Give the model a batch lane

A lane is one more entry in the model's route, with its own price. Add `fake-a` on the `batch` lane, in the model's first tier, at half the sync price. `bobr model lane add` reads the model, adds the entry and writes it back with the version it read:

```sh test
bobr model lane add small-1 --vendor fake-a --lane batch --tier 0 --price-input 0.5 --price-output 1 --reason "batch at half price"
bobr get model small-1 --json | jq -c .spec.route
```

```text output
model small-1 is now version <any> (change <any>)
[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"},{"vendor":"fake-a","vendor_model":"small-1","lane":"batch","price":{"input":0.5,"output":1}}]}]
```

Live calls never use the new entry: they run on the sync entries only.

## 3. Plan before you submit

`bobr batch plan` shows where each row would run, at what estimated cost, and when it would finish, and stores nothing. With a 24-hour deadline every row fits the batch lane:

```sh test
bobr batch plan --rows examples/batch/rows-20.jsonl --op support.triage --within 24h --json |
  jq -c '{rows, targets: [.targets[] | {target: "\(.target.vendor)@\(.target.lane)", rows}], cheaper: (.est_usd < .sync_equivalent_usd), stats_source}'
```

```text output
{"rows":20,"targets":[{"target":"fake-a@batch","rows":20}],"cheaper":true,"stats_source":"prior"}
```

`stats_source` is `prior`: bobr has not measured `fake-a`'s batches yet, so it plans with `expected_minutes`.

## 4. Submit the file and wait

`bobr batch submit` creates the job, adds the file's rows in pages, starts it and, with `--wait`, reads it until it ends. It exits 0 when the job ends, whatever its rows did: its `counts` say how many succeeded:

```sh test
job=$(bobr batch submit examples/batch/rows-20.jsonl --op support.triage --within 24h --wait --json | jq -r .id)
bobr batch show "$job" --json | jq -c '{state, succeeded: .counts.succeeded, on_batch: .by_lane.batch.rows}'
```

```text output
{"state":"completed","succeeded":20,"on_batch":20}
```

This takes about a minute: bobr reads a vendor batch's status 30 seconds after it sends it, then again until the batch ends.

## 5. Read the results

Results come in pages of up to 1,000 rows, in the order the rows were added, each under your own `custom_id`. The vendor never saw those ids: bobr sends its own.

```sh test
bobr batch results "$job" --json | jq -c '.results[0] | {custom_id, state, lane, answered: (.response != null), attempts: (.attempts | length)}'
```

```text output
{"custom_id":"memo-001","state":"succeeded","lane":"batch","answered":true,"attempts":1}
```

## 6. See what it saved

The job keeps its cost, what the same usage costs at the sync price, and the difference. Each row's attempt is a ledger row with lane `batch` and the job's id. The ledger writes those rows a moment after bobr reads the answers in, so the job can read `completed` just before its last rows land: this waits up to a minute for all 20:

```sh test
bobr batch show "$job" --json | jq -c '{saved: (.savings_usd > 0), half: (.cost_usd * 2 - .sync_equivalent_usd | fabs < 1e-9), superseded_usd}'
for i in $(seq 120); do
  [ "$(bobr calls list --job "$job" --json | jq '.calls | length')" -ge 20 ] && break
  sleep 0.5
done
bobr calls list --job "$job" --json | jq -c '[.calls[] | .lane] | {rows: length, lanes: unique}'
```

```text output
{"saved":true,"half":true,"superseded_usd":0}
{"rows":20,"lanes":["batch"]}
```

`superseded_usd` is the hedge tax: answers a vendor billed after bobr had already answered their rows elsewhere. It stays 0 unless a late vendor batch is given up on.

## 7. Explain the job

`bobr batch explain` lists what happened to the job, oldest first: its creation and start, the plan, the vendor batch sent, the end. With `--row` it adds one row's attempts across lanes and vendors:

```sh test
bobr batch explain "$job"
```

```text output
AT<any>KIND<any>CHUNK<any>ROWS
<any>created<any>
<any>started<any>
<any>planned<any>
<any>submitted<any>
<any>completed<any>
```

## Next

- [Batch jobs](../batch.md): lanes, deadlines, escalation, failover, open jobs and the OpenAI-compatible routes.
- [The CLI](../cli.md#batch-jobs): every batch command and its flags.
- `bobr batch targets --model small-1` shows each lane's turnaround and failure rate, measured or prior.
