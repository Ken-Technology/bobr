---
test: none
---

# Import prompts from Langfuse

`bobr prompt import langfuse` copies every prompt of a Langfuse project into bobr: every version, in order, and every label. It reads Langfuse through Langfuse's public API and writes through bobr's admin API, so every version it writes is an audited change with a note, like any other write.

```sh
export LANGFUSE_SECRET_KEY=sk-lf-...
bobr prompt import langfuse --url https://langfuse.example.com --public-key pk-lf-... --reason "move prompts to bobr"
```

```text
3 prompts read, 5 versions imported, 4 labels moved, 5 origins stamped
renamed Onboarding/Welcome to onboarding/welcome
```

## Flags

| Flag | What it does |
| -- | -- |
| `--url` | The address of Langfuse, `http://` or `https://`. Required. |
| `--public-key` | The Langfuse project's public key. Required. |
| `--rename old=new` | The bobr name of one Langfuse prompt. Give it once per prompt. |
| `--reason` | Why the import is made. It is added to the note of every change. This command has no `--note`. |
| `--on-behalf-of` | The issue or person the import is made for. |
| `--dry-run` | Read Langfuse and print what would be written, without writing anything. |
| `--json` | Print the summary as JSON. |

bobr's address and key come from the same place as for every other command: `BOBR_URL` and `BOBR_KEY`, or the config file `bobr init` writes.

## Where the secret key goes

The Langfuse secret key is read from `LANGFUSE_SECRET_KEY`, never from a flag, so it does not end up in your shell history. It goes only to Langfuse, in the Basic auth header of each request. It is never printed, never logged, and never sent to bobr: no reason, spec or error message holds it.

## What it reads

The command lists every prompt of the project and reads every version of each one, with `resolve=false`, so a dependency tag comes back as a tag and not as the text of the prompt it names. It reads everything before it writes anything: when Langfuse cannot be reached or answers an error, the command stops with exit 1 and a message that names Langfuse, and nothing is written.

Then it converts every version and checks it as bobr would. A name bobr does not accept, a broken dependency tag, a message role bobr does not take, or prompts that include each other stop the import here, with nothing written.

## What converts, and how

- **Text prompts** become text prompts. **Chat prompts** become chat prompts with the same messages, in the same order. bobr takes the roles `system`, `user` and `assistant`; any other role stops the import. Templates are stored with `\n` line endings.
- **Placeholders** in a chat prompt are kept by name. bobr fills only a placeholder named `messages` with the messages the caller sends. A Langfuse placeholder by another name, like `history`, should be renamed `messages` in bobr after the import, or the caller's messages will not go there.
- **Tags** are kept.
- **Config** is kept as it is, in the version's `config`. An empty config (`{}`) is left out.
- **Commit messages** go into the note of the change that writes the version.
- **Dependency tags** become includes. `@@@langfusePrompt:name=shared/footer|label=production@@@` becomes `{{> shared/footer@production}}`. A tag pinned to a version, `|version=2`, becomes `{{> shared/footer@vN}}`, where N is the bobr version that Langfuse version 2 became. Prompts are written children first, so a prompt's includes are always there when it is written.

## Names and labels

A Langfuse name bobr does not accept is lowercased, with spaces as `-`: `Onboarding/Welcome` becomes `onboarding/welcome` and `Sales Emails/First Touch` becomes `sales-emails/first-touch`. Every such change is printed as `renamed <from> to <to>`. When the name is still not valid, or two Langfuse names end as the same bobr name, the import stops and says which `--rename` to add:

```sh
bobr prompt import langfuse --url https://langfuse.example.com --public-key pk-lf-... --rename "drafts?old=drafts/old"
```

Labels convert the same way: `Production` becomes `production`. A label bobr does not accept, like `v2` (which reads as a version in bobr) or `a/b`, is skipped with a warning. `latest` is skipped with no warning: in bobr it always names the newest version. When Langfuse has one label on two versions, the newer one wins.

Labels already in bobr are kept: the import adds its labels to the prompt's `prompt_labels` object and moves only the ones Langfuse sets.

## Version numbers

bobr numbers a prompt's versions from 1, whatever Langfuse's numbers were. A Langfuse version whose content equals the version before it makes no bobr version: it maps to that version, and its labels land there. When bobr already holds versions of the prompt, the imported ones come after them.

## Running it again

Every version's note starts with a marker: `langfuse import <Langfuse name> v<N>`, then the commit message and your `--reason`, like `langfuse import Onboarding/Welcome v1: first draft (move prompts to bobr)`. A second run reads the notes of each prompt's changes, finds every version it wrote, and writes nothing again:

```text
3 prompts read, 0 versions imported, 0 labels moved, 0 origins stamped
```

A prompt deleted in bobr after an import is imported again by the next run: only the changes since the newest delete count, so its versions come back, numbered after the delete, with their labels.

When bobr refuses a write partway, the import stops at that write, prints `stopped after <v> versions imported and <l> labels moved, <o> origins stamped` and exits with bobr's error code (5, or 6 for a 429 or a 5xx). Fix the cause and run it again: it picks up where it stopped.

## Dry run

`--dry-run` reads Langfuse and bobr, converts and checks everything, and writes nothing. It prints the plan, then the summary:

```text
would import Onboarding/Welcome v1 as onboarding/welcome v1
would move onboarding/welcome label production to v2
dry run: 3 prompts read, 5 versions imported, 4 labels moved, 5 origins stamped
```

## Protected labels

A label move goes through bobr's prompt guard like any other write. When a key below `admin` moves a protected label (by default `production`), bobr runs its promotion checks first and refuses the move when one fails. Import with an admin key, or expect a refused label move.

## Try it with the fake Langfuse

The repo has a fake Langfuse that serves a small fixture of invented prompts, with no network:

```sh
go run ./internal/fakelangfuse/cmd/fakelangfuse --addr 127.0.0.1:3100
```

In another terminal:

```sh
LANGFUSE_SECRET_KEY=sk-test bobr prompt import langfuse --url http://127.0.0.1:3100 --public-key pk-test --reason "import"
bobr prompt show onboarding/welcome --label production
```

The fake takes `--public-key`, `--secret-key` and `--fixture <file>`, a JSON file of prompts and their versions, to serve your own.

## Original dates and authors

A version imported from another tool can keep when and by whom it was first made. bobr stores that as the change's origin, `origin_at` and `origin_by`, next to its own `created_at` and `actor`, which stay the time and key of the write itself. `origin_at` is kept to the microsecond.

- `PUT /admin/v1/objects/{kind}/{name}` takes `X-Bobr-Origin-At` (RFC 3339, after 2000-01-01T00:00:00Z and not after now) and `X-Bobr-Origin-By` (at most 256 bytes; it needs `X-Bobr-Origin-At`).
- `POST /admin/v1/prompts/push` takes `origin_at` and `origin_by` on each prompt.
- `bobr audit origin <change-id> --at 2025-03-01T10:00:00Z --by git:alice` sets them on a change written before, once: a change that has an origin answers 409 `conflict`, and a change of a kind only the change log holds, such as `key`, `secret` or an earlier stamp's `origin` change, answers 400 `invalid`. It calls `PATCH /admin/v1/changes/{id}/origin`. The stamp is a write, so it leaves one change of kind `origin` in the audit trail, named by the stamped change's id: who stamped it, and the time and author it set (`bobr audit list --kind origin`).

Only an `admin` key may set an origin; any other key gets 403 `forbidden`. A bad time, a time out of range, an author over 256 bytes, or an author with no time answers 400 `invalid`. `GET /admin/v1/changes` and `GET /admin/v1/prompts/{name}/versions` carry the origin when there is one, and `bobr prompt history` shows it in place of the write's time and actor.

`bobr prompt import langfuse` keeps each version's date and author this way: a version it writes takes Langfuse's `createdAt` as `origin_at` and `langfuse:<createdBy>` as `origin_by` (`langfuse` when Langfuse names nobody). Run it again and it stamps the versions an earlier run wrote with no origin, as `bobr audit origin` does (one change of kind `origin` each), and writes no version. The summary counts both as origins stamped. It stamps a version only when bobr's copy holds the same content as Langfuse's: a prompt recreated in Langfuse, or read from another project, has versions of the same numbers with other content, and an origin cannot be changed once set. A version with no `createdAt`, or one bobr would refuse, gets no origin. When bobr refuses a date as after its own now, because Langfuse's clock or yours runs ahead of bobr's and the version was made just before the import, that version is written (or left) with no origin and the import warns `origin of Langfuse prompt <name> v<N> not kept`; run it again later to stamp it. With a key below `admin`, the import writes every version with no origin and warns `origins not kept`; run it again with an admin key to stamp them. A bobr older than origins ignores the origin of a write, and answers the stamp 404 or 405: a version counts as stamped only when bobr's answer to its write carries the date and author back, so the import warns `origins not kept` once, counts none and sends no more origins; upgrade bobr and run it again to stamp them. When two imports run at once, a change the other one stamped first (409 `conflict`) is left as it is: only the import that stamped it counts it.
