---
test: demo
---
# Skills

A skill teaches a coding agent how to do one job with bobr. It is a folder in the [Agent Skills](https://agentskills.io) format: a `SKILL.md` whose front matter gives the skill's `name` and a `description` that says when to use it, then plain instructions, plus any files the instructions link to. An agent reads the descriptions of the skills it has, and loads a skill's instructions when a task matches.

bobr carries six skills, each as it ships:

| Skill | What it does |
| -- | -- |
| `bobr` | operates a bobr server safely: finds an operation, reads its config, calls and spend, switches a model or thinking level with a note that says why, checks the result and reverts |
| `bobr-evals` | builds and runs an eval for an operation |
| `bobr-hill-climb` | improves an operation in rounds against an eval |
| `bobr-judge-calibration` | checks a judge model against labels people gave |
| `bobr-model-upgrade` | moves an operation to a newer model |
| `bobr-cache-tuning` | raises an operation's prompt cache hit rate |

`bobr` ships now; the others follow.

## How skills reach an agent

**In the binary.** Each `bobr` binary carries the skills of its own version, so the skills always match the commands they name.

**Over the API, the CLI and MCP.** Any key with the `read` role can read them:

- `GET /admin/v1/skills` lists every skill with its `name`, `description`, `version` (the server's) and `sha256` (over its files). `bobr skills list` prints one line per skill, and the MCP tool `skills_list` answers the same JSON.
- `GET /admin/v1/skills/{name}` answers one skill with all its files, or with `?file=<path>` only that file. `bobr skills show <name>` prints its `SKILL.md` and the paths of its other files; `bobr skills show <name> --file <path>` prints one file. The MCP tool is `skills_show`.

An agent connected to bobr over [MCP](../mcp.md) can read a skill on its own, without anything installed.

**Into an agent's folder.** `bobr skills install` writes every skill the binary carries into the folder a coding agent reads skills from, one folder per skill:

| `--agent` | In a project | In your home folder (`--global`) |
| -- | -- | -- |
| `claude` (the default) | `.claude/skills` | `~/.claude/skills` |
| `codex` | `.agents/skills` | `~/.agents/skills` |
| `cursor` | `.cursor/skills` | `~/.cursor/skills` |
| `opencode` | `.opencode/skills` | `~/.config/opencode/skills` |
| `gemini` | `.gemini/skills` | `~/.gemini/skills` |

- `--agent A` installs into the agent's folder of the current folder; `--dir D` with it, into that folder of the project `D`.
- `--global` installs into the agent's folder in your home folder. It does not go with `--dir`.
- `--dir D` alone installs into `D` itself, for an agent not in the table.
- With no flag, it installs into `.claude/skills` of the current folder.

It is safe to run again. Each skill folder gets a stamp, `.bobr-skill.json`, with the version and the sha256 it installed. A folder that already holds the same files and stamp is left alone (`unchanged`); any other is made equal to the skill (`written`): changed files are rewritten, and files the skill does not have are removed. The last line counts the skills written, and names the folder.

`--check` writes nothing. It names each skill whose folder is `missing` or `differs` (with the files that differ), and exits 1 when there is one, so a CI job can fail when a checked-in copy drifts from the binary. `--json` prints the report as JSON.

## The rules every skill follows

1. It checks the key first (`bobr whoami --json`) and works with a `change` key. A `read` key only reads; an `admin` key is refused.
2. Every write carries a note that says why (bobr does not require one; the skills always give it) and who it is for, runs as a dry run first, and has its change id written down with the command that reverts it.
3. It reads failures from `error.code` in the JSON and the exit code, retries only exits 4 and 6, and stops at a 403 or `budget_exceeded`. It never works around a refusal.
4. It asks the person for a written yes before it raises production traffic or deletes anything it did not create.
5. Captured text never leaves bobr: a skill never asks for the text of calls.
6. Every number in its report comes from a saved command output, named in the report.
7. Through MCP, each command is the tool named by its words joined with `_`, with each `-` made `_`: `bobr op set` is `op_set`, `bobr tenant-key mode` is `tenant_key_mode`.
8. It follows the operation's eval gate: the operation's `eval_gate`, else its group's, else the project default (`spec.defaults.eval_gate` in `bobr get settings --json`), else `off`.

The `bobr` skill holds the full text: `bobr skills show bobr`.

## Try it

These blocks run on a fresh demo stack, so they hold whatever skills the binary carries.

The `bobr` skill, as the API serves it:

```sh test
bobr skills show bobr --json | jq -r .name
```

```text output
bobr
```

Its version is the server's:

```sh test
bobr skills list --json | jq -r '.skills[] | select(.name == "bobr") | .version'
```

```text output
<any>
```

Install the skills into a project folder twice. The second run changes nothing:

```sh test
tmp=$(mktemp -d)
export tmp
bobr skills install --agent claude --dir "$tmp"
bobr skills install --agent claude --dir "$tmp"
```

```text output
...
0 changed in <any>
```

`--check` finds the folder equal to the binary's skills:

```sh test
bobr skills install --agent claude --dir "$tmp" --check
```

```text output
...
0 changed in <any>
```

After an edit, `--check` names the file and exits 1:

```sh test exit=1
echo "a local edit" >> "$tmp/.claude/skills/bobr/SKILL.md"
bobr skills install --agent claude --dir "$tmp" --check
```

```text output
differs bobr: SKILL.md
...
```
