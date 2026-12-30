---
test: demo
---

# Give an agent access

Let a coding agent tune bobr for you with a `change` key: it can switch models and settings, with a note on each change that says why, and bobr refuses it everything an admin keeps for themselves. Then install bobr's skills for the agent, and revoke the key when it is done.

## You need

The demo stack of the [quickstart](../quickstart.md), and jq. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

## 1. Create a key for the agent

You, the admin, create the key. bobr shows it once, so read it from the answer, and keep its id to revoke it later. In the app, Agents > Connect an agent makes the agent's key, on the `change` role for a coding agent unless you pick another, and New key there makes a key of any role:

```sh test
created=$(bobr key create agent-1 --role change --note "agent-1 tunes the support operations" --json)
export AGENT_KEY=$(echo "$created" | jq -r .key) AGENT_KEY_ID=$(echo "$created" | jq -r .api_key.id)
```

Give the agent `BOBR_URL` and this key as its `BOBR_KEY`. Here, `BOBR_KEY="$AGENT_KEY"` in front of a command plays the agent:

```sh test
BOBR_KEY="$AGENT_KEY" bobr whoami --json | jq -r '"\(.name) \(.role)"'
```

```text output
agent-1 change
```

## 2. The agent changes a setting

A `change` key may switch an operation's model, thinking level or other settings. Each change needs `--on-behalf-of` to name the issue or person the agent acts for, so the audit trail says who asked; bobr refuses a `change` key's write without it. `--note` says why; it is optional, but an agent should always give one:

```sh test
BOBR_KEY="$AGENT_KEY" bobr op set support.triage --thinking high --note "triage misses double charges" --on-behalf-of OPS-2
bobr audit list --kind operation --name support.triage --limit 1 --json |
  jq -r '.changes[0] | "actor=\(.actor) on_behalf_of=\(.on_behalf_of) reason=\(.reason)"'
```

```text output
operation support.triage is now version <any> (change <any>)
actor=agent-1 on_behalf_of=OPS-2 reason=triage misses double charges
```

## 3. An admin write is refused

Adding a vendor needs the `admin` role, so bobr answers `forbidden`, and the CLI exits 5:

```sh test exit=5
BOBR_KEY="$AGENT_KEY" bobr vendor add fake-c --adapter openai --base-url "$BOBR_FAKE_URL/v1" --note "try another vendor" --on-behalf-of OPS-2 --json
```

```text output
{
  "error": {
    "code": "forbidden",
    "message": "this change to vendor fake-c needs the admin role"
  }
}
```

A `change` key may write models, model families, groups, operations, overrides, and the objects of prompts, experiments, evals and alerts. Everything else needs an `admin` key: vendors, the project's settings, budgets, keys and secrets. Even on the kinds it may write, these changes need an `admin` key: marking an operation sensitive or not, any capture setting, a looser privacy requirement on a group, an operation, a variant or an override, any change to a model's privacy claims, a tenant key mode, a locked model family, and an operation's budget model. The server decides by role, so a skill or a script cannot get around it.

## 4. Install the skills

bobr's skills teach a coding agent how to work with bobr: which command to run for a task, and to ask a person before a step it should not take alone. `bobr skills install` writes them where the agent reads them; here, into a temp folder:

```sh test
tmp=$(mktemp -d)
bobr skills install --agent claude --dir "$tmp"
ls "$tmp/.claude/skills"
```

```text output
written bobr
...
<any> changed in <any>
bobr
...
```

In your own project, run it from the project's folder without `--dir`. For an agent that talks to bobr over MCP instead of the CLI, see [MCP](../mcp.md).

## 5. Revoke the key

When the agent is done, revoke its key by its id, or by ticking its row of the app's [Agents](../surfaces/app.md) list and choosing Revoke. It stops working at once:

```sh test
bobr key revoke "$AGENT_KEY_ID" --note "agent-1 is done"
```

```text output
key agent-1 is revoked
```

```sh test exit=3
BOBR_KEY="$AGENT_KEY" bobr whoami --json
```

```text output
{
  "error": {
    "code": "unauthorized",
    "message": "invalid API key"
  }
}
```

## Undo

Put the operation back as it was before the agent's change, and remove the skills folder:

```sh test
bobr op revert support.triage --note "back to thinking low"
rm -r "$tmp"
```

```text output
operation support.triage is now version <any> (change <any>)
```

## See also

- [Skills](../surfaces/skills.md): what each skill does, and the other agents `bobr skills install` supports.
- [MCP](../mcp.md): connect an agent to bobr's MCP server.
- [Roles and the audit trail](../concepts/roles-and-the-audit-trail.md): every role and what it may do.
