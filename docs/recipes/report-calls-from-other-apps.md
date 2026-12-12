---
test: demo
---

# Report calls from other apps

An app that calls a vendor without going through bobr can still put its calls in bobr's ledger, so its rows and spend show up next to everything else. It posts each call as a row; an old ledger comes in as a file with `bobr ledger import`.

## You need

The demo stack of the [quickstart](../quickstart.md), and curl and jq. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

## 1. Create a key for the app

Posting rows needs only a `call` key, the same kind of key an app makes calls with:

```sh test
export APP_KEY=$(bobr key create app-2 --role call --reason "app-2 reports its calls" --json | jq -r .key)
```

## 2. Post a row

`POST /v1/ledger/calls` takes up to 1,000 rows at a time, as `{"calls": [...]}`. A row needs `started_at`, `operation` and `status`; send the model, the vendor, the token counts and whatever else you know. `external_id` is your own id for the call: a row whose `external_id` the project has already stored is skipped, so you can send a row again after a failed post. A row is also skipped when its `id` (with no `id`, a first attempt's `call_id`) already exists in this instance, possibly in another project, so send only ids you made yourself, random UUIDs.

```sh test
now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
curl -sS "$BOBR_URL/v1/ledger/calls" \
  -H "Authorization: Bearer $APP_KEY" -H "Content-Type: application/json" \
  -d @- <<EOF
{"calls": [{
  "external_id": "app-2-0001",
  "started_at": "$now",
  "operation": "support.triage",
  "model": "small-1",
  "vendor": "fake-a",
  "status": "ok",
  "usage": {"input_tokens": 1200, "output_tokens": 300},
  "latency_ms": 840,
  "tenant": "t1"
}]}
EOF
```

```text output
{"inserted":1,"skipped":0}
```

## 3. Read the row

The row is in the ledger with `source` `ingest` and `trusted` `false`, and with the name of the key that posted it as its `caller`. Its cost comes from bobr's own price for `small-1` (`cost_source` `price_table`), not from the app:

```sh test
bobr calls list --source ingest --json |
  jq -r '.calls[0] | "source=\(.source) trusted=\(.trusted) caller=\(.caller) cost_source=\(.cost_source) cost_usd=\(.cost_usd)"'
```

```text output
source=ingest trusted=false caller=app-2 cost_source=price_table cost_usd=<any>
```

## 4. Import a file of old rows

To bring in a ledger the app kept before, write it as NDJSON, one row per line, and import it with `bobr ledger import`. Every line needs an `external_id`, so the import is safe to run again. Import is an admin route, so it runs with the admin key, here the demo's `BOBR_KEY`:

```sh test
rows=$(mktemp)
cat > "$rows" <<EOF
{"external_id": "old-0001", "started_at": "$now", "operation": "support.triage", "model": "small-1", "vendor": "fake-a", "status": "ok", "usage": {"input_tokens": 900, "output_tokens": 200, "vendor_cost_usd": 0.0013}}
{"external_id": "old-0002", "started_at": "$now", "operation": "support.triage", "model": "small-1", "vendor": "fake-a", "status": "error", "error_kind": "rate_limit", "http_status": 429}
EOF
bobr ledger import "$rows"
```

```text output
2 lines: 2 inserted, 0 skipped
```

Imported rows get `source` `import` and `trusted` `true`, and keep their own cost: a row with `usage.vendor_cost_usd` costs that, with `cost_source` `vendor_reported`. A row with no cost and no `cost_source` costs 0, with `cost_source` `none`:

```sh test
bobr calls list --source import --json |
  jq -r '.calls | sort_by(.external_id)[] | "\(.external_id) source=\(.source) trusted=\(.trusted) cost_source=\(.cost_source) cost_usd=\(.cost_usd)"'
```

```text output
old-0001 source=import trusted=true cost_source=vendor_reported cost_usd=0.0013
old-0002 source=import trusted=true cost_source=none cost_usd=0
```

Run the same import again, and every row is skipped:

```sh test
bobr ledger import "$rows"
```

```text output
2 lines: 0 inserted, 2 skipped
```

## Why posted rows are untrusted

Any app with a `call` key can post rows, and bobr cannot check what an app says it did. So bobr marks posted rows `trusted` `false`, sets their `caller` to the key's name whatever the row says, prices them from its own price table, and never counts them toward a budget or a limit, so a key cannot use up someone else's budget. The token counts are still the app's word, so a posted row can show spend that never happened: read `trusted` `false` as "an app says so". An import needs an `admin` key, so its rows are trusted and keep the cost they carry. A trusted row also wins over a posted one: when an import carries the `external_id` of a row an app posted, the imported row takes its place as the same call, so a posted row can never hide an imported one. A row posted with the `external_id` of a stored trusted row is skipped. The SDKs report the calls they send straight to a vendor this way, with their `call` key.

## Undo

Ledger rows are records of calls, not config: they are not changes you revert, and the CLI has no command that deletes them. On the demo, revoke the app's key and remove the file:

```sh test
bobr key revoke "$(bobr key list --json | jq -r '.[] | select(.name == "app-2") | .id')" --reason "app-2 is done"
rm "$rows"
```

```text output
key app-2 is revoked
```

## See also

- [The ledger](../concepts/the-ledger.md): what a row holds and where its cost comes from.
- [HTTP API: ledger](../reference/api/ledger.md): every field of a posted row.
- [Put the OpenAI client through bobr](put-the-openai-client-through-bobr.md): rows that bobr writes itself, for calls through the gateway.
