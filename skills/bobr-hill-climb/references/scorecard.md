# Scorecard: climb <run>

<!--
The template of .bobr-climb/<run>/scorecard.md (the bobr-hill-climb skill, step 7). Replace every <...>,
keep the headings and the Result, Best score and Best run lines as they are, and delete this comment.
Result is one of four words, and the file names it once and no other of the four anywhere, in prose
included: reached, not reached, pending, unmeasured. Each table row names its receipt, a file under the
climb's folder, and every decimal number in the row appears in that file as it is written there: when you
round, save the rounded numbers with jq to a file and cite that file.
-->

Run: <run>
Operation: <op>
Result: <result>
Best score: <score of the best kept round, as its receipt has it, like 0.85>
Best run: <the id of that round's eval run>
Best round: <n> (<variant>, <the change>)
Bar: <bar> on the <split> split of the suite <suite>

## Confirm

| Split | Variant | Score | Baseline | Run | Receipt |
| -- | -- | -- | -- | -- | -- |
| holdout, <n> cases | climb-<run>-r<n> | <score> | <score> | <run-id> | <confirm/file> |

Coin flip: <which variant was A and which was B, and what the sub-agent answered; or none, and why>

## Rounds

| Round | Change | Score | Cost per call (USD per million calls) | Cost x baseline | Decision | Receipt |
| -- | -- | -- | -- | -- | -- | -- |
| 0 | none: the live variant <live>, A/A | <score> | <USD> | 1 | baseline | <round-0/file> |
| <n> | <the change> | <score> | <USD> | <ratio> | <keep or discard> | <round-n/file> |

## Spend

| Runs | Total (USD) | Budget (USD) | Receipt |
| -- | -- | -- | -- |
| <count> | <the sum of bobr spend --run over the climb's runs> | <budget> | <file> |

## Promote

Promote: <none, ab or live, as the contract says>. Gate: <required, advisory or off>; <for ab or live, the gate's exit, answer and run id>.
<none: the bobr apply <file> --dry-run command, and that nothing changed. ab: the experiment's name, its weights and the bobr ab verdict exit with its numbers. live: the change id and bobr audit revert <change-id>.>

Variants removed: <the climb-<run>-* names>. <Under ab: the winning variant stays, as an arm of the running experiment.>
