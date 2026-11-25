# The batch demo

A local stack to try batch jobs with no vendor account: Postgres, bobr with a one-second batch tick, and two fake vendors that take any key. `fake-a` answers like OpenAI (port 9901) and `fake-b` like Anthropic (port 9902), batch APIs included. Every name, text and price here is invented.

| File | What it is |
| -- | -- |
| `compose.yaml` | the stack: `postgres`, `bobr` (built from the repo root), `fake-a` and `fake-b`, each published on `127.0.0.1` only |
| `fakevendor.Dockerfile` | the fake vendor's image, built from the repo root |
| `demo.yaml` | the registry: vendors `fake-a` and `fake-b`, models `small-1` (chat) and `emb-1` (embedding), groups `support` and `docs`, operations `support.summarize`, `support.private` (sensitive) and `docs.embed`, and the setting that sends a job's end to the channel `ops` |
| `rows-100.jsonl` | 100 chat rows, `doc-001` to `doc-100` |
| `rows-50.jsonl`, `rows-20.jsonl` | 50 and 20 chat rows |
| `rows-20a.jsonl` to `rows-20d.jsonl` | 20 chat rows each, custom ids that never repeat across the four |
| `embed-50.jsonl` | 50 embedding rows, `e-00` to `e-49`, for `docs.embed` |

`small-1` has five route entries. Tier 0 is `fake-a` on three lanes: sync, flex (service tier `flex`) and batch, the last two at half the sync price. Tier 1 is `fake-b` on sync and batch, batch at half price.

## Run it

You need Docker and the `bobr` CLI (`make build` puts it in `bin/bobr`). Put two lines in `examples/batch/.env`:

```sh
BOBR_MASTER_KEY=<the output of: openssl rand -base64 32>
POSTGRES_PASSWORD=<the output of: openssl rand -hex 16>
```

From the repo root:

```sh
docker compose -f examples/batch/compose.yaml up -d --build
bobr init --project demo
export BOBR_KEY=<the admin key bobr init printed once>
bobr apply examples/batch/demo.yaml --reason "batch demo"
bobr get model small-1 --json
```

Then submit a file as a job and wait for its end:

```sh
bobr batch submit examples/batch/rows-100.jsonl --op support.summarize --within 1h --wait
bobr batch results <job id>
```

`bobr batch submit` creates the job, adds the file's rows in pages, starts it and, with `--wait`, reads it every 2 seconds until it is completed or canceled. `docs/cli.md` describes every `bobr batch` command.

Stop the stack, and drop its data, with:

```sh
docker compose -f examples/batch/compose.yaml down -v
```
