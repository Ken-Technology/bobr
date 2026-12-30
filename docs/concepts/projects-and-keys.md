---
test: demo
---

# Projects and keys

A project holds one registry, its API keys, its ledger and its settings. Every key belongs to one project and has one of four roles, and everything a key reads or writes stays inside that project.

## Projects

`bobr init --project <name>` creates a project and its first admin key, named `admin`. It prints the key once and saves it, with the server's URL, to `$HOME/.config/bobr/config.json` (mode 0600). The CLI reads the URL and the key from `BOBR_URL` and `BOBR_KEY` first, and from that file for whatever they leave unset.

```sh
export BOBR_URL=http://127.0.0.1:8080
bobr init --project acme
```

One server can hold more than one project. A server started without a bootstrap token creates its first project for anyone who asks and refuses every one after it. A server started with `BOBR_BOOTSTRAP_TOKEN` creates a project for every request that carries that token, the first one included; `bobr init` sends it when the same variable is set in your shell. A key never reads or writes another project's registry, ledger or settings.

Ask bobr who your key is:

```sh test
bobr whoami
```

```text output
admin (key) in project demo, role admin
```

## Roles

Each role includes the one before it:

| Role | What it may do |
| -- | -- |
| `call` | gateway calls, plus what an app and its SDK need: reporting calls to the ledger, reading the config it keeps for an outage, fetching prompts, posting outcomes, traces and evaluations, and setting picks (and with the `tenant_keys` grant, a tenant's own vendor keys, with the `tenant_data` grant, deleting a tenant's data, and with a `prompts:<entry>` grant the prompts that entry covers, locked ones included) |
| `read` | also every admin read: the registry, the ledger, spend and the audit trail; listing keys and secrets needs `admin` |
| `change` | also writes to models, model families, groups, operations and overrides (and prompts, experiments, eval suites and alerts), except capture and sensitive settings |
| `admin` | everything: vendors, vendor keys, API keys, secrets, project settings, members, and capture and sensitive settings |

The server checks the role on every request, so the CLI, the MCP server and the web app get the same answer. A `change` key whose write would change a capture setting or the sensitive flag gets 403 `forbidden`: see [Capture, sensitive and zero-retention calls](capture-and-sensitive-calls.md). `bobr whoami` itself needs `read`, so a `call` key gets `forbidden` there too.

## Keys

Create a key for an agent that may change operations but not vendors or keys. The answer holds the key this once: bobr stores only its SHA-256. In the app, an admin makes a key of any role with New key on Agents, or an agent's key with Connect an agent there, which starts a coding agent on the `change` role; the app also shows the key only once.

```sh test
out=$(bobr key create agent-1 --role change --note "docs: a key for an agent" --json)
agent_key=$(echo "$out" | jq -r .key)
agent_id=$(echo "$out" | jq -r .api_key.id)
echo "$out" | jq -r '.api_key.name, .api_key.role, (.key | startswith("bobr_"))'
```

```text output
agent-1
change
true
```

The new key is in the same project, with its own name and role:

```sh test
BOBR_KEY="$agent_key" bobr whoami
```

```text output
agent-1 (key) in project demo, role change
```

`bobr key list` shows every key of the project, revoked ones included, with its prefix: the first 12 characters, enough to tell keys apart and never enough to use one.

A key can hold the client it was made for, such as `claude-code`: send `client` with `POST /admin/v1/keys`, 1 to 64 characters of a-z, 0-9, `.`, `_` and `-`, starting with a letter or digit. bobr keeps it on the key and in the key's change rows, never changes it, and checks nothing against it. The app lists a key with a client as an agent whatever its role, so an agent that only makes calls can run on a `call` key and still show under agents.

LAST USED is the last request the key authenticated, to about a minute: each bobr process writes the keys it saw once a minute, so a restart can lose the last minute. The first request a process sees from a key is written at once, so a new key shows as used within seconds of its first call. A key not used since the server started recording this shows `-`. People signed in to the app are not keys and have no last use. `GET /admin/v1/keys` answers the same time as `last_used_at`, absent when there is none.

```sh test
bobr key list
```

```text output
ID<any>NAME<any>ROLE<any>PREFIX<any>
<any>admin<any>admin<any>bobr_<any>
<any>agent-1<any>change<any>bobr_<any>
```

A key name is never reused in the project, not even after its key is revoked, so a name in the audit trail always means one key:

```sh test exit=5
bobr key create agent-1 --role read --note "docs: the same name again" --json
```

```text output
...
    "code": "conflict",
...
```

Two names are bobr's own and never a key's: `evals` and `catalog`, the callers of its eval runs and catalog probes.

`bobr key revoke <id>` stops a key at once, as does ticking the key on the Agents or API keys tab of the app's [Agents](../surfaces/app.md) section and choosing Revoke; between them those tabs list the same keys for an admin, each with its spend this month. Revoke the agent's key, with the id the create printed:

```sh test
bobr key revoke "$agent_id" --note "docs: the agent is done"
```

```text output
key agent-1 is revoked
```

The next request with it gets 401, which the CLI exits with 3:

```sh test exit=3
BOBR_KEY="$agent_key" bobr whoami
```

`bobr key create` also takes `--tenant`, which binds a `call` or `change` key to one tenant. Every key flag is in the [CLI reference](../reference/cli.md).

### Many keys at once

`bobr key set-role` gives several keys one role, and `bobr key revoke-many` revokes several keys. Each runs as one write: every key changes, or none does, and when two or more keys change, their changes share one change set in the audit trail, whose note is the one you give with `--note`. Give each key's id with its own `--id`:

```sh test
build_1=$(bobr key create build-1 --role change --note "docs: a build bot" --json | jq -r .api_key.id)
build_2=$(bobr key create build-2 --role change --note "docs: a build bot" --json | jq -r .api_key.id)
bobr key set-role --id "$build_1" --id "$build_2" --role read --note "docs: read only from now"
```

```text output
key build-1: change -> read
key build-2: change -> read
change set <any>
```

With `--dry-run`, either command checks the batch and says what it would change, and writes nothing:

```sh test
bobr key revoke-many --id "$build_1" --id "$build_2" --dry-run
bobr key revoke-many --id "$build_1" --id "$build_2" --note "docs: rotating the build bots"
```

```text output
dry run: would revoke 2 keys; nothing was written
revoked key build-1 (<any>)
revoked key build-2 (<any>)
change set <any>
```

A key already revoked, or already at the role, is left as it is. A revoked key keeps its role, and a key bound to a tenant or holding grants takes only the `call` or `change` role: either refuses the whole batch. Neither command leaves the project without a live admin key. The new role holds from each key's next request, on every process, as a revoke does. The API routes are `POST /admin/v1/keys/revoke` and `POST /admin/v1/keys/update`, and the MCP tools `key_revoke_many` and `key_set_role`.

### Renaming a key

`bobr key rename <id> <to>` renames a key. The key keeps working: its secret, role, tenant and grants stay as they are, and its history moves to the new name. A key's name is the caller of every call it makes, so the rename also rewrites each budget that names it as a caller, and moves its [quota](../budgets.md#quotas) to the new name. Those budgets remember the old name (`former_names.caller`), so the calls made before the rename keep counting, and spend by caller shows them under the new name. When a rename writes two or more changes, they share one change set:

```sh test
ci_bot=$(bobr key create ci-bot --role call --note "docs: a pipeline's key" --json | jq -r .api_key.id)
bobr quota set --caller ci-bot --limit-usd 50 --window month --at-limit block --note "docs: a monthly cap" > /dev/null
bobr key rename "$ci_bot" ci-runner --dry-run
bobr key rename "$ci_bot" ci-runner --note "docs: one name per pipeline"
```

```text output
dry run: renaming key ci-bot to ci-runner would write 3 changes; nothing was written
renamed key ci-bot to ci-runner (change set <any>, 3 changes)
```

The three changes are the key's, the delete of the quota budget `quota.caller.ci-bot`, and the same quota written again as `quota.caller.ci-runner`. A new name follows the rule a new key's name does: 1 to 128 characters of `a-z`, `0-9`, `.`, `_` and `-`, starting with a letter or digit. The old name cannot be given to another key while the renamed key exists, since its calls count there:

```sh test exit=5
bobr key create ci-bot --role call --note "docs: the old name again" 2>&1
```

```text output
<any>key ci-bot is a former name of key ci-runner, and its calls count there; pick another name<any>
```

A revoked key keeps its name. Calls keep the caller name they were made with, and alert filters on `caller:` are not rewritten. The API route is `POST /admin/v1/keys/{id}/rename`, and the MCP tool `key_rename`.

## People

People sign in to the web app with a key of the role `read` or higher, such as the admin key. Once OpenID Connect is set up they sign in as members, and the app takes no key. A member is an email or a whole email domain with a role in the project, `read`, `change` or `admin`; an email's own entry wins over its domain's. Members live in the project settings, so only an admin sets them:

```sh
bobr member set ana@example.com --role change --note "joins the support team"
bobr member set @example.com --role read --note "everyone at example.com may look"
```

Someone no entry matches cannot sign in to the project. [Security](../run/security.md) shows how to set up the sign-in.

## Next

- [Roles and the audit trail](roles-and-the-audit-trail.md): what each write records, and how to undo it.
- [Give an agent access](../recipes/give-an-agent-access.md): a key and a skill for a coding agent.
