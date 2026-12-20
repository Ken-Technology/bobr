---
test: demo
---

# Roles and the audit trail

Every write to bobr's config is checked against the writer's role and stored as a change row: what changed, who changed it and, when the writer adds a note, why. So you can see how a config got to where it is, undo any change, and let people and agents write without the fear of losing track.

## Roles

A key or a member has one of four roles, each including the one before it ([Projects and keys](projects-and-keys.md) has the details):

| Role | What it may write |
| -- | -- |
| `call` | a model pick for a tenant or an entity, among the models the operation allows, and with the `tenant_keys` grant a tenant's own vendor keys, and with a `prompts:<entry>` grant the prompts that entry covers, locked ones included; otherwise only the app's routes: gateway calls, ledger reports, outcomes, traces and evaluations, prompt fetches and the config an SDK keeps for an outage |
| `read` | nothing: it reads the registry, the ledger, spend and the trail |
| `change` | models, model families, groups, operations, overrides, prompts, experiments, eval suites and alerts, and reverts of those |
| `admin` | everything: also vendors, vendor keys, API keys, secrets, project settings and members, capture settings, the sensitive flag and privacy claims |

The server decides from the object before and after the write, so a `change` key may set an operation's model but not, in the same write or another, its capture setting or sensitive flag ([Capture, sensitive and zero-retention calls](capture-and-sensitive-calls.md)).

## The change row

Every write is a change row, whichever way it came: the CLI, the MCP server, the web app, `bobr apply`, or bobr itself when a call registers a new operation. A change row holds:

- the object's kind and name;
- its version before and after, and the spec before and after;
- who: the key's name or the member's email (or `gateway` when bobr wrote it itself), and which of those it was;
- the note, from `--note`, empty when none;
- who the change is made for, from `--on-behalf-of`: an issue or a person. A `change` key must give it, or bobr refuses the write with `invalid`; a member signed in to the web app who gives none makes the change for themselves;
- the time;
- for a version first made elsewhere, such as an import from another tool, its origin: when and by whom it was first made. Only an `admin` key sets it, on the write or once afterwards with `bobr audit origin`, which leaves a change of kind `origin` of its own ([Original dates and authors](../prompts-import.md#original-dates-and-authors)).

API keys and secrets leave change rows too, holding only the key's name and role or the secret's name, never a key or a secret value.

`--dry-run` checks a write and shows it without making it:

```sh test
bobr op set support.triage --thinking high --note "docs: try high" --on-behalf-of "ana@example.com" --dry-run
bobr op show support.triage --json | jq -r .spec.settings.thinking
```

```text output
dry run: operation support.triage would be version <any>; nothing was written
low
```

The same write without `--dry-run`:

```sh test
bobr op set support.triage --thinking high --note "docs: try high" --on-behalf-of "ana@example.com"
```

```text output
operation support.triage is now version <any> (change <any>)
```

## Reading the trail

`bobr audit list` reads the trail, newest first; `--kind` and `--name` narrow it to one object. A change with no note shows `-` in the `NOTE` column:

```sh test
bobr audit list --kind operation --name support.triage
```

```text output
ID<any>KIND<any>NAME<any>VERSION<any>ACTOR<any>NOTE
<any>operation<any>support.triage<any>admin<any>docs: try high
<any>operation<any>support.triage<any>admin<any>demo setup
```

With `--json` each change carries every field, the spec before and after included. The note is its `reason` field, `""` when none:

```sh test
row=$(bobr audit list --kind operation --name support.triage --limit 1 --json | jq -c '.changes[0]')
change=$(echo "$row" | jq -r .id)
echo "$row" | jq -c '{actor, actor_kind, reason, on_behalf_of, before: .before.settings.thinking, after: .after.settings.thinking}'
```

```text output
{"actor":"admin","actor_kind":"key","reason":"docs: try high","on_behalf_of":"ana@example.com","before":"low","after":"high"}
```

## Change sets

A write that changes two or more objects together, such as `bobr apply` or `bobr audit write-set`, keeps them as one change set: all of them or none. Each of its changes carries `change_set`, the set's id, and history can show the set as one entry. A write that changes only one object makes a plain change and no set. An undo of a set is the exception: it is always a set, even when it puts back one object, so the set it undid is marked as undone.

`bobr audit write-set` takes a JSON file (or `-` for standard input) with an optional `title` and a list of `writes`. Each write names a `kind` and a `name` and gives one of `spec` (the whole new spec), `patch` (a JSON merge patch over the live spec) or `"delete": true`, and may give `expected_version`. A set holds at most 1,000 writes. When one write is refused, nothing is written: a `change` key's set is refused whole when one of its writes needs the `admin` role.

```sh test
f=$(mktemp)
cat > "$f" <<'EOF'
{"title": "Add the billing team", "writes": [
  {"kind": "group", "name": "billing", "spec": {"owners": ["ana@example.com"]}},
  {"kind": "group", "name": "support", "patch": {"owners": ["ana@example.com"]}}
]}
EOF
bobr audit write-set "$f" --note "docs: billing joins support" --dry-run
```

```text output
would create group billing
  owners[0]: (none) -> "ana@example.com"
would update group support to version <any>
  owners[0]: (none) -> "ana@example.com"
dry run: change set "Add the billing team" would hold 2 changes; nothing was written
```

The same writes without `--dry-run` make one set:

```sh test
bobr audit write-set "$f" --note "docs: billing joins support"
rm "$f"
```

```text output
change set <any>: Add the billing team (2 changes)
created group billing (change <any>)
  owners[0]: (none) -> "ana@example.com"
updated group support to version <any> (change <any>)
  owners[0]: (none) -> "ana@example.com"
```

`bobr audit set <set-id>` shows a set: its title, who wrote it and when, its note (the `--note`), and its changes:

```sh test
set_id=$(bobr audit list --kind group --name billing --limit 1 --json | jq -r '.changes[0].change_set')
bobr audit set "$set_id"
```

```text output
change set <any>: Add the billing team (2 changes) by admin, <any>
docs: billing joins support
created group billing (change <any>)
  owners[0]: (none) -> "ana@example.com"
updated group support to version <any> (change <any>)
  owners[0]: (none) -> "ana@example.com"
```

## Undoing a change

`bobr audit revert <change-id>` writes the object back to how it was before that change. `bobr revert <kind> <name>` (or `bobr op revert <name>` for an operation) undoes the object's newest change. A revert is a write like any other: it can carry a note, and it is itself a change row, which points at the change it undid.

```sh test
bobr audit revert "$change" --note "docs: back to low"
bobr op show support.triage
```

```text output
operation support.triage is now version <any> (change <any>)
operation support.triage, version <any>, updated by admin at <any>
{
  "group": "support",
  "type": "chat",
  "settings": {
    "model": "small-1",
    "thinking": "low"
  }
}
```

```sh test
bobr audit list --kind operation --name support.triage --limit 1 --json |
  jq -c --arg c "$change" '.changes[0] | {reason, undoes: (.revert_of == ($c | tonumber))}'
```

```text output
{"reason":"docs: back to low","undoes":true}
```

## Undo a change set

A change set is undone as a whole: `bobr audit undo-set 12` writes every object of set 12 back to its state before the set, as one new change set. When an object changed after the set, the undo names it and writes nothing; `--force` writes their state from before the set anyway. A set that holds a change only the change log keeps cannot be undone: a key's creation, revocation, role change or rename, a secret, a dataset, a pick, a tenant key, and the other kinds `bobr audit revert` refuses. A set that [renamed](renames.md) an object renames it back. `bobr audit list --sets` shows each set as one row, `bobr audit list --set 12` lists its changes, and `bobr audit sets` lists the sets, newest first.

The undo is all or none, and its own set points at the set it undid, so undoing the undo puts the edit back. An object the set created is deleted. A single change of a set can still be reverted alone with `bobr audit revert`.

Every read of a set says whether it can be undone: the API marks a set that holds a change bobr never reverts, such as a key's, with `no_undo: true`, and a set an undo undid with `undone_by`, the id of the newest set that undid it. Settings > History offers Undo for neither; to put an undone edit back, undo its undo.

```sh
bobr audit undo-set 12 --note "back to small-1"
```

```text
undid change set 12 as change set 15 (5 changes)
updated operation support.reply to version 5 (change 61)
  settings.model: "large-1" -> "small-1"
...
```

## Two writers at once

`bobr set` and `bobr delete` take `--expected-version`: the write goes through only while the object is at that version, else bobr answers `conflict` and writes nothing. Read the version, decide, and write with it, and a write someone made in between is never overwritten. `support.triage` has moved past version 1, so this write is refused:

```sh test exit=5
bobr set operation support.triage --patch '{"settings": {"max_tokens": 300}}' --expected-version 1 --note "docs: a stale write" --json
```

```text output
...
<any>"conflict"<any>
...
```

## The change webhook

To send each change to another system, set `change_webhook_url` in the project settings. bobr posts every change there, in order, and tries again until the receiver answers 2xx. With `webhook_secret_ref` set to the name of a secret, each request carries `X-Bobr-Signature`: `sha256=` and the hex HMAC-SHA256 of the raw body, keyed with that secret, so the receiver can check the request came from bobr. Both are project settings, so only an admin sets them:

```sh
printf '%s' "$WEBHOOK_SECRET" | bobr secret set change-hook --value - --note "sign change webhooks"
bobr set settings project --note "send changes to the review bot" \
  --patch '{"change_webhook_url": "https://hooks.example.com/bobr", "webhook_secret_ref": "change-hook"}'
```

## Next

- [The registry in git](../recipes/the-registry-in-git.md): keep the registry in files and apply them with a note.
- [Give an agent access](../recipes/give-an-agent-access.md): a `change` key, and the trail that shows what the agent did.
