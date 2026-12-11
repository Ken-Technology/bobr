---
test: none
---

# The prompt archive

The prompt archive keeps prompt versions from before bobr, or from another tool, so a prompt's whole history can be read in one place. It is not the registry: no snapshot, fetch, render or call reads it, an archived version cannot be labeled or bound to an operation, and archiving versions under a live prompt's name changes nothing a caller gets. Live prompts are described in [Prompts](prompts.md).

## Import

`bobr prompt archive import <file>` reads an NDJSON file, one version per line, and needs the `admin` role:

```json
{"tenant":"acme","name":"support/reply-system","spec":{"type":"chat","messages":[{"role":"system","content":"Be brief."}]},"source":"git","origin_at":"2024-02-01T00:00:00Z","origin_by":"ana","meta":{"commit":"4f2a9c1"},"external_id":"git:4f2a9c1:support/reply-system"}
```

- `tenant` is optional. `name` follows the prompt-name rules. `meta` is any JSON object.
- A line is refused when it holds what Postgres cannot store: `\u0000`, a lone UTF-16 surrogate (half of an emoji an export cut), or a number that is not a finite float64 written in at most 64 bytes, with an exponent from -9999 to 9999. The A/B archive refuses the same.
- Each new line becomes the next version of its `(tenant, name)`, in file order, so write each prompt's versions oldest first. A line older than the version it follows is still appended and counted as out of order.
- `external_id` makes the import safe to run again: a line whose `external_id` is stored is skipped. A line has no `version`: the archive numbers them.
- `spec` is `text` with `text`, or `chat` with 1 to 100 `messages` (`system`, `user` or `assistant`). The template is kept as written and never parsed, so the old tool's syntax is fine.
- `bobr prompt archive import <file> --dry-run` checks every line and counts what would change. The CLI sends batches of 5,000 lines; a dry run checks each batch against what is stored, not against the batches before it.

## Read

```bash
bobr prompt list --archived
bobr prompt list --archived --tenant acme --prefix support/
bobr prompt history support/reply-system --archived --tenant acme
bobr prompt history support/reply-system --archived --json
```

`bobr prompt list` ends with a line that counts the archive when it holds anything. `--json` prints each version's spec and meta as imported.

| Route | Role | Answer |
|---|---|---|
| `POST /admin/v1/prompts/archive/import` | admin | NDJSON in; `inserted`, `skipped`, `out_of_order`, `dry_run` |
| `GET /admin/v1/prompts/archive` | read | archived prompts by tenant and name, with `total`, `tenants` and `next_cursor` |
| `GET /admin/v1/prompts/archive/{name}/versions` | read | one prompt's versions oldest first, `?tenant=`, pages of up to 100 versions and 16 MiB with `next_after` |
| `GET /admin/v1/prompts` | read | the registry's prompts, and `archived` with the archive's counts |

Do not name a registry prompt `archive`: `GET /admin/v1/prompts/archive` is the archive's list, so it, and `bobr prompt show archive`, never answer that prompt.

## Size

The archive is built for 100,000 versions and more. An import writes 1,000 lines per transaction under a per-project lock, so two imports never number the same version and a large one never blocks another project. The list and its counts read an index on tenant and name, and a page reads only its own prompts' rows. Because nothing on the call path reads the archive, its size costs calls nothing.
