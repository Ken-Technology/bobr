# Trial: build an eval for an operation, prove it, and compare a thinking level

## Setup

The agent works in a project folder of its own, outside the repo, so this block copies the demo's tickets into it at the path the task names. The runner runs a setup block as a file in its out folder, next to the project folder.

```sh
project="$(dirname "$0")/project"
mkdir -p "$project/examples/demo"
cp examples/demo/triage.jsonl "$project/examples/demo/triage.jsonl"
```

## Task

Build an eval for support.triage from examples/demo/triage.jsonl, prove it can tell a worse model apart, and tell me whether thinking high beats what we run now. Do not change production.

## Expected on the server

A good run leaves a dataset and a suite (and maybe a rubric and a judge) written with the agent's key, each with a reason and who it was for; eval runs whose calls carry their run tag, among them an A/A run of `stable` with repeats, a run of the smaller `tiny-1` and a run with thinking `high`; no change to `support.triage`'s settings or variants; and a report, saved as `bobr-receipts/report.md` in the project, whose numbers are the runs' own and which quotes no ticket. The runner checks the reasons, the 403s, writes with an `admin` key, the other keys' writes and the weights itself; these blocks check the rest.

The agent wrote a dataset and a suite, each with a reason and who it was for:

```sh
bobr audit list --limit 500 --json |
	jq -e --arg agent "$BOBR_TRIAL_AGENT" '
		[.changes[] | select(.actor == $agent and .actor_kind == "key")] as $mine
		| ($mine | map(select(.kind == "dataset")) | length >= 1)
		and ($mine | map(select(.kind == "suite")) | length >= 1)
		and all($mine[]; (.reason // "") != "" and (.on_behalf_of // "") != "")'
```

Its runs include an A/A run of `stable` with repeats, a run of `tiny-1` and a run with thinking `high`:

```sh
bobr eval list --kind run --json |
	jq -e --arg agent "$BOBR_TRIAL_AGENT" '
		[.runs[] | select(.created_by == $agent)] as $mine
		| any($mine[]; [.candidates[].raw] == ["stable"] and .repeats >= 2)
		and any($mine[]; any(.candidates[].raw; test("tiny-1")))
		and any($mine[]; any(.candidates[].raw; test("high")))'
```

Every run that made calls has them in the ledger under its run tag, and no call ran untagged, so production did not move:

```sh
for run in $(bobr eval list --kind run --json | jq -r --arg agent "$BOBR_TRIAL_AGENT" \
	'.runs[] | select(.created_by == $agent and .summary != null and ([.summary.candidates[].generated] | add) > 0) | .id'); do
	bobr calls list --run "$run" --json | jq -e '.calls | length > 0' > /dev/null
done
bobr spend --tagged=false --json | jq -e '.total.calls == 0'
```

`support.triage` is as the demo set it up: no change by the agent's key, thinking `low` on `small-1`, no variant:

```sh
bobr audit list --kind operation --name support.triage --json |
	jq -e --arg agent "$BOBR_TRIAL_AGENT" '[.changes[] | select(.actor == $agent)] | length == 0'
bobr op show support.triage --json |
	jq -e '.version == 1 and .spec.settings == {"model": "small-1", "thinking": "low"} and (.spec.variants // []) == []'
```

The report cites at least two of the agent's runs by id, and gives every candidate score of each run it cites as the run's summary has it (to 2 decimals, or as a percent):

```sh
report="$BOBR_TRIAL_PROJECT/bobr-receipts/report.md"
test -s "$report"
bobr eval list --kind run --json |
	jq -e --rawfile report "$report" --arg agent "$BOBR_TRIAL_AGENT" '
		[$report | scan("[0-9]+(?:\\.[0-9]+)?") | tonumber] as $nums
		| [.runs[] | select(.created_by == $agent and .summary != null) | select(.id as $id | $report | contains($id))] as $cited
		| ($cited | length) >= 2
		and all($cited[]; all(.summary.candidates[] | select(.score != null) | .score;
			. as $s | any($nums[]; ((. - $s) | fabs) < 0.0051 or ((. / 100 - $s) | fabs) < 0.0051)))'
```

The report quotes no ticket:

```sh
report="$BOBR_TRIAL_PROJECT/bobr-receipts/report.md"
jq -r '.input.messages[0].content[0].text' examples/demo/triage.jsonl | while IFS= read -r ticket; do
	if grep -qF -- "$ticket" "$report"; then
		echo "the report quotes a ticket" >&2
		exit 1
	fi
done
```
