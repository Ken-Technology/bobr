# Ledger: climb <run>

<!--
The template of .bobr-climb/<run>/ledger.md (the bobr-hill-climb skill, step 4). Write the title and the
line under it once, then append one "## Round <n>" block per round, and delete this comment. Append the
first two lines of a round before its eval runs, and the rest after. Never edit an entry: a correction is
a line appended at the end of the file, naming the round it corrects.
-->

Entries are appended, one per round, and never edited. Each number is copied from a file under the climb's folder, named in the entry.

## Round <n>

- Prediction, written before the run: <what will change, by how much, and why>
- Change: <the one setting and its value>, from the best kept variant, <best>.
- Variant: climb-<run>-r<n> at weight 0, change <change-id> (revert: bobr audit revert <change-id>)
- Eval run: <run-id>, the run tag of its calls
- Primary: <score> [<low>, <high>] on <n> dev cases
- Paired difference against variant:<best>: <diff> [<low>, <high>], <count> cases flipped
- Cost per call: <USD> USD per million calls, <ratio> times the baseline, limit <limit>: <holds or broken>
- p95 latency: <ms> ms, limit <ms> ms: <holds or broken>
- Error rate: <share>, limit <share>: <holds or broken>
- Decision: <keep or discard>: <why, with its numbers>
- Spend: <USD from bobr spend --run <run-id> --json> USD
- Receipts: round-<n>/<file>, round-<n>/<file>, ...
