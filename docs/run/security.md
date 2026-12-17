---
test: demo
---

# Security

This page covers what protects a bobr server: keys with one role each, vendor keys and secrets sealed with the master key, captured call text, sign-in to the app, and the network in front of bobr. Read it before you let anyone but yourself reach the server.

## Keys and roles

Every API request needs a key, sent as `Authorization: Bearer <key>`, except `GET /healthz`, the sign-in routes under `/auth/`, creating a project (`bobr init`) and a media upload that carries a signed link of its own. A request with no key, or a wrong one, gets 401:

```sh test
curl -sS -w '%{http_code}\n' "$BOBR_URL/admin/v1/keys"
```

```text output
{"error":{"code":"unauthorized","message":"missing API key"}}
401
```

Each key belongs to one project and has one role. The roles are ordered, and each one may do what the roles below it may:

| Role | May |
| -- | -- |
| `call` | make calls through the gateway and report calls to the ledger |
| `read` | read the registry, the change history, the ledger and the spend |
| `change` | change models, groups, operations, overrides and the other objects a change role may write, each change audited |
| `admin` | everything: keys, secrets and vendor keys, vendors, the project settings and members, and the changes that decide what is stored (`sensitive` and the capture settings) |

Give each app its own `call` key, each coding agent a `change` key, and keep `admin` keys for people. A `change` key on a change only an admin may make gets `forbidden`.

`bobr key create` makes a key. It prints the key once: bobr stores only its SHA-256, so nobody can show it again. Create a `call` key for an app:

```sh test
out=$(bobr key create app-1 --role call --note "docs: a key for app 1" --json)
CALL_KEY=$(echo "$out" | jq -r .key)
echo "$out" | jq -r '.api_key.name, .api_key.role'
```

```text output
app-1
call
```

The app can make calls with it:

```sh test
curl -sS -o /dev/null -w '%{http_code}\n' "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $CALL_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}'
```

```text output
200
```

But an admin route refuses it with 403, which the CLI shows as the error code `forbidden` and exit code 5:

```sh test exit=5
BOBR_KEY=$CALL_KEY bobr key list --json
```

```text output
{
  "error": {
    "code": "forbidden",
    "message": "needs the admin role; the caller has call"
  }
}
```

`bobr key list` shows every key of the project by name, role and prefix, never the key, and when each was last used, to about a minute: a key nobody has used for a long time is one to revoke. `bobr key revoke <id>` revokes one: once it answers, every bobr process on the database refuses the key's next request, because each process checks the key against the database on every request, however many keys call it. The one exception is a database that fails: when a process's key check query fails or does not answer within a second, that process serves the live keys it last loaded, less any it has found revoked, to the requests that query was for and for the next 2 seconds, and checks again after that ([Two processes on one database](two-processes.md#how-the-two-work-on-one-database)). A tenant's own vendor key revoked with `bobr tenant-key revoke` stops the same way: each process checks a tenant key against the database before a call runs on it, with the same exception ([Tenancy](../tenancy.md#when-a-tenants-key-fails)). bobr refuses to revoke a project's last admin key. A `call` or `change` key can also be bound to one tenant with `--tenant`, so it calls only as that tenant.

## Creating projects

`bobr init` creates a project and its first admin key. With no `BOBR_BOOTSTRAP_TOKEN` on the server, anyone who reaches it can create the first project, and nobody can create another. Run `bobr init` before anyone else can reach the server, or set `BOBR_BOOTSTRAP_TOKEN`: then creating any project needs it.

## Vendor keys and secrets

A vendor's API key and every other secret, such as the change webhook's signing secret, are set only with the CLI, with an `admin` key:

```sh
printf '%s' "$VENDOR_KEY" | bobr vendor key set <vendor> --value -
printf '%s' "$HOOK_SECRET" | bobr secret set hook-secret --value -
```

`--value -` reads the value from standard input, so it stays out of your shell history and the process list. No MCP tool takes a key or a secret, so one never sits in an agent's transcript, and `--curl` refuses these commands, since the line would hold the value.

bobr seals each value with `BOBR_MASTER_KEY` before it stores it, and no read returns it: not the API, the CLI, the MCP server, the app or `bobr export`. A vendor names its key only by the secret's name, its `key_ref`. `bobr secret list` shows the names and when each was set:

```sh test
bobr secret list
```

```text output
NAME    UPDATED
fake-a  <any>
```

The master key is not in the database. Keep it apart from your database backups ([Backup and restore](backup-and-restore.md)): whoever holds both can open every sealed value.

## Captures

bobr can keep the request and response text of a call, its capture, so you can read what an operation sent and got. A capture is:

- **on unless you turn it off:** each answered call of an operation is captured unless the operation is sensitive or its settings say `capture: false`;
- **never kept for a sensitive operation,** whatever else is set;
- **masked and sealed:** keys and credentials in the text are masked, and the text is sealed with a key derived from `BOBR_MASTER_KEY`;
- **kept `capture_days`** (default 30) from the project settings, then deleted.

Any `read` key can read a call's capture. Only an `admin` may change `sensitive` or a capture setting, in either direction. To keep no text of an operation, turn its capture off, with an `admin` key:

```sh test
bobr set operation support.triage --patch '{"settings": {"capture": false}}' --note "docs: keep no text of triage"
```

```text output
operation support.triage is now version 2 (change <any>)
```

Mark an operation sensitive when its text must never be stored anywhere: no capture, no response cache, no text in logs ([Capture, sensitive and zero-retention calls](../concepts/capture-and-sensitive-calls.md)).

## Deleting a customer's data

When a customer of your product leaves or asks to be erased, an `admin` key, or a `call` or `change` key with the grant `tenant_data`, deletes everything its tenant owns in a project with `bobr tenant delete`: its ledger rows and captures, its traces, the scores on its sessions, its imported feedback, prompt archive versions, A/B outcomes, tenant keys, picks, cache entries and its batch rows (a row still queued is canceled first). `bobr tenant delete-session-scores` deletes the scores of one session only. Both count first with `--dry-run`, need a note, run again safely, and write a `tenant_deletion` change that records who, why and how much. When you bill or limit by the ledger, `bobr tenant delete --keep-usage` keeps the tenant's ledger rows as usage records (time, operation, model, vendor, tokens and cost) and clears every column that can hold its content. Neither is an MCP tool. Give the backend that erases customers a key with the grant rather than an admin key: the grant opens only these two deletes, which also remove the tenant's own vendor keys, and a key bound to a tenant can never carry it. [Deleting a tenant's data](../tenancy.md#deleting-a-tenants-data) says what goes and what stays.

## Signing in to the app

Without OpenID Connect, the app signs in with a key of role `read` or higher, pasted into the sign-in page. To let people sign in with your identity provider, register bobr there with the redirect URL `<BOBR_PUBLIC_URL>/auth/callback`, and set:

| Variable | Value |
| -- | -- |
| `BOBR_PUBLIC_URL` | the app's URL: https with no path, such as `https://bobr.example.com` (http only on localhost) |
| `BOBR_OIDC_ISSUER` | your identity provider's issuer URL |
| `BOBR_OIDC_CLIENT_ID`, `BOBR_OIDC_CLIENT_SECRET` | the client you registered |
| `BOBR_OIDC_ALLOWED_DOMAINS` | optional: the email domains that may sign in, comma-separated |

Then the app signs in only that way. Nobody can sign in until the project's members name them: a lowercase email, or `@` and a domain for everyone at that domain, each with a role. An email's own entry wins over its domain's, and someone no entry matches cannot sign in. Before the first sign-in, name yourself with an admin key:

```sh
bobr member set <email|@domain> --role read|change|admin --note "first admin"
```

`bobr member list` shows the members and `bobr member delete` removes one. When sign-in is on and no project has members, `bobr serve` logs a warning when it starts.

### Sign in with Auth0

Auth0 is an OpenID Connect provider, so bobr signs people in through it with the settings above and no other change. In your Auth0 tenant:

1. **Create the application.** Under Applications, create a Regular Web Application. On its Settings tab, set Allowed Callback URLs to `<BOBR_PUBLIC_URL>/auth/callback`, such as `https://bobr.example.com/auth/callback`. Leave Allowed Logout URLs and Allowed Web Origins empty: sign-in is a plain redirect whose code bobr's server exchanges, and sign-out never goes through Auth0.
2. **Use Client Secret (Basic).** On the Credentials tab, set Authentication Method to Client Secret (Basic). bobr sends the client secret in an HTTP Basic header whenever the provider's discovery document lists `client_secret_basic`, as Auth0's does.
3. **Keep RS256.** Under Advanced Settings, OAuth, the JSON Web Token (JWT) Signature Algorithm must be RS256. bobr refuses an ID token signed any other way, HS256 included.

Then give bobr the application's Domain, Client ID and Client Secret, from its Settings tab:

```sh
BOBR_PUBLIC_URL=https://bobr.example.com
BOBR_OIDC_ISSUER=https://your-tenant.us.auth0.com/
BOBR_OIDC_CLIENT_ID=<Client ID>
BOBR_OIDC_CLIENT_SECRET=<Client Secret>
```

Keep the trailing slash on `BOBR_OIDC_ISSUER`: Auth0's issuer ends with `/`, and bobr compares the issuer in the discovery document and in every ID token to `BOBR_OIDC_ISSUER` exactly. To read the exact value, open `https://your-tenant.us.auth0.com/.well-known/openid-configuration` and copy its `issuer`. bobr fetches that document from the issuer with its trailing slash removed, so the slash changes only the compare. When the issuer is wrong, every sign-in comes back to the app refused, and bobr logs `sign-in: cannot reach the identity provider` with an error that names both issuers.

Signing in through Auth0 does not make someone a member. Nobody can sign in until the project's members name them, as above, and `BOBR_OIDC_ALLOWED_DOMAINS`, when set, refuses every other email domain first.

**Connections.** bobr signs someone in only when Auth0's ID token carries an email with `email_verified` true, and it finds their member entry by that email, lowercase. So any connection that delivers a verified email works, and a person who signs in through two connections with the same address is the same member. A connection that delivers no verified email signs nobody in.

- **Google:** gives the Google account's email.
- **GitHub:** turn on the connection's Email address permission, so Auth0 gets the account's email.
- **Passwordless with email:** the person proves the address with a one-time code or link.
- **Database (username and password):** Auth0 sends a verification email at sign-up, and bobr refuses the person until they follow its link.

To see what a connection delivers, open a user under User Management, Users: `email_verified` must be `true`.

**Local development.** With sign-in on, bobr takes an http `BOBR_PUBLIC_URL` only on `localhost`, `127.0.0.1` and `[::1]`, so a local bobr can use `http://localhost:<port>`. Create a second Auth0 application for it, with the Allowed Callback URL `http://localhost:8080/auth/callback` for port 8080, so the production application lists no localhost URL. Open the app at that same URL: the sign-in cookies belong to its host.

**Signing out** clears bobr's session cookie and nothing else. The Auth0 session stays, so the next sign-in may go straight through without asking for a password. A bobr session lasts 12 hours, and bobr checks the members and the allowed domains at every request: blocking a user in Auth0 does not end a session they already hold, but taking them out of the members does.

## The network

- **Listen on loopback.** The release `compose.yaml` publishes bobr on `127.0.0.1` only. `bobr serve` alone listens on every interface unless `BOBR_LISTEN` says otherwise, such as `127.0.0.1:8080`. Reach a bobr on `127.0.0.1` at `http://127.0.0.1:<port>`, the CLI's default: a client that resolves `localhost` to `::1` first sends its key to whatever holds the port there. The CLI and `bobr mcp` connect to `127.0.0.1` for `localhost` themselves ([CLI](../cli.md#connect)).
- **Put TLS in front.** bobr serves plain HTTP. Serve it to others through a proxy that terminates TLS, and point `BOBR_PUBLIC_URL` at the proxy's https URL.
- **Let the proxy pass 8 KiB of answer headers.** A call that asks for its attempts (`X-Bobr-Attempts: 1`) gets up to 2 KiB of them in one header, on top of bobr's other headers. nginx keeps an answer's headers in `proxy_buffer_size`, one memory page by default (4 KiB on most Linux hosts), and answers 502 without `X-Bobr-Call-Id` when they do not fit, which the SDKs read as bobr being down ([When the gateway is down](../concepts/when-the-gateway-is-down.md)). Set `proxy_buffer_size 8k;` in nginx, or the same limit on another proxy.
- **Keep vendor and webhook URLs off your network.** With `BOBR_OUTBOUND_PRIVATE=deny`, bobr refuses vendor and webhook URLs that reach loopback or private addresses. Link-local and cloud metadata addresses are refused either way.
- **Vendor headers are not secret.** The extra headers a vendor sends (`bobr vendor add --header Name=Value`) are readable by any `read` key and written by `bobr export`, so a vendor key never goes there. A header name may not start with `X-Bobr-`: bobr sets those itself.

## Next

- [Roles and the audit trail](../concepts/roles-and-the-audit-trail.md): what each role may change, and how every change is recorded.
- [Configuration](configuration.md): every sign-in and network variable.
- [Troubleshooting](troubleshooting.md): `unauthorized` and `forbidden`, and what to do.
