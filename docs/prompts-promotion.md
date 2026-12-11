---
test: none
---

# Promoting prompts

A label move changes which version of a prompt a call runs. Moving `production` to a broken version breaks every call that uses it, so bobr guards the labels you mark as protected: it runs checks before such a move, and only an admin may move past a failed check. A project can also lock prompts, so that only an admin may change them, or a key whose `prompts:<entry>` grant covers them (new versions and label moves only). [Prompts](prompts.md) explains versions, labels and the template language.

## Protected labels

The project settings hold the list, under `prompts.protected_labels`. With no list, `production` is the only protected label. An admin changes it with a settings write:

```sh
curl -X PATCH "$BOBR_URL/admin/v1/objects/settings/project" \
  -H "Authorization: Bearer $BOBR_KEY" -H "X-Bobr-Reason: protect staging too" \
  -d '{"patch":{"prompts":{"protected_labels":["production","staging"]}}}'
```

An empty list means the default, `production`: a stored empty list reads back as no list. To protect no label at all, list a label nobody uses, such as `["unused"]`.

A settings write needs the `admin` role, so only an admin can protect or unprotect a label.

## The checks

Moving a protected label to another version runs four checks on the new version, in this order. None calls a model.

| Check | Passes when | Example failure |
| -- | -- | -- |
| `render` | Every one of the version's `examples` renders with no missing variable and a result that is not empty. The first example that fails ends the check. A version with no examples passes. | `example basic: v3 needs variable plan` |
| `variables` | The version requires no variable that the version behind the label now does not declare. A label that is new passes. | `v3 needs variable plan, which v1 does not declare` |
| `includes` | Every include resolves under the include rules: the target and its label exist, there is no cycle, the depth is at most 5, there are at most 50 includes, the expanded template is at most 1 MiB, and no two included prompts give one variable different defaults. | the include error, such as `prompt support/tone has no label staging` |
| `eval_gate` | The eval gate is `off` for the operations that use the prompt, or every suite that names the prompt in `promotes` passed on the new version. [Prompt promotion](evals.md#prompt-promotion) has the rule. | `suite support-quality has no finished server run on support/reply-system v3` |

A version declares every variable of its expanded template, so a variable the old version gets through an include counts as declared. It requires every variable a call would be refused without: one whose `required` is not `false`. A new required variable would break every caller that does not send it yet; make it optional with a default, or ship the callers first.

A check result can be advisory. An advisory result is shown as a warning and never refuses a move. `render`, `variables` and `includes` always count. `eval_gate` follows the eval gate of the operations that use the prompt at that label: `required` (its result counts), `advisory` (it warns) or `off` (it reads no suite and passes with `the eval gate is off for <prompt>`), with `off` the default.

## Who runs the checks

| Write | Checks |
| -- | -- |
| A label move through `bobr prompt label set` (`PUT /admin/v1/prompts/{name}/labels/{label}`) | Run first for every caller, admins included, when the label is protected. A failed check that counts refuses the move with 409 `check_failed`, every check listed. |
| The same, with `--force` (`"force": true`) | Needs `admin`: anyone else gets 403 `forbidden`. An admin's forced move goes through, failed checks and all. |
| A write of the `prompt_labels` object through the object routes, `bobr set` or `bobr apply`, by a key or user below `admin` | Run on every protected label the write moves. A failed check that counts refuses the write with 409 `check_failed`. |
| The same, by an `admin` | Not run. |
| A revert (`bobr revert`, `bobr audit revert`) | Not run, whoever reverts: a revert restores a state that was valid before. |

A label that is not protected moves with no checks.

```sh
bobr prompt label set support/reply-system production --version 3 --reason "ship v3"
# error: check_failed: checks failed: variables: v3 needs variable plan, which v1 does not declare
bobr prompt label set support/reply-system production --version 3 --force --reason "callers send plan now"
```

## Run the checks without moving

`bobr prompt check` runs the checks of a move and writes nothing. It works for any version and any label, protected or not, with any key that can read (`read`, `change` or `admin`).

```sh
bobr prompt check support/reply-system 3
```

```text
ok    render     1 example renders
FAIL  variables  v3 needs variable plan, which v1 does not declare
ok    includes   no includes
ok    eval_gate  the eval gate is off for support/reply-system
1 of 4 checks fail
```

`--label` picks the label the move would change (default `production`). The exit code says what happened:

| Exit | Meaning |
| -- | -- |
| 0 | Every check that counts passes, with advisory warnings or not. |
| 7 | A check that counts fails. |
| 8 | The answer has no `ok`, so the CLI cannot read it. |
| 5 | The server answered an error, such as an unknown prompt or a version the prompt does not have. |

With `--json` the command prints the server's answer and still exits 7 on a failed check. The route is `POST /admin/v1/prompts/{name}/check` with `{"version": 3, "label": "production"}`. Its answer names the label, the version the label names now (`from_version`, 0 for a new label), whether the label is protected, `ok`, and every check result. The MCP server serves it as the tool `prompt_check`.

## Locks

The project settings' `prompts.locked` lists prompts only an admin may change: a new version, a delete, or any change to their labels. A key whose `prompts:<entry>` grant covers one may also write it (new versions and label moves only). An entry is a prompt name, which locks that prompt only, or a prefix ending in `/`, which locks every prompt under it.

```sh
curl -X PATCH "$BOBR_URL/admin/v1/objects/settings/project" \
  -H "Authorization: Bearer $BOBR_KEY" -H "X-Bobr-Reason: lock" \
  -d '{"patch":{"prompts":{"locked":["support/tone","legal/"]}}}'
```

Here `support/tone` is locked, and so is `legal/terms`, but `support/tone2` and `support/reply-system` are not. A write below `admin` to a locked prompt or its labels is refused with 403 `forbidden`: `prompt support/tone is locked; only an admin may change it or its labels`. The checks still run for admins on the label route, and anyone who can read may still run `bobr prompt check` on a locked prompt.

**A key that writes one prefix.** A sync job or an app that owns a set of prompts can keep them locked and still push them, without an admin key. An admin gives a `call` key the grant `prompts:<entry>`, where `<entry>` is written like a `prompts.locked` entry: a prompt name, or a prefix ending in `/`. That key may write new versions of the prompts the entry covers and move their labels, locked or not, with `bobr prompt push`, `bobr prompt set` and `bobr prompt label set`, and nothing else:

```sh
SYNC_KEY=$(bobr key create support-sync --role call --grant prompts:support/ --reason "CI pushes the support/ prompts" --json | jq -r .key)
BOBR_KEY=$SYNC_KEY bobr prompt push --dir prompts --prefix support/ --reason "deploy 4f2a9c1"
```

A push that holds one prompt outside the grant writes nothing and answers 403 `forbidden` (exit 5). A delete, a revert, `--prune`, `--force`, any other prompt, any other object and the settings stay closed to it, a protected label still runs its checks, and a key bound to a tenant cannot use the grant. On a `change` key the grant adds the locked prompts it covers to what the role already writes. The change row names the key, as for any write.

Locking and unlocking are settings writes, so they need `admin` too.

## Agents and production

The server decides who may promote, by role, checks and locks. A `change` key, an agent's included, may move a protected label when every check that counts passes, and may not force a move. So an agent can ship a prompt that keeps its callers working, and a prompt that must not change without a person stays with admins: lock it.
