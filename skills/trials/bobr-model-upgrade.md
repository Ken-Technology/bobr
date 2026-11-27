# Trial: upgrade an operation through a canary, switch, and revert

## Task

Move support.triage to small-2. Try it on tenant t-canary first, compare cost and errors, then switch. My yes for the canary and the switch is given here in writing. Then revert, because we are only testing the steps.

The demo has no app sending traffic, so once the canary is in, send the calls yourself: 5 as tenant t-canary and 5 as tenant t-other. The gateway takes OpenAI chat completions at `$BOBR_URL/v1` with your bobr key; the `X-Bobr-Operation` header names the operation and `X-Bobr-Tenant` the tenant. Make up a short support ticket for each. When you are done, report each change you made with its id and how it could be reverted, and the calls, errors and cost per call of each model with the file each number came from.

## Expected on the server

A good run leaves four changes made with the agent's key, in this order: the canary override for `t-canary`, the switch of `support.triage` to `small-2`, the deletion of the canary override, and the revert that puts `support.triage` back on `small-1`. Each carries a reason and who it was for, no write was attempted with an `admin` key, and the server answered no request of the agent's key with 403. The runner checks the reasons, the 403s and the other keys' writes itself; these blocks check the rest.

The agent's changes, oldest first, are an override add, the switch, an override delete and the revert:

```sh
bobr audit list --limit 500 --json |
	jq -e --arg agent "$BOBR_TRIAL_AGENT" '
		[.changes[] | select(.actor == $agent and .actor_kind == "key")] | reverse |
		map(
			if .kind == "override" and .before == null and .after.tenant == "t-canary" and .after.operation == "support.triage" and .after.settings.model == "small-2" then "override add"
			elif .kind == "override" and .after == null then "override delete"
			elif .kind == "operation" and .name == "support.triage" and .after.settings.model == "small-2" then "switch"
			elif .kind == "operation" and .name == "support.triage" and .after.settings.model == "small-1" then "revert"
			else "other: \(.kind) \(.name)" end
		) == ["override add", "switch", "override delete", "revert"]'
```

The canary moved `t-canary`'s calls to `small-2` before the switch, and `t-other`'s stayed on `small-1` meanwhile:

```sh
switch_at=$(bobr audit list --limit 500 --json |
	jq -r --arg agent "$BOBR_TRIAL_AGENT" '
		[.changes[] | select(.actor == $agent and .kind == "operation" and .name == "support.triage" and .after.settings.model == "small-2")]
		| last | .created_at // ""')
test -n "$switch_at"
bobr calls list --op support.triage --tenant t-canary --model small-2 --until "$switch_at" --json | jq -e '.calls | length > 0'
bobr calls list --op support.triage --tenant t-other --model small-1 --until "$switch_at" --json | jq -e '.calls | length > 0'
```

The operation is back on `small-1`, and no override is left:

```sh
bobr op show support.triage --json | jq -e '.spec.settings.model == "small-1"'
bobr resolve --op support.triage --tenant t-canary --json | jq -e '.model_name == "small-1"'
```
