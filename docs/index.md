---
test: none
---

# What bobr is

bobr is an open-source, self-hosted control plane for every AI call your apps make. It is one Go binary on Postgres: a gateway your apps call instead of the vendors, a registry that says which model each kind of call runs, a ledger with one row and one cost for every attempt, and a CLI, an MCP server and a web app to run it all.

## One gateway for every call

Your apps send their AI calls to bobr, not to each vendor. bobr speaks the OpenAI API (`/v1/chat/completions`, `/v1/embeddings` and more) and the Anthropic API (`/v1/messages`), so the official clients work with only a new base URL and key, and it has a native API of its own (`/v1/calls`). Each call names its operation in the `X-Bobr-Operation` header, and bobr does the rest: it picks the model and the vendor, sends the call, and tells you in the `X-Bobr-Model`, `X-Bobr-Vendor` and `X-Bobr-Cost` headers what it did.

## A registry that decides

An operation is one named kind of AI call your app makes, such as `support.triage`. The registry says which model each operation runs, with which settings. Operations sit in groups, so you can move a whole group to a new model at once, and overrides change the settings for one tenant. An operation can have variants, so a share of its calls runs another model for an A/B test. Each model carries a route: ordered tiers of vendors, with weights, limits and fallback rules, so a call moves to the next vendor when one fails.

Your app's code does not name a model. Switching `support.triage` to another model is a change in the registry, and the next call runs on it.

## A ledger row for every attempt

Every vendor attempt leaves one row in the ledger: the operation, the model, the vendor, the tokens, the latency, the status and the cost, from the model's price in the registry. Refused and failed attempts get a row too. `bobr calls list` and `bobr spend` read them, so you can see what each operation costs and why each call went where it did.

## Changes you can audit and undo

Every change to the registry is stored with who made it and why, and any change can be reverted. A key has one role (`call`, `read`, `change` or `admin`), so an app can only make calls and an agent can change models but not keys.

## The same commands everywhere

The `bobr` CLI, the MCP server for coding agents and the web app run over the same commands and the same admin API. A change made in one shows in the others, with the same checks and the same audit row.

## SDKs that keep working

Thin SDKs in TypeScript, C# and Python call the gateway. When the gateway is down, they call the operation's vendor directly with your app's own vendor key, and report those calls to the ledger later, so your app keeps answering.

## Open source and self-hosted

bobr is Apache-2.0. You run it on your own servers, next to your own Postgres. Your vendor keys and your data stay there: bobr seals the keys with a master key only you hold.

## Where to go next

- [Quickstart](quickstart.md): bring bobr up on your machine with a fake vendor and make a first call.
- [Install](install.md): run bobr from a release, as a binary, or from source.
- [Local start](install.md#local-start): run bobr on your machine with `bobr up`, with Postgres in Docker.
- [How a call is resolved](concepts/how-a-call-is-resolved.md): how bobr picks the model and the vendor for each call.
- [Call API](surfaces/call-api.md): the routes your apps call.
- [CLI](cli.md): the `bobr` command, its output and its exit codes.
- [MCP](mcp.md): let a coding agent change bobr the way a person does.
