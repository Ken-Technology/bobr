---
test: none
---
# A/B tests

An A/B test runs two or more variants of one operation side by side on live calls, and tells you which one is better: on cost, errors and latency, which bobr measures itself, and on the business results your app reports, such as a reply or a booking. This page explains how to set one up, how to read its report, and what bobr does on its own while it runs. Every name here is invented: the operation `support.draft`, the experiment `draft-concise`, the unit `u0042`.

## When to run an experiment

Run an experiment when the question needs real traffic: does a cheaper model keep the reply rate, does a shorter prompt cut cost without more errors, is the new vendor as fast under real load. An experiment takes days, because it waits for enough units and for their outcomes.

Something lighter is often enough:

- **An eval run** answers "is the text still good" on cases you already have, in minutes, with no user seeing the change. Start there when quality is the question.
- **A replay** (below) runs both arms of an experiment's phase on the same captured inputs, and compares them case by case. Use it to check quality next to a running test.
- **A plain switch** with `bobr op set` and `bobr audit revert` is enough when nothing needs measuring, like a vendor's new model version you trust.

## How it fits together

An experiment is a registry object of kind `experiment`. It points at one operation, and that operation's variants are its arms. The weights stay on the variants, so one place sets the split: `bobr variant list support.draft` shows each weight and the live share it gives.

- **Assignment is sticky.** The same unit always gets the same arm. bobr picks the arm by weighted rendezvous hashing, salted with the experiment's name. Raising one arm's weight only moves units into that arm, and a new experiment never inherits the last one's split. Assignment never touches the database and never fails a call.
- **Some calls never count.** A call that names its variant (the `X-Bobr-Variant` header) or carries a run tag (`X-Bobr-Run`) is left out of every report. A call that names its variant runs that variant; a run-tagged call with no variant named is drawn like any other.
- **Reports read trusted rows only:** the rows the gateway wrote for this experiment and this phase. Rows an app posts to the ledger never count.

## Create an experiment

Add the treatment as a variant at weight 0 first, so it takes no traffic yet:

```sh
bobr variant add support.draft concise --model ab-small --max-tokens 256 --note "shorter drafts on a smaller model"
```

Then write the experiment as a draft with the generic `bobr set`:

```sh
bobr set experiment draft-concise --note "test shorter drafts" --spec '{
  "operation": "support.draft",
  "control": "default",
  "unit": "unit",
  "primary": {"metric": "cost_per_call"},
  "guardrails": [{"metric": "error_rate", "max_worse": 0.02}],
  "metrics": ["outcome:reply"],
  "outcome_window_seconds": 86400,
  "mde": 0.05,
  "planned_units": 2000,
  "alpha": 0.05,
  "mode": "sequential",
  "auto_stop": true
}'
```

| Field | Default | What it means |
| -- | -- | -- |
| `operation` | required | the operation under test |
| `control` | `default` | the variant the others are compared with |
| `unit` | `unit` | what is randomized: see [Pick the unit](#pick-the-unit) |
| `primary` | required | the metric that decides, such as `{"metric": "cost_per_call"}`; `better` (`lower` or `higher`) overrides the metric's own direction |
| `guardrails` | none | limits a treatment must not break: `{metric, max_worse, relative}`. `max_worse` is absolute, or a share of the control's value with `relative: true` (0.25 is 25% worse) |
| `metrics` | none | more metrics to watch, such as `outcome:reply`; every call metric is always shown |
| `outcome_window_seconds` | 604800 (7 days) | how long after a unit's first call its outcomes count; at least 60 |
| `mde` | none | the smallest relative change worth finding, such as 0.05 for 5%; it makes the verdict `equivalent` possible |
| `planned_units` | none | units per arm the test plans for; `fixed` mode needs it |
| `alpha` | 0.05 | the false positive rate, above 0 and at most 0.2 |
| `mode` | `sequential` | `sequential` or `fixed`: see [Read an interval](#read-an-interval) |
| `auto_stop` | true | whether a broken guardrail drains the arm and stops the test |

The call metrics are `cost_per_call`, `cost_per_ok_call`, `error_rate`, `fallback_rate`, `latency_ms`, `ttft_ms`, `input_tokens`, `output_tokens`, `reasoning_tokens`, `cache_read_share`, `response_cache_hit_rate` and `calls_per_unit`, and the descriptive `latency_p50`, `latency_p95` and `ttft_p95`. `cache_read_share` is the share of the prompt's tokens (input, cache reads and cache writes) that the vendor's prompt cache served, from 0 to 1. Your app brings `outcome:<name>` (the share of units that had the outcome), `outcome_value:<name>` (the sum of its values per unit) and `score:<name>`. A descriptive metric is shown, but is never a primary metric or a guardrail.

The experiment's `state` is `draft`, `running`, `stopped` or `concluded`. It changes only through `bobr ab start`, `bobr ab stop`, `bobr ab conclude` and auto-stop. Any other write that tries, like `bobr set experiment draft-concise --patch '{"state": "running"}'`, answers `409 conflict`.

While an experiment runs, its `operation`, `control`, `unit` and `started_at` stay as they are: a write that changes one, like `bobr set experiment draft-concise --patch '{"unit": "tenant"}'`, answers `409 conflict` naming the field. Changing them mid-test would pool two operations in one phase, move units between arms, or switch the arm every comparison is against. To test something else, stop the experiment and create a new one. Its other fields, such as `metrics` and `guardrails`, can change while it runs.

A project runs at most 50 experiments at once, or the project setting `ab.max_running`.

In the app, Operations > Experiments > New experiment writes the same draft in a form: the operation, its variants with the control, the primary measure and which way is better, the guardrails, more measures to show, the split, the smallest change worth seeing with the plan for it, how the result is read, and whether a broken guardrail stops the test. The review says in words what the draft will do before it is saved. Edit on an experiment's page changes a draft or a running experiment; while it runs, the operation, the control and the split are read only there, as they are to `bobr set`.

## Pick the unit

The unit is what gets one arm for the whole test. Pick the thing whose outcome you measure:

- `unit` (the default): the `X-Bobr-Unit` header. Use it for a conversation, a ticket or a lead: the thing an outcome like a reply belongs to.
- `tenant`: the `X-Bobr-Tenant` header. Use it when a whole customer must see one behavior.
- `entity`: the `X-Bobr-Entity` header.
- `call`: each call is drawn on its own. Only call metrics make sense then, and there are no outcomes per unit.

A call with no unit key is drawn on its own, as with `call`, and the split check counts it under `no_unit_calls`: send the key on every call.

Unit keys are opaque ids. Never use an email address, a name or any other personal data as a unit key: hash it in your app first, and send the same hash with the outcome.

## Start, ramp and phases

Start with a small canary:

```sh
bobr ab start draft-concise --weights default=90,concise=10 --note "canary"
```

`bobr ab start` sets the weights it names and the state `running` in one audited change.

In the app, Start on a draft's page does the same in two steps. First pick each variant's share of the traffic, in whole percents that add up to 100, with what the plan says at those shares. Then Review runs the start as a dry run and says what starts and what it writes; Start sends it, every variant's weight included, a 0 too.

Then watch the first report. When nothing looks wrong, ramp up:

```sh
bobr ab ramp draft-concise --weights default=50,concise=50 --note "ramp"
```

Every change to the arms' weights or settings starts a new **phase**: a ramp, `bobr variant set` on a live arm's model, or a change to the operation's own settings that a live arm inherits (one it does not set itself). A change outside the operation that touches what an arm runs, such as a new version of its model or a prompt label it follows, does not: it shows as an event on the timeline. A report reads one phase and never pools phases, because units before and after the change saw different things. So ramp for safety, and measure in the last phase. `bobr ab show draft-concise` lists every phase with its weights and start, and the events between them.

Because assignment is sticky, a ramp from 10% to 50% moves only units of `default` into `concise`. A unit that was in `concise` stays there.

`bobr ab stop draft-concise` stops the test and leaves the weights as they are.

## The eval gate

An operation or a group can ask for a passing eval before a variant gets more traffic. Set `settings.eval_gate` to one of three values:

- `required`: bobr refuses a raise of a variant's weight until that variant has a passing eval.
- `advisory`: bobr lets the raise through and lists what failed.
- `off`: bobr checks nothing. Unset means `off`, and bobr sets no gate by itself.

```sh
bobr set operation support.draft --patch '{"settings": {"eval_gate": "required"}}' --note "gate raises"
```

The operation's own value wins, then its group's, then the project defaults'. The stored values decide: a write cannot lift its own gate in the same batch. Lowering a gate needs the `admin` role.

`required` holds on every write path and for every role below `admin`: `bobr ab start`, `bobr ab ramp`, `bobr ab conclude --ship`, `bobr variant add --weight`, `bobr variant set --weight`, `bobr set operation`, `bobr op set`, `bobr apply` and the routes behind them.

**What counts as a raise.** A variant is raised when its weight after the write is above its weight before. A variant the operation did not have counts as 0 before. A write that takes the stable variant (below) to 0, or removes it, also raises every variant it leaves above 0, since all of the traffic moves to them, unless the stable variant is a treatment arm of a running test: pulling an arm out of a test always passes, as auto-stop's drain does. These are never checked:

- the stable variant: `default` while its weight is above 0, else the variant with the highest weight. Shipping the control of a test raises it.
- a new operation, a name never written before: nothing runs on it yet. An operation deleted and created again is checked against its spec before the delete.
- a revert, such as `bobr audit revert`: it goes back to a state that was valid before.
- a lowered weight.
- a settings change at the same weight.

**What counts as a passing eval.** The default suites of the operation are its suites with `default: true`. For each one, bobr takes the newest finished server run (`done`, `stopped` or `failed`) that compares `variant:<v>` and started after the variant's settings last changed. Runs still running or paused are passed over, and client runs never count. The gate must answer `pass` on every default suite. A judge counts only at calibration status `gate`; below it, the suite's code checks decide. A raise that also changes the variant's settings always fails: no run can have tested settings that are not written yet.

**The order that works.** Add the variant at weight 0, run the eval, then raise it:

```sh
bobr variant add support.draft concise --model small-2 --weight 0 --note "new arm"
bobr eval gate --suite draft-quality --candidate variant:concise
bobr ab start draft-concise --weights default=90,concise=10 --note "canary"
```

`bobr variant set support.draft concise --weight 10` works in place of `bobr ab start` outside a test.

**A refusal** answers 409 `check_failed`, and the CLI exits 5. The error lists one check named `eval_gate` per variant that failed, with a message such as:

```text
variant concise of support.draft: suite draft-quality has no finished server run of variant:concise since its settings changed
```

Nothing is written. A dry run is refused the same way.

**Advisory.** Under `advisory`, the raise is applied and audited as usual. Its answer lists each failed check in `warnings`, and the CLI prints each after its normal output:

```text
operation support.draft is now version 7 (change 112)
warn: eval_gate: variant concise of support.draft: operation support.draft has no default suite
```

The exit code stays 0. With `--json`, the CLI prints only the body, which holds the same checks in `warnings`.

**Admins.** A write with an `admin` key skips the gate, as it skips the prompts promotion checks. Its change row is the record of who raised the weight and why.

## Read the report

```sh
bobr ab report draft-concise
bobr ab report draft-concise --phase 1
bobr ab report draft-concise --fresh
```

bobr stores a report of each running experiment every `ab.report_every_seconds` (300 by default), and a final report of the last phase once the experiment stops or concludes. Those are the reports that send alerts and run auto-stop (below). A plain read answers the newest stored report of the phase, the current one unless `--phase` says otherwise. `--fresh` computes it now and stores it too, but sends no alert, and it never holds back the next stored report. `bobr ab history draft-concise --metric cost_per_call` shows one metric's hourly values over a phase.

The report leads with its result in one sentence: `result` in the JSON, and the first line of `bobr ab report`, such as `concise is better than control default on cost_per_call: -8.0% (95% interval -12.1% to -3.9%).` It names the arm the verdict is about (the winner; while the result is undecided, the first treatment still undecided, so an arm already settled never leads it; else the first treatment), the primary metric, the change with its interval and, for an undecided arm, the units per arm that would settle it. It is worked out from the report at each read, so an older stored report has one too. An absolute change is written in its metric's unit, as the report's tables write it: `+25.0%` on `error_rate`, `-60 ms` on `latency_ms`, `+$0.0123` on `cost_per_call`.

Then each arm says what its calls sent (`sent`): the model, the thinking level and the prompt version of each call's last attempt, with how many calls sent each. A draft prompt's version is `0`, which the report shows as `draft`; a group that sent no prompt has no `prompt_version`. A scope override, a family move or a prompt label that moved during the phase shows here as a second group. A report stored before bobr recorded this says `not recorded` until it is computed again (`--fresh`, or the next stored report).

Each metric is computed per unit, then per arm. Clustering by unit keeps the intervals honest: one busy unit's hundred calls are not a hundred independent samples. The report shows, per metric, each arm's value with its interval, and each treatment's change against the control with its interval and its verdict.

p50 and p95 latencies are descriptive: they are shown and never decide.

In the app, an experiment's page (Operations > Experiments, then its name: `#/experiments/<name>`) reads in the same order: the result sentence first, with the numbers it reads under it, then What each variant ran, each `sent` group with its share of the arm's calls (Not recorded on an older report), then the Results tab for the phase the header shows, with a switch there when the experiment has had more than one: the split check, each metric with its interval, the guardrails and the newest replay.

### Read an interval

An interval is the range the true change lies in, at the experiment's `alpha`. When the whole interval is on the good side of 0, the treatment is `better`; on the bad side, `worse`. When it crosses 0, the test cannot tell yet: `undecided`, with the units per arm it would need.

- **`sequential`** (the default) intervals stay valid however often anyone looks. You can read the report every hour and stop as soon as it decides, without raising the false positive rate. The price is a wider interval at a given size: the planner shows how many more units that takes.
- **`fixed`** intervals are narrower, so a test needs fewer units, but they are valid only when read once, at the planned size. A `fixed` experiment needs `planned_units`, and shows no verdict before each arm reaches it. Looking early and stopping on a good number is exactly what `fixed` cannot survive.

### Verdicts

Each treatment gets `better`, `worse`, `equivalent` (with `mde` set, its whole relative interval is inside plus or minus `mde`) or `undecided`, on each metric. The experiment's verdict comes from the primary metric:

- `better`: a treatment is better, and it is the winner.
- `equivalent`: the winner is equivalent on the primary metric and cheaper, or, with no winner, every treatment is equivalent or worse and at least one is equivalent.
- `worse`: every treatment is worse.
- `undecided`: not yet.
- `untrustworthy`: the split check failed, so no number on the report can be trusted.
- `guardrail`: a treatment broke a guardrail.
- `no_control`: the control has no units in this phase. Right after a start, before any call, the result says `No result yet: control default has had no units in this phase.` and the page shows no warning; with the control at weight 0 it says no arm is compared with it, and the page warns.

The result sentence says the same verdict in words: which arm, against the control, on which metric and by how much; for untrustworthy, the split check's finding; for guardrail, the guardrail and its limit.

A script or a CI step reads it with `bobr ab verdict draft-concise`, which prints the verdict as JSON and exits 0 when a treatment is the winner, 7 when the verdict is decided with no winner, and 8 when it is not decided yet. See [the CLI](cli.md#ab-tests).

## The split check

The split check compares the units in each arm with the shares the weights promise. Its test stays valid however often it runs, like the intervals. Its status:

- `ok`: the split matches.
- `too_few`: under 100 units, too early to tell.
- `mismatch`: the counts are too far from the weights (evidence of at least 1,000 against a fair split).
- `leak`: units in an arm at weight 0, or more than 1% of units seen in two arms (crossovers).

An experiment's page says each in words on its Split check card: Split as planned, Too few units yet, Shares off plan and Units leaked.

On `mismatch` or `leak` the experiment's verdict is `untrustworthy`. Do not ship on it. Look for what makes one arm get more units than its weight: a client that retries only on one arm with a new unit key, a cache in front of bobr that answers some calls itself, unit keys that change between calls, or traffic one arm draws that the other does not. Fix the cause, then ramp (a new phase) to measure again. bobr never changes a weight on a split mismatch or a leak.

## Outcomes and maturity

An outcome is a business result your app reports for a unit: a reply, a booking, a purchase. Post it from the app with the SDK:

```ts
await client.outcome({ name: "reply", unit: "u0042", externalId: "reply-8812" });
```

```cs
await client.OutcomeAsync(new Outcome("reply") { Unit = "u0042", ExternalId = "reply-8812" });
```

or with `POST /v1/outcomes`, or by hand with `bobr outcome add --name reply --unit u0042 --external-id reply-8812`. Name one subject: a unit, a tenant, an entity, or a call (`--call`, the call's `X-Bobr-Call-Id`, from which bobr fills the unit). `--external-id` makes a retry safe: the same id is stored once. An outcome carries a name, a number and ids only, never text.

An outcome counts only inside the unit's window: from the unit's first call in the phase until `outcome_window_seconds` later. And a unit counts only once its whole window has passed: it has **matured**. So right after a ramp, `outcome:reply` reads few units, and its note says how many have matured, such as `matured units concise 412 of 990, default 405 of 1010`. This keeps an arm that started later from looking worse just because its units had less time.

Pick a window that covers most outcomes: a reply that usually comes within a day needs a window of a day or two.

## Scores

`score:<name>` compares arms on scores from bobr's evals features. Who gave the score decides whether it may decide the verdict:

- a person's or an app's own scores always decide, read together: a call that has both counts once, with the mean of its scores;
- an LLM judge's scores decide only when the judge's calibration status is `gate`;
- imported scores never decide: they are shown, not trusted.

## Guardrails and auto-stop

A guardrail is a limit on how much worse a treatment may be on one metric, like `{"metric": "error_rate", "max_worse": 0.02}`: at most 2 points more errors than the control. It is broken when the change's interval is beyond the limit with confidence, not when one reading looks bad.

When a treatment breaks a guardrail and `auto_stop` is on, bobr:

1. lowers that arm's weight to 0 (the drain),
2. stops the experiment, with the end reason `guardrail <metric>`,
3. writes both as audited changes with the actor `ab` of kind `system`, and a note that names the metric, its change and its interval,
4. sends the `ab.guardrail` alert.

It never raises a weight, never touches the control, and never acts on a split mismatch or a leak.

To undo a drain, find its change and revert it:

```sh
bobr audit list --kind operation --limit 5
bobr audit revert 24 --note "the vendor fixed its errors"
```

A drained test is stopped. To measure again, fix the arm and create a new experiment.

## Alerts

bobr sends three alerts:

- `ab.srm`: the split check found a mismatch or a leak.
- `ab.decided`: the primary metric reached a verdict for some arm: `better`, `worse` or `equivalent`. It goes out even when that arm is worse, or when the report's verdict is `untrustworthy`.
- `ab.guardrail`: a guardrail broke.

Each goes to every channel the project setting `ab.notify` names, at most once per experiment, phase and type. The stored report lists each alert it sent, with each channel's delivery state. Channels are an admin's settings write:

```sh
bobr channel set ops --type webhook --url https://hooks.example.com/bobr --note "A/B alerts"
bobr set settings project --patch '{"ab": {"notify": ["ops"]}}' --note "A/B alerts to ops"
```

## Plan a test

The planner reads the operation's own ledger and says how many units per arm and how many days a 50/50 test needs to find a given relative change:

```sh
bobr ab plan --op support.draft --metric cost_per_call --mde 0.05
```

It answers for both modes: `units_per_arm.sequential` and `units_per_arm.fixed`, and the days at the operation's current traffic. `--share 0.2` plans for a test that gets 20% of the traffic; `--since 30d` reads more history.

## Replay

A replay runs both arms of a phase on the same captured inputs, as an eval run on a suite, and shows the paired diff, case by case, on the phase's report under `replay`. It also says which arms changed since that phase. It needs bobr's eval runs: until a server has them, its replay route, `POST /admin/v1/experiments/{name}/replay`, answers `not_found`.

```sh
bobr apply examples/ab/suite.yaml
bobr ab replay draft-concise --phase 2 --suite draft-quality --sample 20 --note "quality check of phase 2"
```

The suite runs on the experiment's operation; `examples/ab/suite.yaml` holds one. The replay takes up to `--sample` captured calls of the phase (50 when left out), split evenly across its arms, into a new dataset named `ab.<experiment>.p<phase>-<unix seconds>`. Then it starts an eval run of the suite on that dataset, with the control as the baseline. `--phase` picks the phase, the newest when left out, and `--dry-run` answers what the replay would do without writing anything.

Each arm runs as the registry holds it now, not as it was during the phase. When an arm's settings changed since the phase, or its operation's settings did, the replay's answer says so, and so does the report. The phase's report shows the newest replay under `replay`: its run, the run's status, and once the run is done, each treatment's paired diff against the control and the gate's answer.

In the app, a person with the `change` role starts one from the Replay card of a phase's Results: Replay opens a panel with the suites that test the experiment's operation and how many calls to take, Review says what it would do (a dry run, which writes nothing), and Start replay starts the run and links to it. The card shows the newest replay with its gate's answer in words (Passed, Got worse, Undecided).

A replay calls vendors, so it has a spend cap: the project setting `ab.replay_cap_usd`, 2 USD in a new project, and never above the project's `tests.run_cap_usd`. The evals features' test caps enforce it, together with the project's daily test cap. Each project sets its own; changing it is an admin's settings write:

```sh
bobr set settings project --patch '{"ab": {"replay_cap_usd": 5}}' --note "a larger replay sample"
```

A sensitive operation cannot be replayed: bobr never stores its inputs.

## Conclude

When the test has decided, ship one arm:

```sh
bobr ab conclude draft-concise --ship default --note "concise model unreliable"
```

`bobr ab conclude` sets the shipped variant to 100 and every other to 0, and the state `concluded`, in one audited change. A concluded experiment cannot start again: to test again, create a new one, which gets a fresh split.

Raising production traffic to a new arm is a decision for a person. An agent with a `change` key can ramp and conclude, but its skills tell it to ask a person first.

## Roles

| Command | Role |
| -- | -- |
| `bobr ab list`, `bobr ab show`, `bobr ab report`, `bobr ab verdict`, `bobr ab history`, `bobr ab plan`, `bobr variant list`, `bobr outcome list` | `read` |
| `bobr set experiment`, `bobr ab start`, `bobr ab ramp`, `bobr ab stop`, `bobr ab conclude`, `bobr variant add`, `bobr variant set`, `bobr variant rm`, `bobr ab replay` | `change` |
| `bobr outcome add`, `POST /v1/outcomes` | `call` |
| `ab.notify`, `ab.replay_cap_usd` and the other project settings, channels | `admin` |

Every write that changes traffic or config is audited: it takes `--note`, `--on-behalf-of` and `--dry-run`, and `bobr audit revert` undoes it. [The CLI](cli.md#ab-tests) lists every A/B command.
