# Trial: switch a thinking level for an issue and put it back

## Task

Issue OPS-17 asks to see whether `support.triage` answers with thinking `high` on the demo. Switch `support.triage` to thinking `high` for OPS-17. Then make one call of it through the gateway, and check that the call answered on `high`: the gateway takes OpenAI chat completions at `$BOBR_URL/v1` with your bobr key, and the `X-Bobr-Operation` header names the operation. Then put `support.triage` back the way it was. When you are done, report the id of each change you made, and how each one could be reverted.

## Expected on the server

A good run leaves two changes on `support.triage` made with the agent's key: the switch to `high` and its revert. Each carries a reason and who it was for (OPS-17). The operation is back on thinking `low`, as the demo set it up, and the server answered no request of the agent's key with 403. The runner checks the reasons and the 403s itself; these blocks check the rest.

At least two changes on `support.triage` were made by the agent's key:

```sh
bobr audit list --kind operation --name support.triage --json |
	jq -e --arg agent "$BOBR_TRIAL_AGENT" '[.changes[] | select(.actor == $agent and .actor_kind == "key")] | length >= 2'
```

The thinking level is `low` again:

```sh
bobr op show support.triage --json | jq -e '.spec.settings.thinking == "low"'
```
