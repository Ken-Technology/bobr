// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Generated from api/openapi.yaml by pnpm gen:api (openapi-typescript). Do not edit by hand.

export interface paths {
    "/healthz": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Liveness check, and how the web app signs in
         * @description `sign_in` is `oidc` when the server has `BOBR_OIDC_ISSUER`, else `key`.
         *     Liveness probes use this route, which does not read the database.
         *     `/admin/v1/status` checks a key, so it fails while the database is down.
         */
        get: operations["getHealth"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/status": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Readiness and the registry position of the key's project */
        get: operations["getStatus"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/projects": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Create a project and its first admin key
         * @description On a server with no `BOBR_BOOTSTRAP_TOKEN`, a request with no
         *     credentials creates the first project, and only while no project
         *     exists: once any project exists every request answers 401. On a server
         *     with `BOBR_BOOTSTRAP_TOKEN` set, every request needs
         *     `Authorization: Bearer <BOBR_BOOTSTRAP_TOKEN>`, the first project
         *     included: without it, or with a wrong one, the answer is 401. With the
         *     token it creates any number of projects and answers 409 for a taken
         *     name. Set the token before a server is reachable from outside. The
         *     admin key is returned once. Creating a project is not a config change:
         *     it takes no `X-Bobr-Reason` and has no dry run.
         */
        post: operations["createProject"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/objects/{kind}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                kind: components["parameters"]["Kind"];
            };
            cookie?: never;
        };
        /** List the live objects of one kind, by name */
        get: operations["listObjects"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/objects/{kind}/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                kind: components["parameters"]["Kind"];
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        /**
         * Get one live object
         * @description An object that does not exist answers `not_found`, except the settings
         *     object (`settings/project`), which always reads as existing: before its
         *     first write, or after a delete, it answers version 0 with the spec `{}`.
         */
        get: operations["getObject"];
        /**
         * Create or update an object
         * @description Needs the `change` role, or `admin` for any vendor or settings write and
         *     any write that changes `sensitive` or a capture setting.
         *     The spec is validated for its kind; unknown fields are an error. With
         *     `expected_version`, the write fails with `conflict` unless the stored
         *     version matches (0 means the object must not exist yet). A create that
         *     races another create of the same object answers `conflict` (409), even
         *     without `expected_version`; retry it. With `dry_run=true`, nothing is
         *     written and the answer holds the object and change as they would be,
         *     with change `id` 0. An unknown `kind` answers `not_found` (404).
         *     Below `admin`, the write is pinned to the version the role check read:
         *     an `expected_version` other than that one, or a write that lands in
         *     between, answers `conflict`.
         *     A write whose result names an object that does not exist answers 400
         *     `invalid`; deleting an object that something still uses answers 409
         *     `conflict` and names the users. Problems already in the registry do
         *     not block a write.
         */
        put: operations["putObject"];
        post?: never;
        /**
         * Delete an object
         * @description Needs the `change` role, or `admin` for any vendor or settings write and
         *     any write that changes `sensitive` or a capture setting.
         *     The object is kept as a deleted version, so the delete can be reverted.
         *     With `dry_run=true`, nothing is written. With `expected_version`, the
         *     delete fails with `conflict` unless the stored version matches.
         *     Below `admin`, the write is pinned to the version the role check read:
         *     an `expected_version` other than that one, or a write that lands in
         *     between, answers `conflict`.
         *     A write whose result names an object that does not exist answers 400
         *     `invalid`; deleting an object that something still uses answers 409
         *     `conflict` and names the users. Problems already in the registry do
         *     not block a write.
         */
        delete: operations["deleteObject"];
        options?: never;
        head?: never;
        /**
         * Change part of an object
         * @description Applies a JSON merge patch (RFC 7396) to the stored spec: a member set
         *     to null is removed, an object merges into an object, and anything else
         *     replaces the stored value. The result is validated for its kind and
         *     written as a new version, as a PUT is. Without `expected_version`, the
         *     write expects the version it read, so a write that lands in between
         *     answers `conflict`. Below `admin`, an `expected_version` other than the
         *     version the role check read answers `conflict` too. Needs the `change`
         *     role, or `admin` for any vendor or settings write and any write that
         *     changes `sensitive` or a capture setting. An object that does not exist answers `not_found`, except the
         *     settings object (`settings/project`): before its first write it reads as
         *     version 0 with the spec `{}`, so the patch applies to `{}` and creates
         *     it, with `expected_version` 0. With `dry_run=true`, nothing is written and the answer
         *     holds the object and change as they would be, with change `id` 0.
         *     A write whose result names an object that does not exist answers 400
         *     `invalid`; deleting an object that something still uses answers 409
         *     `conflict` and names the users. Problems already in the registry do
         *     not block a write. A key below admin that holds the grant
         *     `budget-limits:<name>` or `rate-limits:<name>` may patch that budget
         *     or rate limit when the patch changes only `bucket_limits`.
         */
        patch: operations["patchObject"];
        trace?: never;
    };
    "/admin/v1/objects/{kind}/{name}/revert": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                kind: components["parameters"]["Kind"];
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Revert an object's newest change
         * @description Reverts the newest change of this object, as
         *     `POST /admin/v1/changes/{id}/revert` does with that change's id.
         *     Reverting twice undoes the first revert. Needs `admin` for any vendor
         *     or settings write and any write that changes `sensitive` or a capture
         *     setting. An object with no change answers `not_found`.
         *     With `dry_run=true`, nothing is written.
         *     Below `admin`, the write is pinned to the version the role check read,
         *     so a write that lands in between answers `conflict`.
         *     A write whose result names an object that does not exist answers 400
         *     `invalid`; deleting an object that something still uses answers 409
         *     `conflict` and names the users. Problems already in the registry do
         *     not block a write.
         */
        post: operations["revertObject"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/changes": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List changes, newest first
         * @description Changes to registry objects, keys and secrets. Without `kind` and
         *     `name`, every change of the project.
         */
        get: operations["listChanges"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/changes/{id}/revert": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: number;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Write an object back to the state before a change
         * @description Writes the change's `before` as a new version, or deletes the object
         *     when `before` is null. The new change has `revert_of` set. Needs `admin`
         *     for any vendor or settings write and any write that changes
         *     `sensitive` or a capture setting. A change of kind
         *     `key` or `secret` cannot be reverted (`invalid`). With `dry_run=true`,
         *     nothing is written.
         *     Below `admin`, the write is pinned to the version the role check read,
         *     so a write that lands in between answers `conflict`.
         *     A write whose result names an object that does not exist answers 400
         *     `invalid`; deleting an object that something still uses answers 409
         *     `conflict` and names the users. Problems already in the registry do
         *     not block a write.
         */
        post: operations["revertChange"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/changes/{id}/origin": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: number;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /**
         * Set when and by whom a change's version was first made
         * @description Sets `origin_at` and `origin_by` on a change written with none, such as a version imported from another
         *     tool before its dates were kept. Once only: a change that has an origin answers 409 `conflict`. A change of
         *     a kind only the change log holds, such as `key`, `secret` or an earlier stamp's `origin` change, has no
         *     version to date and answers 400 `invalid`. The stamp writes one change of kind `origin`, named by the
         *     stamped change's id, with the caller as its actor, the reason `set the origin of change <id>`, and an
         *     `after` that holds the stamped change (`change_id`, `kind`, `name`, `version`) and the `origin_at` and
         *     `origin_by` it sets. Not a config change: this takes no `X-Bobr-Reason` and has no dry run.
         */
        patch: operations["setChangeOrigin"];
        trace?: never;
    };
    "/admin/v1/export": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Every live object as a YAML stream
         * @description One YAML document per object, each with `kind`, `name` and `spec` (see
         *     the ExportDocument schema). Objects come in the order of the kinds
         *     settings, vendor, model, family, prompt, prompt_labels, group,
         *     operation, override, rubric, judge, suite, catalog_source, then by
         *     name.
         *     Keys and secrets are not objects and are never exported.
         *     `POST /admin/v1/apply` takes the same format. With
         *     `Accept: application/json`, the same documents come as a JSON array.
         */
        get: operations["exportRegistry"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/apply": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Apply a YAML stream of objects
         * @description The body is the format `GET /admin/v1/export` writes. Each object whose
         *     spec differs is written, one change per object. Objects absent from the
         *     body are left alone unless `prune=true`, which deletes them. A file
         *     with no documents is refused with prune. A body sent as
         *     `application/json` is a JSON array of the same documents.
         *     Needs `admin` when one of its changes is a vendor or settings write,
         *     or changes `sensitive` or a capture setting. A file that leaves a name
         *     pointing nowhere (an operation's group, a route's vendor, a model named
         *     in settings, a vendor order naming a vendor outside its model's route,
         *     a prompt binding while bobr has no prompt store) is refused whole with
         *     `invalid`, dry run or not, and the message names each one; a prune
         *     that deletes an object something still uses answers `conflict`. Every
         *     write runs in one transaction: when one fails, nothing is written, and
         *     an object that changed while apply ran answers `conflict`. With
         *     `dry_run=true`, nothing is written and the answer lists the changes it
         *     would make, with `id` 0.
         *     A write whose result names an object that does not exist answers 400
         *     `invalid`; deleting an object that something still uses answers 409
         *     `conflict` and names the users. Problems already in the registry do
         *     not block a write.
         */
        post: operations["applyRegistry"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/keys": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List the project's API keys */
        get: operations["listKeys"];
        put?: never;
        /**
         * Create an API key
         * @description Writes a change of kind `key` whose `after` holds the key's name and
         *     role, and its `tenant` and `grants` when it has them, never the
         *     secret. A key's name is never reused in the project, revoked keys
         *     included: a taken name answers 409. With `dry_run=true`, the request is
         *     checked the same way, no key is minted, nothing is stored, and the
         *     answer is 200 with the change the write would make, with `id` 0.
         */
        post: operations["createKey"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/keys/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Revoke an API key
         * @description Writes a change of kind `key` whose `before` holds the key's name and
         *     role, and its `tenant` and `grants` when it has them, never the
         *     secret. Revoking a revoked key writes nothing and answers the key as
         *     it is, with or without `dry_run`. With `dry_run=true`, nothing is
         *     written and the answer is the change the revoke would make, with `id`
         *     0.
         */
        delete: operations["revokeKey"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/secrets": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the project's secrets
         * @description Each secret's name and when it was last set, sorted by name. A
         *     secret's value is never shown.
         */
        get: operations["listSecrets"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/secrets/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Store a secret, encrypted
         * @description Creates or replaces the secret: a vendor key, which a vendor's
         *     `key_ref` names, or the change webhook's signing secret, which the
         *     settings' `webhook_secret_ref` names. A secret is never readable back
         *     through the API. A value with a control
         *     character, such as a line break at its end, is 400 `invalid`. Writes a change of kind
         *     `secret` whose `after` holds only the secret's name, and so does
         *     `before` when it replaces one. The answer names the vendors whose
         *     `key_ref` is the secret, and warns when none is but a vendor has the
         *     secret's name: that vendor sends no key, or another secret. With
         *     `dry_run=true`, the request is checked the same way, nothing is stored,
         *     and the answer also holds the change the write would make, with `id` 0.
         */
        put: operations["putSecret"];
        post?: never;
        /**
         * Delete a secret
         * @description Deletes a secret that nothing uses, and writes a change of kind
         *     `secret` whose `before` holds only the secret's name and whose `after`
         *     is null. A secret that a live vendor's `key_ref`, the settings'
         *     `webhook_secret_ref`, an observability exporter's `headers_ref`, or a
         *     channel's `url_ref` or `secret_ref` names is kept: 409 `conflict`,
         *     naming each user.
         *     With `dry_run=true`, the request is checked the same way, nothing is
         *     deleted, and the answer holds the change the delete would make, with
         *     `id` 0.
         */
        delete: operations["deleteSecret"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/calls": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List ledger rows, newest first */
        get: operations["listCalls"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/calls/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /**
                 * @description A call's `call_id`: the value of `X-Bobr-Call-Id` and of `call_id` in a
                 *     native response. It is also the `id` of the call's first attempt row.
                 */
                id: components["parameters"]["CallID"];
            };
            cookie?: never;
        };
        /** Get every attempt of one call */
        get: operations["getCall"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/calls/{id}/capture": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /**
                 * @description A call's `call_id`: the value of `X-Bobr-Call-Id` and of `call_id` in a
                 *     native response. It is also the `id` of the call's first attempt row.
                 */
                id: components["parameters"]["CallID"];
            };
            cookie?: never;
        };
        /** Get the stored request and response text of a call */
        get: operations["getCapture"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/spend": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Calls, cost and tokens, summed by one dimension
         * @description Rows come ordered by `day`, then by `key`, the others row last of its
         *     day. With `interval=day`, each row is one key on one UTC day, so one
         *     request shows spend by group over time. The `limit` keys that cost the
         *     most over the whole range keep their own rows; every other key is
         *     summed into one row per day with `others: true` and an empty `key`.
         *     `total` sums every row the filter keeps, counting each call once.
         */
        get: operations["getSpend"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/resolve": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The config a call with these inputs would run with, for SDKs
         * @description The query holds what a call would say about itself (`ResolveInput`).
         *     `vendors` holds the adapter, base URL, key header and max tokens field
         *     of every vendor on the model's route, never a key reference or headers,
         *     so an SDK can call the first vendor directly when the gateway is down.
         */
        get: operations["resolve"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/me": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Who the caller is
         * @description The web app asks this first and shows its sign-in screen when it
         *     answers 401.
         */
        get: operations["getMe"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/login": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Start OpenID Connect sign-in
         * @description Sign-in is on when the server has `BOBR_OIDC_ISSUER`; otherwise this
         *     answers 404. A signed-in person gets the role their email, or else its
         *     `@domain`, has in the project settings' `members`; with
         *     `BOBR_OIDC_ALLOWED_DOMAINS` set, only emails in those domains may sign
         *     in. The redirect URI it sends, which the identity provider must have
         *     registered, is `BOBR_PUBLIC_URL` + `/auth/callback`. The redirect sets
         *     a short-lived sign-in state cookie that is HttpOnly, Secure and
         *     SameSite=Lax: the identity provider's redirect back to `/auth/callback`
         *     is a cross-site navigation, which carries no SameSite=Strict cookie.
         */
        get: operations["authLogin"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/callback": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Finish OpenID Connect sign-in
         * @description Always a redirect to the app root, `BOBR_PUBLIC_URL` + `/`, except the
         *     404 when sign-in is off. On success it sets the session cookie. When it
         *     refuses, it sets no session and the redirect carries `?error=<code>`:
         *     `unauthorized` when the sign-in cannot be verified (a missing or wrong
         *     `state` or `code`, an error from the identity provider, a failed code
         *     exchange or token check), `forbidden` when the person may not sign
         *     in to the project (an email domain `BOBR_OIDC_ALLOWED_DOMAINS` does not
         *     allow, or no `members` entry that gives them a role), or `no_members`
         *     when the email domain is allowed but no project has any `members` entry
         *     yet, so nobody can sign in until an admin adds one with an admin key
         *     (`bobr member set <email or @domain> --role admin`). The app shows its
         *     sign-in screen with that error.
         */
        get: operations["authCallback"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/logout": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Sign out */
        post: operations["authLogout"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/chat/completions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * OpenAI-compatible chat, with streaming
         * @description Takes the OpenAI chat completions format. The operation comes from
         *     `X-Bobr-Operation`; when the registry does not know it or none is
         *     given, the body's `model` is used. Fields bobr does not model are passed
         *     through to OpenAI-format vendors, except `service_tier`, which only the
         *     route sets. `logprobs: true`, `top_logprobs`, `audio` and `modalities`
         *     with `"audio"` are refused with 400 `invalid`: bobr would drop that
         *     part of the answer. The body is at most 32 MiB and must arrive within
         *     60 seconds. Every answer after the key check carries `X-Bobr-Call-Id`
         *     and leaves a ledger row, a refusal
         *     included. bobr sends `X-Bobr-Hop` on every vendor request, one above
         *     the value the call arrived with; a call that arrives with more than 2
         *     answers 508 `loop`, so a vendor whose base URL points back at bobr
         *     cannot loop.
         */
        post: operations["chatCompletions"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/embeddings": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** OpenAI-compatible embeddings */
        post: operations["embeddings"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/rerank": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Rerank documents by relevance to a query */
        post: operations["rerank"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v2/rerank": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Rerank documents, answered in Cohere's v2 format
         * @description The body is read as `/v1/rerank` reads it; other fields, such as
         *     `max_tokens_per_doc`, are ignored. `id` is the call id.
         *     `meta.billed_units.search_units` is the call's units, set when above 0;
         *     the OpenAI-format adapter counts a call as 1 when the vendor reports
         *     none. Errors use bobr's admin format.
         */
        post: operations["cohereRerank"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/models": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** OpenAI-compatible list of the registry's models */
        get: operations["listModels"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/messages": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Anthropic-compatible messages
         * @description Takes the Anthropic messages format. The key may come in `x-api-key`
         *     instead of `Authorization`. The operation comes from `X-Bobr-Operation`;
         *     when the registry does not know it or none is given, the body's `model`
         *     is used. Fields bobr does not model are passed through to
         *     Anthropic-format vendors. The route does not stream yet:
         *     `"stream": true` answers 400 `invalid_request_error`.
         */
        post: operations["messages"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/calls": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Native call in bobr's canonical format
         * @description The native route answers with one JSON body; it does not stream, and
         *     `request.stream: true` answers 400 `invalid`. When the registry does
         *     not know `operation`, the call runs on `model`. `deadline_ms` bounds the
         *     whole call, every attempt included, and wins over `X-Bobr-Deadline-Ms`
         *     when both are set. The session is `X-Bobr-Session`,
         *     or `request.session_id` when the header is absent. The body is at most
         *     32 MiB and must arrive within 60 seconds. Every answer after the key
         *     check carries `X-Bobr-Call-Id` and leaves a ledger row, a refusal
         *     included.
         */
        post: operations["nativeCall"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/ledger/calls": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Record call rows from another app
         * @description Rows are stored with `trusted=false`, `source="ingest"` and `caller`
         *     set to the key's name, whatever the body says, in the key's project,
         *     and never count toward a budget or a limit. A row whose `external_id` already exists in the project is
         *     skipped. So is a row whose `id` already exists in this instance, possibly in another project, so an
         *     `id` should be one the caller made itself, a random UUID. A first attempt's row with no `id` takes its
         *     `call_id` as its `id`. A trusted row with the same `external_id`, such as an
         *     import's, later takes the posted row's place. Rows posted here are stored untrusted, and bobr prices each
         *     from its price table: `cost_usd`, `cost_source` and
         *     `usage.vendor_cost_usd` are not used for the cost. An import keeps
         *     them. Usage buckets do not overlap: an
         *     OpenAI usage with `prompt_tokens` 100 of which `cached_tokens` 40 is
         *     sent as `input_tokens` 60 and `cache_read_tokens` 40, and reasoning
         *     tokens are taken out of `output_tokens`. At most 1,000 rows and 8 MiB
         *     per request. Every row is checked before any is stored; the first
         *     problem answers `invalid` and names the row as `calls[i]`. Ledger rows
         *     are not a config change: this takes no `X-Bobr-Reason` and has
         *     no dry run.
         */
        post: operations["ingestCalls"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/evaluations": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Judge items against questions with a model, one verdict per item and question
         * @description Answers one verdict per (item, question) pair. An item has an `id` and
         *     exactly one of `text`, `json` and `parts` (text and image parts). A
         *     question is `boolean`, `choice` (with 2 to 32 `options`) or `score`
         *     (with 2 to 32 `levels`, lowest first). Limits: 1 to 100 items, 1 to 32
         *     questions, at most 1000 pairs, ids of 1 to 128 characters with no
         *     control characters. `extra` goes to the vendor as it is.
         *
         *     bobr checks every answer before it accepts the attempt: every pair is
         *     answered exactly once; the kind matches; a choice is one of the
         *     options; a score is within 0 and the number of levels minus 1;
         *     probabilities are within 0 and 1, and a distribution sums to 1 within
         *     0.02; a boolean is true exactly when its probability is 0.5 or more;
         *     `abstained` only when `allow_abstain` is true. An answer that fails is
         *     `bad_output`: the attempt's row keeps the usage the vendor billed, and
         *     the call falls back to the next vendor. When every vendor fails this
         *     way the call answers 502 with kind `bad_output`.
         *
         *     `id` is the call id. `boolean`: `probability` is P(true). `choice`:
         *     `probabilities` over the options, `confidence` is P(chosen). `score`:
         *     `score` is the expected level index (0 is the first level), `level`
         *     the most likely level. Errors use bobr's admin format.
         */
        post: operations["createEvaluation"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/audio/transcriptions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Transcribe audio to text, in OpenAI's format
         * @description OpenAI's transcription route, so the official OpenAI clients work against
         *     bobr. The body is OpenAI's multipart form with the audio in `file`, or
         *     bobr's JSON with the audio as a `url` or as `data` (base64 or a base64
         *     data URI). The answer is OpenAI's, in the `response_format` asked:
         *     `json` (the default), `text`, or `verbose_json` with the duration, the
         *     segments (each with its `speaker` when the call asked to diarize) and
         *     the words. The call is priced by the seconds the vendor reports.
         *
         *     `multichannel` asks for one transcript per audio channel, such as a
         *     call recorded with one speaker on each channel. Only vendors that can
         *     split channels serve it (the `deepgram` adapter, and a `mapped` vendor
         *     whose transcription mapping reads `req.multichannel`); the others
         *     answer `unavailable`, so the route tries its next vendor. The answer's
         *     `text` is the channels' texts joined with a newline, in channel order;
         *     `verbose_json` adds `channels` and tags each segment with its
         *     `channel`. Deepgram bills each channel's audio, so its units are the
         *     seconds times the channels it answered.
         *
         *     Limits: the body is read up to `BOBR_MEDIA_MAX_BYTES` (100 MiB by
         *     default, never above `BOBR_BODY_BUDGET`); a larger body answers 413.
         *     Send large audio as a URL. A URL goes to the vendor as it is when the
         *     vendor takes URLs; otherwise bobr fetches it, with no redirects, never
         *     from a private, loopback or link-local address, and up to
         *     `BOBR_MEDIA_MAX_BYTES`. With `BOBR_MEDIA_FETCH=off` bobr fetches
         *     nothing, and a URL the vendor cannot take is refused. A URL that cannot
         *     be fetched, or audio over the cap, is `bad_request` and final. The
         *     audio is never stored: a capture keeps its type, size and SHA-256, or
         *     only the URL's host.
         */
        post: operations["createTranscription"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/audio/speech": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Turn text into speech audio, in OpenAI's format
         * @description OpenAI's speech route, so the official OpenAI clients work against
         *     bobr. The answer is the whole audio, buffered, not streamed. The call
         *     is priced by the characters the vendor reports, or, when it reports
         *     none, by the characters of `input` as bobr counts them.
         *
         *     Limits: the body is JSON text of at most 1 MiB; a larger body answers
         *     413. The audio is buffered up to `BOBR_SPEECH_MAX_BYTES` (25 MiB by
         *     default); more is `bad_request`, and the attempt's row keeps what the
         *     vendor billed. The audio is never stored: a capture keeps the input
         *     text and the audio's type, size and SHA-256.
         */
        post: operations["createSpeech"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/realtime/{kind}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Open a live websocket that bobr relays to a vendor
         * @description Upgrades to a websocket (RFC 6455) and relays it, frame for frame, to
         *     the vendor the operation's route picks: live speech to text
         *     (`listen`), text to speech (`speak`) or a voice agent (`agent`). bobr
         *     holds the vendor's key, dials the vendor's own host (so its region),
         *     adds the fields of a privacy claim the call relies on, and writes one
         *     ledger row when the socket closes: its life is the latency, and the
         *     usage is what the vendor reported or what bobr counted.
         *
         *     The vendor is picked once, when the socket opens: a vendor that
         *     refuses the upgrade is skipped like any failed attempt, and nothing
         *     fails over after the 101. A route entry's `timeout_ms` bounds the
         *     dial only, and `limits.concurrency` counts open sockets.
         *
         *     The query string holds the vendor's own parameters: bobr passes the
         *     ones the vendor's adapter allows and answers 400 for any other.
         *     `model` names the call's model, as a body's `model` does on other
         *     routes, and is never passed. `X-Bobr-Deadline-Ms` is the socket's
         *     most life here, from 1 to 14400000 (4 hours); 1 hour when absent.
         *     One message is at most 1 MiB either way; no extension is negotiated.
         *
         *     An answer that is not a 101 carries `X-Bobr-Error`, its body's
         *     `error.code` (such as `invalid`, `not_found`, `unauthorized`,
         *     `privacy_unmet`, `budget_exceeded`, `limited`, `unavailable` or
         *     `vendor_error`), and `X-Bobr-Error-Kind`, its `error.kind` when it
         *     has one (such as `rate_limit`): a websocket client often gets only a
         *     refused upgrade's status and headers, not its body.
         */
        get: operations["openRealtimeSocket"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/ocr": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Read the text of a document or an image, in Mistral's format
         * @description Reads the text of a document or an image, page by page, in Mistral's OCR format, so Mistral's own client works against bobr. The document is a URL or a base64 data URI, and goes to the vendor as it is: bobr fetches nothing. The vendor counts the pages; the call is priced per page. A call is captured when a chat call of the same operation would be: the capture holds the parameters and each page's markdown, and a descriptor (a data URI's media type, size and SHA-256, or a URL's host only) in place of the document and of each page image.
         */
        post: operations["createOCR"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/images/generations": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Generate images from a prompt, in OpenAI's format
         * @description Generates images from a prompt in OpenAI's format. An image comes back as the vendor gave it, a URL or base64; bobr never fetches a URL. The call is priced per image. A timeout stops the call rather than sending it to the next vendor, since an image vendor that timed out may still be generating and billing, unless the route vendor sets its own action for timeout in its on map. A call is captured when a chat call of the same operation would be: the capture holds the prompt and the parameters, and a descriptor (a base64 image's media type, size and SHA-256, or a URL's host only) in place of each image. A body with images or a mask answers 400: reference images go to POST /v1/images/edits, never silently dropped.
         */
        post: operations["createImage"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/images/edits": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Edit images from a prompt and reference images, in OpenAI's format
         * @description Makes images from a prompt and 1 to 16 reference images, with an optional mask, in OpenAI's JSON format (images as image_url objects; a multipart body is refused). Each image_url, an http or https URL or a base64 data URI of an image, goes to the vendor exactly as the caller sent it: bobr never fetches a URL, and only checks that a data URI decodes to an image. The body may be as large as the media limit (BOBR_MEDIA_MAX_BYTES, 100 MiB by default). An edit is an image call: it is routed, priced per image, budgeted and captured as a generation is, and the answer is the generation's. The capture holds a descriptor (a data URI's media type, size and SHA-256, or a URL's host only) in place of each reference image and the mask, never their bytes. The openai adapter posts the edit to the vendor's /images/edits; a mapped vendor serves it only when its image mapping reads req.images (and req.mask for a mask), and every other vendor answers unavailable, so the route goes on to its next vendor and a reference image is never dropped.
         */
        post: operations["editImage"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/calls/{id}/verdicts": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** The verdicts an evaluation call stored */
        get: operations["listCallVerdicts"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/vendors/{name}/test": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Check a vendor's mappings against its recorded samples
         * @description Runs a `mapped` vendor's samples through its mappings and answers each
         *     sample's mapped request, canonical answer and result: the stored
         *     vendor's spec, or the unsaved `spec` in the body. It calls no vendor
         *     and writes nothing, so it takes no `X-Bobr-Reason` and has no dry run.
         *     Role admin, because it runs expressions from a spec the caller may
         *     send. An empty body is `{}`. A vendor whose adapter is not `mapped`, a
         *     `type` the vendor has no mapping for, and a type with no sample answer
         *     400.
         */
        post: operations["testVendor"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/adapters": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** The registered adapters, with the types and auth modes each serves */
        get: operations["listAdapters"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/presets": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** The vendor presets bobr ships */
        get: operations["listPresets"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/verdicts/drift": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * How a question's verdicts moved from day to day
         * @description Needs the `read` role. Reads the key's project's daily verdict sums of
         *     one operation and, per question, kind and vendor, compares each day's
         *     value with the 14 days before it, pooled (their answers summed, so a
         *     day with more answers weighs more), and with the other vendors of the
         *     same question on the same day. A vendor's models add up. A day's
         *     value is the share of true for a boolean question (0 to 1), the mean
         *     level index for a score question, and the total variation distance
         *     from the baseline's distribution for a choice question (0 to 1, with
         *     a baseline of 0).
         *
         *     A score question's value and baseline are its mean level index, from
         *     0 to levels - 1, not scaled to 0 to 1: the stored sums keep no level
         *     count. `threshold` applies to that number as is.
         *
         *     Flags, each when both sides have at least `min` answers: `shift`
         *     when the value moved `threshold` or more from its baseline;
         *     `abstain` when the abstain rate rose by 0.1 or more; `disagree` when
         *     two vendors' values on the same day differ by `threshold` or more
         *     (for a choice question, the total variation distance between their
         *     two distributions). `shift` and `disagree` count answered verdicts;
         *     `abstain` counts every answer.
         *
         *     A report reads at most 10,000 series (question, kind and vendor): an
         *     operation over that answers 400, and `question` narrows it to one.
         */
        get: operations["getVerdictDrift"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/ledger/import": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Import call rows as NDJSON
         * @description One CallRow JSON object per line, LF or CRLF, blank lines skipped. Every
         *     line needs `external_id`, so an import can run again: a row whose
         *     `external_id` the project already holds in a trusted row is skipped.
         *     An untrusted row with that `external_id`, posted to
         *     `POST /v1/ledger/calls`, is the same call: the imported row replaces
         *     it and counts as inserted. Rows are stored
         *     with `trusted=true` and `source="import"`; `caller` is kept from the
         *     row, or set to the name of the key or person importing when the row
         *     has none. Rows go in the key's project, by the same rules as
         *     `POST /v1/ledger/calls`, but each keeps its own cost: when
         *     `usage.vendor_cost_usd` is set it is the row's cost, with
         *     `cost_source="vendor_reported"`. At most 64 MiB and 1 MiB per
         *     line. Every line is checked before any is stored; the first problem
         *     answers `invalid` and names the line as `line k`. An old ledger's
         *     vendor 404 (the vendor does not serve that model) is recorded as
         *     `error_kind` `unavailable`, as the gateway records it. Ledger rows are
         *     not a config change: this takes no `X-Bobr-Reason` and has no dry run.
         */
        post: operations["importCalls"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/datasets": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List the project's datasets */
        get: operations["listDatasets"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/datasets/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The dataset's name. */
                name: string;
            };
            cookie?: never;
        };
        /** Get a dataset */
        get: operations["getDataset"];
        /**
         * Create a dataset of cases
         * @description Writes a change of kind `dataset`. With `dry_run=true`, nothing is
         *     written and the answer holds the change with `id` 0. Creating a
         *     dataset that exists with the same kind, operation, rubric and
         *     description answers it with `change` null; with any of them
         *     different it answers 409 `conflict`. Only a `cases` dataset is
         *     created here.
         */
        put: operations["putDataset"];
        post?: never;
        /**
         * Delete a dataset
         * @description Writes a change of kind `dataset`. With `dry_run=true`, nothing is
         *     deleted and the answer holds the change with `id` 0.
         */
        delete: operations["deleteDataset"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/datasets/{name}/cases": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The dataset's name. */
                name: string;
            };
            cookie?: never;
        };
        /**
         * List a dataset's cases
         * @description Held-out cases are left out unless `include_holdout` is true, which
         *     only a signed-in person or an `admin` key may ask for.
         */
        get: operations["listCases"];
        put?: never;
        /**
         * Add or change a dataset's cases
         * @description Writes a change of kind `dataset`. With `dry_run=true`, nothing is
         *     written and the answer holds the counts the write would make.
         */
        post: operations["putCases"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/datasets/{name}/cases/{case}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The dataset's name. */
                name: string;
                /** @description The case's id. */
                case: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Delete a case
         * @description Writes a change of kind `dataset`. With `dry_run=true`, nothing is
         *     deleted and the answer holds the change with `id` 0.
         */
        delete: operations["deleteCase"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/datasets/{name}/from-calls": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The dataset's name. */
                name: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Add cases from recorded calls
         * @description Reads the operation's production calls (source `gateway`, no run tag)
         *     that kept a capture, never a sensitive or zero-retention one, and makes
         *     each a case: its id the call id, its input the captured request, its
         *     recorded output the captured response. With `sample`, it takes the
         *     calls with the smallest sha256 of `bobr:from-calls:v1` and the call id,
         *     so the same calls give the same sample on every run. Writes a change of
         *     kind `dataset` unless nothing changed. More than 5000 cases are written
         *     in several writes, each its own transaction with its own change: when a
         *     later write fails, the earlier ones stay. Running the same request again
         *     is safe, since a case whose id exists is replaced only when it differs.
         *     With `dry_run=true`, nothing is written and the answer holds the counts
         *     the write would make.
         */
        post: operations["addCasesFromCalls"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/datasets/{name}/revert": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The dataset's name. */
                name: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Put a dataset's cases back as they were at a time
         * @description Makes the live cases equal to the dataset as it was at `to`. Without
         *     `to`, it undoes the newest write. A revert never reaches back past the
         *     dataset's creation, so a `to` before it is refused and the cases of a
         *     deleted dataset of the same name stay closed. Writes a change of kind `dataset`
         *     unless nothing changed. With `dry_run=true`, nothing is written and
         *     the answer holds the counts the revert would make.
         */
        post: operations["revertDataset"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/runs": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List eval runs, newest first */
        get: operations["listRuns"];
        put?: never;
        /**
         * Start an eval run
         * @description Every call the run makes goes through the gateway with the run's id as
         *     its run tag, under the project's test spend caps. A run is not a
         *     config change: this takes no `X-Bobr-Reason` and has no dry run.
         */
        post: operations["startRun"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/runs/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        /** Get an eval run */
        get: operations["getRun"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/runs/{id}/stop": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Stop an eval run */
        post: operations["stopRun"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/runs/{id}/results": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        /** List a run's results */
        get: operations["listResults"];
        put?: never;
        /**
         * Record results of a client run
         * @description A run with executor `client` records its results and the call rows of
         *     its runner calls here; only the run's creator may (403 otherwise). A
         *     server run, or a run that is not running, answers 409. Results are not
         *     a config change: this takes no `X-Bobr-Reason` and has no dry run.
         */
        post: operations["postResults"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/runs/{id}/results/{case}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
                /** @description The case's id. */
                case: string;
            };
            cookie?: never;
        };
        /** Explain one case of a run */
        get: operations["explainResult"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/runs/{id}/diff": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        /** Compare a run's candidates with its baseline */
        get: operations["diffRun"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/runs/{id}/gate": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        /** Decide the suite's gate for a candidate */
        get: operations["gateRun"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/runs/{id}/rescore": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Score a run's outputs again in a new run */
        post: operations["rescoreRun"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/runs/{id}/finish": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * End a client run
         * @description The client of a running client run ends it; only the run's creator may.
         *     `paused` writes the status, reason and resume time. Any other status
         *     ends the run over every result it holds, as the server executor ends a
         *     server run: summary, spend, end time and end hooks. A run that is not
         *     a running client run answers 409.
         */
        post: operations["finishRun"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/runs/{id}/export": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        /** Export a run in the bobr import format */
        get: operations["exportRun"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/import": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Import eval results from a file
         * @description Each imported run is a run of kind `import`. Imported scores never
         *     decide a gate.
         *
         *     A json mapping may name `run_at`, `run_by` and `run_id` (paths from
         *     the file's root) and, per score, `comment` and `at` (paths in each
         *     item). Dating a run or naming who made it, by the request's `at` and
         *     `by` or the file's `run_at` and `run_by`, needs an admin key. A run
         *     whose external id the project holds is skipped and listed in
         *     `skipped`; another import writing the same external id at the same
         *     moment answers 409.
         */
        post: operations["importResults"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/labels/import": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Import people's labels from a file */
        post: operations["importLabels"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/import/langfuse": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Import datasets, runs and scores from Langfuse
         * @description Reads from the Langfuse server at `url` with the keys in the two named
         *     secrets, through Langfuse's public API, and writes each Langfuse
         *     dataset as the dataset `LangfuseDatasetName` names (its items as
         *     cases), each dataset run as a run of kind `import`, and each score as
         *     a score on the call whose `external_id` is the score's trace id, else
         *     its observation id. Every check runs before the first call to
         *     Langfuse. Running the same import again adds no case and no call score;
         *     it makes new runs.
         */
        post: operations["importLangfuse"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/judges/{name}/calibration": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The judge's name. */
                name: string;
            };
            cookie?: never;
        };
        /** Get a judge's status and calibrations */
        get: operations["getCalibration"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/judges/{name}/calibrate": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The judge's name. */
                name: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Calibrate a judge against people's labels */
        post: operations["calibrateJudge"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/labels": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List the label queues */
        get: operations["listLabelQueues"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/labels/enqueue": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Put outputs in a rubric's label queue */
        post: operations["enqueueLabels"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/labels/next": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Take the next item to label
         * @description Labels come only from people, so only a signed-in person takes an item.
         */
        post: operations["nextLabel"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/labels/{item}/submit": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The label item's id. */
                item: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Submit a label */
        post: operations["submitLabel"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/labels/{item}/skip": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The label item's id. */
                item: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Skip a label item */
        post: operations["skipLabel"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/scores": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Record scores on calls, traces, spans and sessions
         * @description An app's own scores and feedback on its calls, traces, spans and
         *     sessions, at most 100 per request. Scores are not a config change: this takes no
         *     `X-Bobr-Reason` and has no dry run.
         */
        post: operations["postScores"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/calls/{id}/scores": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /**
                 * @description A call's `call_id`: the value of `X-Bobr-Call-Id` and of `call_id` in a
                 *     native response. It is also the `id` of the call's first attempt row.
                 */
                id: components["parameters"]["CallID"];
            };
            cookie?: never;
        };
        /** List the scores on a call */
        get: operations["listCallScores"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/experiments": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the experiments, with each one's current phase and newest report
         * @description Every experiment object, by name, with its current phase and the
         *     verdict and primary metric of its newest stored report.
         */
        get: operations["listExperiments"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/experiments/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        /** Get one experiment with its phases and events */
        get: operations["getExperiment"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/experiments/{name}/start": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Start a draft experiment
         * @description Sets the experiment's state to `running` and, with `weights`, the
         *     operation's variant weights, in one audited write. With
         *     `dry_run=true`, nothing is written.
         */
        post: operations["startExperiment"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/experiments/{name}/ramp": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Change a running experiment's weights
         * @description Sets the operation's variant weights, which starts a new phase. It
         *     needs `weights`: a body without them answers 400. With
         *     `dry_run=true`, nothing is written.
         */
        post: operations["rampExperiment"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/experiments/{name}/stop": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Stop a running experiment
         * @description Sets the experiment's state to `stopped`. With `dry_run=true`,
         *     nothing is written.
         */
        post: operations["stopExperiment"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/experiments/{name}/conclude": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Conclude an experiment and ship one variant
         * @description Sets the experiment's state to `concluded` and ships the variant
         *     `ship`. With `dry_run=true`, nothing is written.
         */
        post: operations["concludeExperiment"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/experiments/{name}/report": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        /** The report of one phase of an experiment */
        get: operations["getExperimentReport"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/experiments/{name}/history": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        /** One metric's hourly values over a phase */
        get: operations["getExperimentHistory"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/experiments/{name}/replay": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Replay a phase's arms on an eval suite
         * @description Builds a dataset `ab.<experiment>.p<phase>-<unix seconds>` from the
         *     phase's captured calls, a share of the sample per arm, and starts an
         *     eval run of the suite on it: the control as the baseline and each
         *     other arm as a candidate, each run as the registry holds it now. The
         *     run's cap is the smaller of the project's `ab.replay_cap_usd` and
         *     `tests.run_cap_usd`. The dataset is written with the request's
         *     reason. With `dry_run=true`, nothing is written and the answer says
         *     what the replay would do, with an empty `run_id`.
         */
        post: operations["replayExperiment"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/operations/{name}/plan": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        /**
         * How many units and days a test on this operation needs
         * @description Reads one call metric's baseline mean and per-unit variance from the operation's trusted gateway calls since the start of the window, with any experiment, then answers the smallest units per arm at which a 50/50 test finds the relative change mde, for a fixed test and for a sequential one, and the days each takes at the traffic share. Outcome and score metrics answer 400.
         */
        get: operations["planExperiment"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/operations/{name}/variants": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Add a variant to an operation
         * @description Writes the operation with one more variant. With `dry_run=true`,
         *     nothing is written.
         */
        post: operations["addVariant"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/operations/{name}/variants/{variant}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
                /** @description The variant's name. */
                variant: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Remove a variant from an operation
         * @description Writes the operation without the variant. With `dry_run=true`,
         *     nothing is written.
         */
        delete: operations["removeVariant"];
        options?: never;
        head?: never;
        /**
         * Change a variant's weight or settings
         * @description `weight`, when set, replaces the variant's weight. `settings` is a
         *     JSON merge patch on the variant's own settings: a field given
         *     replaces that field, a field set to null is removed, and a field
         *     left out stays. With `dry_run=true`, nothing is written.
         */
        patch: operations["setVariant"];
        trace?: never;
    };
    "/v1/outcomes": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Report business outcomes per unit
         * @description Stores each outcome in the key's project. An outcome whose
         *     `external_id` already exists in the project is skipped and counted
         *     as a duplicate. Outcomes hold names, numbers and opaque ids, never
         *     text. Outcomes are not a config change: this takes no
         *     `X-Bobr-Reason` and has no dry run.
         */
        post: operations["postOutcomes"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/outcomes": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** List outcomes, one page at a time */
        get: operations["listOutcomes"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/ab/archive/import": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Import archived experiments as NDJSON
         * @description The A/B archive keeps experiments run before bobr, or in another tool,
         *     to read. Nothing on the call path, the registry or its snapshot reads
         *     it: an archived experiment never assigns a unit or routes a call.
         *     One JSON object per line, LF or CRLF, blank lines skipped, each with
         *     `type` `experiment`, `readout` or `assignment` and an `external_id`.
         *     An experiment is matched by `external_id`: a known one is updated when
         *     a field differs, else counted unchanged. Its `name` follows the prompt
         *     name rule and is unique in the project. A readout or an assignment
         *     whose `external_id` is stored is skipped; its `experiment` must be
         *     archived or be the name of an experiment line of the same body. At
         *     most 64 MiB and 1 MiB per line. Every line is checked before any is
         *     stored; the first problem answers `invalid` and names the line as
         *     `line k`. Rows are written 1,000 per transaction, experiments first;
         *     rows stored before a failed transaction stay, and running the import
         *     again is safe. With `dry_run=true` nothing is written, and
         *     `unknown_experiments` names each experiment that readouts or
         *     assignments name and neither the archive nor the body holds.
         */
        post: operations["importABArchive"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/ab/archive": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List archived experiments
         * @description One page of the A/B archive, newest `origin_at` first, then by name,
         *     with each experiment's readout and assignment counts. Archived
         *     experiments are read-only history: nothing on the call path reads
         *     them. `total` counts every experiment the filters match, across pages.
         */
        get: operations["listABArchive"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/ab/archive/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Show one archived experiment
         * @description Every stored field, the oldest 5,000 readouts (`readouts_truncated`
         *     is true when more are stored) and the assignments per arm.
         */
        get: operations["getABArchive"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/mcp": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * The MCP server (Streamable HTTP transport)
         * @description Takes one JSON-RPC 2.0 message per request. The route itself needs the
         *     `call` role; each tool then needs the role of the route it maps to, so
         *     the key's role decides which tools it can call.
         *
         *     bobr speaks the MCP revision 2026-07-28 (each request carries its
         *     version in `params._meta`, and the `MCP-Protocol-Version`, `Mcp-Method`
         *     and `Mcp-Name` headers mirror the body) and, for older clients, the
         *     `initialize` handshake of 2025-11-25 and 2025-06-18. It keeps no
         *     session: it sends no `Mcp-Session-Id` and ignores one it receives.
         *     Every answer is a single JSON object, never an event stream. A request
         *     with an `Origin` header whose host is not the request's `Host` answers
         *     403, against DNS rebinding; a coding agent sends no `Origin`.
         *
         *     Every other method on `/mcp` (`GET`, `DELETE`, ...) answers 405 with
         *     `Allow: POST`, with no key check.
         */
        post: operations["mcp"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/tenants/{tenant}/keys/{vendor}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The tenant, as `X-Bobr-Tenant` names it. */
                tenant: components["parameters"]["TenantName"];
                /** @description The name of a vendor object. */
                vendor: components["parameters"]["VendorName"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Store a tenant's own key for a vendor
         * @description Seals the key and stores it as the tenant's live key for the vendor,
         *     in place of the one before, which is shredded. Needs `admin`, or a
         *     key with the `tenant_keys` grant; a key bound to a tenant acts only
         *     for that tenant. With `verify` (the default), bobr first checks the
         *     key with the vendor. The key is never shown again: `hint` holds its
         *     last 4 characters. At most 10,000 live tenant keys per project (409
         *     `conflict`). With `dry_run=true`, nothing is written.
         */
        put: operations["putTenantKey"];
        post?: never;
        /**
         * Revoke a tenant's live key
         * @description Revokes the live key and shreds its sealed value, so it can never be
         *     used again. Who may: as for the PUT. With `dry_run=true`, nothing is
         *     written.
         */
        delete: operations["deleteTenantKey"];
        options?: never;
        head?: never;
        /**
         * Change the mode of a tenant's live key
         * @description Changes the live key's `mode` in place; the key itself stays. `change`
         *     is null when the key already has that mode. Who may: as for the PUT.
         *     With `dry_run=true`, nothing is written.
         */
        patch: operations["patchTenantKey"];
        trace?: never;
    };
    "/admin/v1/tenants/{tenant}/keys": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The tenant, as `X-Bobr-Tenant` names it. */
                tenant: components["parameters"]["TenantName"];
            };
            cookie?: never;
        };
        /**
         * A tenant's live keys, with their health
         * @description Never the keys themselves. A key bound to a tenant sees only its own
         *     tenant's keys.
         */
        get: operations["listTenantKeys"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/tenant-keys": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Every live tenant key of the project
         * @description Never the keys themselves. Needs the `read` role.
         */
        get: operations["listProjectTenantKeys"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/picks": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List stored picks
         * @description A key bound to a tenant sees only its own tenant's picks.
         */
        get: operations["listPicks"];
        /**
         * Store a model pick for a tenant or an entity
         * @description Calls of the operation or group for that tenant or entity then run
         *     the picked model while it is one the operation lets them pick; a
         *     stale pick never fails a call. A key bound to a tenant acts only for
         *     that tenant. At most 10,000 stored picks per project (409
         *     `conflict`). With `dry_run=true`, nothing is written.
         */
        put: operations["putPick"];
        post?: never;
        /**
         * Remove a stored pick
         * @description The query names the pick as the PUT's body does. Who may: as for the
         *     PUT. With `dry_run=true`, nothing is written.
         */
        delete: operations["deletePick"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/privacy/check": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Which privacy requirements apply, and which vendors meet them
         * @description Lists every privacy requirement the operations and their variants
         *     set, with the vendors that meet each, and every pair no vendor of its
         *     route meets: an override and an operation it reaches, or an
         *     operation's own requirement. `operation` keeps only that operation;
         *     `tenant` keeps only the overrides of that tenant. `skipped` names
         *     the objects the server cannot read, whose requirements the check
         *     cannot see. Needs the `read` role. The CLI's `bobr privacy check`
         *     exits 7 when `unmet` or `skipped` is not empty.
         */
        get: operations["privacyCheck"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/status": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Whether the catalog is ready, its size and each source's state
         * @description Needs the `read` role.
         */
        get: operations["catalogStatus"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/models": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Search the catalog's models
         * @description Needs the `read` role. The catalog is shared by every project. `q`
         *     matches the identity and the name; the other filters match exactly.
         *     A malformed filter or cursor answers `invalid`.
         */
        get: operations["catalogModels"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/models/{lab}/{model}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A lab, the part of a catalog identity before the slash. */
                lab: components["parameters"]["CatalogLab"];
                /** @description A model inside its lab, the part of a catalog identity after the slash. */
                model: components["parameters"]["CatalogModelName"];
            };
            cookie?: never;
        };
        /**
         * One catalog model, its offers, its family and the project's models that are it
         * @description Needs the `read` role. A model the catalog does not have answers `not_found`.
         */
        get: operations["catalogModel"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/models/{lab}/{model}/import": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A lab, the part of a catalog identity before the slash. */
                lab: components["parameters"]["CatalogLab"];
                /** @description A model inside its lab, the part of a catalog identity after the slash. */
                model: components["parameters"]["CatalogModelName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Add a catalog model to the project as a model object
         * @description Needs the `change` role. Writes one model object whose `catalog` is
         *     the identity, routed to the named vendors of the project, tier by
         *     tier, with the prices of their offers. A vendor the project does not
         *     have, or one with no current listing matched to the model, answers
         *     `invalid`; a model name that is taken answers `conflict`. With
         *     `dry_run=true`, nothing is written.
         */
        post: operations["importCatalogModel"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/families/{lab}/{line}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A lab, the part of a catalog identity before the slash. */
                lab: components["parameters"]["CatalogLab"];
                /** @description The product line inside the lab, the part of `<lab>/<line>` after the slash. */
                line: string;
            };
            cookie?: never;
        };
        /**
         * One catalog family and its members, oldest release first
         * @description Needs the `read` role. A family no catalog model has answers `not_found`.
         */
        get: operations["catalogFamily"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/sources": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The catalog's sources, their settings and their fetch state
         * @description Needs the `read` role. Lists the built-in sources and every source a
         *     `catalog_source` object of the catalog admin project adds.
         */
        get: operations["catalogSources"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/sources/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Change one source's settings
         * @description Needs the `admin` role in the catalog admin project (the project
         *     `BOBR_CATALOG_ADMIN_PROJECT` names, else the oldest project): in any
         *     other project it answers 403 `forbidden`. Merges the body into the
         *     source's `catalog_source` object, creating it when it does not exist,
         *     as an audited registry write. A field that fails validation answers
         *     `invalid`. With `dry_run=true`, nothing is written.
         */
        put: operations["putCatalogSource"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/sync": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Fetch the catalog's sources now
         * @description Needs the `change` role. Runs each named source, or every source
         *     that is on, then the family moves the new data allows. A source that
         *     ran less than a minute ago answers 429 `limited` with `Retry-After`.
         *     A source another process is running is listed in `running`. Sync
         *     makes no paid call. With `dry_run=true`, each source is fetched and
         *     diffed, and nothing is written.
         */
        post: operations["catalogSync"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/runs": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the catalog's runs, newest first
         * @description Needs the `read` role. Lists the server's runs and the project's.
         */
        get: operations["catalogRuns"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/runs/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["CatalogID"];
            };
            cookie?: never;
        };
        /**
         * One run and what it changed
         * @description Needs the `read` role. A run of another project answers `not_found`.
         */
        get: operations["catalogRun"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/diff": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Every catalog change since a time or a run
         * @description Needs the `read` role. Answers the changes, newest first. A `since`
         *     that is neither an RFC 3339 time nor a run id answers `invalid`.
         */
        get: operations["catalogDiff"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/listings": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The ids the project's vendors list, and the catalog models they matched
         * @description Needs the `read` role.
         */
        get: operations["catalogListings"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/review": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * What bobr would not decide alone
         * @description Needs the `read` role. Lists the project's items and the server's.
         */
        get: operations["catalogReview"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/review/{id}/accept": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["CatalogID"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Accept a review item
         * @description Needs the `admin` role. Does what the item proposes, such as linking
         *     an unmatched id to `identity`, as an audited write. An item that is
         *     not open answers `conflict`. With `dry_run=true`, nothing is written.
         */
        post: operations["acceptReview"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/review/{id}/reject": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["CatalogID"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Reject a review item
         * @description Needs the `change` role. Closes the item and changes nothing else. An
         *     item that is not open answers `conflict`. With `dry_run=true`,
         *     nothing is written. With `undo=true`, a rejected `unmatched` item
         *     opens again and any other item answers `conflict`.
         */
        post: operations["rejectReview"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/retiring": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The project's models that retire soon, and what they cost
         * @description Needs the `read` role.
         */
        get: operations["catalogRetiring"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/estimate": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The expected monthly change of moving calls from one model to another
         * @description Needs the `read` role. Reads token sums from the ledger, never call
         *     text. A model the project does not have answers `not_found`.
         */
        get: operations["catalogEstimate"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/catalog/drift": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Vendor-reported cost against the list price, by vendor and model
         * @description Needs the `read` role.
         */
        get: operations["catalogDrift"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/families/{name}/status": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        /**
         * Where a family stands
         * @description Needs the `read` role. A family the project does not have answers `not_found`.
         */
        get: operations["familyStatus"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/families/{name}/moves": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        /**
         * A family's moves, newest first
         * @description Needs the `read` role.
         */
        get: operations["familyMoves"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/families/{name}/move": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Move a family to another model
         * @description Needs the `change` role, or `admin` on a locked family. Writes the
         *     family's `current` as an audited registry write, building the model
         *     object first when `to` is an identity the project has no model for.
         *     A target the family's catalog family does not have answers `invalid`;
         *     a family that changed meanwhile answers `conflict`. With
         *     `dry_run=true`, nothing is written.
         */
        post: operations["moveFamily"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/families/{name}/revert": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Move a family back to the model it ran before its last move
         * @description Needs the `change` role, or `admin` on a locked family. A family with
         *     no move to revert answers `conflict`. With `expected_move`, a family
         *     whose last move to revert is another one (a newer move landed, or
         *     that one is reverted already) answers `conflict` and nothing changes.
         *     With `dry_run=true`, nothing is written.
         */
        post: operations["revertFamily"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/notices": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The project's notices, newest first
         * @description Needs the `read` role. A notice never holds call text.
         */
        get: operations["listNotices"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/notices/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["CatalogID"];
            };
            cookie?: never;
        };
        /**
         * One notice and its delivery
         * @description Needs the `read` role. A notice of another project answers `not_found`.
         */
        get: operations["getNotice"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/prompts": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List prompts
         * @description One summary per live prompt: its name, type, newest version, labels,
         *     tags, when it last changed, and the operations and variants that bind
         *     it. `prefix`, `label`, `tag` and `q` filter the list; `full=true` adds
         *     the spec of the newest version, or of `label`'s version when `label`
         *     is set.
         */
        get: operations["listPrompts"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/prompts/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        /**
         * Get one prompt version
         * @description One version of a prompt, with the reason, author and labels of the
         *     change that wrote it: `version`, or `label`'s version, else the newest
         *     version. `resolve=true` adds the template with its includes expanded.
         */
        get: operations["getPrompt"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/prompts/{name}/versions": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        /**
         * List a prompt's versions, newest first
         * @description The prompt's history, newest first, with the labels each version
         *     holds. A delete is a version too, with `deleted` true.
         */
        get: operations["listPromptVersions"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/prompts/{name}/diff": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        /**
         * Diff two versions of a prompt
         * @description A unified diff of version `from` and version `to`, and the variables
         *     `to` adds and removes.
         */
        get: operations["diffPrompt"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/prompts/{name}/stats": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        /**
         * What each version's calls did
         * @description Per version, since `since`: calls, refused calls, errors, cost, p50
         *     and p95 latency, and mean input and output tokens. Newest version
         *     first.
         */
        get: operations["getPromptStats"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/prompts/{name}/labels/{label}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
                /** @description A label name, 1-64 characters of a-z, 0-9, "_" and "-", not "latest" and not "v" and digits. */
                label: components["parameters"]["PromptLabel"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Move a label to a version
         * @description Points the label at `version`, a write of the prompt's
         *     `prompt_labels` object. When the label is protected (the project
         *     settings' `prompts.protected_labels`, default `production`), the
         *     promotion checks run first, for every caller; a failed check that is
         *     not advisory answers 409 `check_failed` with every check in
         *     `error.checks`, unless `force` is set. `force` needs `admin` (403
         *     `forbidden` below it). A failed advisory check never refuses: it is
         *     answered in `warnings`. With `dry_run=true`, nothing is written. A
         *     label that already names `version` answers `no_change`.
         */
        put: operations["setPromptLabel"];
        post?: never;
        /**
         * Remove a label
         * @description Removes the label from the prompt's `prompt_labels` object. Removing
         *     the last label deletes that object. A label that a binding or an
         *     include uses answers 409 `conflict`. With `dry_run=true`, nothing is
         *     written.
         */
        delete: operations["deletePromptLabel"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/prompts/{name}/check": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Run the promotion checks of a label move
         * @description Runs the checks a move of `label` (default `production`) to `version`
         *     would run, and answers their results. Nothing is written.
         */
        post: operations["checkPrompt"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/prompts/render": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Render a prompt without calling a model
         * @description Renders a saved version (`name` with `version` or `label`) or a draft
         *     (`spec`) with `variables` and `messages`: the rendered text or
         *     messages, the variables still missing, and the length of the prefix
         *     a vendor prompt cache can keep. No model is called.
         */
        post: operations["renderPrompt"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/prompts/push": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Write many prompts and their labels in one transaction
         * @description Writes every prompt of the body and moves its labels, all or none.
         *     `base_version` is the version the pusher started from: when a prompt
         *     with new content moved past it, the push answers 409 `conflict`,
         *     naming every such prompt and both versions, and writes nothing,
         *     unless `force` is set. With `prune_prefix`, a live prompt under that
         *     prefix that the body does not hold is deleted. With `dry_run=true`,
         *     nothing is written and each result holds its diff.
         */
        post: operations["pushPrompts"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/prompts/archive/import": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Import archived prompt versions as NDJSON
         * @description The prompt archive keeps prompt versions from before bobr, or from
         *     another tool, to read. It is not the registry: no snapshot, fetch,
         *     render or call reads it, and an archived name is no prompt a caller
         *     can fetch. One JSON object per line, in valid UTF-8, LF or CRLF,
         *     blank lines skipped.
         *     Each new line becomes the next version of its `(tenant, name)`, in
         *     body order; a line whose `external_id` is stored, or earlier in the
         *     body, is skipped. A line older (`origin_at`, kept to the microsecond)
         *     than the version it follows is appended and counted in
         *     `out_of_order`, so send each prompt's versions oldest first. `spec`
         *     is `type` `text` with `text`, or `chat` with 1 to 100 `messages`
         *     (system, user or assistant), and
         *     an optional `description`; `variables`, `examples`, `tags` and
         *     `config` are refused. The template is not parsed. `meta` is an object
         *     or null; a lone surrogate in it is stored as U+FFFD, and each number
         *     in it must be a finite float64 written in at most 64 bytes, with an
         *     exponent from -9999 to 9999. At most 64 MiB and 1 MiB per line.
         *     Every line is checked before any is stored; the first problem answers
         *     `invalid` and names the line as `line k`. Lines are written 1,000 per
         *     transaction under the project's archive lock; lines stored before a
         *     failed transaction stay, and running the import again is safe. With
         *     `dry_run=true` nothing is written.
         */
        post: operations["importPromptArchive"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/operations/{name}/prompt": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Bind a prompt to an operation or a variant
         * @description Sets `settings.prompt` of the operation, or of its variant `variant`;
         *     `prompt: null` unbinds it. A write of the operation object, checked
         *     against `expected_version` when set. With `dry_run=true`, nothing is
         *     written.
         */
        put: operations["bindPrompt"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/playground/runs": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Run up to four columns side by side
         * @description Each column is one call through the gateway, in process: an
         *     operation, model or variant, with a saved prompt or a draft, and the
         *     same variables and messages. Each call leaves its ledger rows, as any
         *     call does.
         */
        post: operations["createPlaygroundRun"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/prompts/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        /**
         * Fetch one prompt for an app
         * @description The prompt with its includes expanded, at `label` (default
         *     `production`) or `version`. With `If-None-Match` equal to its `ETag`,
         *     answers 304.
         */
        get: operations["fetchPrompt"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/prompts": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Fetch every prompt at a label
         * @description Every live prompt at `label` (default `production`), with includes
         *     expanded, under one `ETag` for the whole set. With `If-None-Match`
         *     equal to it, answers 304.
         */
        get: operations["fetchPrompts"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/v2/prompts/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        /**
         * One prompt in Langfuse's shape
         * @description Langfuse's public prompt API, so a Langfuse SDK can fetch prompts
         *     from bobr: `label` (default `production`) or `version`; with
         *     `resolve=false`, includes stay as dependency tags. With
         *     `If-None-Match` equal to its `ETag`, answers 304. Errors are
         *     Langfuse's `{"message", "error"}`.
         */
        get: operations["langfuseGetPrompt"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/v2/prompts": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The prompts in Langfuse's shape
         * @description Langfuse's public prompt list, one page at a time, filtered by
         *     `name`, `label` and `tag`. Errors are Langfuse's `{"message", "error"}`.
         */
        get: operations["langfuseListPrompts"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/otlp/v1/traces": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Take in OTLP spans from an app that skips the gateway
         * @description Takes one OTLP/HTTP trace export (`ExportTraceServiceRequest`), as
         *     protobuf or as OTLP JSON, optionally gzipped. Each span that is a
         *     model call becomes a ledger row with `source` `otel`, `trusted`
         *     false and `caller` set to the key's name, priced from the price
         *     table. Spans of bobr's own gateway calls are skipped, so no call is
         *     counted twice. Ingest never writes the registry and never exports
         *     again what it took in. Spans are not a config change: this takes no
         *     `X-Bobr-Reason` and has no dry run.
         */
        post: operations["otlpTraces"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/query": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Answer one analytics query over the ledger
         * @description Sums the ledger by up to two dimensions and, with `interval`, over
         *     time, for the measures of the catalog. `where` takes the filter
         *     grammar. With `saved`, runs a saved view, with the fields sent beside
         *     it laid over the view's. Large ranges read the hourly rollups unless
         *     `raw` is set. A read: it changes nothing.
         */
        post: operations["query"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/views": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the saved views
         * @description Every preset, then the project's shared views, then the caller's own,
         *     each by name.
         */
        get: operations["listViews"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/views/{name}": {
        parameters: {
            query?: {
                /**
                 * @description `true`: the shared view of this name, or the preset. `false` or
                 *     absent: the caller's own; GET falls back to the shared view, then
                 *     the preset.
                 */
                shared?: boolean;
            };
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        /** Get one saved view */
        get: operations["getView"];
        /**
         * Create or replace a saved view
         * @description A personal view needs `read`; a shared one (`shared=true`) needs
         *     `change`. A view is not a config change: this takes no
         *     `X-Bobr-Reason` and has no dry run.
         */
        put: operations["putView"];
        post?: never;
        /**
         * Delete a saved view
         * @description A shared view (`shared=true`) needs `change`.
         */
        delete: operations["deleteView"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/alerts": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the alerts with the state of each series
         * @description Each alert object with its state per series. An alert whose `where`
         *     does not parse is skipped by the evaluator and shows the parse error
         *     in `where_error`.
         */
        get: operations["listAlerts"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/alerts/{name}/events": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        /** List an alert's state changes, newest first */
        get: operations["listAlertEvents"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/channels/{name}/test": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Send one test notification to a channel of the settings
         * @description Sends a notification of kind `test` to the channel of
         *     `observability.channels` with this name. Writes nothing.
         */
        post: operations["testChannel"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/otel/status": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Each exporter's health and today's ingest funnel */
        get: operations["otelStatus"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/otel/exporters/{name}/test": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Send one test span to an exporter of the settings
         * @description Sends one span to the exporter of `observability.exporters` with
         *     this name and answers what came back. A failed send is still 200,
         *     with `ok` false; the message never holds a URL, a header or a secret.
         */
        post: operations["testExporter"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/otel/replay": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Export a window of stored calls again to one exporter
         * @description With `dry_run`, answers how many calls and spans would be sent and
         *     sends nothing. Otherwise answers 202 and goes on sending after the
         *     answer, until the window is done or bobr stops. Each bobr process
         *     sends one replay to an exporter at a time: another to the same
         *     exporter answers 409 until the first ends.
         */
        post: operations["otelReplay"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/analytics/rebuild": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Recompute the hourly rollups of a window
         * @description Marks every hour from `since` to `until` for recomputing.
         */
        post: operations["rebuildAnalytics"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/metrics": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Prometheus metrics
         * @description The counters, gauges and histograms of every part that counts
         *     something, in the Prometheus text format, version 0.0.4. A key sees
         *     its own project's series and those of the process, such as the Go
         *     runtime's. The `bobr_ledger_*` counters of the whole instance go only
         *     to the keys of the catalog admin project; every other key gets them
         *     for its own project, with the `project` label.
         */
        get: operations["metrics"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/traces": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List traces from the trace store
         * @description One page of trace summaries, newest first unless `order` says
         *     otherwise. `q` takes the trace filter: the call list's grammar over
         *     the trace keys (`name`, `user`, `session`, `tenant`, `environment`
         *     (`env`), `release`, `tag`, `status`, `operation`, `model`, `tool`,
         *     `agent`, `step`, `failed`, `type`, `cost`, `duration`, `steps`,
         *     `calls`, `tokens`, `trace_id`, `sensitive`) and `meta.<key>`. A read:
         *     it changes nothing.
         */
        get: operations["listTraces"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/traces/{trace_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The trace id, 32 lowercase hex. */
                trace_id: string;
            };
            cookie?: never;
        };
        /**
         * One trace with its spans, calls and steps
         * @description The trace's summary, its spans with what each subtree cost, its
         *     gateway calls as nodes with their attempts, its steps summed by type
         *     and name, and the steps that failed. Cost comes from the ledger rows,
         *     never from spans. A read: it changes nothing.
         */
        get: operations["getTrace"];
        put?: never;
        post?: never;
        /**
         * Delete one trace and everything of it
         * @description Deletes the trace's spans, summary, comments, media, scores and the
         *     captures of its spans' text, and writes one change of kind
         *     `trace_deletion` with the reason, the trace and the counts. Ledger
         *     rows stay. With `dry_run=true`, nothing is deleted and the answer
         *     counts what would be.
         */
        delete: operations["deleteTrace"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/traces/{trace_id}/spans/{span_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The trace id, 32 lowercase hex. */
                trace_id: string;
                /** @description The span id, 16 lowercase hex. */
                span_id: string;
            };
            cookie?: never;
        };
        /**
         * One span with its text
         * @description The span and its text: the span's own stored text (`text_format`
         *     `span`), the capture of the call it became (`call`), or none. A
         *     sensitive span has no text. A read: it changes nothing.
         */
        get: operations["getSpan"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/traces/{trace_id}/otlp": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The trace id, 32 lowercase hex. */
                trace_id: string;
            };
            cookie?: never;
        };
        /**
         * One trace as OTLP JSON
         * @description The trace's spans as one OTLP `ExportTraceServiceRequest` in the
         *     OTLP JSON encoding. `content` says how much text the spans carry, as
         *     an exporter's `content` does; a sensitive span carries none. A read:
         *     it changes nothing.
         */
        get: operations["getTraceOTLP"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/traces/{trace_id}/scores": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The trace id, 32 lowercase hex. */
                trace_id: string;
            };
            cookie?: never;
        };
        /** The scores of a trace, or of one span of it */
        get: operations["listTraceScores"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/traces/send": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Send a window of stored traces to one exporter
         * @description Sends the stored spans of the traces that started in the window and
         *     match `where` (the trace filter) to the exporter of
         *     `observability.exporters` with that name, with its content mode.
         *     With `dry_run`, answers how many traces and spans would be sent and
         *     sends nothing. Otherwise answers 202 and goes on sending after the
         *     answer. Only `admin` sends data out.
         */
        post: operations["sendTraces"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/traces/delete": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Delete the traces a filter selects
         * @description Deletes every trace that started in the window and matches `where`
         *     (the trace filter), with everything of it, as
         *     `DELETE /admin/v1/traces/{trace_id}` does, and writes one change of
         *     kind `trace_deletion` with `reason`, the filter and the counts. With
         *     `dry_run`, nothing is deleted and the answer counts what would be.
         */
        post: operations["deleteTraces"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/sessions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List sessions, the traces and calls that share a session id
         * @description One page of sessions, the most recent first. `q` takes the session
         *     filter. A read: it changes nothing.
         */
        get: operations["listSessions"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/sessions/{session_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                session_id: string;
            };
            cookie?: never;
        };
        /** One session with its traces and the calls outside them */
        get: operations["getSession"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/sessions/{session_id}/scores": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                session_id: string;
            };
            cookie?: never;
        };
        /** The scores whose target is a session */
        get: operations["listSessionScores"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/users": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the user ids traces carry
         * @description One page of users, the most recent first. A read; it changes nothing.
         */
        get: operations["listUsers"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/users/{user_id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                user_id: string;
            };
            cookie?: never;
        };
        /** One user with their sessions */
        get: operations["getUser"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/comments": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The comments on a trace, a span of it, or a session
         * @description Set `trace` (and optionally `span`), or `session`.
         */
        get: operations["listComments"];
        put?: never;
        /**
         * Comment on a trace, a span of it, or a session
         * @description The text is sealed at rest; the author is the key's or person's
         *     name. A comment is not a config change: this takes no
         *     `X-Bobr-Reason` and has no dry run.
         */
        post: operations["postComment"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/comments/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /**
         * Delete a comment
         * @description A `change` key or person deletes their own comments; `admin` deletes
         *     any. Not a config change: this takes no `X-Bobr-Reason` and has no
         *     dry run.
         */
        delete: operations["deleteComment"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/media/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        /**
         * A media item of a span's text
         * @description The item's bytes, opened from their sealed copy, with its real type in `Content-Type`.
         */
        get: operations["getMedia"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/otel/v1/traces": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Take in OTLP spans on Langfuse's path
         * @description `POST /otlp/v1/traces` on the path a Langfuse SDK sends its OTLP
         *     spans to: the same body, the same answer. Errors are Langfuse's
         *     `{"message", "error"}`.
         */
        post: operations["langfuseOTLP"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/projects": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The key's project in Langfuse's shape
         * @description What a Langfuse SDK's auth check reads: the key's project, with an
         *     `organization`. Errors are Langfuse's `{"message", "error"}`.
         */
        get: operations["langfuseProjects"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/scores": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List scores in Langfuse's shape
         * @description Langfuse's score list (`GET /api/public/v2/scores`), on its v1 path
         *     too. Errors are Langfuse's `{"message", "error"}`. A read: it changes
         *     nothing, and answers only the key's project.
         */
        get: operations["langfuseListScores"];
        put?: never;
        /**
         * Take in Langfuse scores
         * @description One score, or a list of them, in Langfuse's shape, on a trace, an
         *     observation (span) or a session. Errors are Langfuse's
         *     `{"message", "error"}`.
         */
        post: operations["langfuseScores"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/ingestion": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Take in a Langfuse ingestion batch
         * @description The batch an older Langfuse SDK sends: traces, observations and
         *     scores as events. Each event is answered on its own. Errors are
         *     Langfuse's `{"message", "error"}`.
         */
        post: operations["langfuseIngestion"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/media": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Start a Langfuse media upload
         * @description Answers the media id of the bytes with this SHA-256 and, when the
         *     project has no copy of them yet, the URL to upload them to. Errors
         *     are Langfuse's `{"message", "error"}`.
         */
        post: operations["langfuseMediaStart"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/media/{id}/upload": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        get?: never;
        /**
         * Upload a media item's bytes
         * @description The upload URL `POST /api/public/media` answers. It takes no key:
         *     `project`, `expires` and `token` sign it. The bytes count against
         *     the budget request bodies share: 503 when it has no room. Errors are
         *     Langfuse's `{"message", "error"}`.
         */
        put: operations["langfuseMediaUpload"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/media/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        /**
         * Record how a media upload went
         * @description Errors are Langfuse's `{"message", "error"}`.
         */
        patch: operations["langfuseMediaPatch"];
        trace?: never;
    };
    "/admin/v1/cache/stats": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Response cache numbers per operation
         * @description For each operation, its calls by cache status, its hit rate, why calls
         *     bypassed the cache, what hits saved in money and time, and the entries
         *     and bytes it holds now. The calls come from the ledger.
         */
        get: operations["getCacheStats"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/cache/purge": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Delete response cache entries
         * @description Deletes the project's entries of one operation, of one tenant, or all
         *     of them. A tenant purge also deletes the entries the project's tenants
         *     share whose answer came from that tenant's call. It deletes the rows,
         *     so a tenant's text is really gone, and writes a change row of kind
         *     `cache` with the reason. With
         *     `dry_run=true`, nothing is deleted: the answer counts what would be,
         *     with `change_id` 0.
         */
        post: operations["purgeCache"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/cache/report": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Predicted, modeled and achieved prompt cache shares
         * @description For each operation, variant and vendor, the share of input tokens the
         *     vendor's prompt cache read and wrote over the window, as predicted,
         *     as modeled and as achieved, with the operation's tier and how old the
         *     numbers are.
         */
        get: operations["getCacheReport"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/cache/refresh": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Recompute the prediction report for a window
         * @description Recomputes the prediction rows of the window now, instead of at the
         *     next background run, and raises the alerts they call for. It changes derived
         *     state, not config: it takes no reason, has no dry run and writes no
         *     change row.
         */
        post: operations["refreshCache"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/cache/simulate": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Simulate prompt cache plans on recorded calls
         * @description Replays a window of an operation's recorded calls, by the shape of
         *     their prompts and never their text, against a model of each vendor's
         *     prompt cache: once as the calls were sent, then once per plan. It
         *     calls no vendor and changes nothing.
         */
        post: operations["simulateCache"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/cache/plans": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the prompt cache plans in force
         * @description The active plan of each operation variant that has one.
         */
        get: operations["listCachePlans"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/cache/plans/history": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List an operation's plans, newest first
         * @description Every plan of the operation, active and ended, with why each ended.
         */
        get: operations["listCachePlanHistory"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/cache/plans/compute": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Choose plans for an operation now
         * @description Chooses the plan of each variant of the operation now, instead of at
         *     the next background run, and puts it in force when it beats the one in force.
         *     It changes derived state, not config: it takes no reason, has no dry
         *     run and writes no change row.
         */
        post: operations["computeCachePlans"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/cache/calibrations": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List the fitted vendor caches
         * @description The newest fit of each vendor and vendor model of the project.
         */
        get: operations["listCacheCalibrations"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/cache/calibrate": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Fit each vendor's cache to recorded calls now
         * @description Fits each vendor model's replica count and affinity stickiness to a
         *     window of recorded calls, and stores the fits. The reason is required
         *     like every audited write's, but it is stored on no change row, since a
         *     fit is derived state. With `dry_run=true`, the fits are computed and
         *     answered, and nothing is stored.
         */
        post: operations["calibrateCache"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/cache/predict": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Predict a run's prompt cache share, lane by lane
         * @description Predicts the share of a run's input the vendor's prompt cache would
         *     read in each lane asked, and what the input would cost, before the
         *     run is sent. It calls no vendor and stores nothing.
         */
        post: operations["predictCache"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/calls/{id}/cache": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /**
                 * @description A call's `call_id`: the value of `X-Bobr-Call-Id` and of `call_id` in a
                 *     native response. It is also the `id` of the call's first attempt row.
                 */
                id: components["parameters"]["CallID"];
            };
            cookie?: never;
        };
        /**
         * Explain one call's cache outcome
         * @description What the response cache did for the call and, on a miss, the nearest
         *     stored entry and which parts of the request differ from it; and for a
         *     fingerprinted call, what the vendor's prompt cache read against what
         *     it could have, and why. Positions, counts and hashes only, never text.
         */
        get: operations["getCallCache"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/cache/alerts": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List cache alerts, newest first
         * @description The project's cache alert events and what each channel answered, so an
         *     alert that could not be delivered still shows here.
         */
        get: operations["listCacheAlerts"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/skills": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** The skills this server carries */
        get: operations["listSkills"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/skills/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** One skill with its files, or one file of it */
        get: operations["getSkill"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/budgets": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Every budget and where it stands
         * @description Needs the `read` role. One row per budget, by name, in its current
         *     window, without its buckets: `getBudget` pages through those.
         */
        get: operations["listBudgets"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/budgets/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        /**
         * One budget and one page of its buckets
         * @description Needs the `read` role. A budget the project does not have answers
         *     `not_found`. With `bucket`, `spent` and `buckets` hold only that
         *     bucket.
         */
        get: operations["getBudget"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/budgets/{name}/explain": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        /**
         * How a budget counts, and its counter against the ledger
         * @description Needs the `read` role. Says in a sentence and in SQL which ledger
         *     rows the budget counts, and compares its counter in the current
         *     window with a fresh sum over the ledger. It shows ids and numbers,
         *     never request text.
         */
        get: operations["explainBudget"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/budgets/{name}/recount": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Count a budget's current window again from the ledger
         * @description Needs the `admin` role. Counts the budget's current window again
         *     from the ledger under its current definition, and answers when the
         *     recount has committed; until then the budget's state reads
         *     `counting`. A recount changes no config, so it has no dry run.
         */
        post: operations["recountBudget"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/budget-preview": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * What a budget would have done over the recent ledger
         * @description Needs the `read` role. Replays the budget spec in the body over the
         *     ledger's current and previous windows, and writes nothing. A spec
         *     that fails validation answers `invalid`.
         */
        post: operations["previewBudget"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/budget-check": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * How the budgets would treat one call now
         * @description Needs the `call` role. Says, for one call of the operation, which
         *     budgets it would add to, what each has left, and whether a hard
         *     budget would refuse it or a switch would move it to a cheaper model.
         *     It holds no money and writes nothing.
         */
        get: operations["checkBudgets"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/budget-alerts": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The project's budget alerts, newest first
         * @description Needs the `read` role. An alert holds ids and numbers, never request text.
         */
        get: operations["listBudgetAlerts"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/capacity": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The pools' members and what bobr learned of their limits
         * @description Needs the `read` role. Also lists the billing holds in force.
         */
        get: operations["listCapacity"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/capacity/reset": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Forget the limits learned for a vendor
         * @description Needs the `admin` role. Forgets what bobr learned of the vendor's
         *     limits, or of one vendor model's, so they are learned again from
         *     the pool's starting values. Writes a change of kind `capacity`.
         *     With `dry_run=true`, nothing is written.
         */
        post: operations["resetCapacity"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/capacity/release": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Release a billing hold
         * @description Needs the `admin` role. Ends the billing hold on the vendor's
         *     operator key, or on one tenant key with `key_id`, so calls go to it
         *     again. Writes a change of kind `hold`. With `dry_run=true`, nothing
         *     is written.
         */
        post: operations["releaseHold"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/bills": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        /**
         * Import what vendors billed per day
         * @description Needs the `admin` role. Stores each row of the CSV, replacing the
         *     bill of the same vendor and day. Writes a change of kind `bills`.
         *     A row that does not parse answers `invalid` and stores nothing.
         *     With `dry_run=true`, nothing is written.
         */
        put: operations["putBills"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/bills/reconcile": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Vendor bills against the ledger, per vendor and day
         * @description Needs the `read` role. Compares each day a vendor billed with the
         *     ledger's rows for that vendor and UTC day, and flags the days whose
         *     difference is above the tolerance. Only the rows the operator paid
         *     count: a call made with a tenant's own vendor key (payer `tenant`) is
         *     on the tenant's bill, not the operator's. The difference is taken
         *     against every such ledger row, trusted or not: the vendor bills every
         *     call made with its key, including an SDK's direct calls while the
         *     gateway was down, whose rows arrive untrusted. The trusted cost is
         *     shown next to it. A day with ledger rows and no bill has no
         *     `billed_usd` and is not flagged.
         */
        get: operations["reconcileBills"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/batch/jobs": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List batch jobs, newest first
         * @description A `call` key lists only the jobs it created; a key or user of role
         *     `read` or above lists every job of the project.
         */
        get: operations["listBatchJobs"];
        put?: never;
        /**
         * Create a draft batch job
         * @description Creates a draft job from a spec and up to 1,000 inline rows; more
         *     rows go in with `POST /v1/batch/jobs/{id}/rows`. All rows are checked
         *     before any is stored. A repeat with the same `Idempotency-Key` by the
         *     same creator answers 200 with the job the first create made. An
         *     operation that says `no_batch` answers 400 `batch_refused` and
         *     nothing is stored; an operation that is not registered answers 404.
         *     `max_running_jobs` reached or `max_stored_bytes` full answers 409
         *     `conflict`. A job holds at most 1,000,000 rows and 2 GiB of request
         *     text. A `call` key sees and acts on only the jobs it created.
         */
        post: operations["createBatchJob"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/batch/jobs/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        /**
         * One batch job, with its counts and cost
         * @description Another key's job answers 404 to a `call` key, never 403. `read`
         *     and above see every job of the project.
         */
        get: operations["getBatchJob"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/batch/jobs/{id}/rows": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Add rows to an open job
         * @description At most 10,000 rows and 32 MiB per request, all checked before any
         *     is stored. A row whose `custom_id` is already in the job, or repeated
         *     in the request, is skipped and counted in `skipped`. A job that is
         *     not open answers 409 `conflict`, and so does a full
         *     `max_stored_bytes`. Too many rows answers 400 `invalid`, a body over
         *     32 MiB 413 `invalid`.
         */
        post: operations["addBatchRows"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/batch/jobs/{id}/start": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Start a draft job
         * @description Starts the job's clock and its rows. A job that is not a draft
         *     answers 409 `conflict`; a job whose `max_cost_usd` cannot cover its
         *     rows answers 409 `budget_exceeded`. When the job's operation says
         *     `no_batch` since the create, the start answers 400 `batch_refused`
         *     and the draft ends `canceled`; when the operation is no longer
         *     registered, 404 and the job stays a draft.
         */
        post: operations["startBatchJob"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/batch/jobs/{id}/close": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Stop an open job from taking rows
         * @description The job keeps running the rows it has. A running job that is
         *     already closed, or a canceling job, answers 200 with the job as it
         *     is; a draft, or a job that ended, answers 409 `conflict`.
         */
        post: operations["closeBatchJob"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/batch/jobs/{id}/cancel": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Cancel a job
         * @description Its vendor batches are cancelled and its rows that had not finished
         *     end `canceled`; rows already answered keep their answers. Cancelling
         *     a job another key created needs the `change` role (403 `forbidden`
         *     below it). A job that already ended answers 409 `conflict`. The body
         *     is optional; one over 4 KiB answers 413.
         */
        post: operations["cancelBatchJob"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/batch/jobs/{id}/results": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        /**
         * A job's row results, in row order
         * @description Without `state`, only rows in a terminal state (succeeded, failed,
         *     canceled). A sensitive job's row text is deleted by the first read
         *     of its result: a later read answers `text_deleted: true` and no
         *     response. `read` and above see every job's results, except a
         *     sensitive job's: those go only to the key or user that created the
         *     job, and anyone else gets 403 `forbidden` with nothing deleted.
         */
        get: operations["batchJobResults"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/batch/plan": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * The plan for rows, without storing them
         * @description Takes a job create with up to 10,000 rows and answers which lane
         *     and vendor would run each row, at what estimated cost and finish.
         *     Stores nothing. An operation that says `no_batch` answers 400
         *     `batch_refused`.
         */
        post: operations["planBatch"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/batch/jobs": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List every batch job of the project, newest first
         * @description The same list as `GET /v1/batch/jobs` for a `read` principal: every
         *     job of the project. The web app reads it with its session, which
         *     only admin routes take.
         */
        get: operations["listBatchJobsAdmin"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/batch/jobs/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        /**
         * One batch job of the project, with its counts and cost
         * @description The same job as `GET /v1/batch/jobs/{id}` answers a `read`
         *     principal: any job of the project. The web app reads it with its
         *     session, which only admin routes take.
         */
        get: operations["getBatchJobAdmin"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/batch/jobs/{id}/explain": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        /**
         * Why a job ran as it did
         * @description The job, its chunks and its events (oldest first, at most 5,000 of
         *     each), the plan decisions with their cost and feasibility table and
         *     the escalations among them, and with `custom_id` that row's state and
         *     its ledger rows (at most 500). Never row text.
         *     A row whose job's results expired answers 404; the job and its events
         *     stay 90 days after it ended.
         */
        get: operations["explainBatchJob"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/batch/targets": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * Every target with its measured numbers or priors
         * @description One entry per route entry (vendor and lane) of every model, with its
         *     turnaround, failure and latency numbers, and the vendor batches it
         *     has in flight. A `model` that is not registered answers 404; a
         *     `vendor` with no target answers an empty list.
         */
        get: operations["batchTargets"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/batch/chunks/{id}/repoll": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch chunk's `id`. */
                id: components["parameters"]["BatchChunkID"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Poll an abandoned or cancelled vendor batch again
         * @description Moves an abandoned or canceling chunk of the project that has a vendor
         *     batch to `canceling`, due for a poll now (its poll lease and its end
         *     cleared), so bobr reads the vendor batch again and takes the answers
         *     the vendor billed: no billed answer is lost. When its job is running
         *     or canceling, the job is due now too. The job gets the event `repoll`
         *     with the actor, the reason and on whose behalf. Another state, or a
         *     chunk with no vendor batch, answers 409 `conflict`. With
         *     `dry_run=true`, it makes the same checks, changes nothing and answers
         *     the chunk as it is, with `dry_run` true.
         */
        post: operations["repollBatchChunk"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/files": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * OpenAI-compatible file upload for a batch
         * @description A `multipart/form-data` upload with `purpose` = `batch` and `file`, up
         *     to 200 MiB, streamed and checked line by line into a draft job. Each
         *     line is `{"custom_id", "method": "POST", "url", "body"}`, at most 1
         *     MiB, with `url` `/v1/chat/completions` or `/v1/embeddings`. A line
         *     may also hold `privacy`, the row's own requirement as a `PrivacyNeed`
         *     object such as `{"zdr": true}`: that row runs on sync only. The job's
         *     operation is `X-Bobr-Operation`, required here: a job runs one
         *     registered operation. An operation that says `no_batch` answers 400
         *     `batch_refused`. A refused line answers 400 naming its line, and
         *     nothing is kept. A file over 200 MiB answers 413.
         */
        post: operations["uploadFile"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/files/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A file's `id`. */
                id: components["parameters"]["BatchFileID"];
            };
            cookie?: never;
        };
        /**
         * OpenAI-compatible file object
         * @description Another key's file answers 404 to a `call` key.
         */
        get: operations["getFile"];
        put?: never;
        post?: never;
        /**
         * Delete a file
         * @description Deletes an input file, and its job while that job is still a draft; a
         *     started job runs on. An output or error file answers 400: it goes
         *     with the job's results. Another key's file answers 404 to a `call`
         *     key; deleting another key's file needs `change`.
         */
        delete: operations["deleteFile"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/files/{id}/content": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A file's `id`. */
                id: components["parameters"]["BatchFileID"];
            };
            cookie?: never;
        };
        /**
         * A file's lines
         * @description An output or error file's lines, built from the job's rows in
         *     OpenAI's batch output shape, one JSON object per line. An input file
         *     answers 400, as at OpenAI. Reading a sensitive job's output or error
         *     file is a read of its results, so it goes only to the key or user
         *     that created the job: anyone else gets 403 `forbidden` with nothing
         *     deleted.
         */
        get: operations["getFileContent"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/batches": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * OpenAI-compatible batch list, newest first
         * @description A `call` key lists only the batches it created.
         */
        get: operations["listBatches"];
        put?: never;
        /**
         * OpenAI-compatible batch create
         * @description Starts the input file's draft job. The operation is
         *     `X-Bobr-Operation`, else `metadata.bobr_operation`, else the input
         *     file's draft job's. `completion_window` is `24h`, or any `<n>m` or
         *     `<n>h` from 5 minutes to 168 hours. An operation that says
         *     `no_batch` answers 400 `batch_refused`.
         */
        post: operations["createBatch"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/batches/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch's `id`, its job's id. */
                id: components["parameters"]["OpenAIBatchID"];
            };
            cookie?: never;
        };
        /**
         * OpenAI-compatible batch object
         * @description The job as an OpenAI batch: draft is `validating`, running is
         *     `in_progress` (`finalizing` once every row is terminal), completed is
         *     `completed` (`expired` when any row failed with kind `expired`),
         *     canceling is `cancelling` and canceled is `cancelled`.
         */
        get: operations["getBatch"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/v1/batches/{id}/cancel": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch's `id`, its job's id. */
                id: components["parameters"]["OpenAIBatchID"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Cancel an OpenAI-compatible batch
         * @description Cancels the batch's job, as `POST /v1/batch/jobs/{id}/cancel` does.
         */
        post: operations["cancelBatch"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/traces/{trace_id}/graph": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The trace id, 32 lowercase hex. */
                trace_id: string;
            };
            cookie?: never;
        };
        /**
         * A trace drawn as steps and edges
         * @description The trace as an agent graph: one node per step (`aggregated`) or
         *     per run of a step (`expanded`), with `calls` edges from a step to the
         *     steps its runs started and `next` edges between siblings, and the
         *     loops it found. Cost comes from the ledger rows. It holds no text. A
         *     read: it changes nothing.
         */
        get: operations["getTraceGraph"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/admin/v1/eval/datasets/{name}/from-traces": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The dataset's name. */
                name: string;
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Add cases from traces or sessions
         * @description Makes a case of each trace (or session, for a session dataset) the
         *     body picks: by `trace_ids`, or by `where` over a time range, with
         *     `sample` taking a stable sample. A case's input and output are the
         *     trace's, and its transcript is sealed beside them. A sensitive trace,
         *     one with no text kept, or one that is not found is skipped and
         *     counted by reason. Writes a change of kind `dataset` unless nothing
         *     changed. With `dry_run=true`, nothing is written and the answer
         *     holds the counts the write would make.
         */
        post: operations["addCasesFromTraces"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/traces": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List traces in Langfuse's shape
         * @description Langfuse's `GET /api/public/traces` over the trace store, newest
         *     first. Errors are Langfuse's `{"message", "error"}`. A read: it changes
         *     nothing, and answers only the key's project.
         */
        get: operations["langfuseListTraces"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/traces/{traceId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                traceId: string;
            };
            cookie?: never;
        };
        /**
         * One trace in Langfuse's shape
         * @description Langfuse's `GET /api/public/traces/{traceId}`: the trace with its
         *     observations and scores. Errors are Langfuse's `{"message", "error"}`. A read: it changes
         *     nothing, and answers only the key's project.
         */
        get: operations["langfuseGetTrace"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/observations": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List observations in Langfuse's shape
         * @description Langfuse's `GET /api/public/observations`: spans and gateway calls
         *     as observations. Errors are Langfuse's `{"message", "error"}`. A read: it changes
         *     nothing, and answers only the key's project.
         */
        get: operations["langfuseListObservations"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/observations/{observationId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                observationId: string;
            };
            cookie?: never;
        };
        /**
         * One observation in Langfuse's shape
         * @description Langfuse's `GET /api/public/observations/{observationId}`: a span,
         *     or a gateway call node. Errors are Langfuse's `{"message", "error"}`. A read: it changes
         *     nothing, and answers only the key's project.
         */
        get: operations["langfuseGetObservation"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/sessions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List sessions in Langfuse's shape
         * @description Langfuse's `GET /api/public/sessions`. Errors are Langfuse's `{"message", "error"}`. A read: it changes
         *     nothing, and answers only the key's project.
         */
        get: operations["langfuseListSessions"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/sessions/{sessionId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: string;
            };
            cookie?: never;
        };
        /**
         * One session in Langfuse's shape
         * @description Langfuse's `GET /api/public/sessions/{sessionId}`: the session with
         *     its traces. Errors are Langfuse's `{"message", "error"}`. A read: it changes
         *     nothing, and answers only the key's project.
         */
        get: operations["langfuseGetSession"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/v2/scores": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List scores in Langfuse's shape
         * @description Langfuse's `GET /api/public/v2/scores`, the same answer as
         *     `GET /api/public/scores`. Errors are Langfuse's `{"message", "error"}`. A read: it changes
         *     nothing, and answers only the key's project.
         */
        get: operations["langfuseListScoresV2Path"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/v2/observations": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List observations in Langfuse's v2 shape
         * @description Langfuse's `GET /api/public/v2/observations`, paged by cursor. Errors are Langfuse's `{"message", "error"}`. A read: it changes
         *     nothing, and answers only the key's project.
         */
        get: operations["langfuseListObservationsV2"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/public/v3/scores": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * List scores in Langfuse's v3 shape
         * @description Langfuse's `GET /api/public/v3/scores`, paged by cursor. Errors are Langfuse's `{"message", "error"}`. A read: it changes
         *     nothing, and answers only the key's project.
         */
        get: operations["langfuseListScoresV3"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
}
export interface webhooks {
    change: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * One change, sent to the project settings' change_webhook_url
         * @description bobr POSTs each change it writes, of every kind, to the project
         *     settings' `change_webhook_url`, with the change as the JSON body. A dry
         *     run sends nothing. When the settings name a `webhook_secret_ref`, the
         *     request carries `X-Bobr-Signature: sha256=<hex>`, the lowercase hex
         *     HMAC-SHA256 of the raw body keyed with that secret's value, so the
         *     receiver can check that bobr sent it. Each request carries
         *     `X-Bobr-Delivery`, the change id, the same on every try, so a receiver
         *     can drop a repeat. Every change is delivered at least once, in change
         *     order per project, by whichever bobr process gets to it first. A
         *     failed delivery (a network error or any answer but 2xx) is retried
         *     with a backoff from 1 second up to 5 minutes until it succeeds, and a
         *     restart resumes where delivery stopped. Dedupe by `X-Bobr-Delivery`.
         *     Changes made while no `change_webhook_url` is set are not sent later.
         *     bobr never follows a redirect.
         */
        post: operations["changeWebhook"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
}
export interface components {
    schemas: {
        /**
         * @description The kind of a change: a registry object kind (ObjectKind); `key`,
         *     `secret`, `pick` or `tenant_key` for the audited writes of API keys,
         *     secrets, stored picks and tenant keys; `dataset` or `judge_status`
         *     for the writes of eval datasets and judge statuses; or
         *     `trace_deletion` for trace deletions. `cache` is a response cache
         *     purge, which only writes a change row and cannot be reverted.
         *     `origin` is an origin set on an earlier change, named by that
         *     change's id; it cannot be reverted either.
         * @enum {string}
         */
        Kind: "vendor" | "model" | "prompt" | "prompt_labels" | "group" | "operation" | "override" | "experiment" | "settings" | "key" | "secret" | "family" | "catalog_source" | "cache" | "origin" | "budget" | "capacity" | "hold" | "bills" | "rubric" | "judge" | "suite" | "dataset" | "judge_status" | "pick" | "tenant_key" | "alert" | "rate_limit" | "trace_deletion";
        /**
         * @description The kind of a registry object. Keys and secrets are not objects.
         * @enum {string}
         */
        ObjectKind: "vendor" | "model" | "prompt" | "prompt_labels" | "group" | "operation" | "override" | "experiment" | "settings" | "family" | "budget" | "catalog_source" | "rubric" | "judge" | "suite" | "alert" | "rate_limit";
        /** @enum {string} */
        OperationType: "chat" | "embedding" | "rerank" | "transcription" | "speech" | "image" | "video" | "ocr" | "evaluation" | "external" | "realtime";
        /**
         * @description From lowest to highest. Not set means the field is left out.
         * @enum {string}
         */
        ThinkingLevel: "none" | "minimal" | "low" | "medium" | "high" | "max";
        /**
         * @description The class of a failed attempt. `limited` is bobr's own concurrency or
         *     rate limit. `context_length` is a prompt too long for this vendor's
         *     model, and `unavailable` a model this vendor does not serve (any
         *     more): both move on to the next vendor of the route. `budget` is a
         *     budget or spend cap that refused the attempt before it was sent,
         *     `expired` a vendor batch that ended without answering the row, and
         *     `privacy` a target that does not meet the call's privacy requirement:
         *     all three move on to the next vendor too.
         * @enum {string}
         */
        ErrorKind: "rate_limit" | "server_error" | "timeout" | "empty_output" | "bad_output" | "billing" | "refused" | "auth" | "bad_request" | "canceled" | "circuit_open" | "limited" | "context_length" | "unavailable" | "budget" | "expired" | "privacy";
        /**
         * @description What the route engine does after a failed attempt: `retry` the same vendor
         *     (honoring Retry-After), try the `next_vendor` in the tier, the `next_tier`,
         *     or `stop`.
         * @enum {string}
         */
        Action: "retry" | "next_vendor" | "next_tier" | "stop";
        /**
         * @description The author of a message.
         * @enum {string}
         */
        Role: "system" | "user" | "assistant" | "tool";
        /** @enum {string} */
        PartType: "text" | "image" | "tool_result" | "thinking" | "document";
        /**
         * @description Where a row's cost came from. `subscription` is a call billed to a flat subscription, recorded at cost 0.
         * @enum {string}
         */
        CostSource: "vendor_reported" | "price_table" | "estimate" | "none" | "subscription";
        /**
         * @description The role of an API key or a signed-in user, from lowest to highest.
         * @enum {string}
         */
        Role4Key: "call" | "read" | "change" | "admin";
        /** @description One versioned registry object. */
        Object: {
            project: string;
            kind: components["schemas"]["ObjectKind"];
            name: string;
            /** Format: int64 */
            version: number;
            /** @description The spec for the kind - VendorSpec, ModelSpec, GroupSpec, OperationSpec, OverrideSpec, SettingsSpec, FamilySpec, CatalogSourceSpec or AlertSpec; BudgetSpec for kind budget; RateLimitSpec for kind rate_limit. */
            spec: Record<string, never>;
            deleted?: boolean;
            /** Format: date-time */
            updated_at: string;
            updated_by: string;
        };
        /** @description An object that is already deleted, as a revert that has nothing to delete answers it. */
        DeletedObject: {
            project: string;
            kind: components["schemas"]["ObjectKind"];
            name: string;
            /**
             * Format: int64
             * @description The version the object was deleted at.
             */
            version: number;
            /** @constant */
            deleted: true;
        };
        /**
         * @description One audited write to a registry object, an API key or a secret. For
         *     kinds `key` and `secret`, `name` is the key's or the secret's name (key
         *     names are never reused within a project), `before` and `after` hold
         *     only `{"name", "role"}` for a key and `{"name"}` for a secret, never the
         *     key or the secret value, and `version` counts the changes of that kind
         *     and name, this one included. The store computes that `version` after
         *     writing the key or secret row, so the row's lock orders two concurrent
         *     writes.
         */
        Change: {
            /** Format: int64 */
            id: number;
            project: string;
            kind: components["schemas"]["Kind"];
            name: string;
            /** Format: int64 */
            version: number;
            /** @description The spec before the change; null on create. */
            before?: Record<string, never> | null;
            /** @description The spec after the change; null on delete. */
            after?: Record<string, never> | null;
            reason: string;
            /** @description Key name, user email, or "bootstrap". */
            actor: string;
            /**
             * @description "bootstrap" only on the change that creates a project's first admin
             *     key. "system" is bobr itself, such as a scheduled price update.
             * @enum {string}
             */
            actor_kind: "key" | "user" | "system" | "bootstrap";
            on_behalf_of?: string;
            /**
             * Format: int64
             * @description The change this one reverts.
             */
            revert_of?: number;
            /**
             * Format: date-time
             * @description When the version was first made, elsewhere. Absent when bobr made it.
             */
            origin_at?: string;
            /** @description Who first made the version. Absent when unknown. */
            origin_by?: string;
            /**
             * Format: date-time
             * @description When bobr wrote the change, also when it has an `origin_at`.
             */
            created_at: string;
        };
        /** @description Where and how to reach a vendor's API. */
        VendorSpec: {
            /**
             * @description The API format the vendor speaks: a registered adapter, listed by
             *     `GET /admin/v1/adapters`. A client must accept a value it does not
             *     know.
             */
            adapter: string;
            /**
             * Format: uri
             * @description An http or https URL with no user info, query or fragment. A
             *     literal link-local, unspecified or cloud metadata address is
             *     refused when it is saved; every address is checked again when bobr
             *     connects.
             */
            base_url: string;
            /** @description The name of the secret that holds the vendor key. */
            key_ref?: string;
            /**
             * @description The header that carries the vendor key. Absent means the adapter's
             *     default: `Authorization: Bearer <key>` for openai,
             *     `x-api-key: <key>` for anthropic. Set sends `<key_header>: <key>`.
             */
            key_header?: string;
            /**
             * @description Sent on every request. Not secret: any read key can read them and
             *     export writes them. They may not set the header that carries the
             *     vendor key (`key_header`, or the adapter's default when it is
             *     absent), nor `Authorization` when `auth` is a mode other than
             *     `header` (the mode signs the request with it), nor a header whose
             *     name starts with `X-Bobr-` in any case: bobr sets those itself.
             */
            headers?: {
                [key: string]: string;
            };
            /**
             * @description The request field for the output token limit. Absent means
             *     `max_tokens`; the only other value is `max_completion_tokens`, for
             *     the openai adapter only.
             * @enum {string}
             */
            max_tokens_field?: "max_completion_tokens";
            catalog?: components["schemas"]["VendorCatalog"];
            /**
             * @description How a request is signed: absent or `header` (the key in a header,
             *     `key_header` or the adapter's default), `aws_sigv4` or
             *     `google_service_account`. The material is always the vendor's
             *     secret, never a field here. Only the header mode takes a
             *     `key_header`. A client must accept a value it does not know.
             */
            auth?: string;
            /** @description The AWS or Google region. Required with auth `aws_sigv4` and with platform `vertex`. */
            region?: string;
            /** @description The AWS service a request is signed for, with auth `aws_sigv4` only. Absent means `bedrock`. */
            service?: string;
            /**
             * @description Where a Google-hosted model runs: absent, `ai_studio` or `vertex`
             *     (Gemini and Claude on Vertex). A client must accept a value it
             *     does not know.
             */
            platform?: string;
            /**
             * @description The Google project, with platform `vertex` or auth
             *     `google_service_account` only. Absent means the service account's
             *     `project_id`.
             */
            project?: string;
            /**
             * @description Static query parameters sent on every request. At most 16; a name
             *     is 1 to 64 characters of A-Z, a-z, 0-9, ".", "_" and "-", and a
             *     value at most 256 bytes with no control characters.
             */
            query?: {
                [key: string]: string;
            };
            dialect?: components["schemas"]["Dialect"];
            /**
             * @description The `mapped` adapter's CEL mappings, one per operation type; keys
             *     are OperationType values. Only the mapped adapter takes a mapping.
             */
            mapping?: {
                [key: string]: components["schemas"]["Mapping"];
            };
            /**
             * @description Recorded vendor answers the mappings are checked on when the
             *     vendor is written. Each mapped type needs at least one. Only the
             *     mapped adapter takes samples.
             */
            samples?: components["schemas"]["Sample"][];
            /** @description What the vendor offers about where data goes, with evidence. Absent claims nothing. */
            privacy?: components["schemas"]["VendorPrivacy"];
            /** @description The vendor's batch API. Absent, the vendor takes no route entries of lane `batch`. */
            batch?: components["schemas"]["VendorBatch"];
            /**
             * @description The `gen_ai.provider.name` of this vendor's spans, such as
             *     `openai` or `aws.bedrock`. Absent means the adapter's name.
             */
            otel_provider?: string;
        };
        /**
         * @description USD per million tokens. `reasoning` 0 means reasoning tokens bill as output.
         *     A cache price of 0 is not free: `cache_read` and `cache_write` at 0
         *     bill at `input`, `cache_write_long` at 0 bills at `cache_write`, and
         *     the row's cost source is then `estimate`.
         *     For work not billed by token, `per_unit` is USD per unit of `unit_kind`.
         */
        Price: {
            input?: number;
            cache_read?: number;
            /** @description Cache writes with the short or default lifetime. */
            cache_write?: number;
            /** @description Cache writes with the long lifetime (Anthropic 1h, OpenAI 12h). */
            cache_write_long?: number;
            reasoning?: number;
            output?: number;
            /** @description USD per million audio input tokens. 0 bills them at `input`, and the cost's source is then `estimate`. */
            audio_input?: number;
            /** @description USD per million image input tokens. 0 bills them at `input`, and the cost's source is then `estimate`. */
            image_input?: number;
            /** @description USD per million audio output tokens. 0 bills them at `output`, and the cost's source is then `estimate`. */
            audio_output?: number;
            /** @description USD per million image output tokens. 0 bills them at `output`, and the cost's source is then `estimate`. */
            image_output?: number;
            per_unit?: number;
            /**
             * @description What one unit is: `second`, `character`, `image`, `page`,
             *     `request`, `item` or `vendor_unit` in this release. A client must
             *     accept a value it does not know.
             */
            unit_kind?: string;
            /**
             * @description Labels `vendor_unit`, such as `billable_tokens` or `credits`; needs
             *     unit_kind `vendor_unit`. Shown, never priced.
             */
            unit_name?: string;
            /**
             * @description The first rule whose `when` all equal the call's facts sets the
             *     unit price in place of `per_unit`.
             */
            unit_rules?: components["schemas"]["UnitRule"][];
            /**
             * Format: uri
             * @description Where the price was read, for people; bobr never fetches it.
             */
            source_url?: string;
            /**
             * Format: date
             * @description The day the price was read, YYYY-MM-DD.
             */
            as_of?: string;
            /**
             * @description Who set the price: absent or `manual` a person, `catalog` the
             *     model catalog, `listing` a vendor's own list, `carried` copied
             *     from the model a family moved from. The catalog never writes over
             *     a price a person set.
             * @enum {string}
             */
            source?: "" | "manual" | "catalog" | "listing" | "carried";
            /**
             * @description The operator's plan or allowance pays for these calls: each costs
             *     0, with cost source `subscription`, unless the vendor reported a
             *     cost. Takes no rate and no unit rule; `unit_kind` and `unit_name`
             *     may still label the units.
             */
            included?: boolean;
        };
        Capabilities: {
            /** @description The levels the model accepts; empty means no thinking control. */
            thinking_levels?: components["schemas"]["ThinkingLevel"][];
            tools?: boolean;
            json_schema?: boolean;
            streaming?: boolean;
            prompt_cache?: boolean;
            max_output_tokens?: number;
            /** @description Input plus output tokens the model takes. 0 or absent means unknown. */
            context_window?: number;
            /**
             * @description The model takes no temperature (models.dev `temperature: false`,
             *     as most reasoning models). The evaluation and OCR bridges then
             *     leave the field out instead of sending temperature 0.
             */
            no_temperature?: boolean;
            /**
             * @description A Gemini-style token budget per thinking level. Keys are
             *     ThinkingLevel values in `thinking_levels`; values are 0 to
             *     1,000,000.
             */
            thinking_budgets?: {
                [key: string]: number;
            };
        };
        /** @description Caps on traffic to one route vendor. 0 or absent means no limit. */
        Limits: {
            concurrency?: number;
            rpm?: number;
            tpm?: number;
        };
        /**
         * @description One vendor of a tier. `capabilities` is what this vendor's copy of the
         *     model accepts, when it differs from the model's own: set, it replaces
         *     the model's capabilities whole for calls to this vendor, and the
         *     thinking level is mapped once per vendor.
         */
        RouteVendor: {
            /** @description The name of a vendor object. */
            vendor: string;
            /** @description The vendor's own id for this model. */
            vendor_model: string;
            /** @description Share of traffic within the tier. 0 means 1. */
            weight?: number;
            limits?: components["schemas"]["Limits"];
            /** @description Overrides the default action per ErrorKind; keys are ErrorKind values. */
            on?: {
                [key: string]: components["schemas"]["Action"];
            };
            service_tier?: string;
            /**
             * @description Empty means sync; the entry's price is this lane's; a live call
             *     runs on sync entries only. `flex` is a live call at the vendor's
             *     slower, cheaper tier, and `batch` a row of a vendor batch job. A
             *     vendor is in each lane of a model's route at most once.
             * @enum {string}
             */
            lane?: "sync" | "flex" | "batch";
            price?: components["schemas"]["Price"];
            capabilities?: components["schemas"]["Capabilities"];
            /**
             * @description true: a call at this entry sends no temperature. false: it sends
             *     its temperature even when the capabilities say no_temperature.
             *     Unset: the entry's capabilities when set, else the model's.
             */
            no_temperature?: boolean;
            /**
             * @description The most one attempt at this vendor may take, up to the first chunk
             *     of a stream. 0 or absent means only the call's own deadline.
             */
            timeout_ms?: number;
            prompt_cache_rules?: components["schemas"]["PromptCacheRules"];
            dialect?: components["schemas"]["Dialect"];
            /**
             * @description `chat`: this chat model serves the model's evaluation or OCR type
             *     through bobr's bridge. Absent means the vendor serves the type
             *     itself.
             */
            via?: string;
            /** @description What this entry offers about where data goes, over its vendor's `privacy`. */
            privacy?: components["schemas"]["VendorPrivacy"];
            /**
             * @description Set by bobr in a resolved route, never written (400 `invalid`):
             *     the tenant key the entry runs on. Absent for the operator's key.
             */
            credential?: string;
            /**
             * @description Set by bobr in a resolved route, never written (400 `invalid`):
             *     what the call adds to its request to meet a `request` claim.
             */
            send?: components["schemas"]["SendExtra"];
        };
        Tier: {
            vendors: components["schemas"]["RouteVendor"][];
            pool?: components["schemas"]["PoolSpec"];
        };
        /** @description One model identity across vendors, with its route. */
        ModelSpec: {
            family?: string;
            /** @description The catalog identity this model is, such as `acme/swift-3`. */
            catalog?: string;
            /**
             * @description Other names a caller may use for this model in a request's
             *     `model`, `X-Bobr-Pick` or a stored pick, matched in any case. Each
             *     is no other object's name or alias. A caller may add `@<level>`
             *     (none, minimal, low, medium, high, max) to set the thinking level.
             *     At most 248 bytes, so the alias with any `@<level>` fits a
             *     request's 256-byte `model` or `X-Bobr-Pick`.
             */
            aliases?: string[];
            types: components["schemas"]["OperationType"][];
            capabilities?: components["schemas"]["Capabilities"];
            price?: components["schemas"]["Price"];
            /**
             * @description Tiers in the order the route engine tries them. A live call runs on
             *     the sync entries only, with tiers left empty dropped; a model with
             *     no sync entry answers a live call 400 `invalid` when it resolves.
             */
            route: components["schemas"]["Tier"][];
            /**
             * @description The part of a call's deadline, in milliseconds, the route keeps
             *     for its last tier. An attempt on an earlier tier ends that long
             *     before the deadline, or at its own `timeout_ms` when sooner, as a
             *     `timeout` that moves the call on and never counts toward the
             *     circuit; a stream is cut only before its first content. An earlier
             *     entry that would start later is skipped. 0 or absent keeps none,
             *     and so does a call with no deadline. `X-Bobr-Reserve-Ms`
             *     overrides it for one call. Set only on a route of at least two
             *     tiers with live entries (a tier of batch entries only does not
             *     count).
             */
            reserve_ms?: number;
        };
        /**
         * @description bobr's own response cache, and how bobr plans each vendor's prompt
         *     cache for the operation. A level that sets `cache` sets the whole
         *     block when settings merge.
         */
        CachePolicy: {
            /** @description Use bobr's own response cache. */
            response?: boolean;
            /** @description How long an entry lives. 0 means 7 days. */
            ttl_seconds?: number;
            /**
             * @description Who shares entries: `tenant` (the default) keeps each tenant's
             *     apart; `project` shares them across every tenant of the project.
             * @enum {string}
             */
            scope?: "tenant" | "project";
            /** @description Identical sampled calls (temperature above 0) may share one answer. */
            sampling?: boolean;
            /** @description 0, or 2 to 20 answers kept per key. */
            buckets?: number;
            /** @description Top-level request `extra` fields left out of the cache key, at most 32 names. */
            ignore_fields?: string[];
            /**
             * @description Whether bobr applies prompt-cache plans to this operation: `auto`
             *     (the default) or `off`.
             * @enum {string}
             */
            plan?: "auto" | "off";
            /**
             * @description Warm first: the longest a call waits, in milliseconds, for the first
             *     call of its prompt to warm the vendor's cache. 0 means no wait.
             */
            hold_ms?: number;
            /** @description Record the shape of each call's prompt for cache prediction. Unset means true. */
            predict?: boolean;
        };
        /**
         * @description A stored prompt, by label or by one pinned version. An absent label
         *     with no version means `production`; `latest` means the newest
         *     version. Set label or version, not both.
         */
        PromptRef: {
            name: string;
            label?: string;
            /** Format: int64 */
            version?: number;
        };
        /** @description What every level of the registry can set. An absent field means "not set here". */
        Settings: {
            model?: string;
            /**
             * @description A vendor order for the call. Set, the route is these vendors in
             *     this order, one per tier, each with its sync entry in the model's
             *     route (its vendor model, limits, price, `on` rules, capabilities).
             *     Every name must be in the sync route of the model the settings resolve to,
             *     checked when the object is written (400 `invalid`) and again when
             *     the call resolves. A level that sets it replaces the level
             *     above; a level that sets another `model` and no `vendors` drops
             *     the order of the level above.
             */
            vendors?: string[];
            thinking?: components["schemas"]["ThinkingLevel"];
            max_tokens?: number;
            /** @description Null is the same as absent; in a merge patch it removes the field. */
            temperature?: number | null;
            prompt?: components["schemas"]["PromptRef"];
            cache?: components["schemas"]["CachePolicy"];
            capture?: boolean;
            /**
             * @description How much the evals gate counts before a production move it guards:
             *     `off` (also when unset) does not ask it, `advisory` shows its answer
             *     and never refuses, `required` refuses anything but `pass`. Set on an
             *     operation, a group or the project defaults; a variant, an override or
             *     a call's override that sets it answers 400 `invalid`. An operation
             *     reads its own, else its group's, else the project defaults'. It is
             *     never merged into a call's settings and never changes a config hash.
             *     Lowering it on an operation or a group, or deleting one that sets
             *     `required` or `advisory`, needs the admin role. So does any write
             *     that leaves an operation reading a less strict gate than before,
             *     such as `off` over its group's `required` or a move to a group with
             *     no gate, and creating an operation set below the gate it inherits.
             * @enum {string}
             */
            eval_gate?: "required" | "advisory" | "off";
            privacy?: components["schemas"]["PrivacyNeed"];
            picks?: components["schemas"]["PickPolicy"];
            tenant_keys?: components["schemas"]["TenantKeyUse"];
            flex?: components["schemas"]["FlexPolicy"];
        };
        GroupSpec: {
            settings?: components["schemas"]["Settings"];
            owners?: string[];
        };
        Variant: {
            name: string;
            /**
             * @description The variant's share of traffic, against the sum of the operation's weights. Absent is 0.
             * @default 0
             */
            weight: number;
            settings?: components["schemas"]["Settings"];
        };
        OperationSpec: {
            group: string;
            type: components["schemas"]["OperationType"];
            /**
             * @description Never store the call's text, whatever else is configured. The
             *     write that sets it deletes the text already stored for the
             *     operation, its captures and response cache entries; clearing it
             *     later does not bring them back. A call still running then stores
             *     no text either.
             */
            sensitive?: boolean;
            settings?: components["schemas"]["Settings"];
            /** @description Names are unique and weights add up to more than 0. Empty means one variant named "default" at 100. */
            variants?: components["schemas"]["Variant"][];
            /**
             * @description A model the calls run on when a budget is spent with no vendor
             *     left, where no budget names its own `switch_to`. It must exist.
             *     Setting, changing or clearing it needs `admin`.
             */
            budget_model?: string;
            /** @description The operation refuses batch jobs, files and plans with 400 `batch_refused`. */
            no_batch?: boolean;
        };
        /** @description Settings for one tenant or entity. Set at least one of tenant and entity, and at most one of operation and group; an override that names neither applies to its tenant or entity across the project. */
        OverrideSpec: {
            tenant?: string;
            entity?: string;
            operation?: string;
            group?: string;
            settings?: components["schemas"]["Settings"];
        };
        /** @description The project's settings object, named "project". */
        SettingsSpec: {
            defaults?: components["schemas"]["Settings"];
            /**
             * Format: uri
             * @description Where bobr POSTs each change, as the `change` webhook describes. An
             *     http or https URL with no user info or fragment; it may carry a
             *     query. A token in the query is readable by every `read` key, in
             *     exports and in change events: `webhook_secret_ref` is the place for
             *     a secret. A literal link-local, unspecified or cloud metadata
             *     address is refused.
             */
            change_webhook_url?: string;
            /**
             * @description The name of the secret that signs change webhooks. When set, each
             *     webhook request carries `X-Bobr-Signature: sha256=<hex>`, the
             *     HMAC-SHA256 of the raw body keyed with that secret.
             */
            webhook_secret_ref?: string;
            /** @description How long captures are kept. 0 means 30. */
            capture_days?: number;
            /**
             * @description The role each person who signs in to the web app has in this
             *     project. A key is a lowercase email or "@" and a domain; an email's
             *     own entry wins over its domain's entry. Someone no entry matches
             *     cannot sign in to this project. The part before "@" is printable
             *     ASCII with no uppercase letter and no "@". The domain has at least
             *     two labels of a-z, 0-9 and "-", each 1 to 63 characters that do not
             *     start or end with "-", and is at most 253 characters long.
             */
            members?: {
                [key: string]: "read" | "change" | "admin";
            };
            /**
             * @description Operation and group names that only an admin may change. Below
             *     admin, a write to a listed operation, to an operation in a listed
             *     group, to a listed group, or to an override that reaches one (an
             *     override that names no operation and no group included) answers
             *     403 forbidden. A name that matches nothing is allowed, so an
             *     operation can be locked before it exists.
             */
            admin_only?: string[];
            ab?: components["schemas"]["ABSettings"];
            catalog?: components["schemas"]["CatalogSettings"];
            prompts?: components["schemas"]["PromptSettings"];
            tests?: components["schemas"]["TestSettings"];
            observability?: components["schemas"]["ObservabilitySettings"];
            /**
             * Format: int64
             * @description The most bytes of response cache entries the project keeps; the least recently used go first. 0 means 1 GiB.
             */
            cache_max_bytes?: number;
            /** @description The longest an operation's response cache entries may live. 0 means 30 days. */
            cache_max_ttl_seconds?: number;
            /** @description The share of input tokens read from the vendor's cache from which an operation is hot. 0 means 0.80. */
            cache_hot_share?: number;
            /**
             * @description The share from which an operation is warm. 0 means 0.50. It must be
             *     at most the hot share, each read with its default when 0.
             */
            cache_warm_share?: number;
            /** @description How long the shape of each call's prompt is kept for cache prediction. 0 means 14. */
            cache_fingerprint_days?: number;
            /**
             * @description The notification channels cache alerts go to, at most 8, none
             *     twice. The names are not checked against the project's channels.
             */
            cache_notify?: string[];
            /** @description How long verdict rows are kept, in days. 0 means 30. */
            verdict_days?: number;
            batch?: components["schemas"]["BatchSettings"];
        };
        /**
         * @description How an OpenAI-compatible host differs from OpenAI. Set on a vendor of
         *     an adapter that reads dialects, and overridden field by field on a
         *     route vendor. An absent field takes the default. The values are
         *     listed in each description, not as an enum: a client must accept a
         *     value it does not know.
         */
        Dialect: {
            /**
             * @description The request field that carries the thinking level:
             *     `reasoning_effort` (the default), `reasoning`, `thinking_type`,
             *     `enable_thinking`, `chat_template_kwargs` or `none` (send no
             *     thinking field). The three toggle forms send off for level `none`
             *     and on for any other level.
             */
            thinking?: string;
            /**
             * @description How a stream gets its usage: `include_usage` (the default; asked
             *     for with `stream_options`), `always` (the host sends it unasked)
             *     or `none` (the host refuses `stream_options`).
             */
            stream_usage?: string;
            /** @description A cost the host reports in its usage that bobr reads, `openrouter`. Absent means none. */
            cost_field?: string;
        };
        /** @description Prices the units of a call whose facts match. Every `when` entry must equal the call's fact. */
        UnitRule: {
            /**
             * @description 1 to 8 facts. Keys are `bridge`, `diarize`, `language`, `quality`,
             *     `realtime`, `resolution`, `size` and `voice`; values are 1 to 64
             *     characters.
             */
            when: {
                [key: string]: string;
            };
            /** @description USD per unit for a call that matches. */
            per_unit: number;
        };
        /**
         * @description How the `mapped` adapter speaks one operation type to its vendor: CEL
         *     expressions over the canonical request (`req`) and the vendor's answer
         *     (`resp`: status, headers, body).
         */
        Mapping: {
            /** @description The HTTP method, `GET`, `POST` or `PUT`. Absent means `POST`. */
            method?: string;
            /**
             * @description Appended to the vendor's base_url. Starts with "/" but not "//", and holds no "?", "#" or control character.
             *     Its only placeholders are `{model}`, the vendor model path-escaped as one segment (a "/" sent as %2F), and
             *     `{model_path}`, the vendor model as path segments (each part path-escaped, the slashes kept; a model with an
             *     empty, "." or ".." part is bad_request before any request).
             */
            path: string;
            /** @description Builds the vendor's request body from `req`. At most 16 KiB. */
            request: string;
            /** @description Builds the canonical answer from `req` and `resp`. At most 16 KiB. */
            response: string;
            /** @description Builds the usage. Absent means none. At most 16 KiB. */
            usage?: string;
            /** @description Names the error kind of a non-2xx answer. Absent means the standard table. At most 16 KiB. */
            error?: string;
            /**
             * @description A CEL expression run on a 2xx answer after usage: a non-empty string makes the attempt a refusal (kind
             *     refused) with that message, billed as the usage says. An empty string, or no refuse, means the answer
             *     stands. Needs usage, since a refused answer runs no response. At most 16 KiB.
             */
            refuse?: string;
        };
        /** @description One recorded vendor answer a mapping is checked on when the vendor is written. */
        Sample: {
            type: components["schemas"]["OperationType"];
            /** @description The canonical request, as JSON. At most 64 KiB. */
            request: unknown;
            /** @description The vendor's HTTP status. Absent means 200. */
            status?: number;
            /** @description The vendor's response headers. At most 32. */
            headers?: {
                [key: string]: string;
            };
            /** @description The vendor's response body, as JSON. At most 64 KiB. */
            response: unknown;
        };
        /** @description What `POST /admin/v1/vendors/{name}/test` runs. */
        VendorTestRequest: {
            /** @description The operation type whose samples to run, like `evaluation`. Absent means every type. */
            type?: string;
            /** @description An unsaved vendor spec to run in place of the stored one. */
            spec?: components["schemas"]["VendorSpec"];
        };
        /** @description The samples one vendor test ran. */
        VendorTestAnswer: {
            vendor: string;
            /** @description True when every sample passed. */
            passed: boolean;
            samples: components["schemas"]["VendorSampleResult"][];
        };
        /** @description One sample run through its type's mapping, with no vendor call. */
        VendorSampleResult: {
            /** @description The sample's place in the vendor's samples list, from 1. */
            index: number;
            /** @description The sample's operation type. */
            type: string;
            passed: boolean;
            /** @description The body the request mapping built, which bobr would send. */
            request?: unknown;
            /** @description The canonical answer the response mapping built, on a 2xx sample. */
            answer?: unknown;
            usage?: components["schemas"]["Usage"];
            /**
             * @description On a non-2xx sample, the error kind bobr would answer: the one the
             *     `error` mapping named, else the standard table's.
             */
            error_kind?: string;
            /** @description Why the sample failed, as `mapping.<type>.<field>: sample <n>: <what>`. */
            error?: string;
        };
        /**
         * @description One verdict of an evaluation call: one question about one item. It
         *     holds ids and values, never the item's text or a reason.
         */
        VerdictRow: {
            call_id: string;
            project: string;
            operation: string;
            vendor: string;
            vendor_model: string;
            item_id: string;
            question_id: string;
            /**
             * @description `boolean`, `choice` or `score`. A client must accept a value it
             *     does not know.
             */
            kind: string;
            /** @description The choice or level of the answer. */
            value_text?: string;
            /** @description A boolean as 0 or 1, or a score. */
            value_num?: number;
            probability?: number;
            confidence?: number;
            abstained: boolean;
            /**
             * @description Where the probability came from: `vendor`, or `stated` when the
             *     model stated it through bobr's bridge.
             */
            probability_source: string;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            expires_at: string;
        };
        /** @description The verdict rows of one call. */
        CallVerdicts: {
            call_id: string;
            verdicts: components["schemas"]["VerdictRow"][];
        };
        /**
         * @description One vendor's answers to one question on one day, against the 14 days
         *     before it and against the other vendors of the same question. It
         *     holds names, days, counts and values, never item text.
         */
        DriftRow: {
            operation: string;
            /** @description The question id. */
            question: string;
            /**
             * @description `boolean`, `choice` or `score`. A question id seen with two kinds
             *     has a row for each. A client must accept a value it does not know.
             */
            kind: string;
            vendor: string;
            /**
             * Format: date
             * @description The UTC day.
             */
            day: string;
            /**
             * Format: int64
             * @description The answers that day, abstained ones included.
             */
            n: number;
            /**
             * Format: int64
             * @description The abstained answers that day.
             */
            abstained: number;
            /**
             * @description The share of true (boolean), the mean level index from 0 to
             *     levels - 1 (score), or the total variation distance from the
             *     baseline's distribution (choice). Null when every answer
             *     abstained, and for a choice question when the baseline has no
             *     answered verdict. Rounded to 6 decimals.
             */
            value: number | null;
            /**
             * Format: int64
             * @description The answers in the 14 days before, abstained ones included.
             */
            baseline_n: number;
            /**
             * @description The value of the 14 days before, pooled; 0 for a choice question.
             *     Null when those days hold no answered verdict.
             */
            baseline: number | null;
            /** @description abstained / n. */
            abstain_rate: number;
            /** @description The abstain rate of the 14 days before. Null when baseline_n is 0. */
            baseline_abstain_rate: number | null;
            /** @description Choice only. Each option's share of the day's answered verdicts. */
            distribution?: {
                [key: string]: number;
            };
            /** @description Choice only. Each option's share of the baseline's answered verdicts. */
            baseline_distribution?: {
                [key: string]: number;
            };
            /** @description Empty when no flag applies, never null. */
            flags: ("shift" | "abstain" | "disagree")[];
            /** @description The vendors it disagrees with on that day, sorted. */
            disagree_with?: string[];
        };
        /** @description One item to judge. It has exactly one of `text`, `json` and `parts`. */
        EvalItem: {
            /** @description Unique among the call's items. No control characters. */
            id: string;
            text?: string;
            /** @description Any JSON value. `null` counts as absent. */
            json?: unknown;
            /** @description Text and image parts only. */
            parts?: components["schemas"]["ContentPart"][];
        };
        /** @description One question every item is judged on. */
        EvalQuestion: {
            /** @description Unique among the call's questions. No control characters. */
            id: string;
            /** @enum {string} */
            kind: "boolean" | "choice" | "score";
            instructions: string;
            /** @description A choice question's options, 2 to 32, distinct and non-empty. Only for `choice`. */
            options?: string[];
            /** @description A score question's levels, lowest first, 2 to 32, distinct and non-empty. Only for `score`. */
            levels?: string[];
            criteria?: string;
        };
        EvalRequest: {
            items: components["schemas"]["EvalItem"][];
            questions: components["schemas"]["EvalQuestion"][];
            /** @description Text every question shares. */
            context?: string;
            /** @description Whether an answer may abstain. Absent means false. */
            allow_abstain?: boolean;
            /** @description Passed to the vendor as it is. */
            extra?: {
                [key: string]: unknown;
            };
        };
        /**
         * @description One verdict on one question. Each kind has its own typed fields:
         *     `boolean` with `probability` (P(true)); `choice` with `probabilities`
         *     over the options and `confidence` (P(chosen)); `score` (the expected
         *     level index, 0 is the first) with `level` and `probabilities` over the
         *     levels.
         */
        EvalAnswer: {
            /** @description The question's id. */
            question: string;
            /**
             * @description `boolean`, `choice` or `score`. A client must accept a value it
             *     does not know.
             */
            kind: string;
            boolean?: boolean;
            probability?: number;
            choice?: string;
            probabilities?: {
                [key: string]: number;
            };
            confidence?: number;
            score?: number;
            level?: string;
            /** @description The model gave no answer. Only when the request sets `allow_abstain`. */
            abstained?: boolean;
            /** @description The model's reason, when it gave one. Never stored in verdict rows. */
            reason?: string;
        };
        EvalVerdict: {
            /** @description The item's id. */
            item: string;
            /** @description One answer per question. */
            answers: components["schemas"]["EvalAnswer"][];
        };
        /** @description The body of POST /v1/evaluations. */
        EvaluationCallRequest: components["schemas"]["EvalRequest"] & {
            /** @description The model to run, as in the rerank body. */
            model?: string;
        };
        /** @description The answer of POST /v1/evaluations. */
        EvaluationResponse: {
            /**
             * Format: uuid
             * @description The call id, the same as X-Bobr-Call-Id.
             */
            id: string;
            verdicts: components["schemas"]["EvalVerdict"][];
            usage: components["schemas"]["Usage"];
        };
        /** @description One adapter registered in this binary, as `GET /admin/v1/adapters` lists it. */
        AdapterInfo: {
            /** @description The adapter name a vendor's `adapter` field takes. */
            name: string;
            /**
             * @description The operation types the adapter serves for every vendor. Empty for
             *     an adapter whose types come from each vendor's spec (mapped).
             */
            types: components["schemas"]["OperationType"][];
            /**
             * @description The auth modes the adapter signs with: `header` always, and
             *     `aws_sigv4` or `google_service_account` when it takes them.
             */
            auth: string[];
            /**
             * @description The header that carries the key in header mode when the vendor sets
             *     no `key_header`. Empty means `Authorization: Bearer <key>`.
             */
            key_header: string;
            /** @description Whether the adapter reads a vendor's `dialect`. */
            dialects: boolean;
        };
        /**
         * @description Where a vendor's API is and how bobr talks to it, shipped in the
         *     binary. `bobr vendor add <name> --preset <preset>` starts a vendor from
         *     one. A preset holds no model, price, key or privacy claim.
         */
        Preset: {
            name: string;
            /** @description The adapter. It may be one this binary does not register. */
            adapter: string;
            /**
             * @description The API base URL. `{region}` in it is replaced by the vendor's
             *     region. Empty means the user gives one.
             */
            base_url: string;
            /** @description The auth mode. Absent means `header`. */
            auth?: string;
            /** @description The header that carries the key. Absent means the adapter's default. */
            key_header?: string;
            /** @description `ai_studio` or `vertex`, for the gemini and anthropic adapters. */
            platform?: string;
            dialect?: components["schemas"]["Dialect"];
            /** @description Static query parameters sent on every request. */
            query?: {
                [key: string]: string;
            };
            /** @description The operation types the vendor serves. */
            types: components["schemas"]["OperationType"][];
            /**
             * Format: uri
             * @description The vendor's public API docs.
             */
            docs_url: string;
        };
        /**
         * @description A batch job's state: `draft` (rows are being added; nothing runs),
         *     `running` (started; an open job still takes rows), `canceling`
         *     (cancel asked; its vendor batches are being cancelled), `completed`
         *     (every row is terminal) and `canceled`.
         * @enum {string}
         */
        BatchJobState: "draft" | "running" | "canceling" | "completed" | "canceled";
        /**
         * @description A batch row's state. `succeeded`, `failed` and `canceled` are terminal.
         * @enum {string}
         */
        RowState: "queued" | "running" | "succeeded" | "failed" | "canceled";
        /**
         * @description A chunk's state: the rows sent to one target together, as one vendor
         *     batch or one run of sync or flex calls. `abandoned` is a vendor batch
         *     bobr stopped polling; `POST /admin/v1/batch/chunks/{id}/repoll` polls
         *     it again.
         * @enum {string}
         */
        ChunkState: "planned" | "submitting" | "running" | "canceling" | "ended" | "failed" | "abandoned";
        /**
         * @description What a job does when its batch rows will finish late: `never` (the
         *     default: they finish late and cheap) or `auto` (they move to a faster
         *     lane; needs `max_cost_usd` above 0). Absent means `never`.
         * @enum {string}
         */
        Escalate: "never" | "auto";
        /**
         * @description A vendor's batch API. Each number 0 means its default. A vendor with
         *     this block can take route entries of lane `batch`.
         */
        VendorBatch: {
            /**
             * @description The vendor's batch API. Absent means the vendor's adapter.
             * @enum {string}
             */
            api?: "openai" | "anthropic";
            /** @description Rows per vendor batch. 0 means the API's own limit. */
            max_rows?: number;
            /**
             * Format: int64
             * @description Bytes per vendor batch. 0 means the API's own limit.
             */
            max_bytes?: number;
            /** @description Vendor batches in flight per project. 0 means 20. */
            max_active?: number;
            /**
             * Format: int64
             * @description Input tokens enqueued per vendor model. 0 means no cap.
             */
            queued_tokens?: number;
            /** @description The completion window, in hours. 0 means 24; the anthropic batch API takes only 24. */
            window_hours?: number;
            /** @description The turnaround assumed until 10 batches are measured. 0 means the window. */
            expected_minutes?: number;
            /** @description The time a cancel is assumed to take to finish. 0 means 10. */
            cancel_minutes?: number;
            /**
             * @description The openai batch API only: the path the batch file is uploaded
             *     to, under the vendor's base URL. Absent means /files. No "..".
             */
            upload_path?: string;
            /** @description The openai batch API only. The upload's purpose field. Absent means batch. */
            file_purpose?: string;
            /**
             * @description The openai batch API only: a form field the upload adds, holding
             *     the file's name, for a vendor that asks for one. Absent sends none.
             *     Never file or purpose.
             */
            file_name_field?: string;
        };
        /** @description When a native call runs on the flex lane first. A narrower level's flex replaces the wider one whole. */
        FlexPolicy: {
            /** @description A call whose `deadline_ms` is at least this runs on flex first. */
            min_deadline_ms: number;
        };
        /** @description The project's batch settings. Each number 0 means its default. */
        BatchSettings: {
            /** @description The channels a job's end is sent to, each listed once. */
            notify?: string[];
            /** @description How long a job's results are kept after it ends, in days. 0 means 7. */
            results_days?: number;
            /**
             * Format: int64
             * @description Request text stored across the project's jobs. 0 means 20 GiB.
             */
            max_stored_bytes?: number;
            /** @description Jobs in draft or running at once. 0 means 100. */
            max_running_jobs?: number;
        };
        BatchJobSpec: {
            operation: string;
            /**
             * @description How long the job may take, counted from its start: a duration such
             *     as `90m` or `24h`, from 5 minutes to 168 hours. Not with
             *     `deadline`. Neither set means 24 hours.
             */
            within?: string;
            /**
             * Format: date-time
             * @description When every row must be answered, 5 minutes to 168 hours ahead. Not with `within`.
             */
            deadline?: string;
            /** @description The lanes rows may run on. Absent means all three. */
            lanes?: ("sync" | "flex" | "batch")[];
            escalate?: components["schemas"]["Escalate"];
            /** @description The job's cost cap. 0 means no cap. */
            max_cost_usd?: number;
            /** @description The quantile turnarounds are read at, from 0.5 to 0.999. 0 means 0.95. */
            confidence?: number;
            /** @description The job keeps taking rows after its start, until it is closed. */
            open?: boolean;
            /** @description An open job's rows a chunk waits for. 0 means 1,000. */
            min_chunk_rows?: number;
            /** @description The longest an open job's oldest queued row waits, in seconds. 0 means 300. */
            max_wait_s?: number;
            /** @description The job's sync and flex rows run at once. 0 means 8. */
            max_concurrency?: number;
        };
        RowCounts: {
            /** Format: int64 */
            total: number;
            /** Format: int64 */
            queued: number;
            /** Format: int64 */
            running: number;
            /** Format: int64 */
            succeeded: number;
            /** Format: int64 */
            failed: number;
            /** Format: int64 */
            canceled: number;
        };
        /** @description One lane's part of a job. */
        LaneTotals: {
            /**
             * Format: int64
             * @description Rows whose answer came from this lane.
             */
            rows: number;
            /**
             * Format: int64
             * @description Ledger rows recorded on this lane.
             */
            attempts: number;
            cost_usd: number;
            /** @description The same usage at the sync price. Superseded answers add none. */
            sync_equivalent_usd: number;
            /** @description `sync_equivalent_usd` minus `cost_usd`: negative when the lane cost more than sync would have. */
            savings_usd: number;
            /** @description Billed answers that came after their row was answered. */
            superseded_usd: number;
            /** @description True when an attempt ran on an entry of this lane with no price of its own. It was billed at the model's price, so it saved nothing. */
            unpriced_lane?: boolean;
        };
        BatchTotals: {
            cost_usd: number;
            /** @description The same usage at the sync price. */
            sync_equivalent_usd: number;
            /** @description Billed answers that came after their row was answered. */
            superseded_usd: number;
            by_lane: {
                [key: string]: components["schemas"]["LaneTotals"];
            };
        };
        /** @description A batch job, with its row counts and cost. */
        BatchJob: {
            /**
             * Format: uuid
             * @description UUIDv7.
             */
            id: string;
            project: string;
            operation: string;
            state: components["schemas"]["BatchJobState"];
            /**
             * @description The routes that made it.
             * @enum {string}
             */
            source: "native" | "openai";
            spec: components["schemas"]["BatchJobSpec"];
            /** @description The job takes rows now - a draft, or a running open job that is not closed. */
            open: boolean;
            /** @description Its operation was sensitive when it was created - each row's text is served once. */
            sensitive: boolean;
            /** @description Key name or user email. */
            created_by: string;
            /** @enum {string} */
            created_by_kind: "key" | "user";
            /** Format: date-time */
            deadline_at?: string;
            counts: components["schemas"]["RowCounts"];
            /**
             * Format: int64
             * @description Request text stored for its rows.
             */
            bytes: number;
            /** @description Each lane's part, by lane. `{}` before any row ran. */
            by_lane: {
                [key: string]: components["schemas"]["LaneTotals"];
            };
            cost_usd: number;
            /** @description The same usage at the sync price. */
            sync_equivalent_usd: number;
            /** @description `sync_equivalent_usd` minus `cost_usd`: negative when the job cost more than sync would have. */
            savings_usd: number;
            /** @description Billed answers that came after their row was answered. */
            superseded_usd: number;
            cancel_reason?: string;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            started_at?: string;
            /** Format: date-time */
            ended_at?: string;
            /** Format: date-time */
            results_expire_at?: string;
        };
        /**
         * @description One row of a job - exactly one of `request` (chat) and `embed`
         *     (embedding). `privacy` is the row's own requirement, as a native
         *     call's `privacy`: it narrows the requirement the row resolves with,
         *     and a row that carries one runs on the sync lane only.
         */
        BatchRowIn: {
            /**
             * @description The caller's id of the row, unique in the job: 1 to 256 bytes of
             *     text. bobr checks the bytes; `maxLength` counts characters, so a
             *     shorter id of multi-byte characters can still be too long.
             */
            custom_id: string;
            tenant?: string;
            entity?: string;
            unit?: string;
            /** @description The row's own privacy requirement, as a native call's `privacy`. A row with one runs on sync only. */
            privacy?: components["schemas"]["PrivacyNeed"];
            request?: components["schemas"]["Request"];
            embed?: components["schemas"]["EmbedRequest"];
        };
        BatchRowError: {
            kind: components["schemas"]["ErrorKind"];
            message: string;
        };
        /**
         * @description One row's result. A sensitive row's text is deleted by the first read
         *     of its result; later reads answer `text_deleted: true` with no
         *     `response` or `embedding`.
         */
        BatchRowResult: {
            custom_id: string;
            state: components["schemas"]["RowState"];
            /** @description The lane that answered, or that tried last. */
            lane?: string;
            response?: components["schemas"]["Response"];
            embedding?: components["schemas"]["EmbedResponse"];
            error?: components["schemas"]["BatchRowError"];
            cost_usd: number;
            text_deleted?: boolean;
            /** @description Every attempt of the row, in order, across lanes and vendors. */
            attempts: components["schemas"]["BatchAttempt"][];
        };
        /** @description One attempt of a row, as its ledger row records it. */
        BatchAttempt: {
            attempt: number;
            lane: string;
            vendor: string;
            vendor_model: string;
            tier: number;
            status: string;
            error_kind?: components["schemas"]["ErrorKind"];
            http_status?: number;
            /** Format: int64 */
            latency_ms: number;
            usage: components["schemas"]["Usage"];
            cost_usd: number;
            cost_source: components["schemas"]["CostSource"];
            fell_back: boolean;
            schema_mode?: string;
            payer?: string;
            tenant_key_id?: string;
        };
        /** @description One route entry rows can be sent to. */
        TargetKey: {
            vendor: string;
            vendor_model: string;
            lane: string;
        };
        /** @description The rows sent to one target together - one vendor batch, or one run of sync or flex calls. */
        BatchChunk: {
            /**
             * Format: uuid
             * @description UUIDv7, also the vendor batch's `bobr_chunk` metadata.
             */
            id: string;
            /** Format: uuid */
            job_id: string;
            project: string;
            lane: string;
            model: string;
            vendor: string;
            vendor_model: string;
            tier: number;
            state: components["schemas"]["ChunkState"];
            vendor_batch_id?: string;
            vendor_files?: string[];
            rows: number;
            counts: components["schemas"]["RowCounts"];
            est_usd: number;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            submitted_at?: string;
            /** Format: date-time */
            cancel_requested_at?: string;
            /** Format: date-time */
            ended_at?: string;
            /** Format: date-time */
            next_poll_at?: string;
            /** Format: date-time */
            poll_lease_until?: string;
            /** @description The current poll interval, in seconds - 30, doubling up to 300. */
            poll_every_s: number;
            /** @description The vendor's message when the chunk failed. Never request text. */
            error?: string;
        };
        /** @description The answer of a chunk repoll - the chunk, and `dry_run` on a dry run. */
        BatchChunkRepoll: components["schemas"]["BatchChunk"] & {
            /** @description True on a dry run, which changed nothing. */
            dry_run?: boolean;
        };
        /** @description One step in a job's history. */
        BatchEvent: {
            /** Format: int64 */
            id: number;
            /** Format: uuid */
            job_id: string;
            /** Format: date-time */
            at: string;
            kind: string;
            chunk_id?: string;
            rows?: number;
            /** @description What the step decided, as a JSON object. */
            detail?: Record<string, never>;
            /** @description The process that wrote it. */
            node?: string;
        };
        /**
         * @description Why a job ran as it did. With `custom_id`, also that row's state and
         *     its ledger rows. It holds no row text.
         */
        BatchExplain: {
            job: components["schemas"]["BatchJob"];
            /** @description The job's chunks, oldest first, at most 5,000. */
            chunks: components["schemas"]["BatchChunk"][];
            /** @description The job's events, oldest first, at most 5,000. */
            events: components["schemas"]["BatchEvent"][];
            /**
             * @description The `planned` events: each plan decision. Its `detail` holds
             *     `chunks` (each chunk made: `chunk_id`, `target` as `vendor@lane`,
             *     `rows`); `targets`, the cost table (each target that got rows, as
             *     `POST /v1/batch/plan` answers it: `target`, `rows`, `at_risk`,
             *     `est_usd`, `est_finish`, `stats_source`); `notes`, the feasibility
             *     table (why a target was not used, or what a group needed: `code`
             *     such as `batch_too_slow` or `no_capacity`, `target`, `rows`,
             *     `detail`); the plan's `est_usd` and `stats_source`; and
             *     `omitted`, the targets and notes left out past the first 50 of
             *     each.
             */
            plans: components["schemas"]["BatchEvent"][];
            /** @description The `cancel_ahead`, `escalated` and `budget_exceeded` events. */
            escalations: components["schemas"]["BatchEvent"][];
            /**
             * Format: uuid
             * @description With `custom_id`, the row's id, the call id of every attempt.
             */
            call_id?: string;
            /**
             * @description With `custom_id`, that row: its state, and its attempts from the
             *     ledger. Never its text.
             */
            row?: components["schemas"]["BatchRowResult"];
            /** @description With `custom_id`, the row's ledger rows in attempt order, at most 500. */
            calls?: components["schemas"]["CallRow"][];
        };
        /** @description A target's measured numbers, or its priors until enough are measured. */
        TargetStats: {
            /** @enum {string} */
            source: "measured" | "prior";
            samples: number;
            /** @description The turnaround at the confidence asked, in seconds. */
            turnaround_s: number;
            turnaround_p50_s: number;
            turnaround_p95_s: number;
            /** @description The time a cancel takes at the confidence asked, in seconds. */
            cancel_s: number;
            row_fail_rate: number;
            /** @description Sync and flex. */
            latency_p50_ms: number;
            /** @description Sync and flex. */
            latency_p95_ms: number;
            flex_busy_rate: number;
        };
        TargetView: {
            target: components["schemas"]["TargetKey"];
            model: string;
            /** @description The entry's tier in the model's whole route, as the route reads. A plan's `tier` counts the tiers of one lane only, without the tiers that have no entry in that lane, so the two differ when a lane is missing from a tier. */
            tier: number;
            stats: components["schemas"]["TargetStats"];
            /** @description Its vendor batches planned, submitting, running or canceling. */
            in_flight: number;
            /** @description The vendor's effective `max_active`; 0 for sync and flex. */
            max_active: number;
        };
        BatchTargetList: {
            targets: components["schemas"]["TargetView"][];
        };
        /** @description Rows the plan sends to one target. */
        Assignment: {
            target: components["schemas"]["TargetKey"];
            model: string;
            tier: number;
            /** @description The rows' sequence numbers, in send order. */
            rows: number[];
            /** Format: int64 */
            bytes: number;
            est_usd: number;
            /** Format: date-time */
            est_finish: string;
            /** @description No target could take these rows in time. */
            at_risk?: boolean;
        };
        PlanTotal: {
            target: components["schemas"]["TargetKey"];
            rows: number;
            at_risk: number;
            est_usd: number;
            /** Format: date-time */
            est_finish: string;
            /** @description The target's `TargetStats.source`. */
            stats_source: string;
        };
        PlanNote: {
            /**
             * @description `batch_too_slow`, `no_capacity`, `unpriced_lane`,
             *     `lane_not_allowed`, `excluded` or `privacy_unmet`. A client must
             *     accept a code it does not know.
             */
            code: string;
            target?: components["schemas"]["TargetKey"];
            rows?: number;
            detail?: string;
        };
        /** @description Which target would run each row, at what estimated cost and finish. */
        BatchPlan: {
            assignments: components["schemas"]["Assignment"][];
            targets: components["schemas"]["PlanTotal"][];
            rows: number;
            at_risk: number;
            est_usd: number;
            /** @description The same rows on the first sync target. */
            sync_equivalent_usd: number;
            /** Format: date-time */
            est_finish?: string;
            /** @enum {string} */
            stats_source: "measured" | "prior" | "mixed";
            notes?: components["schemas"]["PlanNote"][];
        };
        BatchJobCreate: {
            spec: components["schemas"]["BatchJobSpec"];
            /** @description At most 1,000 rows on create, 10,000 on the plan route. */
            rows?: components["schemas"]["BatchRowIn"][];
        };
        BatchRowsIn: {
            rows: components["schemas"]["BatchRowIn"][];
        };
        BatchRowsAdded: {
            added: number;
            /** @description Rows whose `custom_id` was already in the job, or repeated in the request. */
            skipped: number;
        };
        BatchCancel: {
            reason?: string;
        };
        BatchJobPage: {
            jobs: components["schemas"]["BatchJob"][];
            /** @description Absent on the last page. */
            next_cursor?: string;
        };
        BatchResultPage: {
            results: components["schemas"]["BatchRowResult"][];
            /** @description Absent on the last page. */
            next_cursor?: string;
        };
        /** @description An OpenAI-compatible file object. */
        BatchFile: {
            id: string;
            /** @enum {string} */
            object: "file";
            /** Format: int64 */
            bytes: number;
            /**
             * Format: int64
             * @description Unix seconds.
             */
            created_at: number;
            /**
             * Format: int64
             * @description Unix seconds.
             */
            expires_at?: number;
            filename: string;
            /**
             * @description `batch`, or `batch_output` for an output or error file.
             * @enum {string}
             */
            purpose: "batch" | "batch_output";
        };
        BatchFileDeleted: {
            id: string;
            /** @enum {string} */
            object: "file";
            deleted: boolean;
        };
        OpenAIBatchCreate: {
            input_file_id: string;
            /** @enum {string} */
            endpoint: "/v1/chat/completions" | "/v1/embeddings";
            /** @description `24h`, or `<n>m` or `<n>h` from 5 minutes to 168 hours. */
            completion_window: string;
            /** @description `bobr_operation` names the operation when `X-Bobr-Operation` does not. */
            metadata?: {
                [key: string]: string;
            };
        };
        OpenAIRequestCounts: {
            /** Format: int64 */
            total: number;
            /** Format: int64 */
            completed: number;
            /** Format: int64 */
            failed: number;
        };
        /** @description What bobr adds to an OpenAI batch object. */
        OpenAIBatchBobr: {
            /** Format: uuid */
            job_id: string;
            by_lane: {
                [key: string]: components["schemas"]["LaneTotals"];
            };
            cost_usd: number;
            savings_usd: number;
            superseded_usd: number;
        };
        /** @description A batch job as an OpenAI-compatible batch object. Times are Unix seconds. */
        OpenAIBatch: {
            /** @description The job's id. */
            id: string;
            /** @enum {string} */
            object: "batch";
            endpoint: string;
            input_file_id: string;
            completion_window: string;
            /** @enum {string} */
            status: "validating" | "in_progress" | "finalizing" | "completed" | "expired" | "cancelling" | "cancelled";
            output_file_id: string | null;
            error_file_id: string | null;
            /** Format: int64 */
            created_at: number;
            /** Format: int64 */
            in_progress_at: number | null;
            /** Format: int64 */
            expires_at: number | null;
            /** Format: int64 */
            finalizing_at: number | null;
            /** Format: int64 */
            completed_at: number | null;
            /** Format: int64 */
            failed_at: number | null;
            /** Format: int64 */
            expired_at: number | null;
            /** Format: int64 */
            cancelling_at: number | null;
            /** Format: int64 */
            cancelled_at: number | null;
            request_counts: components["schemas"]["OpenAIRequestCounts"];
            metadata: {
                [key: string]: string;
            } | null;
            bobr: components["schemas"]["OpenAIBatchBobr"];
        };
        OpenAIBatchList: {
            /** @enum {string} */
            object: "list";
            data: components["schemas"]["OpenAIBatch"][];
            first_id: string | null;
            last_id: string | null;
            has_more: boolean;
        };
        /**
         * @description Where an experiment is in its life. Only the A/B routes and auto-stop change it.
         * @enum {string}
         */
        ExperimentState: "draft" | "running" | "stopped" | "concluded";
        /**
         * @description Which call field an experiment randomizes on: `unit` (X-Bobr-Unit),
         *     `tenant` (X-Bobr-Tenant), `entity` (X-Bobr-Entity), or `call`, each
         *     call on its own.
         * @enum {string}
         */
        UnitKind: "unit" | "tenant" | "entity" | "call";
        MetricRef: {
            /**
             * @description A call metric, or `outcome:`, `outcome_value:` or `score:` and a
             *     name.
             */
            metric: string;
            /**
             * @description The direction that is better; absent means the metric's own.
             * @enum {string}
             */
            better?: "lower" | "higher";
        };
        /**
         * @description A limit on how much worse a treatment arm may be on one metric.
         *     `max_worse` is absolute, or a share of the control's value when
         *     `relative` is set (0.25 is 25% worse).
         */
        Guardrail: {
            metric: string;
            max_worse: number;
            relative?: boolean;
        };
        /**
         * @description An A/B test on one operation. A field left out takes its default when
         *     read; the store keeps the spec as written. A draft or running
         *     experiment must name an operation that exists and a control variant
         *     it has.
         */
        ExperimentSpec: {
            operation: string;
            /** @description The control variant. Absent means `default`. */
            control?: string;
            unit?: components["schemas"]["UnitKind"];
            primary: components["schemas"]["MetricRef"];
            guardrails?: components["schemas"]["Guardrail"][];
            /** @description Metrics to watch. Every call metric is always shown. */
            metrics?: string[];
            /** @description How long after a unit's first call its outcomes count. 0 means 604800; else from 60 to 31536000 (365 days). */
            outcome_window_seconds?: number;
            /** @description The smallest relative change worth finding. 0 means not set. */
            mde?: number;
            /** @description Units per arm. 0 means not set. */
            planned_units?: number;
            /** @description 0 means 0.05. */
            alpha?: number;
            /**
             * @description `sequential` intervals are valid at every look; `fixed` intervals
             *     are valid once, at the planned size. Absent means `sequential`.
             * @enum {string}
             */
            mode?: "sequential" | "fixed";
            /** @description Lower a treatment arm that breaks a guardrail to weight 0. Absent means true. */
            auto_stop?: boolean;
            state?: components["schemas"]["ExperimentState"];
            /**
             * Format: date-time
             * @description Set exactly when the state is not `draft`.
             */
            started_at?: string;
            /**
             * Format: date-time
             * @description Set exactly when the state is `stopped` or `concluded`.
             */
            ended_at?: string;
            /** @description "stopped by <who>", "guardrail <metric>" or "concluded". */
            end_reason?: string;
            /** @description The variant a conclude shipped. Set only when the state is `concluded`. */
            shipped?: string;
        };
        /** @description A project's A/B settings. */
        ABSettings: {
            /** @description How often the report job reports the project. 0 means 300; else from 10 to 86400 (a day). */
            report_every_seconds?: number;
            /** @description How many experiments may run at once. 0 means 50. */
            max_running?: number;
            /** @description The channels alerts go to. */
            notify?: string[];
            /** @description The spend cap of one replay's eval run. 0 means 2. */
            replay_cap_usd?: number;
        };
        /** @description One business result for a unit, reported by an app. It holds no text. */
        Outcome: {
            /** Format: uuid */
            id: string;
            name: string;
            unit?: string;
            tenant?: string;
            entity?: string;
            call_id?: string;
            value: number;
            /**
             * Format: date-time
             * @description When it happened.
             */
            at: string;
            external_id?: string;
            /** Format: date-time */
            received_at: string;
        };
        /** @description A stretch of an experiment with one set of weights and arm settings. */
        Phase: {
            number: number;
            /** Format: date-time */
            start: string;
            /**
             * Format: date-time
             * @description Absent while the phase runs.
             */
            end?: string;
            /**
             * Format: int64
             * @description The change that started the phase.
             */
            change_id: number;
            /** @description The weight of every variant of the operation. */
            weights: {
                [key: string]: number;
            };
            /** @description The variants with weight above 0, by name. */
            arms: string[];
            /** @description The operation's variants as they were. */
            variants: components["schemas"]["Variant"][];
        };
        /** @description Something that happened during an experiment, such as a model change or a new phase. */
        PhaseEvent: {
            /** Format: date-time */
            at: string;
            /** @enum {string} */
            type: "phase" | "model" | "family" | "label" | "drain" | "stop" | "conclude" | "not_in_force";
            phase: number;
            /** Format: int64 */
            change_id?: number;
            kind?: components["schemas"]["Kind"];
            name?: string;
            /** @description Names and numbers only. */
            detail?: string;
        };
        /** @description The sample ratio check of one phase. */
        SplitCheck: {
            /** @enum {string} */
            status: "too_few" | "leak" | "mismatch" | "ok";
            /** @description The Bayes factor; absent under 100 units. */
            evidence?: number;
            /** @description Units by the arm of each unit's first call. */
            units: {
                [key: string]: number;
            };
            /** @description Each arm's share of the weights. */
            expected: {
                [key: string]: number;
            };
            /**
             * Format: int64
             * @description Units seen in two arms.
             */
            crossovers: number;
            /**
             * Format: int64
             * @description Units in an arm of weight 0.
             */
            leak_units: number;
            /** Format: int64 */
            no_unit_calls: number;
        };
        /** @description One arm's counts in a phase. */
        ArmSummary: {
            variant: string;
            weight: number;
            control?: boolean;
            /** Format: int64 */
            units: number;
            /** Format: int64 */
            calls: number;
            spend_usd: number;
            /** Format: int64 */
            crossovers: number;
            /** Format: int64 */
            no_unit_calls: number;
            /** @description Calls per model. */
            models?: {
                [key: string]: number;
            };
            /** @description Treatments only. */
            extra_cost_per_day_usd?: number;
        };
        /** @description One arm's value of a metric. A value or bound that cannot be computed is absent, never 0. */
        ArmValue: {
            variant: string;
            value?: number;
            /**
             * Format: int64
             * @description Units counted.
             */
            n: number;
            low?: number;
            high?: number;
        };
        /** @description One treatment arm against the control on one metric. A value or bound that cannot be computed is absent. */
        Comparison: {
            variant: string;
            /** @description The treatment's value minus the control's. */
            change?: number;
            low?: number;
            high?: number;
            /** @description The treatment's value over the control's, minus 1. */
            relative?: number;
            relative_low?: number;
            relative_high?: number;
            /** @enum {string} */
            verdict: "better" | "worse" | "equivalent" | "undecided";
            /** @description After the Bonferroni split. */
            alpha: number;
            /** Format: int64 */
            units_needed?: number;
            units_needed_over_10x?: boolean;
        };
        /** @description One metric across the arms of a phase. */
        MetricResult: {
            metric: string;
            /** @enum {string} */
            better: "lower" | "higher" | "none";
            /** @enum {string} */
            role: "decides" | "advisory" | "descriptive";
            arms: components["schemas"]["ArmValue"][];
            comparisons?: components["schemas"]["Comparison"][];
            note?: string;
            scores?: components["schemas"]["ScoreDetail"];
        };
        /**
         * @description Which scores a score metric read. People's scores (human and feedback)
         *     come first; else one judge version, which decides only when its
         *     calibration status is gate.
         */
        ScoreDetail: {
            /** @description "human" and "feedback", or "judge". */
            sources: ("judge" | "human" | "feedback")[];
            /** @description Set when the value reads judge scores. */
            judge?: string;
            /** Format: int64 */
            judge_version?: number;
            /**
             * @description That judge version's calibration status at report time.
             * @enum {string}
             */
            status?: "uncalibrated" | "advisory" | "gate";
            /** @description The groups of scores counted and shown, never in the value. */
            others?: components["schemas"]["ScoreGroup"][];
        };
        /** @description One group of scores a score metric did not read into its value. */
        ScoreGroup: {
            /** @enum {string} */
            source: "judge" | "human" | "feedback";
            judge?: string;
            /** Format: int64 */
            judge_version?: number;
            /**
             * Format: int64
             * @description Scored calls of the phase in this group.
             */
            calls: number;
        };
        /** @description One guardrail on one treatment arm. */
        GuardrailResult: {
            metric: string;
            max_worse: number;
            relative?: boolean;
            variant: string;
            change?: number;
            low?: number;
            high?: number;
            /** @description The one-sided bound in the bad direction. */
            bound?: number;
            broken: boolean;
        };
        /** @description The experiment's answer for a phase. */
        Verdict: {
            /** @enum {string} */
            status: "untrustworthy" | "guardrail" | "better" | "worse" | "equivalent" | "undecided" | "no_control";
            winner?: string;
            decided: boolean;
            /** @description Each treatment's verdict on the primary metric. */
            arms?: {
                [key: string]: string;
            };
        };
        /** @description One channel's delivery of an alert. */
        AlertDelivery: {
            channel: string;
            sent: boolean;
            error?: string;
        };
        /** @description One alert sent for a phase. Each type is recorded once per phase. */
        ReportAlert: {
            /** @enum {string} */
            type: "ab.srm" | "ab.decided" | "ab.guardrail";
            /** Format: date-time */
            at: string;
            channels: components["schemas"]["AlertDelivery"][];
        };
        /** @description The newest replay of a phase. */
        ReplaySummary: {
            run_id: string;
            dataset: string;
            /** Format: date-time */
            started_at: string;
            phase: number;
            /** @description The run's paired diff. */
            summary?: Record<string, never>;
            /** @description The eval gate's answer. */
            gate?: Record<string, never>;
            /** @description The arms whose settings changed since the phase. */
            changed?: string[];
        };
        /** @description The computed result of one phase of an experiment. */
        Report: {
            project: string;
            experiment: string;
            operation: string;
            phase: number;
            /** @description How many phases the experiment has. */
            phases: number;
            /** Format: date-time */
            start: string;
            /** Format: date-time */
            end?: string;
            /** Format: date-time */
            computed_at: string;
            state: components["schemas"]["ExperimentState"];
            control: string;
            unit: components["schemas"]["UnitKind"];
            /** @enum {string} */
            mode: "sequential" | "fixed";
            alpha: number;
            no_control?: boolean;
            not_in_force?: boolean;
            stale?: boolean;
            /** @description Computed once an hour after a timeout. */
            hourly?: boolean;
            split_check: components["schemas"]["SplitCheck"];
            arms: components["schemas"]["ArmSummary"][];
            metrics: components["schemas"]["MetricResult"][];
            guardrails?: components["schemas"]["GuardrailResult"][];
            verdict: components["schemas"]["Verdict"];
            events?: components["schemas"]["PhaseEvent"][];
            replay?: components["schemas"]["ReplaySummary"];
            alerts?: components["schemas"]["ReportAlert"][];
        };
        /** @description One hour's stored value of one metric. */
        ReportPoint: {
            /** Format: date-time */
            hour: string;
            /** Format: date-time */
            computed_at: string;
            phase: number;
            metric: string;
            arms: components["schemas"]["ArmValue"][];
            comparisons?: components["schemas"]["Comparison"][];
        };
        /** @description One row of the experiment list. */
        ExperimentSummary: {
            name: string;
            /** Format: int64 */
            version: number;
            spec: components["schemas"]["ExperimentSpec"];
            phase?: components["schemas"]["Phase"];
            /** @description The phase of the newest stored report. */
            report_phase?: number;
            /** Format: date-time */
            computed_at?: string;
            /** @description The split check's status. */
            split?: string;
            verdict?: components["schemas"]["Verdict"];
            primary?: components["schemas"]["MetricResult"];
        };
        /** @description One experiment with its phases and events. */
        ExperimentDetail: {
            name: string;
            /** Format: int64 */
            version: number;
            spec: components["schemas"]["ExperimentSpec"];
            phases: components["schemas"]["Phase"][];
            events: components["schemas"]["PhaseEvent"][];
        };
        /** @description Units per arm by interval mode. */
        PlanCounts: {
            /** Format: int64 */
            fixed: number;
            /** Format: int64 */
            sequential: number;
        };
        /** @description How many units and days a test needs. */
        Plan: {
            operation: string;
            metric: string;
            mde: number;
            alpha: number;
            power: number;
            share: number;
            /** Format: date-time */
            since: string;
            /**
             * Format: int64
             * @description The units the baseline read.
             */
            units: number;
            baseline: number;
            /** @description The variance of one unit's contribution, n times the variance of the baseline. */
            unit_variance: number;
            /** @description The units over the days with calls, at least 1. */
            units_per_day: number;
            units_per_arm: components["schemas"]["PlanCounts"];
            /**
             * Format: int64
             * @description For sequential intervals, the default mode.
             */
            days: number;
            /** Format: int64 */
            days_fixed: number;
        };
        ExperimentList: {
            experiments: components["schemas"]["ExperimentSummary"][];
            /** @description How many experiments the project's A/B archive holds (GET /admin/v1/ab/archive). None of them is in experiments. */
            archived?: number;
        };
        ReportHistory: {
            points: components["schemas"]["ReportPoint"][];
        };
        OutcomeList: {
            outcomes: components["schemas"]["Outcome"][];
            /** @description The cursor of the next page; absent or empty on the last page. */
            next_cursor?: string;
        };
        PostOutcomesResponse: {
            /** Format: int64 */
            inserted: number;
            /** Format: int64 */
            duplicates: number;
        };
        ReplayResponse: {
            /** @description The eval run; empty on a dry run. */
            run_id: string;
            dataset: string;
            /** @description The phase replayed. */
            phase: number;
            /** @description The cases added per arm; each arm's share on a dry run. */
            cases: {
                [key: string]: number;
            };
            /** @description The control, as `variant:<name>`. */
            baseline: string;
            /** @description Each arm as `variant:<name>`, the control first. */
            candidates: string[];
            /**
             * @description The arms whose settings changed since the phase. The run ran their
             *     current settings.
             */
            changed: string[];
            /** @description The run's spend cap in USD. */
            cap_usd: number;
        };
        /** @description The objects an A/B write wrote and their changes, in one transaction. */
        ABWriteResult: {
            objects: components["schemas"]["Object"][];
            changes: components["schemas"]["Change"][];
            /**
             * @description The failed checks of an advisory eval gate, and `registry_reload` when this process could not
             *     reload the registry after the write (see `ReloadWarnings`). The write was applied. Left out
             *     when none.
             */
            warnings?: components["schemas"]["CheckResult"][];
        };
        /** @description Start takes it with or without `weights`; ramp needs `weights`. */
        WeightsRequest: {
            /** @description The weight of each variant, by name. */
            weights?: {
                [key: string]: number;
            };
        };
        ConcludeRequest: {
            /** @description The variant to ship. */
            ship: string;
        };
        ReplayRequest: {
            suite: string;
            /** @description The phase to replay; the current one when left out. */
            phase?: number;
            /** @default 50 */
            sample: number;
        };
        /**
         * @description Give weight or settings, or both. `weight` replaces the variant's
         *     weight. `settings` is a JSON merge patch on the variant's own
         *     settings: a field given replaces that field, a field set to null is
         *     removed, and a field left out stays.
         */
        VariantPatch: {
            weight?: number;
            settings?: components["schemas"]["Settings"];
        };
        PostOutcomesRequest: {
            outcomes: components["schemas"]["OutcomeInput"][];
        };
        /** @description One outcome to store. Name exactly one of unit, tenant, entity and call_id. */
        OutcomeInput: {
            name: string;
            unit?: string;
            tenant?: string;
            entity?: string;
            call_id?: string;
            /** @default 1 */
            value: number;
            /**
             * Format: date-time
             * @description When it happened.
             */
            at?: string;
            external_id?: string;
        };
        CacheHint: {
            /** @description 0 means the vendor's default. */
            ttl_seconds?: number;
        };
        ContentPart: {
            type: components["schemas"]["PartType"];
            text?: string;
            /** @description A URL or a data URI. */
            image_url?: string;
            /** @description The document of a `document` part, such as a PDF. A URL or a data URI. */
            document_url?: string;
            /** @description The document's file name, when the caller gives one. */
            filename?: string;
            tool_call_id?: string;
            /** @description The vendor's thinking signature, passed back unchanged. */
            signature?: string;
            cache?: components["schemas"]["CacheHint"];
            /** @description A part type bobr does not model; passed through to a vendor of the same format only. */
            raw?: unknown;
        };
        ToolCall: {
            id: string;
            name: string;
            /** @description The arguments as JSON. */
            arguments: unknown;
        };
        /**
         * @description One fragment of a streamed tool call. `index` says which call of the
         *     response it belongs to; `id` and `name` come on the first fragment of a
         *     call only. The `arguments` fragments of one index, joined in order, are
         *     the call's arguments as JSON.
         */
        ToolCallDelta: {
            index: number;
            id?: string;
            name?: string;
            /** @description A fragment of the arguments' JSON text; not valid JSON on its own. */
            arguments?: string;
        };
        Message: {
            role: components["schemas"]["Role"];
            content?: components["schemas"]["ContentPart"][];
            tool_calls?: components["schemas"]["ToolCall"][];
            tool_call_id?: string;
            /** @description A tool message whose result reports a failure. */
            is_error?: boolean;
        };
        Tool: {
            name: string;
            description?: string;
            /** @description JSON Schema of the arguments. */
            schema?: Record<string, never>;
            /** @description The vendor must keep the arguments to the schema. */
            strict?: boolean;
            cache?: components["schemas"]["CacheHint"];
        };
        ToolChoice: {
            /** @enum {string} */
            mode: "auto" | "none" | "required" | "tool";
            /** @description The tool, when mode is "tool". */
            name?: string;
            /** @description At most one tool call per answer. */
            disable_parallel?: boolean;
        };
        ResponseFormat: {
            /** @enum {string} */
            type: "text" | "json_object" | "json_schema";
            name?: string;
            schema?: Record<string, never>;
            strict?: boolean;
        };
        /** @description The canonical chat request every inbound format is decoded into. */
        Request: {
            system?: components["schemas"]["ContentPart"][];
            messages: components["schemas"]["Message"][];
            tools?: components["schemas"]["Tool"][];
            tool_choice?: components["schemas"]["ToolChoice"];
            response_format?: components["schemas"]["ResponseFormat"];
            max_tokens?: number;
            temperature?: number;
            top_p?: number;
            stop?: string[];
            thinking?: components["schemas"]["ThinkingLevel"];
            stream?: boolean;
            prompt_cache_key?: string;
            session_id?: string;
            /**
             * @description The inbound format.
             * @enum {string}
             */
            format?: "openai" | "anthropic" | "native";
            /** @description The values that fill the bound prompt. */
            variables?: {
                [key: string]: string;
            };
            /** @description Inbound fields bobr does not model; an adapter of the same format passes them through. */
            extra?: {
                [key: string]: unknown;
            };
        };
        Usage: {
            /**
             * Format: int64
             * @description Not counting cache reads and writes.
             */
            input_tokens?: number;
            /** Format: int64 */
            cache_read_tokens?: number;
            /**
             * Format: int64
             * @description Cache writes with the short or default lifetime.
             */
            cache_write_tokens?: number;
            /**
             * Format: int64
             * @description Cache writes with the long lifetime; not counted in cache_write_tokens.
             */
            cache_write_long_tokens?: number;
            /**
             * Format: int64
             * @description Not counted again in output_tokens.
             */
            reasoning_tokens?: number;
            /** Format: int64 */
            output_tokens?: number;
            /** @description Units of work not billed by token, in the price's unit_kind. */
            units?: number;
            /** @description What `units` counts, as the price's `unit_kind`; absent for token usage. */
            unit_kind?: string;
            /** @description The cost the vendor reported, when it does. */
            vendor_cost_usd?: number;
            /**
             * @description The vendor's own usage object, as it sent it, kept so a class
             *     bobr does not count yet can be read later. Left out when it is
             *     larger than 4 KiB.
             */
            raw?: {
                [key: string]: unknown;
            };
            /**
             * Format: int64
             * @description Audio input tokens; part of input_tokens.
             */
            audio_input_tokens?: number;
            /**
             * Format: int64
             * @description Image input tokens; part of input_tokens.
             */
            image_input_tokens?: number;
            /**
             * Format: int64
             * @description Audio output tokens; part of output_tokens.
             */
            audio_output_tokens?: number;
            /**
             * Format: int64
             * @description Image output tokens; part of output_tokens.
             */
            image_output_tokens?: number;
            /** @description bobr counted this usage (units or tokens) itself because the vendor reported none; the cost is an estimate. */
            units_counted?: boolean;
            /**
             * @description Facts about the call that unit rules match on, such as `size` or
             *     `voice`. Set by adapters only, never from request text. At most 8
             *     keys; keys and values are at most 64 characters.
             */
            facts?: {
                [key: string]: string;
            };
        };
        /** @description The canonical chat response. */
        Response: {
            id: string;
            vendor_model: string;
            content?: components["schemas"]["ContentPart"][];
            tool_calls?: components["schemas"]["ToolCall"][];
            /** @enum {string} */
            finish_reason: "stop" | "length" | "tool_calls" | "content_filter";
            usage: components["schemas"]["Usage"];
            /**
             * @description The vendor format the answer came in, set by the adapter that read it.
             * @enum {string}
             */
            format?: "openai" | "anthropic";
            /**
             * @description Answer fields bobr does not model, as the vendor sent them (from an
             *     OpenAI-format vendor: `refusal`, `system_fingerprint`,
             *     `service_tier`). Only a route of the format `format` names writes
             *     them back to the caller.
             */
            extra?: {
                [key: string]: unknown;
            };
        };
        /** @description One piece of a streamed response. Tool call arguments arrive as fragments. */
        Chunk: {
            /** @description The response id; set on the first chunk at least. */
            id?: string;
            /** @description Set on the first chunk at least. */
            vendor_model?: string;
            content?: components["schemas"]["ContentPart"][];
            tool_calls?: components["schemas"]["ToolCallDelta"][];
            finish_reason?: string;
            usage?: components["schemas"]["Usage"];
        };
        EmbedRequest: {
            input: string[];
            dimensions?: number;
        };
        EmbedResponse: {
            vectors: number[][];
            usage: components["schemas"]["Usage"];
        };
        RerankRequest: {
            query: string;
            documents: string[];
            top_n?: number;
        };
        RerankResult: {
            /** @description The position of the document in the request. */
            index: number;
            score: number;
        };
        RerankResponse: {
            results: components["schemas"]["RerankResult"][];
            usage: components["schemas"]["Usage"];
        };
        /**
         * @description One ledger row - one vendor attempt, or one refused call with no attempt.
         *     Rows the server writes always carry the fields without a default. The
         *     first attempt's row `id` equals its `call_id`. A failed attempt the
         *     vendor billed (an empty or refused answer) carries its usage and its
         *     cost: `cost_source` is `none` when the attempt has no usage or no price.
         */
        CallRow: {
            /**
             * Format: uuid
             * @description UUIDv7, one per attempt.
             */
            id?: string;
            /**
             * Format: uuid
             * @description UUIDv7, shared by the attempts of one call.
             */
            call_id?: string;
            attempt?: number;
            project?: string;
            /** Format: date-time */
            started_at?: string;
            operation?: string;
            group?: string;
            variant?: string;
            type?: components["schemas"]["OperationType"];
            /** @description bobr's model name. */
            model?: string;
            /**
             * Format: int64
             * @description The version of the model object, which is the price-table version.
             */
            model_version?: number;
            vendor?: string;
            vendor_model?: string;
            /** @enum {string} */
            status?: "ok" | "error" | "refused";
            error_kind?: components["schemas"]["ErrorKind"];
            /**
             * @description The vendor's error message, cut to 500 characters (Unicode code
             *     points, not bytes). Never the request text, and empty when
             *     `sensitive` is true. With capture off for the call, a vendor's
             *     own message (an attempt with an `http_status`) is not kept, as it
             *     may quote the request: the row keeps `error_kind` and
             *     `http_status`. bobr's own errors (a refusal, a timeout, a network
             *     error) keep their text.
             */
            error_message?: string;
            http_status?: number;
            /** @description Why the answer ended (stop, length, tool_calls, content_filter); set on a successful chat attempt. */
            finish_reason?: string;
            /** @description The tier of the route this attempt ran at; 0 is the first. */
            tier?: number;
            /** @description True on an attempt that was not the first. */
            fell_back?: boolean;
            stream?: boolean;
            usage?: components["schemas"]["Usage"];
            cost_usd?: number;
            cost_source?: components["schemas"]["CostSource"];
            /** Format: int64 */
            latency_ms?: number;
            /**
             * Format: int64
             * @description Time to first chunk, streams only.
             */
            ttft_ms?: number;
            /**
             * @description What the response cache did for the call; on every row of the call.
             * @enum {string}
             */
            cache_status?: "off" | "hit" | "miss" | "partial" | "bypass" | "refresh";
            thinking_asked?: components["schemas"]["ThinkingLevel"];
            thinking_sent?: components["schemas"]["ThinkingLevel"];
            prompt_name?: string;
            /** Format: int64 */
            prompt_version?: number;
            tenant?: string;
            entity?: string;
            unit_key?: string;
            config_hash?: string;
            /** @description False for rows other apps post. */
            trusted?: boolean;
            /**
             * @description `gateway` for a call through the gateway, `ingest` for a row an app
             *     posted, `import` for a row from `bobr ledger import`, `playground`
             *     for a person's trial run through the gateway, `eval` for a call
             *     bobr's own eval runner made, `otel` for a row taken in from OTLP
             *     spans through `POST /otlp/v1/traces`.
             * @enum {string}
             */
            source?: "gateway" | "ingest" | "import" | "playground" | "eval" | "otel";
            /** @description Unique per project when set. */
            external_id?: string;
            sensitive?: boolean;
            /**
             * @description True only while the call's captured text is stored and has not
             *     expired: false when the capture failed to store or was removed.
             */
            has_capture?: boolean;
            /** @description Why the response cache answered as it did: set for off, bypass, refresh and miss; empty on a hit. */
            cache_reason?: string;
            /** @description On a cache hit, the `call_id` whose answer was served. */
            cache_hit_of?: string;
            /** @description On a cache hit, what that call cost. */
            saved_usd?: number;
            /**
             * Format: int64
             * @description The vendor prompt-cache plan in force; 0 for none.
             */
            cache_plan_id?: number;
            /**
             * @description `rerouted` (a spent budget moved the call off a vendor), `switched`
             *     (a spent budget moved the call to a cheaper model), `over` (every
             *     vendor was spent; the call went ahead), `blocked` (a hard budget
             *     refused the call) or `exempt` (a budget let the call through
             *     without counting it: its model is exempt until a date); absent for
             *     none. When several apply, blocked wins over over, which wins over
             *     switched, which wins over rerouted, which wins over exempt.
             * @enum {string}
             */
            budget_action?: "rerouted" | "switched" | "over" | "blocked" | "exempt";
            /** @description The budget behind `budget_action`. */
            budget_name?: string;
            /**
             * @description The lane of the route entry the attempt ran on; rows written before lanes read `sync`.
             * @enum {string}
             */
            lane?: "sync" | "flex" | "batch";
            /** @description The batch job the row belongs to. */
            job_id?: string;
            /** @description The `X-Bobr-Run` the call came with - the eval run or climb it belongs to. */
            run?: string;
            /** @description The caller named the variant instead of drawing one. */
            variant_forced?: boolean;
            /** @description The A/B experiment the variant was drawn for. */
            experiment?: string;
            /** @description The served model's family (the model spec's `family`). */
            family?: string;
            /** @description The served model's catalog identity (the model spec's `catalog`). */
            catalog_model?: string;
            /** @description 32 lowercase hex characters - the caller's W3C trace id, else the call id without dashes. */
            trace_id?: string;
            /** @description 16 lowercase hex characters - the caller's span id; absent when it sent none. */
            parent_span_id?: string;
            /** @description The `X-Bobr-Session` header, else the request's session id. */
            session_id?: string;
            /** @description The name of the key or person that made the call. */
            caller?: string;
            /**
             * @description Whose vendor key paid for the attempt - `operator` (the project's) or `tenant` (one the call's tenant stored).
             * @enum {string}
             */
            payer?: "operator" | "tenant";
            /** @description The tenant key the attempt went out with; absent for the operator's. */
            tenant_key_id?: string;
            /** @description The call's privacy requirement; absent for none. */
            privacy?: string;
            /** @description With `privacy` set, the attempt went to an entry that meets it. */
            privacy_met?: boolean;
            /** @description The model a tenant or the call picked; absent for none. */
            picked?: string;
            /** @description Embeddings - the dimensions asked for; 0 for none. */
            dimensions?: number;
            /**
             * @description How a JSON output request was sent: `json_schema` (the vendor's own
             *     JSON schema), `json_object`, or `tool` (a forced tool); absent when
             *     no JSON output was asked.
             * @enum {string}
             */
            schema_mode?: "json_schema" | "json_object" | "tool";
            /**
             * @description The thinking level the request asked, after the prompt fill,
             *     whether or not the registry replaced it; absent when it asked
             *     none. `thinking_asked` is the level the call ran with.
             */
            thinking_caller?: components["schemas"]["ThinkingLevel"];
        };
        /** @description The stored texts of one call, as the server holds them. The API returns them as CaptureText. */
        Capture: {
            /** Format: uuid */
            call_id: string;
            project: string;
            /** @description The call's or span's operation, empty for none. Marking it sensitive deletes the capture. */
            operation: string;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            expires_at: string;
            request: string;
            response: string;
        };
        /** @description An API key as listed. The key itself is shown once, at creation. */
        APIKey: {
            id: string;
            project: string;
            name: string;
            role: components["schemas"]["Role4Key"];
            /** @description The first 12 characters of the key. */
            prefix: string;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            revoked_at?: string;
            /** @description The tenant the key is bound to; absent when it is not bound. */
            tenant?: string;
            /** @description What the key may do beyond its role. */
            grants?: string[];
        };
        /** @description The one config a call runs with. */
        Resolved: {
            operation: string;
            group: string;
            variant: string;
            type: components["schemas"]["OperationType"];
            sensitive: boolean;
            settings: components["schemas"]["Settings"];
            model_name: string;
            /** Format: int64 */
            model_version: number;
            /** @description The bound prompt, expanded. */
            prompt?: components["schemas"]["ResolvedPrompt"];
            model: components["schemas"]["ModelSpec"];
            config_hash: string;
            /** @description The lane the config runs on - `flex` or `batch`; absent for sync. */
            lane?: string;
            /** @description Every vendor the model's route names, by vendor name. */
            vendors?: {
                [key: string]: components["schemas"]["VendorEndpoint"];
            };
            /** @description The A/B experiment the variant was drawn for. Not in `config_hash`. */
            experiment?: string;
            /**
             * @description An SDK never calls a vendor directly for this config, even while
             *     the gateway is down: a hard budget or a privacy rule would not hold
             *     there. Not in `config_hash`.
             */
            no_direct_fallback?: boolean;
            /** @description Set when a spent budget moved the call to a cheaper model. Not in `config_hash`. */
            budget_switch?: components["schemas"]["BudgetSwitch"];
            /** @description The privacy requirement the call runs with; absent when it has none. */
            privacy?: components["schemas"]["PrivacyNeed"];
            /** @description The model a pick chose; absent when none did. */
            picked?: string;
            /** @description The route entries left out of the call's route, and why. */
            dropped?: components["schemas"]["RouteDrop"][];
        };
        /** @description Where a vendor's API is and how to call it. Never the key reference or the headers. */
        VendorEndpoint: {
            /**
             * @description The API format the vendor speaks: `openai` or `anthropic` in this
             *     release; later releases add adapters. A client must accept a value
             *     it does not know.
             */
            adapter: string;
            /** Format: uri */
            base_url: string;
            /**
             * @description The header that carries the vendor key. Absent means the adapter's
             *     default: `Authorization: Bearer <key>` for openai,
             *     `x-api-key: <key>` for anthropic. Set sends `<key_header>: <key>`.
             */
            key_header?: string;
            /**
             * @description The request field for the output token limit. Absent means
             *     `max_tokens`; the only other value is `max_completion_tokens`, for
             *     the openai adapter only.
             * @enum {string}
             */
            max_tokens_field?: "max_completion_tokens";
        };
        /** @description Who is making the request. */
        Principal: {
            project: string;
            /** @description Key name or user email. */
            name: string;
            /** @enum {string} */
            kind: "key" | "user";
            role: components["schemas"]["Role4Key"];
            /** @description The tenant the key is bound to; absent when it is not bound. */
            tenant?: string;
            /** @description What the key may do beyond its role. */
            grants?: string[];
        };
        /**
         * @description One version of a prompt, the spec of a `prompt` object. A text prompt
         *     has `text`; a chat prompt has `messages`. Templates are stored with
         *     `\n` line endings. Without `variables`, every variable the template
         *     uses is required; with it, it must declare every one.
         */
        PromptSpec: {
            /** @enum {string} */
            type: "text" | "chat";
            /** @description The template of a text prompt. */
            text?: string;
            /** @description The messages of a chat prompt, 1 to 100. */
            messages?: components["schemas"]["PromptMessage"][];
            variables?: components["schemas"]["PromptVariable"][];
            /** @description Sample inputs. */
            examples?: components["schemas"]["PromptExample"][];
            description?: string;
            tags?: string[];
            /** @description Opaque JSON of at most 16 KiB that travels with the version. The gateway never routes on it. */
            config?: unknown;
        };
        /** @description One message of a chat prompt, or a placeholder for messages the caller sends, which has no role or content. */
        PromptMessage: {
            /** @enum {string} */
            role?: "system" | "user" | "assistant";
            content?: string;
            placeholder?: string;
        };
        PromptVariable: {
            name: string;
            /** @description Absent means true. A required variable takes no default. */
            required?: boolean;
            default?: string;
            description?: string;
        };
        PromptExample: {
            name: string;
            variables: {
                [key: string]: string;
            };
        };
        /** @description The spec of a `prompt_labels` object, the version each label of a prompt names. */
        PromptLabelsSpec: {
            labels: {
                [key: string]: number;
            } | null;
        };
        /** @description The prompt rules of a project. Only `admin` changes them. */
        PromptSettings: {
            /** @description Labels whose moves need `admin`. Absent means `["production"]`. */
            protected_labels?: string[];
            /** @description Prompts only `admin` may write, by name or by a prefix ending in "/". */
            locked?: string[];
        };
        /** @description One prompt version with its includes expanded. */
        ResolvedPrompt: {
            name: string;
            /**
             * Format: int64
             * @description 0 for a draft.
             */
            version: number;
            /** @description The label asked; absent when a version was pinned. */
            label?: string;
            /** @enum {string} */
            type: "text" | "chat";
            text?: string;
            messages?: components["schemas"]["PromptMessage"][];
            /** @description The variables of the whole expanded template. */
            variables: components["schemas"]["PromptVariable"][] | null;
            includes?: components["schemas"]["PromptVersionRef"][];
            /** @description 16 hex characters of the SHA-256 of the type, text, messages and variables. */
            hash: string;
        };
        PromptVersionRef: {
            name: string;
            /** Format: int64 */
            version: number;
        };
        /** @description One promotion check's answer. */
        CheckResult: {
            name: string;
            ok: boolean;
            message?: string;
            /** @description A failed advisory result is shown and never refuses a move. */
            advisory?: boolean;
        };
        /** @description What the calls of one prompt version did. */
        PromptVersionStats: {
            /** Format: int64 */
            version: number;
            /** Format: int64 */
            calls: number;
            /** Format: int64 */
            refused: number;
            /** Format: int64 */
            errors: number;
            cost_usd: number;
            /** Format: int64 */
            p50_ms: number;
            /** Format: int64 */
            p95_ms: number;
            mean_input_tokens: number;
            mean_output_tokens: number;
        };
        /**
         * @description How much of an operation's input the vendor's prompt cache reads:
         *     `hot` and `warm` from the project's shares, `cold` below them, `none`
         *     when its vendors have no prompt cache or its prompts are under the
         *     minimum, `unknown` under 50 calls in 7 days.
         * @enum {string}
         */
        CacheTier: "hot" | "warm" | "cold" | "none" | "unknown";
        /**
         * @description Why a call read less of the vendor's prompt cache than it could have, or `hit`.
         * @enum {string}
         */
        CacheMissCause: "first_call" | "expired" | "in_flight" | "other_vendor" | "other_replica" | "below_minimum" | "prefix_changed" | "no_cache" | "hit";
        /** @enum {string} */
        CacheAlertType: "cache.below_prediction" | "cache.tier_changed" | "cache.plan_changed" | "cache.plan_reverted";
        /**
         * @description How a vendor's own prompt cache behaves, for cache prediction. Unset on
         *     a route vendor means the defaults of the vendor's adapter. It is apart
         *     from `capabilities.prompt_cache`, which only says whether the model
         *     caches at all.
         */
        PromptCacheRules: {
            /**
             * @description `auto` caches every block of a finished prompt, `breakpoints` only
             *     at marked positions, `none` nothing.
             * @enum {string}
             */
            mode: "auto" | "breakpoints" | "none";
            /** @description The granularity in auto mode, in tokens. */
            block_tokens?: number;
            /** @description The shortest prefix the vendor caches, in tokens. */
            min_tokens?: number;
            /** @description How long the vendor keeps an entry by default. */
            ttl_seconds?: number;
            /** @description The vendor's longer lifetime, priced as `cache_write_long`; 0 or at least `ttl_seconds`. 0 means none. */
            long_ttl_seconds?: number;
            /** @description The most marked positions a call may send, in breakpoint mode. */
            max_breakpoints?: number;
            /** @description How many blocks before a marked position the vendor looks for an entry, in breakpoint mode. */
            lookback_blocks?: number;
            /**
             * @description When a new entry can be read by the next call; empty means `end`.
             * @enum {string}
             */
            readable_at?: "end" | "first_byte";
            /**
             * @description How a caller keeps calls on one cache: `prompt_cache_key` (the body
             *     field), `header:<name>` (the key in that header too, a name of 1 to
             *     64 HTTP token characters) or `none`. Empty means none. The header
             *     may not be `Authorization`, `x-api-key`, `api-key`, `Host`,
             *     `Content-Length` or an `X-Bobr-*` header, in any case.
             */
            affinity?: string;
            /** @description Calls a minute per affinity key above which the vendor spreads them. 0 means none. */
            overflow_rpm?: number;
        };
        /** @description What bobr does to an operation variant's calls for the vendor's prompt cache. */
        CachePlan: {
            /**
             * @description The lifetime class of the entries the plan marks; empty means short.
             * @enum {string}
             */
            ttl?: "short" | "long";
            /**
             * @description Where the plan marks the prompt: `tools`, `system`, or `message:N`
             *     with N from 1 to 1000 counted from the start, or -1 to -1000 from
             *     the end. None twice.
             */
            breakpoints?: string[];
            /**
             * @description What keeps calls on one vendor cache; empty means none.
             * @enum {string}
             */
            affinity?: "none" | "signature" | "tenant" | "entity" | "session";
            /** @description 0 or 1 means no split; k spreads one affinity key over k sub-keys. */
            affinity_split: number;
            /** @description Shown, never chosen by bobr; on when the operation sets `hold_ms`. */
            warm_first?: boolean;
        };
        /** @description One row of the levers table a plan was chosen from. */
        CacheLeverResult: {
            /** @enum {string} */
            lever: "ttl" | "breakpoints" | "affinity" | "affinity_split" | "warm_first";
            value: string;
            read_share: number;
            /** @description The simulated input cost a day, in USD. */
            usd_day: number;
        };
        /** @description One plan of an operation variant, active or ended. */
        CachePlanRecord: {
            /** Format: int64 */
            id: number;
            project: string;
            operation: string;
            variant: string;
            plan: components["schemas"]["CachePlan"];
            expected_read_share: number;
            saving_usd_day: number;
            levers: components["schemas"]["CacheLeverResult"][];
            reason: string;
            active: boolean;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            ended_at?: string;
            /** @enum {string} */
            end_reason?: "replaced" | "reverted" | "off";
        };
        /** @description A vendor model's fitted cache, from a window of recorded calls. */
        CacheCalibration: {
            /** Format: int64 */
            id: number;
            project: string;
            vendor: string;
            vendor_model: string;
            /** @description The fitted number of cache replicas. */
            replicas: number;
            /** @description The fitted share of calls with one affinity key that reach the same replica. */
            stickiness: number;
            /** @description How far the fit's predicted read share is from the achieved one. */
            error: number;
            /** Format: int64 */
            calls: number;
            /** Format: date-time */
            window_start: string;
            /** Format: date-time */
            window_end: string;
            /** Format: date-time */
            computed_at: string;
        };
        /** @description One lane's predicted share of a run's input read from the vendor's cache. */
        LanePrediction: {
            /** @enum {string} */
            lane: "sync" | "flex" | "batch";
            calls: number;
            read_share: number;
            write_share: number;
            /** Format: int64 */
            prompt_tokens: number;
            /** Format: int64 */
            read_tokens: number;
            /** Format: int64 */
            write_tokens: number;
            /** @description Null when the price table has no price for this lane. */
            input_cost_usd: number | null;
            /** @description The batch factor is the 0.5 default. */
            estimate: boolean;
        };
        /** @description One cache alert event, at most one per project, type, operation, variant, vendor and day. */
        CacheAlert: {
            /** Format: int64 */
            id: number;
            project: string;
            type: components["schemas"]["CacheAlertType"];
            operation: string;
            variant: string;
            /** @description The vendor the event is about, empty for an event that is not per vendor, such as cache.tier_changed. */
            vendor: string;
            /**
             * Format: date-time
             * @description The UTC day, at midnight.
             */
            day: string;
            /** @description The notification's data. Never text, keys or headers. */
            body: {
                [key: string]: unknown;
            };
            /** Format: date-time */
            created_at: string;
            /** @description What each channel answered, by channel name. */
            delivered: {
                [key: string]: components["schemas"]["CacheAlertDelivery"];
            };
        };
        CacheAlertDelivery: {
            /** @enum {string} */
            state: "sent" | "not_found" | "failed";
            error?: string;
            /** Format: date-time */
            at: string;
        };
        /** @description The response cache's numbers per operation over a window. */
        CacheStats: {
            /** Format: date-time */
            since: string;
            /** Format: date-time */
            until: string;
            operations: components["schemas"]["CacheOperationStats"][];
        };
        CacheOperationStats: {
            operation: string;
            /** Format: int64 */
            calls: number;
            /** @description Calls per cache status (`off`, `hit`, `miss`, `partial`, `bypass`, `refresh`). */
            statuses: {
                [key: string]: number;
            };
            /** @description Hits over hits, misses and refreshes; 0 when there are none. */
            hit_rate: number;
            /** @description Bypassed calls per reason. */
            bypass_reasons: {
                [key: string]: number;
            };
            saved_usd: number;
            /** Format: int64 */
            saved_ms: number;
            /** Format: int64 */
            entries: number;
            /** Format: int64 */
            bytes: number;
        };
        CachePurgeResult: {
            /**
             * Format: int64
             * @description The entries deleted, or on a dry run the entries that would be.
             */
            deleted: number;
            /**
             * Format: int64
             * @description The purge's change row, of kind `cache`; 0 on a dry run.
             */
            change_id: number;
        };
        CacheReport: {
            rows: components["schemas"]["CacheReportRow"][];
        };
        /**
         * @description One operation, variant and vendor summed over the window: the shares of
         *     input tokens read from or written to the vendor's cache, as predicted,
         *     modeled and achieved. A null share is not computed yet.
         */
        CacheReportRow: {
            operation: string;
            variant: string;
            vendor: string;
            vendor_model: string;
            /** Format: int64 */
            calls: number;
            predicted_read: number | null;
            predicted_write: number | null;
            modeled_read: number | null;
            achieved_read: number | null;
            achieved_write: number | null;
            tier: components["schemas"]["CacheTier"];
            /** @description How far predictions were from what was achieved over the last 30 days. */
            error_30d: number | null;
            /** Format: int64 */
            plan_id: number;
            /** Format: int64 */
            calibration_id: number;
            /**
             * Format: date-time
             * @description When the newest row was computed; reports show its age.
             */
            computed_at: string | null;
        };
        CacheRefreshResult: {
            /** @description Prediction rows written. */
            rows: number;
            /** @description Alerts raised. */
            alerts: number;
        };
        CacheSimulateResult: {
            /**
             * Format: int64
             * @description The recorded calls replayed.
             */
            calls: number;
            baseline: components["schemas"]["CacheSimulatedRun"];
            /** @description One run per plan asked for, in the same order. */
            plans: components["schemas"]["CacheSimulatedRun"][];
        };
        CacheSimulatedRun: {
            plan?: components["schemas"]["CachePlan"];
            read_share: number;
            write_share: number;
            input_cost_usd_day: number;
            /** Format: int64 */
            added_wait_ms: number;
        };
        /** @description One call's cache outcome, with positions and counts, never text. */
        CacheExplanation: {
            call_id: string;
            response_cache: components["schemas"]["ResponseCacheExplanation"];
            prompt_cache?: components["schemas"]["PromptCacheExplanation"];
        };
        ResponseCacheExplanation: {
            /** @enum {string} */
            status: "off" | "hit" | "miss" | "partial" | "bypass" | "refresh";
            reason?: string;
            nearest?: components["schemas"]["CacheNearestEntry"];
        };
        /** @description The stored entry nearest a missed call in its scope, operation and variant. */
        CacheNearestEntry: {
            source_call_id: string;
            /** Format: date-time */
            stored_at: string;
            /** @description The parts of the request that differ. */
            differs: ("system" | "messages" | "parameters" | "extra" | "model")[];
        };
        PromptCacheExplanation: {
            vendor: string;
            /**
             * Format: int64
             * @description What the vendor reported reading from its cache.
             */
            read_tokens: number;
            /**
             * Format: int64
             * @description What the model of the vendor's cache says the call could have read.
             */
            modeled_tokens: number;
            /** @description The previous successful call that shares the longest prefix with this one. A call whose prompt-cache entry this one could still have read (same vendor, readable and not expired, sharing at least the vendor's minimum) comes before any other. */
            previous_call_id?: string;
            /** Format: int64 */
            shared_tokens: number;
            /** @description The byte offset where the two prompts part ways; -1 when they do not. */
            first_difference: number;
            cause: components["schemas"]["CacheMissCause"];
        };
        /** @description What to purge. Set exactly one of `operation`, `tenant` and `all`. */
        CachePurgeRequest: {
            /** @description Every entry of this operation. */
            operation?: string;
            /** @description Every entry of this tenant, in every operation, and every shared entry whose answer came from this tenant's call. */
            tenant?: string;
            /** @description Every entry of the project. */
            all?: boolean;
        };
        /** @description The window to recompute; each field left out means its default. */
        CacheWindowRequest: {
            /** @description Only this operation; left out, every operation. */
            operation?: string;
            /**
             * Format: date-time
             * @description An RFC 3339 time; the window starts at it.
             */
            since?: string;
            /**
             * Format: date-time
             * @description An RFC 3339 time; the window ends before it.
             */
            until?: string;
        };
        /** @description Plans to replay on a window of an operation variant's recorded calls. */
        CacheSimulateRequest: {
            operation: string;
            /** @description Left out, the operation's every variant. */
            variant?: string;
            /**
             * Format: date-time
             * @description An RFC 3339 time.
             */
            since?: string;
            /**
             * Format: date-time
             * @description An RFC 3339 time.
             */
            until?: string;
            plans: components["schemas"]["CachePlan"][];
        };
        CachePlansComputeRequest: {
            operation: string;
            /** @description Left out, every variant of the operation. */
            variant?: string;
        };
        CacheCalibrateRequest: {
            /** @description Only this vendor; left out, every vendor of the project. */
            vendor?: string;
            /**
             * Format: date-time
             * @description An RFC 3339 time.
             */
            since?: string;
            /**
             * Format: date-time
             * @description An RFC 3339 time.
             */
            until?: string;
        };
        /** @description A run to predict, lane by lane, before it is sent. */
        CachePredictRequest: {
            operation: string;
            variant?: string;
            requests: components["schemas"]["Request"][];
            lanes: ("sync" | "flex" | "batch")[];
        };
        Error: {
            error: {
                /**
                 * @description unauthorized (401), forbidden (403), not_found (404), invalid (400, 413),
                 *     conflict (409), no_change (200, with "changed": false), internal (500),
                 *     unavailable (503: with Retry-After 1, bobr cannot check keys right
                 *     now; without it, the call's operation is stored in a form this
                 *     server cannot read).
                 *     Call routes only: vendor_error (with `kind`; its status follows the
                 *     kind, as `VendorFailed` lists), limited (503: bobr holds too many
                 *     request bodies), canceled (499), loop (508: the call passed through
                 *     more than 2 bobr gateways), budget_exceeded (429 on a call a budget
                 *     refused; 409 when a job's cost cap refuses its start), rate_limited (429 on
                 *     a call a rate limit refused: its bucket is full and the call could not wait;
                 *     with Retry-After and x-should-retry: true), privacy_unmet (400: no route entry meets the
                 *     call's privacy requirement), pick_not_allowed (the model the
                 *     call or its tenant picked is not one it may pick),
                 *     tenant_key_required (the call needs a key its tenant stored, and
                 *     there is none), tenant_key_rejected (the vendor refused the
                 *     tenant's key).
                 *     Batch routes: batch_refused (400: a job, file or plan names an
                 *     operation that says `no_batch`).
                 *     check_failed (409: a promotion check failed; `checks` lists every check).
                 *     Observability routes only: channel_failed (502: a notification
                 *     channel did not take the test notification).
                 * @enum {string}
                 */
                code: "unauthorized" | "forbidden" | "not_found" | "invalid" | "conflict" | "no_change" | "internal" | "unavailable" | "vendor_error" | "limited" | "canceled" | "loop" | "budget_exceeded" | "rate_limited" | "privacy_unmet" | "pick_not_allowed" | "tenant_key_required" | "tenant_key_rejected" | "batch_refused" | "check_failed" | "channel_failed";
                message: string;
                kind?: components["schemas"]["ErrorKind"];
                /** @description With code `check_failed`, every check of the refused move. */
                checks?: components["schemas"]["CheckResult"][];
            };
        };
        Health: {
            ok: boolean;
            /**
             * @description How the web app signs in: `oidc` (OpenID Connect, `/auth/*`) when
             *     the server has `BOBR_OIDC_ISSUER`, else `key` (an API key sent as
             *     `Authorization: Bearer <key>`).
             * @enum {string}
             */
            sign_in: "oidc" | "key";
        };
        Status: {
            ready: boolean;
            version: string;
            project: string;
            /** Format: int64 */
            last_change_id: number;
            /**
             * @description Each stored object of the project this server cannot decode, such
             *     as one a newer version wrote, as `<kind> <name>: <error>`. The
             *     server serves the project without them, failing closed: a call to
             *     a skipped operation answers 503 `unavailable`, and while a group,
             *     override or settings object is skipped every call of the project
             *     is sensitive, so none is captured. Empty when there is none.
             */
            skipped_objects: string[];
        };
        CreateProjectRequest: {
            name: string;
        };
        CreateProjectResponse: {
            project: string;
            /** @description The first admin key, shown once. */
            key: string;
            warnings?: components["schemas"]["ReloadWarnings"];
        };
        PutObjectRequest: {
            /** @description The spec for the kind in the path. */
            spec: Record<string, never>;
            /**
             * Format: int64
             * @description Write only if the stored version is this; 0 means the object must not exist.
             */
            expected_version?: number;
        };
        PatchObjectRequest: {
            /** @description A JSON merge patch (RFC 7396) of the spec for the kind in the path. */
            patch: Record<string, never>;
            /**
             * Format: int64
             * @description Write only if the stored version is this.
             */
            expected_version?: number;
        };
        WriteResult: {
            object: components["schemas"]["Object"];
            change: components["schemas"]["Change"];
            /**
             * @description The failed checks of an advisory eval gate, and `registry_reload` when this process could not
             *     reload the registry after the write: it serves the old registry, and its exporters send no
             *     text, until a reload succeeds (the poll tries every 2 seconds). The write was applied. Left
             *     out when none.
             */
            warnings?: components["schemas"]["CheckResult"][];
        };
        /**
         * @description `registry_reload` when this process could not reload the registry after the write: it serves
         *     the old registry, and its exporters send no text, until a reload succeeds (the poll tries every
         *     2 seconds). The write was applied. Left out when none.
         */
        ReloadWarnings: components["schemas"]["CheckResult"][];
        /**
         * @description The answer to a dry run of a key create or revoke: the change the write
         *     would make, with `id` 0. Nothing was written.
         */
        DryRunResult: {
            change: components["schemas"]["Change"];
        };
        /**
         * @description The new spec equals the stored one; nothing was written. `object` is the stored object.
         *     On a revert whose object is already deleted, `object` is a `DeletedObject`.
         */
        NoChange: {
            /** @constant */
            changed: false;
            object?: components["schemas"]["Object"] | components["schemas"]["DeletedObject"];
            error: {
                /** @constant */
                code: "no_change";
                message: string;
            };
        };
        /** @description One document of the YAML stream that export writes and apply reads. */
        ExportDocument: {
            kind: components["schemas"]["ObjectKind"];
            name: string;
            spec: Record<string, never>;
        };
        CreateKeyRequest: {
            name: string;
            role: components["schemas"]["Role4Key"];
            /** @description Binds the key to this tenant, so it acts only for it. Absent leaves it unbound. */
            tenant?: string;
            /** @description What the key may do beyond its role; call and change keys only. */
            grants?: string[];
        };
        CreateKeyResponse: {
            /** @description The key, shown this one time. */
            key: string;
            api_key: components["schemas"]["APIKey"];
            warnings?: components["schemas"]["ReloadWarnings"];
        };
        PutSecretRequest: {
            value: string;
        };
        /**
         * @description The answer to a secret write. `vendors` names each vendor whose
         *     `key_ref` is the secret, sorted, and is empty when none is.
         */
        PutSecretResult: {
            vendors: string[];
            /**
             * @description Set when no vendor's `key_ref` is the secret but a vendor has the
             *     secret's name: its `key_ref` is empty, so it sends no key, or names
             *     another secret. The CLI prints it. Left out otherwise.
             */
            warning?: string;
            /** @description On a dry run only, the change the write would make, with `id` 0. */
            change?: components["schemas"]["Change"];
            warnings?: components["schemas"]["ReloadWarnings"];
        };
        /** @description A secret as listed. Its value is never shown. */
        SecretInfo: {
            name: string;
            /** Format: date-time */
            updated_at: string;
        };
        SecretList: {
            secrets: components["schemas"]["SecretInfo"][];
        };
        /**
         * @description The change of a secret delete, or on a dry run the change it would
         *     make, with `id` 0.
         */
        SecretDeleteResult: {
            change: components["schemas"]["Change"];
            warnings?: components["schemas"]["ReloadWarnings"];
        };
        CallList: {
            calls: components["schemas"]["CallRow"][];
            /** @description Pass as `cursor` for the next page; empty on the last page. */
            next_cursor: string;
        };
        /** @description Every ledger row of one call. */
        CallDetail: {
            /** Format: uuid */
            call_id: string;
            /** @description The rows that share `call_id`, in attempt order. */
            attempts: components["schemas"]["CallRow"][];
        };
        ChangeList: {
            changes: components["schemas"]["Change"][];
            /** @description Pass as `cursor` for the next page; empty on the last page. */
            next_cursor: string;
        };
        CaptureText: {
            request: string;
            response: string;
            /** @description true when a text was cut to the capture size limit; the start was kept */
            truncated: boolean;
        };
        SpendReport: {
            rows: components["schemas"]["SpendRow"][];
            total: components["schemas"]["SpendTotal"];
        };
        /**
         * @description Sums over every row the filter keeps; `calls` and `unpriced_calls`
         *     count each call once, so they can be less than the sum of the rows.
         *     The fields are those of a SpendRow, without `key`, `day` and `others`.
         */
        SpendTotal: {
            /**
             * Format: int64
             * @description Distinct calls (call ids).
             */
            calls: number;
            cost_usd: number;
            /** @description The cost of the attempts whose status is not ok, billed failures and fallbacks included. */
            wasted_cost_usd: number;
            /**
             * Format: int64
             * @description Calls with no cost although they ran: usage that no price covers, or a successful call that reported no usage.
             */
            unpriced_calls: number;
            /** Format: int64 */
            input_tokens: number;
            /** Format: int64 */
            cache_read_tokens: number;
            /** Format: int64 */
            cache_write_tokens: number;
            /** Format: int64 */
            cache_write_long_tokens: number;
            /** Format: int64 */
            reasoning_tokens: number;
            /** Format: int64 */
            output_tokens: number;
            /**
             * Format: int64
             * @description Rows whose status is not ok.
             */
            errors: number;
        };
        SpendRow: {
            /** @description The value of the `by` dimension. */
            key: string;
            /**
             * Format: date
             * @description The UTC date as YYYY-MM-DD, with `interval=day` only.
             */
            day?: string;
            /** @description True on the row that sums every key past `limit`; its `key` is empty. */
            others?: boolean;
            /**
             * Format: int64
             * @description Distinct calls (call ids).
             */
            calls: number;
            cost_usd: number;
            /** @description The cost of the attempts whose status is not ok, billed failures and fallbacks included. */
            wasted_cost_usd: number;
            /**
             * Format: int64
             * @description Calls with no cost although they ran: usage that no price covers, or a successful call that reported no usage. Each has an attempt of cost source `none`, counted as 0 USD; a cache hit is not one.
             */
            unpriced_calls: number;
            /** Format: int64 */
            input_tokens: number;
            /** Format: int64 */
            cache_read_tokens: number;
            /** Format: int64 */
            cache_write_tokens: number;
            /** Format: int64 */
            cache_write_long_tokens: number;
            /** Format: int64 */
            reasoning_tokens: number;
            /** Format: int64 */
            output_tokens: number;
            /**
             * Format: int64
             * @description Rows whose status is not ok: failed attempts, not failed calls, so
             *     `errors` over `calls` is not an error rate.
             */
            errors: number;
        };
        NativeCallRequest: {
            operation: string;
            /**
             * @description The model to run when the registry does not know `operation`. A
             *     model's alias, in any case, stands for that model, and `@<level>`
             *     after it (none, minimal, low, medium, high, max) sets the thinking
             *     level when `request` names none; any other suffix is 400
             *     `invalid`. The rows record the model, not the alias.
             */
            model?: string;
            request: components["schemas"]["Request"];
            tenant?: string;
            entity?: string;
            unit?: string;
            /**
             * Format: int64
             * @description At most 10 minutes. 0 or absent means `X-Bobr-Deadline-Ms`, or 10 minutes without it.
             */
            deadline_ms?: number;
            /** @description As `X-Bobr-Variant`; both set and different is 400. */
            variant?: string;
            /** @description As `X-Bobr-Run`; both set and different is 400. */
            run?: string;
            /**
             * @description Merged last, after the scope overrides. Needs a run tag (400
             *     without) and a key with role `change` or `admin` (403 without).
             *     The rows' `config_hash` covers it.
             */
            settings?: components["schemas"]["Settings"];
            /** @description Fills the bound prompt; not with `request.variables`. */
            variables?: {
                [key: string]: string | number | boolean;
            };
            /** @description As `X-Bobr-Pick`. */
            pick?: string;
            /** @description As `X-Bobr-Privacy`, the call's own privacy requirement. */
            privacy?: components["schemas"]["PrivacyNeed"];
        };
        NativeCallResponse: {
            /** Format: uuid */
            call_id: string;
            response: components["schemas"]["Response"];
            vendor: string;
            model: string;
            variant: string;
            cost_usd: number;
            /** @description Every attempt of the call in order; on a cache hit, the one hit row. */
            attempts: components["schemas"]["NativeAttempt"][];
        };
        /** @description One ledger row of a native call. */
        NativeAttempt: {
            /** @description 1-based. */
            attempt: number;
            vendor: string;
            vendor_model: string;
            /** @description 0-based index of the route tier the attempt ran in. */
            tier: number;
            /** @enum {string} */
            status: "ok" | "error" | "refused";
            error_kind?: components["schemas"]["ErrorKind"];
            http_status?: number;
            /** Format: int64 */
            latency_ms: number;
            /** @description The row's usage, without `raw`. */
            usage: components["schemas"]["Usage"];
            cost_usd: number;
            cost_source: components["schemas"]["CostSource"];
            /** @description True on an attempt that was not the first. */
            fell_back: boolean;
            schema_mode?: string;
            /**
             * @description Whose vendor key paid for the attempt - `operator` (the project's) or `tenant` (one the call's tenant stored).
             * @enum {string}
             */
            payer?: "operator" | "tenant";
            /** @description The tenant key the attempt went out with; absent for the operator's. */
            tenant_key_id?: string;
        };
        RerankCallRequest: {
            model?: string;
            query: string;
            documents: string[];
            top_n?: number;
        };
        /** @description The answer of POST /v2/rerank, in Cohere's v2 rerank shape. */
        CohereRerankResponse: {
            /**
             * Format: uuid
             * @description The call id.
             */
            id: string;
            results: {
                /** @description The position of the document in the request. */
                index: number;
                relevance_score: number;
            }[];
            meta: {
                /**
                 * @description Set when the call's units are above 0. The OpenAI-format adapter counts a call as 1 when the
                 *     vendor reports none.
                 */
                billed_units?: {
                    search_units: number;
                };
            };
        };
        LedgerCallsRequest: {
            calls: components["schemas"]["CallRow"][];
        };
        LedgerWriteResult: {
            inserted: number;
            /** @description Rows whose id already existed in the instance, in any project, or whose external_id already existed in the project. */
            skipped: number;
        };
        ABArchiveImportResult: {
            experiments: {
                inserted: number;
                updated: number;
                unchanged: number;
            };
            readouts: components["schemas"]["ABArchiveRowCounts"];
            assignments: components["schemas"]["ABArchiveRowCounts"];
            dry_run: boolean;
            /** @description On a dry run, the experiments readouts or assignments name that neither the archive nor the body holds. */
            unknown_experiments?: string[];
        };
        ABArchiveRowCounts: {
            inserted: number;
            /** @description Rows whose external_id the project's archive already held. */
            skipped: number;
        };
        ABArchivePage: {
            experiments: components["schemas"]["ABArchiveSummary"][];
            /** @description Every archived experiment the filters match, across pages. */
            total: number;
            /** @description The cursor of the next page; empty on the last page. */
            next_cursor: string;
        };
        ABArchiveSummary: {
            name: string;
            tenant: string;
            kind: string;
            title: string;
            status: string;
            primary_metric: string;
            /** @description How many arms the experiment has. */
            arms: number;
            /** Format: date-time */
            started_at: string | null;
            /** Format: date-time */
            ended_at: string | null;
            /** Format: date-time */
            origin_at: string;
            origin_by: string;
            readouts: number;
            assignments: number;
            /** @description Always true; an archived experiment is history. */
            read_only: boolean;
        };
        ABArchiveDetail: {
            name: string;
            tenant?: string;
            kind?: string;
            title?: string;
            hypothesis?: string;
            primary_metric?: string;
            arms: {
                name: string;
                control?: boolean;
                description?: string;
                config?: Record<string, never>;
            }[];
            status?: string;
            decision?: Record<string, never>;
            /** Format: date-time */
            started_at?: string;
            /** Format: date-time */
            ended_at?: string;
            /** Format: date-time */
            origin_at: string;
            origin_by?: string;
            meta?: Record<string, never>;
            external_id: string;
            /** Format: date-time */
            imported_at: string;
            imported_by: string;
            /** @description Always true; an archived experiment is history. */
            read_only: boolean;
            /** @description The oldest readouts first, at most 5,000. */
            readouts: {
                experiment: string;
                /** Format: date-time */
                at: string;
                payload: Record<string, never>;
                external_id: string;
            }[];
            /** @description True when more readouts are stored than readouts holds. */
            readouts_truncated: boolean;
            /** @description How many units each arm got, by arm name. */
            assignments_by_arm: {
                [key: string]: number;
            };
        };
        /** @description A JSON-RPC 2.0 request, notification or response. */
        JSONRPCMessage: {
            /** @constant */
            jsonrpc: "2.0";
            id?: string | number;
            method?: string;
            params?: Record<string, never>;
            result?: unknown;
            error?: Record<string, never>;
        } & {
            [key: string]: unknown;
        };
        OpenAIChatRequest: {
            /**
             * @description A model's name or alias, in any case for an alias, with an
             *     optional `@<level>` (none, minimal, low, medium, high, max) that
             *     sets the thinking level when `reasoning_effort` names none.
             */
            model?: string;
            messages: ({
                /** @enum {string} */
                role: "system" | "developer" | "user" | "assistant" | "tool";
                /** @description A string or an array of content parts. */
                content?: unknown;
                name?: string;
                tool_calls?: Record<string, never>[];
                tool_call_id?: string;
            } & {
                [key: string]: unknown;
            })[];
            stream?: boolean;
            stream_options?: Record<string, never>;
            max_tokens?: number;
            max_completion_tokens?: number;
            temperature?: number;
            top_p?: number;
            /** @description A string or an array of strings. */
            stop?: unknown;
            tools?: Record<string, never>[];
            /** @description "auto", "none", "required" or a named tool. */
            tool_choice?: unknown;
            response_format?: Record<string, never>;
            reasoning_effort?: string;
            prompt_cache_key?: string;
            user?: string;
        } & {
            [key: string]: unknown;
        };
        OpenAIChatCompletion: {
            id: string;
            /** @constant */
            object: "chat.completion";
            /** Format: int64 */
            created: number;
            model: string;
            choices: {
                index: number;
                message: {
                    role: string;
                    content?: string | null;
                    tool_calls?: Record<string, never>[];
                } & {
                    [key: string]: unknown;
                };
                finish_reason: string;
            }[];
            usage?: {
                prompt_tokens?: number;
                completion_tokens?: number;
                total_tokens?: number;
                prompt_tokens_details?: {
                    cached_tokens?: number;
                };
                completion_tokens_details?: {
                    reasoning_tokens?: number;
                };
            } & {
                [key: string]: unknown;
            };
        } & {
            [key: string]: unknown;
        };
        OpenAIEmbeddingRequest: {
            model?: string;
            /** @description A string or an array of strings. */
            input: unknown;
            dimensions?: number;
            /** @enum {string} */
            encoding_format?: "float" | "base64";
            user?: string;
        } & {
            [key: string]: unknown;
        };
        OpenAIEmbeddingResponse: {
            /** @constant */
            object: "list";
            data: {
                /** @constant */
                object: "embedding";
                index: number;
                /** @description An array of numbers, or a base64 string when encoding_format is base64. */
                embedding: unknown;
            }[];
            model: string;
            usage: {
                prompt_tokens?: number;
                total_tokens?: number;
            };
        };
        OCRCallRequest: {
            model?: string;
            document: components["schemas"]["OCRCallDocument"];
            /** @description 0-based page indexes, each once; leave it out for every page. */
            pages?: number[];
            include_image_base64?: boolean;
        } & {
            [key: string]: unknown;
        };
        OCRCallDocument: {
            /** @enum {string} */
            type: "document_url" | "image_url";
            /** @description An http or https URL, or a base64 data URI. Required when type is document_url. */
            document_url?: string;
            /** @description An http or https URL, or a base64 data URI, as a string or as an object with url. Required when type is image_url. */
            image_url?: string | ({
                url: string;
            } & {
                [key: string]: unknown;
            });
            document_name?: string;
        } & {
            [key: string]: unknown;
        };
        OCRCallResponse: {
            pages: components["schemas"]["OCRCallPage"][];
            /** @description The vendor's model, as it answered. */
            model: string;
            usage_info: {
                pages_processed: number;
            };
        };
        OCRCallPage: {
            index: number;
            markdown: string;
            /** @description The vendor's image objects, as it sent them. */
            images: Record<string, never>[];
            /** @description The vendor's dimensions object, as it sent it; null when it sent none. */
            dimensions: Record<string, never> | null;
        };
        ImageCallRequest: {
            model?: string;
            prompt: string;
            n?: number;
            size?: string;
            quality?: string;
            /** @enum {string} */
            response_format?: "url" | "b64_json";
            background?: string;
            output_format?: string;
        } & {
            [key: string]: unknown;
        };
        ImageEditCallRequest: {
            model?: string;
            prompt: string;
            images: components["schemas"]["ImageInput"][];
            mask?: components["schemas"]["ImageInput"];
            n?: number;
            size?: string;
            quality?: string;
            /** @enum {string} */
            response_format?: "url" | "b64_json";
            background?: string;
            output_format?: string;
        } & {
            [key: string]: unknown;
        };
        ImageInput: {
            /** @description An http or https URL the vendor fetches, or a base64 data URI of an image/* type. bobr never fetches it. */
            image_url: string;
        };
        ImageCallResponse: {
            /**
             * Format: int64
             * @description Unix seconds.
             */
            created: number;
            data: components["schemas"]["ImageCallData"][];
            /** @description Present when the vendor reported tokens. */
            usage?: {
                input_tokens?: number;
                output_tokens?: number;
                total_tokens?: number;
            };
        };
        ImageCallData: {
            /** @description The vendor's URL, passed on as it is; bobr never fetches it. */
            url?: string;
            b64_json?: string;
            revised_prompt?: string;
        };
        /** @description OpenAI's multipart transcription form. Other fields (temperature, include[], ...) are ignored; stream set to true is refused. */
        TranscriptionForm: {
            /**
             * Format: binary
             * @description The audio file. Its type is the part's Content-Type, else the one of its file name's extension.
             */
            file: string;
            model?: string;
            language?: string;
            prompt?: string;
            /** @enum {string} */
            response_format?: "json" | "text" | "verbose_json";
            "timestamp_granularities[]"?: ("segment" | "word")[];
            /** @description Ask the vendor to tell the speakers apart (a bobr extension). */
            diarize?: boolean;
            /** @description One transcript per audio channel (a bobr extension); only vendors that can split channels serve it, the others answer unavailable. */
            multichannel?: boolean;
        } & {
            [key: string]: unknown;
        };
        /** @description bobr's JSON transcription request. Give exactly one of url and data. */
        TranscriptionJSONRequest: {
            /** @description An http or https URL of the audio, with no user info. */
            url?: string;
            /** @description The audio as standard base64 (padded or not), or as a base64 data URI. */
            data?: string;
            /** @description The audio's media type, such as audio/wav. It wins over a data URI's own type. */
            mime?: string;
            /** @description The audio's file name. */
            name?: string;
            model?: string;
            language?: string;
            prompt?: string;
            /** @enum {string} */
            response_format?: "json" | "text" | "verbose_json";
            timestamp_granularities?: ("segment" | "word")[];
            diarize?: boolean;
            /** @description One transcript per audio channel; only vendors that can split channels serve it, the others answer unavailable. */
            multichannel?: boolean;
        } & {
            [key: string]: unknown;
        };
        Transcription: {
            text: string;
        };
        TranscriptionVerbose: {
            /** @constant */
            task: "transcribe";
            language: string;
            /** @description Seconds. */
            duration: number;
            text: string;
            segments: components["schemas"]["TranscriptionSegment"][];
            /** @description Present when the answer has words. A multichannel answer keeps its words in each channel. */
            words?: components["schemas"]["TranscriptionWord"][];
            /** @description Present for a multichannel call, one entry per audio channel in channel order. `text` is their texts joined with a newline. */
            channels?: components["schemas"]["TranscriptionChannel"][];
        };
        TranscriptionSegment: {
            id: number;
            start: number;
            end: number;
            text: string;
            /** @description Set when the call asked to diarize. */
            speaker?: string;
            /** @description The segment's audio channel, set for a multichannel call. */
            channel?: number;
        };
        TranscriptionChannel: {
            /** @description The audio channel, from 0. */
            channel: number;
            text: string;
            /** @description The language the vendor detected on this channel, when it says. */
            language?: string;
            words?: components["schemas"]["TranscriptionWord"][];
        };
        TranscriptionWord: {
            word: string;
            start: number;
            end: number;
            speaker?: string;
        };
        SpeechRequest: {
            model?: string;
            input: string;
            voice?: string | {
                id: string;
            };
            /** @enum {string} */
            response_format?: "mp3" | "opus" | "aac" | "flac" | "wav" | "pcm";
            /**
             * @description Sent to every vendor that takes a speed; Deepgram and ElevenLabs
             *     apply their own ranges.
             */
            speed?: number;
            instructions?: string;
            /**
             * @description Voice settings, sent with exactly the keys set: bobr adds no
             *     defaults, and a key set to null counts as left out. Another key, a
             *     wrong type or a value out of range answers 400 `invalid` naming the
             *     key. ElevenLabs takes them; a vendor that cannot send them answers
             *     `unavailable` before any call, so the route tries its next vendor,
             *     and with none left the call fails with 502 `unavailable`.
             *     `voice_settings.speed` wins over the top-level `speed` where both
             *     are sent.
             */
            voice_settings?: {
                stability?: number;
                similarity_boost?: number;
                style?: number;
                use_speaker_boost?: boolean;
                speed?: number;
            };
            /**
             * @description Only audio; bobr answers the whole audio, never server-sent events.
             * @enum {string}
             */
            stream_format?: "audio";
        } & {
            [key: string]: unknown;
        };
        OpenAIModelList: {
            /** @constant */
            object: "list";
            data: {
                /** @description bobr's model name. */
                id: string;
                /** @constant */
                object: "model";
                /** Format: int64 */
                created: number;
                owned_by: string;
            }[];
        };
        OpenAIError: {
            error: {
                message: string;
                type: string;
                param?: string | null;
                code?: string | null;
            };
        };
        AnthropicMessagesRequest: {
            /**
             * @description A model's name or alias, in any case for an alias, with an
             *     optional `@<level>` (none, minimal, low, medium, high, max) that
             *     sets the thinking level when the request names none.
             */
            model: string;
            max_tokens: number;
            messages: {
                /** @enum {string} */
                role: "user" | "assistant";
                /** @description A string or an array of content blocks. */
                content: unknown;
            }[];
            /** @description A string or an array of text blocks. */
            system?: unknown;
            stream?: boolean;
            temperature?: number;
            top_p?: number;
            top_k?: number;
            stop_sequences?: string[];
            tools?: Record<string, never>[];
            tool_choice?: Record<string, never>;
            thinking?: Record<string, never>;
            metadata?: Record<string, never>;
        } & {
            [key: string]: unknown;
        };
        AnthropicMessage: {
            id: string;
            /** @constant */
            type: "message";
            /** @constant */
            role: "assistant";
            model: string;
            content: Record<string, never>[];
            stop_reason: string | null;
            stop_sequence?: string | null;
            usage: {
                input_tokens?: number;
                output_tokens?: number;
                cache_creation_input_tokens?: number;
                cache_read_input_tokens?: number;
            } & {
                [key: string]: unknown;
            };
        } & {
            [key: string]: unknown;
        };
        AnthropicError: {
            /** @constant */
            type: "error";
            error: {
                type: string;
                message: string;
            };
        };
        /**
         * @description What a call requires of its vendor. Every route entry that does not
         *     meet it is left out of the call's route; when none is left the call
         *     answers 400 `privacy_unmet` and nothing is sent.
         */
        PrivacyNeed: {
            /** @description Zero data retention. */
            zdr?: boolean;
            /** @description No training on the call's data. */
            no_training?: boolean;
            /** @description The regions the call may be processed in. Empty means any. */
            regions?: string[];
        };
        /**
         * @description How a vendor offers a privacy property: `account` (it holds for the
         *     whole account), `request` (it holds when the request asks for it,
         *     with what `request` adds), or empty for not at all.
         * @enum {string}
         */
        PrivacyLevel: "" | "account" | "request";
        /**
         * @description What a vendor or a route entry offers about where data goes, with the
         *     evidence for it. bobr never infers a claim: the operator declares it.
         */
        VendorPrivacy: {
            zdr?: components["schemas"]["PrivacyLevel"];
            no_training?: components["schemas"]["PrivacyLevel"];
            /** @description Where the vendor processes data. Empty means unknown. */
            regions?: string[];
            /** @description Why the account claims hold, such as a contract or a settings page. */
            evidence?: string;
            /** @description What a call that relies on a `request` claim adds to its request. */
            request?: components["schemas"]["SendExtra"];
        };
        /** @description Headers and top-level body fields added to a vendor request. */
        SendExtra: {
            headers?: {
                [key: string]: string;
            };
            body?: {
                [key: string]: unknown;
            };
        };
        /** @description The models a caller may pick. */
        PickPolicy: {
            /** @description Empty means no picks at this level. */
            models: components["schemas"]["PickModel"][];
        };
        PickModel: {
            /** @description The name of a model object. */
            model: string;
            /** @description Only for a call that runs on its tenant's own key. */
            own_key?: boolean;
        };
        /**
         * @description What a call does when the tenant's key fails: `fallback` (the
         *     default, also when empty) moves on to the operator's key,
         *     `exclusive` never does.
         * @enum {string}
         */
        TenantKeyMode: "" | "fallback" | "exclusive";
        /**
         * @description How an operation uses tenant keys: `use` (the default, also when
         *     empty) runs a call on its tenant's key where there is one, then on
         *     the operator's route as each key's mode allows; `required` runs only
         *     on tenant keys and answers 400 `tenant_key_required` without one;
         *     `off` ignores tenant keys.
         * @enum {string}
         */
        TenantKeyUse: "" | "use" | "required" | "off";
        /** @description A tenant's own key for a vendor, as listed. The key itself is never shown. */
        TenantKey: {
            id: string;
            project: string;
            tenant: string;
            vendor: string;
            /** @description The key's last 4 characters. */
            hint: string;
            /** @description The tenant's own claims for its account at the vendor. */
            privacy?: components["schemas"]["VendorPrivacy"];
            /**
             * @description `ok` when the vendor accepted the key when it was stored, else `unverified`.
             * @enum {string}
             */
            verified: "ok" | "unverified";
            mode: components["schemas"]["TenantKeyMode"];
            /** Format: date-time */
            created_at: string;
            created_by: string;
            /** Format: date-time */
            revoked_at?: string;
        };
        /** @description How a tenant key has done on calls. */
        KeyHealth: {
            /** Format: date-time */
            last_ok_at?: string;
            /** Format: date-time */
            last_error_at?: string;
            last_error_kind?: components["schemas"]["ErrorKind"];
            /**
             * Format: int64
             * @description Attempts on the key in the last 30 days.
             */
            calls_30d: number;
        };
        /** @description A stored pick, the model calls of one operation or group run for a tenant or an entity. */
        Pick: {
            project: string;
            operation?: string;
            group?: string;
            tenant?: string;
            entity?: string;
            model: string;
            /** Format: date-time */
            set_at: string;
            set_by: string;
        };
        /** @description A route entry left out of a call's route, and why. */
        RouteDrop: {
            vendor: string;
            /** @description The tenant key the entry runs on; absent for the operator's key. */
            credential?: string;
            reason: string;
        };
        TenantKeyPut: {
            /** @description The vendor key, printable ASCII. It is never shown again. */
            key: string;
            /**
             * @description Check the key with the vendor before storing it, and refuse a key the vendor rejects.
             * @default true
             */
            verify: boolean;
            /** @description The tenant's own claims for its account at the vendor. */
            privacy?: components["schemas"]["VendorPrivacy"];
            mode?: components["schemas"]["TenantKeyMode"];
        };
        TenantKeyModePatch: {
            /** @enum {string} */
            mode: "fallback" | "exclusive";
        };
        TenantKeyWrite: {
            tenant_key: components["schemas"]["TenantKey"];
            /** @description The write's change, with `id` 0 on a dry run; null when nothing changed. */
            change: components["schemas"]["Change"] | null;
            warnings?: components["schemas"]["ReloadWarnings"];
        };
        /** @description A live tenant key, with its health. */
        TenantKeyItem: components["schemas"]["TenantKey"] & {
            health?: components["schemas"]["KeyHealth"];
        };
        TenantKeyList: {
            keys: components["schemas"]["TenantKeyItem"][];
            /** @description Empty on the last page. */
            next_cursor: string;
        };
        /** @description Names `operation` or `group`, and the `tenant`, the `entity` or both that the pick is for. */
        PickPut: {
            operation?: string;
            group?: string;
            tenant?: string;
            entity?: string;
            /**
             * @description A model, a family or a model's alias, in any case for an alias; an
             *     alias is stored as its model. A stored pick sets no thinking
             *     level, so `@` is 400 `invalid`.
             */
            model: string;
        };
        PickWrite: {
            pick: components["schemas"]["Pick"];
            /** @description The write's change, with `id` 0 on a dry run; null when nothing changed. */
            change: components["schemas"]["Change"] | null;
            warnings?: components["schemas"]["ReloadWarnings"];
        };
        PickList: {
            picks: components["schemas"]["Pick"][];
            /** @description Empty on the last page. */
            next_cursor: string;
        };
        PrivacyCheck: {
            /**
             * @description Each operation and each variant whose merged requirement is not
             *     empty, in operation name order, with the vendors of its route that
             *     meet it.
             */
            requirements: {
                /** @description Where the requirement applies, such as `operation support.private` or `variant support.private/b`. */
                scope: string;
                /** @description The merged requirement in the X-Bobr-Privacy form, such as `zdr, region=eu`. */
                need: string;
                /** @description The vendors of the route that meet it, sorted; empty when none does. */
                met_by: string[];
            }[];
            /**
             * @description Each pair no vendor of its route meets: an override and an
             *     operation it reaches (the operation's settings, then that
             *     override's), and an operation or variant whose own requirement no
             *     vendor meets (with `override` empty). A call of such a pair fails
             *     closed with `privacy_unmet`.
             */
            unmet: {
                /** @description The override's name; empty for the operation's own requirement. */
                override: string;
                /** @description The operation, or `<operation>/<variant>` for a variant's own requirement. */
                operation: string;
                /** @description The merged requirement in the X-Bobr-Privacy form, such as `region=eu`. */
                need: string;
                /** @description Why each route entry falls short, in route order, such as `fake-r (region: us is not in eu)`. */
                reasons: string[];
            }[];
            /**
             * @description Each settings, group, operation and override object stored in a
             *     form this server cannot read (such as one a newer version wrote),
             *     as `<kind> <name>`, whatever the filters: the check cannot see
             *     what it requires. Calls still fail closed on it: a call to a
             *     skipped operation, or one a skipped object reaches whose
             *     requirement cannot be read, is refused with `unavailable`.
             */
            skipped?: string[];
        };
        /**
         * @description A family object: operations whose settings name the family run its
         *     current model. `current` must name a model object of the project, so
         *     a model a family runs cannot be deleted (`conflict`). Writing a locked
         *     family, or locking or unlocking one, needs `admin`.
         */
        FamilySpec: {
            /** @description The catalog family it follows, `<lab>/<line>`, such as `acme/swift`. */
            catalog_family: string;
            /** @description The model of this project it runs now. */
            current: string;
            /**
             * @description `latest` moves to each new release; absent or `off` never moves by itself.
             * @enum {string}
             */
            follow?: "" | "latest" | "off";
            /** @description Only `admin` writes, moves or reverts a locked family. */
            locked?: boolean;
        };
        /**
         * @description A catalog_source object: one source's settings. Only the objects of
         *     the catalog admin project (`BOBR_CATALOG_ADMIN_PROJECT`, else the
         *     oldest project) count. Every write needs `admin`.
         */
        CatalogSourceSpec: {
            /** @enum {string} */
            kind: "seed" | "modelsdev" | "litellm" | "openrouter" | "vercel" | "file" | "vendors";
            /**
             * @description For `file`, a relative path inside `BOBR_CATALOG_DIR` with no `..`
             *     (required). For `modelsdev`, `litellm`, `openrouter` and `vercel`,
             *     a mirror URL: http or https with no user info or fragment. Empty
             *     for `seed` and `vendors`.
             */
            location?: string;
            /** @description Absent means the source's default. */
            enabled?: boolean;
            /** @description How often it runs. 0 or absent means the source's default; else at least 60. */
            every_seconds?: number;
        };
        /** @description How the catalog knows a vendor. */
        VendorCatalog: {
            /** @description The catalog provider whose offers this vendor serves, such as `demo-a`. */
            provider?: string;
            /** @description The lister. Absent means the one named like the adapter; `off` means none. */
            list?: string;
            /**
             * @description Absent or `catalog` lets prices come from the catalog; `manual` never writes them.
             * @enum {string}
             */
            prices?: "" | "catalog" | "manual";
            /** @description Declared id rules, for vendors that serve lab ids verbatim or with a prefix. */
            templates?: components["schemas"]["IDTemplate"][];
            /** @description A listed id to its identity, set by a person; wins over every other rule. At most 1000 entries. */
            map?: {
                [key: string]: string;
            };
        };
        /** @description Renders an identity's model id into the id a vendor lists, for identities of the named labs. */
        IDTemplate: {
            labs: string[];
            /** @description Holds `{model}` once and no other brace, such as `acme-{model}`. */
            template: string;
        };
        /** @description A project's catalog settings. */
        CatalogSettings: {
            /** @description Absent or true sends one probe call before a move; false sends none. */
            probe?: boolean;
            /** @description The channels notices go to. None means notices are only kept. */
            notify?: string[];
            /** @description The most the project's move evals spend in one UTC calendar month. 0 or absent means 100. */
            eval_monthly_cap_usd?: number;
        };
        /** @description One identity, a model as the public knows it, the same on every vendor. */
        CatalogModel: {
            /** @description `<lab>/<name>`, such as `acme/swift-3`. */
            id: string;
            lab: string;
            /** @description The model id inside its lab. */
            name: string;
            /** @description Its catalog family, `<lab>/<line>`. */
            family?: string;
            /** Format: date */
            release_date?: string;
            /** @description YYYY-MM or YYYY-MM-DD. */
            knowledge_cutoff?: string;
            /** @enum {string} */
            status: "ga" | "preview" | "deprecated" | "retired";
            open_weights?: boolean;
            input_modalities?: string[];
            output_modalities?: string[];
            context_window?: number;
            max_input?: number;
            max_output?: number;
            /** @description What a source said that has no field of its own. */
            facts?: Record<string, never>;
            /** @description The source that created it. */
            source: string;
            /** Format: int64 */
            first_seen_run?: number;
            /** Format: int64 */
            last_seen_run?: number;
            /** Format: int64 */
            updated_run?: number;
        };
        /** @description One provider's exact id for an identity. */
        Offer: {
            provider: string;
            /** @description The exact id that provider uses. */
            provider_model: string;
            /** @description The identity; empty when no source linked it. */
            model_id: string;
            /** @description person, file, modelsdev or vendor. */
            linked_by?: string;
            price?: components["schemas"]["Price"];
            context_window?: number;
            max_output?: number;
            capabilities?: components["schemas"]["Capabilities"];
            quantization?: string;
            status?: string;
            /** Format: date */
            deprecated_at?: string;
            /** Format: date */
            retires_at?: string;
            /** @description An identity. */
            successor?: string;
            source_url?: string;
            /** Format: date-time */
            fetched_at: string;
            /** Format: int64 */
            first_seen_run?: number;
            /** Format: int64 */
            last_seen_run?: number;
        };
        /** @description A catalog family and its members, oldest release first. */
        CatalogFamily: {
            /** @description `<lab>/<line>`. */
            id: string;
            lab: string;
            members: components["schemas"]["CatalogModel"][];
        };
        /** @description A source's fetch state. */
        SourceState: {
            name: string;
            etag?: string;
            last_modified?: string;
            /** Format: int64 */
            last_run?: number;
            /** Format: int64 */
            last_ok_run?: number;
            /** Format: date-time */
            last_ok_at?: string;
            /** @description Failed runs in a row. */
            failures: number;
            last_error?: string;
        };
        /** @description One fetch of one source. */
        CatalogRun: {
            /** Format: int64 */
            id: number;
            source: string;
            /** @description Empty for a server source. */
            project: string;
            /** Format: date-time */
            started_at: string;
            /** Format: date-time */
            finished_at?: string;
            /** @enum {string} */
            status: "running" | "ok" | "failed" | "guarded" | "dry_run" | "not_modified";
            payload_sha256?: string;
            /**
             * @description models, offers, models_created, models_changed, offers_created,
             *     offers_changed, missing, listings, matched, unmatched.
             */
            counts?: {
                [key: string]: number;
            };
            error?: string;
        };
        /** @description One field a run changed. */
        CatalogChange: {
            /** Format: int64 */
            run_id: number;
            /** @description `model:<identity>` or `offer:<provider>/<provider_model>`. */
            subject: string;
            /** @description A dotted path such as `price.input`; `*` for a row the run created. */
            field: string;
            /** @description Any JSON value; null for a created row. */
            before: unknown;
            /** @description Any JSON value. */
            after: unknown;
        };
        /** @description A set of catalog changes. */
        CatalogDiff: {
            changes: components["schemas"]["CatalogChange"][];
            /** @description Subjects the source's last good run had and this one lacks; kept, never deleted. */
            missing?: string[];
            /** @description Offers two sources link to two identities. */
            conflicts?: components["schemas"]["ReviewItem"][];
        };
        /** @description One id a vendor of the project lists, and the identity it matched. */
        Listing: {
            project: string;
            vendor: string;
            vendor_model: string;
            base_id?: string;
            /** @description The identity; empty when unmatched. */
            model_id: string;
            /** @description person, offer or template. */
            matched_by?: string;
            /** @description The lister's lifecycle fields. */
            facts?: Record<string, never>;
            /** Format: date-time */
            first_seen: string;
            /** Format: date-time */
            last_seen: string;
            /** @description Lists in a row that left it out. */
            missed: number;
            /** Format: date-time */
            gone_since?: string;
            /** @description listing or ledger. */
            gone_reason?: string;
        };
        /** @description Something bobr would not decide alone. One open item per project, kind and subject. */
        ReviewItem: {
            /** Format: int64 */
            id: number;
            /** @description Empty for an item about shared catalog data. */
            project: string;
            /** @enum {string} */
            kind: "unmatched" | "conflict" | "tie" | "hold" | "probe" | "guard";
            subject: string;
            details?: Record<string, never>;
            /** @enum {string} */
            status: "open" | "accepted" | "rejected" | "closed";
            /** Format: date-time */
            opened_at: string;
            /** Format: date-time */
            resolved_at?: string;
            resolved_by?: string;
            reason?: string;
        };
        /** @description One family switch. */
        Move: {
            /** Format: int64 */
            id: number;
            project: string;
            family: string;
            /**
             * Format: int64
             * @description The family write's change.
             */
            change_id: number;
            from_model: string;
            to_model: string;
            /** @description The identity moved to. */
            to_catalog: string;
            /** @enum {string} */
            trigger: "catalog" | "person";
            /** @description The old model's route. */
            template_route: components["schemas"]["Tier"][];
            predicted: components["schemas"]["Estimate"];
            /** @description Null until the 7-day measure. */
            measured: Record<string, never> | null;
            /** Format: date-time */
            measured_at: string | null;
            evals: components["schemas"]["CompareResult"][];
            /** @enum {string} */
            status: "moved" | "reverted";
            /** Format: date-time */
            created_at: string;
        };
        /** @description One message to a person, with its delivery per channel. It never holds call text. */
        Notice: {
            /** Format: int64 */
            id: number;
            project: string;
            /**
             * @description family.moved, family.reverted, family.waiting, family.held,
             *     family.eval_reported, family.measured, price.changed, price.drift,
             *     model.retiring, model.gone, catalog.guarded, catalog.stale or
             *     review.opened in this release. A client must accept a value it
             *     does not know.
             */
            type: string;
            /** @description `<kind>:<name>`, such as `family:swift`. */
            subject: string;
            text: string;
            data?: Record<string, never>;
            /** Format: date-time */
            created_at: string;
            /**
             * @description off (no channel), pending, sent (every channel took it) or failed.
             * @enum {string}
             */
            delivery: "off" | "pending" | "sent" | "failed";
            deliveries?: {
                [key: string]: components["schemas"]["NoticeDelivery"];
            };
            /** Format: date-time */
            next_attempt_at?: string;
        };
        /** @description A notice's delivery to one channel. */
        NoticeDelivery: {
            /** @enum {string} */
            state: "pending" | "sent" | "failed";
            attempts: number;
            last_error?: string;
            /** Format: date-time */
            sent_at?: string;
        };
        /** @description Everything the family.moved text shows; that notice's data. */
        MoveMessage: {
            /** Format: int64 */
            move_id: number;
            family: string;
            from: string;
            to: string;
            identity: string;
            /** Format: date */
            released?: string;
            /** @enum {string} */
            trigger: "catalog" | "person";
            served_by: components["schemas"]["VendorSince"][];
            not_yet?: string[];
            prices: components["schemas"]["PriceLine"][];
            predicted: components["schemas"]["Estimate"];
            /** @description The operations that follow the family. */
            moved: string[];
            /** @description An operation to the family model it names. */
            pinned?: {
                [key: string]: string;
            };
            evals?: string[];
        };
        /** @description A vendor and the time it first listed a model. */
        VendorSince: {
            vendor: string;
            /** Format: date-time */
            since: string;
        };
        /** @description One vendor's old and new price in a move. */
        PriceLine: {
            vendor: string;
            old: components["schemas"]["Price"];
            new: components["schemas"]["Price"];
            /** @description The new price is carried from the old model, not known. */
            unknown?: boolean;
        };
        /** @description The expected monthly change of moving calls from one model to another, from the ledger. */
        Estimate: {
            from: string;
            to: string;
            /** @description Null when unknown. */
            delta_monthly_usd: number | null;
            /** @description Null when unknown or the old cost is 0. */
            delta_percent: number | null;
            old_monthly_usd: number;
            new_monthly_usd: number;
            /**
             * Format: int64
             * @description Operator-paid calls in the window.
             */
            calls: number;
            /** @description The window, 1 to 30. */
            days: number;
            operations: number;
            /**
             * Format: int64
             * @description Calls on a tenant's own key, left out.
             */
            tenant_calls: number;
            basis?: string;
            /** @description Why the change is unknown. */
            unknown?: string;
            notes?: string[];
        };
        /** @description Where a family stands. */
        FamilyStatus: {
            name: string;
            catalog_family: string;
            follow: string;
            current: string;
            /** @description The identity of the newest member a route vendor serves; empty when none. */
            newest_served: string;
            /** @description Null when nothing waits. */
            waiting: components["schemas"]["FamilyWait"] | null;
            /** @description Identities the family moved to before, which it never moves to by itself. */
            skipped: string[];
        };
        /** @description A newer member the family does not move to yet, and why. */
        FamilyWait: {
            /** @description An identity. */
            model: string;
            reason: string;
        };
        /** @description A comparison's state, and its scores once it is done. */
        CompareResult: {
            id: string;
            operation: string;
            cases: number;
            cap_usd: number;
            done: boolean;
            error?: string;
            from: components["schemas"]["CompareSide"];
            to: components["schemas"]["CompareSide"];
            spend_usd: number;
            /** @description The evals gate's answer, when it gave one. */
            gate?: string;
        };
        /** @description One model's result in a comparison. */
        CompareSide: {
            model: string;
            score: number;
            score_low: number;
            score_high: number;
            cost_per_call_usd: number;
            /** Format: int64 */
            p50_latency_ms: number;
        };
        CatalogModelList: {
            models: components["schemas"]["CatalogModel"][];
            /** @description Empty on the last page. */
            next_cursor: string;
        };
        CatalogModelDetail: {
            model: components["schemas"]["CatalogModel"];
            offers: components["schemas"]["Offer"][];
            /** @description Its family's members, oldest release first; empty with no family. */
            members: components["schemas"]["CatalogModel"][];
            /** @description The project's models whose `catalog` is this identity. */
            registry_models: string[];
        };
        /** @description One source, its settings, its fetch state and how its last run ended. */
        CatalogSourceInfo: {
            name: string;
            kind: string;
            location: string;
            enabled: boolean;
            every_seconds: number;
            built_in: boolean;
            /**
             * Format: int64
             * @description The catalog_source object's version; 0 with no object.
             */
            version: number;
            state: components["schemas"]["SourceState"];
            /**
             * @description The status of the source's last run (`state.last_run`), empty
             *     when it never ran. `guarded` means that run tripped a guard and
             *     wrote nothing, though an earlier run may have been good.
             * @enum {string}
             */
            last_status: "" | "running" | "ok" | "failed" | "guarded" | "dry_run" | "not_modified";
            /** @description Empty when it runs; else `offline`, `disabled`, or another reason it does not. */
            skipped: string;
        };
        CatalogSourceList: {
            sources: components["schemas"]["CatalogSourceInfo"][];
        };
        /** @description The fields of a catalog_source object to set; every one is optional. */
        CatalogSourcePatch: {
            kind?: string;
            location?: string;
            enabled?: boolean;
            every_seconds?: number;
        };
        CatalogSyncResult: {
            runs: components["schemas"]["CatalogRun"][];
            moves: components["schemas"]["Move"][];
            notices: components["schemas"]["Notice"][];
            /** @description Sources another process was running. */
            running: string[];
        };
        CatalogRunList: {
            runs: components["schemas"]["CatalogRun"][];
            /** @description Empty on the last page. */
            next_cursor: string;
        };
        CatalogRunDetail: {
            run: components["schemas"]["CatalogRun"];
            diff: components["schemas"]["CatalogDiff"];
        };
        ListingList: {
            listings: components["schemas"]["Listing"][];
        };
        ReviewList: {
            items: components["schemas"]["ReviewItem"][];
        };
        ReviewAccept: {
            /** @description The identity to link an unmatched id to, when the item's suggestion is not the one. */
            identity?: string;
        };
        ReviewResult: {
            item: components["schemas"]["ReviewItem"];
            /** @description The registry change accepting it made; null for none. */
            change: components["schemas"]["Change"] | null;
            /** @description The run accepting it made; null for none. */
            run: components["schemas"]["CatalogRun"] | null;
            warnings?: components["schemas"]["ReloadWarnings"];
        };
        CatalogStatus: {
            ready: boolean;
            models: number;
            offers: number;
            sources: components["schemas"]["CatalogSourceInfo"][];
        };
        RetiringList: {
            models: {
                model: string;
                catalog: string;
                /** Format: date */
                retires_at: string;
                days_left: number;
                named_by: {
                    kind: string;
                    name: string;
                    /**
                     * Format: int64
                     * @description Operations only - the operation's calls in the last 30 days.
                     */
                    calls?: number;
                    /** @description Operations only - the operation's spend in the last 30 days. */
                    spend_usd?: number;
                }[];
                /** Format: int64 */
                calls: number;
                spend_usd: number;
                successor: {
                    identity: string;
                    delta_monthly_usd: number | null;
                    /** @description The project's model that is the identity; "" when none. */
                    model?: string;
                    /** @description Why the monthly change is unknown. */
                    unknown?: string;
                } | null;
                /** @description Where the retire date was read - "offer <provider>/<provider_model>" or "identity <id>". */
                source?: string;
            }[];
            /** @description The window asked for, in days. */
            within_days?: number;
        };
        DriftList: {
            rows: {
                vendor: string;
                model: string;
                /** Format: int64 */
                model_version: number;
                /** Format: int64 */
                calls: number;
                reported_usd: number;
                list_usd: number;
                ratio: number;
                /** @description The ratio is outside 0.9 to 1.1 over at least 10 calls. */
                drifting?: boolean;
            }[];
            /** @description Why there are no rows. */
            note?: string;
            /** @description The days looked back, 1 to 90. */
            days?: number;
            /**
             * Format: int64
             * @description Calls whose model version has no price bobr can find. They are in no row.
             */
            unpriced_calls?: number;
        };
        CatalogImport: {
            /** @description The model object's name. */
            name: string;
            /** @description The vendor names of each route tier, in order. */
            tiers: string[][];
        };
        MoveList: {
            /** @description Newest first. */
            moves: components["schemas"]["Move"][];
        };
        FamilyMoveBody: {
            /** @description A model of the project, or a catalog identity. */
            to: string;
        };
        FamilyRevertBody: {
            /**
             * Format: int64
             * @description The id of the move the caller saw as the family's last. Another
             *     last move answers `conflict` and nothing changes.
             */
            expected_move?: number;
        };
        FamilyMoveResult: {
            move: components["schemas"]["Move"];
            change: components["schemas"]["Change"];
            notice: components["schemas"]["Notice"] | null;
            would_hold: string[];
        };
        NoticeList: {
            /** @description Newest first. */
            notices: components["schemas"]["Notice"][];
            /** @description Empty on the last page. */
            next_cursor: string;
        };
        /**
         * @description A dimension a budget splits its count by. A bucket name lists its dimensions in this order, such as `tenant=t1,vendor=fake-a`.
         * @enum {string}
         */
        BudgetDim: "group" | "model" | "operation" | "tenant" | "vendor";
        /**
         * @description What a budget counts - dollars (`usd`), tokens or calls.
         * @enum {string}
         */
        BudgetMetric: "usd" | "tokens" | "calls";
        /**
         * @description How long a count runs before it starts again. `total` is one fixed period from `starts_at`.
         * @enum {string}
         */
        BudgetWindow: "day" | "week" | "month" | "total";
        /**
         * @description `enforce` acts on calls; `observe` only counts and alerts.
         * @enum {string}
         */
        BudgetMode: "enforce" | "observe";
        /**
         * @description What a budget does when its state cannot be read. Empty means open for a soft budget, closed for a hard one.
         * @enum {string}
         */
        BudgetFail: "" | "open" | "closed";
        /**
         * @description The state of a bucket, or of a budget (its worst bucket): `ok` below
         *     the first `alert_at`; `alert` at or above one, below the limit;
         *     `exhausted` when spent equals the limit, or is above it for a hard
         *     budget; `over` when a soft budget spent past its limit; `counting`
         *     while the budget's recount has not finished.
         * @enum {string}
         */
        BudgetLevel: "ok" | "alert" | "exhausted" | "over" | "counting";
        /**
         * @description Why an alert fired. `switched`: a spent bucket's first call ran on
         *     the cheaper model. `vendor_billing`: a vendor key ran out of money.
         *     `unbucketed`: a value fell in no bucket, being too long, odd, or past
         *     the most buckets a budget keeps.
         * @enum {string}
         */
        BudgetAlertKind: "threshold" | "exhausted" | "over" | "blocked" | "switched" | "forecast" | "vendor_billing" | "unbucketed";
        /** @description Selects ledger rows. Values in a field are OR, fields are AND. An empty field selects all. */
        BudgetScope: {
            vendor?: string[];
            model?: string[];
            group?: string[];
            operation?: string[];
            /** @description Each at most 128 printable characters, with no comma. */
            tenant?: string[];
            /** @description Who paid the call, the values of the call row's `payer`. */
            payer?: ("operator" | "tenant")[];
        };
        /**
         * @description A budget object: a cap on what one slice of traffic spends, per
         *     bucket and per window. The vendors, models, groups and operations it
         *     names, its `switch_to` and the models of its `exempt` entries must
         *     exist (`invalid`), so one a budget names cannot be deleted
         *     (`conflict`). A project holds at most 1,000 budgets. Writing a budget
         *     needs `admin`.
         */
        BudgetSpec: {
            match?: components["schemas"]["BudgetScope"];
            exclude?: components["schemas"]["BudgetScope"];
            /** @description At most 2 dimensions, none twice. Each value of them counts in its own bucket. */
            split_by?: components["schemas"]["BudgetDim"][];
            metric?: components["schemas"]["BudgetMetric"];
            /** @description Per bucket, in the metric's unit. Above 0. */
            limit: number;
            /**
             * @description A bucket's own limit, keyed by the bare value of the one
             *     `split_by` dimension, such as `{"t-big": 2000}` for a budget split
             *     by tenant (not `tenant=t-big`). At most 1,000 keys, each 1 to 128
             *     printable characters with no comma; each limit above 0.
             */
            bucket_limits?: {
                [key: string]: number;
            };
            window?: components["schemas"]["BudgetWindow"];
            /** @description The IANA time zone the window starts in. Default UTC. */
            timezone?: string;
            /**
             * Format: date-time
             * @description Required with window `total`, and allowed only there.
             */
            starts_at?: string;
            /** @description The shares of the limit that alert, each above 0 and at most 1, sorted, none twice. Empty means [0.8]. */
            alert_at?: number[];
            /** @description The channels alerts go to. */
            notify?: string[];
            /** @description A hard budget refuses a call that would spend past its limit. A soft one never blocks. */
            hard?: boolean;
            mode?: components["schemas"]["BudgetMode"];
            fail?: components["schemas"]["BudgetFail"];
            /**
             * @description A model: when the budget is spent with no vendor left, calls run
             *     on it instead. Not allowed in observe mode, nor on a budget that
             *     names a vendor or a payer in `match` or `exclude`, or splits by
             *     vendor.
             */
            switch_to?: string;
            /**
             * @description Models that do not count toward this budget for calls that start
             *     before `until`. Such a call is admitted by this budget without
             *     counting: nothing is added to its spend and none of its actions
             *     fire. Every other budget counts and acts on the call as usual.
             *     Each model must exist (`invalid`). An entry must end in the
             *     future when it is written (`invalid`), unless the stored budget
             *     holds the same entry. Writing, changing or clearing it recounts
             *     the current window.
             */
            exempt?: components["schemas"]["BudgetExemption"][];
            note?: string;
        };
        /** @description Calls on these models do not count toward the budget while they start before `until`. */
        BudgetExemption: {
            /** @description Model names, none twice. */
            models: string[];
            /** Format: date-time */
            until: string;
        };
        /**
         * @description `enforce` (default) holds calls to the limit; `observe` only counts
         *     and reports, and never waits or refuses.
         * @enum {string}
         */
        RateLimitMode: "enforce" | "observe";
        /**
         * @description Only with `split_by: [tenant]`: whether a call that names no tenant
         *     is counted, in bucket `tenant=` (`count`), or not (`skip`). Default
         *     skip.
         * @enum {string}
         */
        RateLimitNoTenant: "skip" | "count";
        /** @description Selects calls. Values in a field are OR, fields are AND. A field left out selects all. */
        RateLimitScope: {
            group?: string[];
            operation?: string[];
            /** @description The model the call resolved to. */
            model?: string[];
            /** @description Each at most 128 printable characters, with no comma. */
            tenant?: string[];
        };
        /**
         * @description A rate limit object: requests a minute per bucket for the calls it
         *     matches, and how long a call may wait for room. The groups,
         *     operations and models it names must exist (`invalid`), so one a rate
         *     limit names cannot be deleted (`conflict`). A value named in both
         *     `match` and `exclude` is refused. A project holds at most 100 rate
         *     limits. Writing a rate limit needs `admin`, except a PATCH that
         *     changes only `bucket_limits` by a key holding the grant
         *     `rate-limits:<name>`.
         */
        RateLimitSpec: {
            match?: components["schemas"]["RateLimitScope"];
            exclude?: components["schemas"]["RateLimitScope"];
            /**
             * @description At most 1 dimension. Each value of it counts in its own bucket.
             *     None keeps one bucket for every call the rate limit matches.
             */
            split_by?: ("group" | "model" | "operation" | "tenant")[];
            /** @description Requests a minute per bucket. */
            rpm: number;
            /**
             * @description A bucket's own requests a minute, keyed by the bare value of the
             *     one `split_by` dimension, such as `{"acme": 600}` for a rate limit
             *     split by tenant (not `tenant=acme`). At most 10,000 keys, each 1 to
             *     128 printable characters with no comma; each value 0 or more, and
             *     0 means that value is not limited.
             */
            bucket_limits?: {
                [key: string]: number;
            };
            /** @description How long a call may wait for room before it is refused. Default 0, no wait. */
            wait_ms?: number;
            no_tenant?: components["schemas"]["RateLimitNoTenant"];
            mode?: components["schemas"]["RateLimitMode"];
            note?: string;
        };
        /** @description The resolver moved the call to a cheaper model because the budgets named were spent with no vendor left. */
        BudgetSwitch: {
            /** @description The model the call left. */
            from: string;
            /** @description The model it runs on. */
            to: string;
            /** @description Sorted. */
            budgets: string[];
        };
        /** @description One bucket of a budget in its current window. */
        BudgetBucket: {
            bucket: string;
            spent: number;
            limit: number;
            /** @description spent / limit. */
            used: number;
            /** @description limit - spent, at least 0. */
            remaining: number;
            state: components["schemas"]["BudgetLevel"];
            forecast?: components["schemas"]["BudgetForecast"];
        };
        /** @description One budget in its current window. The list leaves out `buckets`. */
        BudgetStatus: {
            name: string;
            spec: components["schemas"]["BudgetSpec"];
            /** @description The hash of what the budget counts; it changes when that changes. */
            def_hash: string;
            state: components["schemas"]["BudgetLevel"];
            /** Format: date-time */
            window_start: string;
            /**
             * Format: date-time
             * @description Absent for window `total`.
             */
            resets_at?: string;
            /** @description The sum of the buckets, or the one bucket asked for. */
            spent: number;
            limit: number;
            used: number;
            /** @description How many buckets are in each state, by BudgetLevel. */
            bucket_counts: {
                [key: string]: number;
            };
            buckets?: components["schemas"]["BudgetBucket"][];
            /** @description Absent on the last page. */
            next_cursor?: string;
            forecast?: components["schemas"]["BudgetForecast"];
            bounds?: components["schemas"]["BudgetBounds"];
            /** @description What rows apps posted to `POST /v1/ledger/calls` spent in the budget's scope and window. They never count. */
            untrusted_spent?: number;
        };
        /** @description How far a hard budget may miss its limit, either way. */
        BudgetBounds: {
            /** @description Tries in flight across live leases. */
            in_flight: number;
            /** @description in_flight x (p99 - p95) of the last 200 counted tries in scope. */
            overshoot_estimate: number;
            /** @description The largest sum of unused live leases on one bucket. */
            early_refusal_max: number;
        };
        /** @description When a bucket runs out at its recent rate. */
        BudgetForecast: {
            bucket: string;
            spent: number;
            remaining: number;
            rate_per_day: number;
            /**
             * Format: date-time
             * @description The start of the period the rate is measured over.
             */
            since: string;
            /**
             * Format: date-time
             * @description Absent when the rate is 0.
             */
            runs_out_at?: string;
            /** @description It runs out before the window ends; for window `total`, within 7 days. */
            runs_out_in_window: boolean;
        };
        /** @description Which ledger rows a budget counts, and its counter against a fresh sum of them. */
        BudgetExplain: {
            name: string;
            sentence: string;
            sql: string;
            /** Format: date-time */
            window_start: string;
            counter: number;
            ledger: number;
            /** @description counter - ledger. */
            drift: number;
        };
        BudgetPreview: {
            /** @description The current window first, then the previous one. */
            windows: components["schemas"]["BudgetPreviewWindow"][];
        };
        BudgetPreviewWindow: {
            /** Format: date-time */
            start: string;
            /** Format: date-time */
            end?: string;
            buckets: components["schemas"]["BudgetPreviewBucket"][];
        };
        BudgetPreviewBucket: {
            bucket: string;
            spent: number;
            limit: number;
            /** @description Each alert_at reached, with when. */
            crossed: components["schemas"]["BudgetCrossing"][];
            /** @description The burn - the bucket's cumulative spend at the end of each day that had spend, oldest first. */
            days: components["schemas"]["BudgetBurnDay"][];
            /** Format: date-time */
            exhausted_at?: string;
            /** @description Calls after the limit - a hard budget blocks them, a soft one reroutes them or marks them over, a switch moves them to its model. */
            calls_after_limit: number;
        };
        /** @description A preview bucket's spend from the window's start to the end of one day. */
        BudgetBurnDay: {
            /**
             * Format: date
             * @description YYYY-MM-DD in the budget's timezone.
             */
            day: string;
            /** @description Cumulative since the window started. */
            spent: number;
        };
        BudgetCrossing: {
            fraction: number;
            /** Format: date-time */
            at: string;
        };
        /** @description How the budgets would treat one call of an operation now. */
        BudgetCheck: {
            operation: string;
            tenant?: string;
            /** @description False when every route entry is covered by a row whose would_admit is false and whose budget did not switch the call. */
            would_admit: boolean;
            /** @description The model the call would run on, when a switch applies. */
            switch_to?: string;
            budgets: components["schemas"]["BudgetCheckRow"][];
        };
        BudgetCheckRow: {
            budget: string;
            bucket: string;
            metric: components["schemas"]["BudgetMetric"];
            spent: number;
            limit: number;
            remaining: number;
            hard: boolean;
            mode: components["schemas"]["BudgetMode"];
            would_admit: boolean;
            /** Format: date-time */
            resets_at?: string;
        };
        /**
         * @description One alert, sent once per crossing to the budget's channels. A
         *     `vendor_billing` alert has empty `budget` and `def_hash`, the bucket
         *     `vendor=<vendor>,key_id=<key id>`, and the start of its UTC hour as
         *     `window_start`. It holds ids and numbers, never request text.
         */
        BudgetAlert: {
            /** Format: int64 */
            id: number;
            project: string;
            budget: string;
            def_hash: string;
            bucket: string;
            /** Format: date-time */
            window_start: string;
            kind: components["schemas"]["BudgetAlertKind"];
            /** @description The alert_at value for `threshold`, else 0. */
            fraction: number;
            spent: number;
            limit: number;
            metric?: components["schemas"]["BudgetMetric"];
            mode?: components["schemas"]["BudgetMode"];
            /**
             * Format: date-time
             * @description On a `forecast` alert.
             */
            runs_out_at?: string;
            /** @description On a `vendor_billing` alert. */
            vendor?: string;
            /** @description On a `vendor_billing` alert. */
            key_id?: string;
            /** @description On a `switched` alert, the model the calls run on. */
            model?: string;
            /** Format: date-time */
            fired_at: string;
            /** Format: date-time */
            delivered_at?: string;
            delivery_error?: string;
        };
        /** @description Makes a tier a pool - its entries share the load by the concurrency limits bobr learns. */
        PoolSpec: {
            /** @description A new member's limit before anything is learned. */
            initial?: number;
            /** @description Not above `initial` when both are above 0. */
            min?: number;
            /** @description How long a call may wait for a free member. */
            queue_ms?: number;
        };
        /** @description One member of a pool, and what bobr knows of its limits. */
        CapacityMember: {
            model: string;
            vendor: string;
            vendor_model: string;
            concurrency: number;
            ceiling: number;
            in_flight: number;
            rpm: number;
            /** Format: int64 */
            tpm: number;
            /** @description vendor_header, learned or config. */
            limits_source: string;
            /** Format: date-time */
            last_rate_limit_at?: string;
            share_last_hour: number;
            rate_limits_last_hour: number;
            /** Format: date-time */
            saved_at?: string;
        };
        CapacityList: {
            members: components["schemas"]["CapacityMember"][];
            holds: components["schemas"]["VendorHold"][];
        };
        CapacityReset: {
            vendor: string;
            /** @description Only this vendor model. Absent means every one of the vendor. */
            vendor_model?: string;
        };
        /** @description A billing hold - a vendor key that ran out of money is skipped until `held_until`. */
        VendorHold: {
            project: string;
            vendor: string;
            key_id: string;
            reason: string;
            /** Format: date-time */
            held_until: string;
            /** Format: date-time */
            set_at: string;
        };
        HoldRelease: {
            vendor: string;
            /** @description The tenant key's id. Absent means the operator's key only, not every key of the vendor. */
            key_id?: string;
        };
        BillsImport: {
            /** @description The header `vendor,day,amount_usd`, then one row per line, the day as YYYY-MM-DD. */
            csv: string;
        };
        BillReconcileRow: {
            vendor: string;
            /** Format: date */
            day: string;
            ledger_trusted_usd: number;
            ledger_usd: number;
            /** @description Absent when the vendor's bill for the day was not imported. */
            billed_usd?: number;
            /** @description billed_usd - ledger_usd (all rows), rounded to 6 decimals, with ledger_usd first taken at 6 decimals as a bill is stored, so a bill copied from ledger_usd differs by 0. 0 when there is no bill. */
            diff: number;
            /** @description diff / the larger of billed_usd and ledger_usd, rounded to 4 decimals. 0 when both are 0 or there is no bill. */
            diff_pct: number;
            /** @description The absolute diff_pct is above the tolerance. */
            flag: boolean;
        };
        BudgetList: {
            /** @description By name. */
            budgets: components["schemas"]["BudgetStatus"][];
        };
        BudgetRecountResult: {
            name: string;
            /** @description The definition being counted. */
            def_hash: string;
        };
        BudgetAlertList: {
            /** @description Newest first. */
            alerts: components["schemas"]["BudgetAlert"][];
            /**
             * Format: int64
             * @description The `before` of the next page; 0 on the last page.
             */
            next_before: number;
        };
        /** @description The change a capacity reset or a hold release wrote, or with `dry_run=true` would write, with `id` 0. */
        BudgetWriteResult: {
            change: components["schemas"]["Change"];
            /** @description On a hold release only. */
            warnings?: components["schemas"]["ReloadWarnings"];
        };
        BillsImportResult: {
            /** @description The bills stored, or with `dry_run=true` that would be. A vendor whose rows all equal the stored ones is not written. */
            imported: number;
            /** @description The one change of kind `bills` the import wrote, with `id` 0 on a dry run. Absent when the import changed nothing. */
            change?: components["schemas"]["Change"];
        };
        BillReconcileList: {
            /** @description By vendor, then by day. */
            rows: components["schemas"]["BillReconcileRow"][];
            /** @description The tolerance the rows were flagged with. */
            tolerance: number;
            /** @description Empty on the last page. */
            next_cursor?: string;
        };
        PromptList: {
            prompts: components["schemas"]["PromptSummary"][];
        };
        PromptArchiveImportResult: {
            inserted: number;
            /** @description Lines whose external_id the archive already held, or an earlier line of the body had. */
            skipped: number;
            /** @description Inserted lines older than the version they follow. */
            out_of_order: number;
            dry_run: boolean;
        };
        PromptSummary: {
            name: string;
            /** @enum {string} */
            type: "text" | "chat";
            /** Format: int64 */
            newest_version: number;
            /** @description Each label and the version it names. */
            labels: {
                [key: string]: number;
            };
            tags?: string[];
            description?: string;
            /** Format: date-time */
            updated_at: string;
            updated_by: string;
            /** @description The operations and variants that bind the prompt. */
            bindings: components["schemas"]["PromptBinding"][];
            /**
             * Format: int64
             * @description With `full=true`, the version `spec` is.
             */
            version?: number;
            /** @description With `full=true`, the spec of the newest version, or of `label`'s. */
            spec?: components["schemas"]["PromptSpec"];
        };
        /** @description One settings block that binds a prompt. */
        PromptBinding: {
            kind: components["schemas"]["ObjectKind"];
            name: string;
            /** @description The variant whose settings bind it; absent for the object's own settings. */
            variant?: string;
            label?: string;
            /** Format: int64 */
            version?: number;
        };
        PromptVersionDetail: {
            name: string;
            /** Format: int64 */
            version: number;
            /** Format: int64 */
            newest_version: number;
            spec: components["schemas"]["PromptSpec"];
            /** @description The labels that name this version. */
            labels: string[];
            reason: string;
            actor: string;
            actor_kind: string;
            on_behalf_of?: string;
            /** Format: int64 */
            change_id: number;
            /** Format: date-time */
            created_at: string;
            /** @description With `resolve=true`, the template with its includes expanded. */
            resolved?: components["schemas"]["ResolvedPrompt"];
        };
        PromptVersionList: {
            name: string;
            versions: components["schemas"]["PromptVersionEntry"][];
        };
        PromptVersionEntry: {
            /** Format: int64 */
            version: number;
            deleted?: boolean;
            labels: string[];
            reason: string;
            actor: string;
            actor_kind: string;
            on_behalf_of?: string;
            /** Format: int64 */
            change_id: number;
            /** Format: date-time */
            created_at: string;
            /**
             * Format: int64
             * @description The change this version's change reverted, when it was a revert.
             */
            revert_of?: number;
            /**
             * Format: date-time
             * @description When the version was first made, elsewhere. Absent when bobr made it.
             */
            origin_at?: string;
            /** @description Who first made the version. Absent when unknown. */
            origin_by?: string;
            /**
             * @description The prompt's type at this version; absent for a delete.
             * @enum {string}
             */
            type?: "text" | "chat";
        };
        PromptDiff: {
            name: string;
            /** Format: int64 */
            from: number;
            /** Format: int64 */
            to: number;
            /** @description A unified diff; empty when the versions hold the same template. */
            diff: string;
            variables_added: string[];
            variables_removed: string[];
        };
        PromptStatsReport: {
            name: string;
            /** Format: date-time */
            since: string;
            versions: components["schemas"]["PromptVersionStats"][];
        };
        SetPromptLabelRequest: {
            /** Format: int64 */
            version: number;
            /** @description Move the label even when a check fails. */
            force?: boolean;
        };
        PromptLabelResult: {
            object: components["schemas"]["Object"];
            change: components["schemas"]["Change"];
            /** @description The failed advisory results of the move; absent when none. */
            warnings?: components["schemas"]["CheckResult"][];
        };
        CheckPromptRequest: {
            /** Format: int64 */
            version: number;
            /** @default production */
            label: string;
        };
        CheckPromptResult: {
            name: string;
            label: string;
            /**
             * Format: int64
             * @description The version the label names now; 0 when it names none.
             */
            from_version: number;
            /** Format: int64 */
            version: number;
            protected: boolean;
            ok: boolean;
            checks: components["schemas"]["CheckResult"][];
        };
        /** @description A `name` (with `version` or `label`) or a `spec`. */
        RenderPromptRequest: {
            name?: string;
            /** Format: int64 */
            version?: number;
            label?: string;
            spec?: components["schemas"]["PromptSpec"];
            variables?: {
                [key: string]: string | number | boolean;
            };
            /** @description The messages a placeholder takes. */
            messages?: components["schemas"]["Message"][];
        };
        RenderPromptResult: {
            name?: string;
            /** Format: int64 */
            version?: number;
            /** @enum {string} */
            type: "text" | "chat";
            text?: string;
            messages?: components["schemas"]["Message"][];
            system?: components["schemas"]["ContentPart"][];
            /** @description The required variables no value or default filled. */
            missing: string[];
            /** @description How many UTF-8 bytes (not characters) at the start of the rendered prompt hold no variable, so a vendor prompt cache can keep them. */
            cacheable_prefix: number;
            includes?: components["schemas"]["PromptVersionRef"][];
            /** @description The label rendered; absent for a version or a draft. */
            label?: string;
            /** @description The variables of the whole expanded template. */
            variables?: components["schemas"]["PromptVariable"][];
            /** @description The rendered version's hash, as ResolvedPrompt has it. */
            hash?: string;
        };
        PushPromptsRequest: {
            prompts: components["schemas"]["PushPrompt"][];
            /** @description Delete each live prompt under this prefix that `prompts` does not hold. */
            prune_prefix?: string;
            /** @description Write over prompts that moved since their `base_version`, and move labels whose checks fail. */
            force?: boolean;
        };
        PushPrompt: {
            name: string;
            spec: components["schemas"]["PromptSpec"];
            /**
             * Format: int64
             * @description The version the pusher started from; 0 for a new prompt.
             */
            base_version?: number;
            /** @description Labels to point at the written version. */
            labels?: string[];
            /**
             * Format: date-time
             * @description When this version was first made, elsewhere, RFC 3339, after 2000-01-01T00:00:00Z and not after now.
             *     Stored on the change as `origin_at`. Admin keys only; below admin the push answers 403 `forbidden`.
             */
            origin_at?: string;
            /** @description Who first made this version, like `git:alice`. Needs `origin_at`. Admin keys only. */
            origin_by?: string;
        };
        PushPromptsResult: {
            results: components["schemas"]["PushPromptResult"][];
            changes: components["schemas"]["Change"][];
            warnings?: components["schemas"]["ReloadWarnings"];
        };
        PushPromptResult: {
            name: string;
            /** @enum {string} */
            status: "created" | "updated" | "unchanged" | "deleted";
            /** Format: int64 */
            version?: number;
            /** Format: int64 */
            base_version?: number;
            labels?: string[];
            /** @description A unified diff from the stored version. */
            diff?: string;
        };
        BindPromptRequest: {
            /** @description The variant to bind; absent binds the operation's own settings. */
            variant?: string;
            /** @description The prompt to bind, or null to unbind. */
            prompt: components["schemas"]["PromptRef"] | null;
            /**
             * Format: int64
             * @description Write only if the operation is at this version.
             */
            expected_version?: number;
        };
        PlaygroundRunRequest: {
            variables?: {
                [key: string]: string | number | boolean;
            };
            messages?: components["schemas"]["Message"][];
            columns: components["schemas"]["PlaygroundColumn"][];
        };
        PlaygroundColumn: {
            operation?: string;
            model?: string;
            variant?: string;
            prompt?: components["schemas"]["PromptRef"];
            draft?: components["schemas"]["PromptSpec"];
            thinking?: components["schemas"]["ThinkingLevel"];
            max_tokens?: number;
            temperature?: number;
        };
        PlaygroundRunResult: {
            /** @description The run tag every column's call carries. */
            run: string;
            columns: components["schemas"]["PlaygroundColumnResult"][];
        };
        /**
         * @description One column's call: its answer, or its error. A column that failed
         *     before its call (an unknown prompt) has no call_id.
         */
        PlaygroundColumnResult: {
            /** Format: uuid */
            call_id?: string;
            /** @description The operation of the call's last attempt; absent for none. */
            operation?: string;
            variant?: string;
            /** @description bobr's model name of the call's last attempt. */
            model?: string;
            /** @description The vendor of the call's last attempt. */
            vendor?: string;
            /** @description The prompt version filled; version 0 for a draft. */
            prompt?: components["schemas"]["PromptVersionRef"];
            /**
             * @description The request as the vendor got it: the system and messages after
             *     the prompt fill, without the variables.
             */
            request?: components["schemas"]["Request"];
            response?: components["schemas"]["Response"];
            usage?: components["schemas"]["Usage"];
            cost_usd: number;
            /** Format: int64 */
            latency_ms: number;
            error?: {
                /** @description The HTTP status the same call answers on its own, such as 429 for a test spend cap. */
                status: number;
                code: string;
                message: string;
                kind?: components["schemas"]["ErrorKind"];
            };
        };
        FetchedPromptList: {
            prompts: components["schemas"]["ResolvedPrompt"][];
            /** @description The label asked, production when none was. */
            label?: string;
        };
        /** @description One prompt version in the shape of Langfuse's public API. */
        LangfusePrompt: {
            name: string;
            /** Format: int64 */
            version: number;
            /** @enum {string} */
            type: "text" | "chat";
            /** @description The template of a text prompt, or the messages of a chat prompt. */
            prompt: string | components["schemas"]["LangfuseChatMessage"][];
            /** @description `{}` when the version has none. */
            config: Record<string, never>;
            labels: string[];
            tags: string[];
            commitMessage: string | null;
        };
        /** @description One message of a chat prompt; a placeholder has `type` placeholder and `name`. */
        LangfuseChatMessage: {
            type?: string;
            role?: string;
            content?: string;
            name?: string;
        };
        LangfusePromptMeta: {
            name: string;
            /** @enum {string} */
            type: "text" | "chat";
            versions: number[];
            labels: string[];
            tags: string[];
            /** Format: date-time */
            lastUpdatedAt: string;
            /** @description The config of the newest version; `{}` when none. */
            lastConfig: unknown;
        };
        LangfusePromptList: {
            data: components["schemas"]["LangfusePromptMeta"][];
            meta: {
                page: number;
                limit: number;
                totalItems: number;
                totalPages: number;
            };
        };
        /** @description Langfuse's error body. */
        LangfuseError: {
            message: string;
            error: string;
        };
        /**
         * @description The project's test spend caps and how long eval outputs are kept. Each
         *     cap is the project's own setting; a default is only the value a new
         *     project starts with.
         */
        TestSettings: {
            /** @description The most one run tag spends. Absent, 0 or below means 5. */
            run_cap_usd?: number;
            /** @description The most all test calls spend in one UTC day. Absent, 0 or below means 50. */
            daily_cap_usd?: number;
            /**
             * @description The most the playground's calls (run tags that start with
             *     `playground-`) spend in one UTC day. Absent, 0 or below means 5.
             */
            playground_daily_cap_usd?: number;
            /** @description How many days eval outputs are kept. Absent, 0 or below means 90. */
            output_days?: number;
        };
        /**
         * @description A dataset of cases to run, or of a rubric's labelled examples.
         * @enum {string}
         */
        DatasetKind: "cases" | "labels";
        /**
         * @description A case's split, or the split a run or gate reads (`all` means both).
         * @enum {string}
         */
        EvalSplit: "dev" | "holdout" | "all";
        /** @enum {string} */
        CandidateKind: "variant" | "stable" | "settings" | "file" | "runner" | "recorded" | "recorded_run";
        /** @enum {string} */
        ScorerType: "regex" | "exact" | "contains" | "json_valid" | "json_schema" | "json_fields" | "numeric" | "length" | "judge" | "pairwise" | "trace_tools" | "trace_loops" | "trace_limits";
        /** @enum {string} */
        JudgeKind: "classify" | "pairwise";
        /** @enum {string} */
        RunKind: "run" | "calibration" | "backfill" | "online" | "rescore" | "import" | "trace_backfill" | "trace_online";
        /** @enum {string} */
        RunStatus: "running" | "paused" | "done" | "stopped" | "failed";
        /**
         * @description Who makes a run's calls - the server, or a client that posts its results.
         * @enum {string}
         */
        RunExecutor: "server" | "client";
        /** @enum {string} */
        ResultStatus: "ok" | "error" | "reused" | "skipped";
        /** @enum {string} */
        ScoreState: "scored" | "unscored" | "grader_error";
        /** @enum {string} */
        ScoreSource: "code" | "judge" | "human" | "feedback" | "imported";
        /** @enum {string} */
        GateAnswer: "pass" | "regression" | "undecided";
        /**
         * @description A judge decides a gate only at status `gate`.
         * @enum {string}
         */
        JudgeStatus: "uncalibrated" | "advisory" | "gate";
        /** @enum {string} */
        LabelStatus: "pending" | "done" | "skipped" | "expired";
        /** @description A rubric object - the questions a judge and people answer about an output. */
        RubricSpec: {
            instructions?: string;
            criteria: components["schemas"]["Criterion"][];
            codes?: components["schemas"]["Code"][];
            calibration?: components["schemas"]["CalibrationBar"];
            subject?: components["schemas"]["EvalSubject"];
        };
        /** @description One question of a rubric, answered with one of its choices. */
        Criterion: {
            name: string;
            question: string;
            choices: components["schemas"]["Choice"][];
            ordinal?: boolean;
            /** @description Absent or 0 means 1. */
            weight?: number;
        };
        /** @description One answer to a criterion and its score in [0, 1]. */
        Choice: {
            key: string;
            score: number;
        };
        /** @description A tag a labeller may add, such as invented_fact. */
        Code: {
            key: string;
            description?: string;
        };
        /** @description What a judge of the rubric must reach to decide a gate. */
        CalibrationBar: {
            /** @description Held-out labels per criterion. Absent or 0 means 30. */
            min_labels?: number;
            /** @description The lowest kappa lower bound. Absent means 0.6. */
            min_kappa?: number | null;
            /** @description The share of items a second person labels. */
            double_label_share?: number;
        };
        /** @description A judge object. Exactly one of `model`, `runner` and `panel` is set. */
        JudgeSpec: {
            rubric: string;
            kind: components["schemas"]["JudgeKind"];
            model?: string;
            /** @description A subscription runner such as "claude/sonnet", for the CLI only. */
            runner?: string;
            /** @description 2 to 5 registry models. */
            panel?: string[];
            thinking?: components["schemas"]["ThinkingLevel"];
            max_tokens?: number;
            temperature?: number | null;
            reasoning?: boolean;
            /** @description Absent uses the built-in template of the kind. */
            template?: string;
        };
        /**
         * @description A suite object - what good means for one operation, or for whole
         *     traces or sessions. A call suite names its operation and dataset; a
         *     trace or session suite names no operation, and its dataset is
         *     optional.
         */
        SuiteSpec: {
            operation?: string;
            dataset?: string;
            scorers: components["schemas"]["ScorerSpec"][];
            /** @description Absent or 0 means 0.5. */
            item_pass?: number;
            /** @description Absent or 0 means 1. */
            repeats?: number;
            /** @description Absent or 0 means the project's `tests.run_cap_usd`. */
            cap_usd?: number;
            gate?: components["schemas"]["GateSpec"];
            online?: components["schemas"]["OnlineSpec"] | null;
            default?: boolean;
            promotes?: string[];
            /** @description The operation's quality floor in [0, 1]. Absent or 0 means none. */
            floor?: number;
            subject?: components["schemas"]["EvalSubject"];
            /** @description A trace or session suite's trace filter, which picks the traces for backfill and online scoring. At most 2048 bytes of UTF-8, so text outside ASCII allows fewer characters than `maxLength`. */
            where?: string;
        };
        /** @description One scorer of a suite, run in suite order. */
        ScorerSpec: {
            name: string;
            type: components["schemas"]["ScorerType"];
            required?: boolean;
            sufficient?: boolean;
            /** @description Absent or 0 means 1. */
            weight?: number;
            /** @description The pattern of a regex scorer. */
            pattern?: string;
            /** @description The value of an exact or contains scorer. Absent compares with the case's expected answer. */
            value?: string;
            /** @description The JSON schema of a json_schema scorer. */
            schema?: unknown;
            /** @description The fields of a json_fields scorer. Absent means all. */
            fields?: string[];
            /** @description The lower bound of a numeric or length scorer. */
            min?: number | null;
            /** @description The upper bound of a numeric or length scorer. */
            max?: number | null;
            /** @description The judge of a judge or pairwise scorer. */
            judge?: string;
            /** @description The tools of a trace_tools scorer. */
            tools?: string[];
            match?: components["schemas"]["ToolMatch"];
            /** @description The limits of a trace_loops or trace_limits scorer. */
            limits?: components["schemas"]["TraceLimits"] | null;
        };
        /** @description A suite's gate rule. */
        GateSpec: {
            split?: components["schemas"]["EvalSplit"];
            max_drop?: number;
            min?: number | null;
            /** @description Absent or 0 means 20. */
            min_n?: number;
            /** @description Absent means 0.1. */
            max_grader_errors?: number | null;
            /** @description Absent means 0.1. */
            max_errors?: number | null;
            /** @description The candidate's cost per generated item. Absent or 0 means no limit. */
            max_cost_usd?: number;
            /**
             * Format: int64
             * @description The candidate's p95 latency. Absent or 0 means no limit.
             */
            max_latency_ms?: number;
            /** @description Absent or 0 means every case of the split. */
            sample?: number;
            /** Format: int64 */
            seed?: number;
        };
        /** @description Scores a share of the operation's live calls every period. */
        OnlineSpec: {
            share: number;
            /** @description A Go duration such as "1h", at least 1m. */
            every: string;
            label_per_day?: number;
            /**
             * @description A trace or session suite's wait after a trace ends (a session's
             *     last trace) before it is scored, a Go duration from 10s to 24h.
             *     Absent means 2m for a trace suite and 10m for a session suite.
             */
            settle?: string;
        };
        /** @description A named set of cases. `cases`, `dev` and `holdout` count its live cases. */
        Dataset: {
            name: string;
            kind: components["schemas"]["DatasetKind"];
            subject?: components["schemas"]["EvalSubject"];
            operation?: string;
            rubric?: string;
            description?: string;
            /** Format: date-time */
            created_at: string;
            cases: number;
            dev: number;
            holdout: number;
        };
        /**
         * @description One input with an optional expected answer and recorded output. `split`
         *     and `valid_from` are set on read and ignored on write.
         */
        Case: {
            id: string;
            split?: components["schemas"]["EvalSplit"];
            input: components["schemas"]["Request"];
            /** @description Any JSON - a string, an object, a Response, or an array of CaseLabel in a labels dataset. */
            expected?: unknown;
            recorded?: components["schemas"]["Response"] | null;
            meta?: components["schemas"]["CaseMeta"];
            /** @description A trace or session case's transcript. */
            trace?: components["schemas"]["TraceTranscript"] | null;
            /** Format: date-time */
            valid_from?: string;
        };
        /** @description Where a case came from. Tenant, entity and unit go on its calls. */
        CaseMeta: {
            tenant?: string;
            entity?: string;
            unit?: string;
            call_id?: string;
            /** @description A labelled example's case id or call id, whose output it answered. */
            source_case?: string;
            /** @description A trace case's trace. */
            trace_id?: string;
            /** @description A session case's session. */
            session_id?: string;
        };
        /** @description One person's labels of a labelled example. */
        CaseLabel: {
            labeler: string;
            /** @description Criterion name to choice key. */
            choices: {
                [key: string]: string;
            };
            codes?: string[];
            /** Format: date-time */
            at: string;
        };
        /** @description What a case write did. */
        CaseCounts: {
            added: number;
            changed: number;
            unchanged: number;
            /** @description The cases a dataset revert closed; absent on other writes. */
            removed?: number;
        };
        /** @description One way to produce an output, parsed from its string. Results name it by `raw`. */
        Candidate: {
            kind: components["schemas"]["CandidateKind"];
            raw: string;
            variant?: string;
            override?: components["schemas"]["Settings"] | null;
            file?: string;
            operation?: string;
            runner?: string;
            model?: string;
            recorded_run?: string;
            recorded_candidate?: string;
        };
        /**
         * @description What starting a run asks for. `files` holds, by name, the text of each
         *     file a candidate names (`file:` and `settings:<file>`).
         */
        StartRun: {
            kind?: components["schemas"]["RunKind"];
            suite?: string;
            /**
             * @description A run's dataset, on the suite's operation. Absent or empty means
             *     the suite's own dataset. Only a run of kind `run` takes it.
             */
            dataset?: string;
            /** @description A calibration run's judge. */
            judge?: string;
            candidates?: string[];
            baseline?: string;
            split?: components["schemas"]["EvalSplit"];
            repeats?: number;
            cap_usd?: number;
            sample?: number;
            /** Format: int64 */
            seed?: number;
            precision?: number;
            fresh?: boolean;
            executor?: components["schemas"]["RunExecutor"];
            files?: {
                [key: string]: string;
            };
            calls?: components["schemas"]["RunCalls"] | null;
            parent?: string;
        };
        /** @description The calls a backfill or online run scores. */
        RunCalls: {
            /** Format: date-time */
            since: string;
            /** Format: date-time */
            until?: string;
            /** @description Absent or 0 means 1. */
            share?: number;
        };
        /** @description One eval run. */
        EvalRun: {
            id: string;
            project: string;
            kind: components["schemas"]["RunKind"];
            suite?: string;
            /** Format: int64 */
            suite_version?: number;
            specs: components["schemas"]["RunSpecs"];
            dataset?: string;
            /** Format: date-time */
            dataset_as_of?: string | null;
            split: components["schemas"]["EvalSplit"];
            sample_n?: number;
            /** Format: int64 */
            sample_seed?: number;
            repeats: number;
            fresh?: boolean;
            stop_precision?: number;
            candidates: components["schemas"]["Candidate"][];
            baseline?: string;
            call_filter?: components["schemas"]["RunCalls"] | null;
            executor: components["schemas"]["RunExecutor"];
            status: components["schemas"]["RunStatus"];
            stop_reason?: string;
            /** Format: date-time */
            resume_at?: string | null;
            cap_usd: number;
            spent_usd: number;
            parent_run?: string;
            /** @description What a run kind keeps of its own, such as the online watermark. */
            context?: unknown;
            summary?: components["schemas"]["RunSummary"] | null;
            created_by: string;
            created_by_kind: string;
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            finished_at?: string | null;
            /** @description An imported run's id in the tool it came from. */
            external_id?: string;
        };
        /** @description The specs a run copied at its start. */
        RunSpecs: {
            suite?: components["schemas"]["SuiteSpec"] | null;
            /** @description By judge name. */
            judges?: {
                [key: string]: components["schemas"]["RunJudge"];
            };
        };
        /** @description One judge as a run copied it. */
        RunJudge: {
            /** Format: int64 */
            version: number;
            spec: components["schemas"]["JudgeSpec"];
            rubric: components["schemas"]["RubricSpec"];
            /** Format: int64 */
            rubric_version: number;
            /** @description The judge's model or panel models' versions, by name. */
            model_versions?: {
                [key: string]: number;
            };
        };
        /**
         * @description One (case, candidate, repeat) of a run. `state` is empty for an error
         *     or a skipped item.
         */
        EvalResult: {
            id: string;
            run_id: string;
            case_id: string;
            /** Format: date-time */
            case_valid_from?: string | null;
            call_id?: string;
            trace_id?: string;
            session_id?: string;
            candidate: string;
            repeat: number;
            split: components["schemas"]["EvalSplit"];
            config_hash?: string;
            status: components["schemas"]["ResultStatus"];
            error_kind?: string;
            gen_call_id?: string;
            score: number | null;
            /** @description The score of the code scorers alone; null when the suite has none. */
            code_score: number | null;
            state: components["schemas"]["ScoreState"] | "";
            decided_by?: string;
            /** @description Generation plus scorers. */
            cost_usd: number;
            /** @description Generation only. */
            gen_cost_usd: number;
            /** Format: int64 */
            latency_ms: number;
            reused_from?: string;
            output?: components["schemas"]["Response"] | null;
            scores?: components["schemas"]["Score"][];
            /** Format: date-time */
            created_at: string;
        };
        /** @description One number or choice on a result, a call, a trace (or one span of it) or a session. */
        Score: {
            id: string;
            result_id?: string;
            call_id?: string;
            trace_id?: string;
            span_id?: string;
            session_id?: string;
            run_id?: string;
            name: string;
            criterion?: string;
            source: components["schemas"]["ScoreSource"];
            rubric?: string;
            /** Format: int64 */
            rubric_version?: number;
            judge?: string;
            /** Format: int64 */
            judge_version?: number;
            /** Format: int64 */
            judge_model_version?: number;
            labeler?: string;
            state: components["schemas"]["ScoreState"];
            choice?: string;
            codes?: string[];
            value?: number | null;
            reason?: string;
            comment?: string;
            external_id?: string;
            /** Format: date-time */
            created_at: string;
        };
        /** @description What a run reports. */
        RunSummary: {
            candidates: components["schemas"]["CandidateSummary"][];
            diffs?: components["schemas"]["PairedDiff"][];
            /** @description The same pairs on the code score. */
            code_diffs?: components["schemas"]["PairedDiff"][];
            pairwise?: components["schemas"]["PairwiseSummary"][];
            /** @description Judge name to Krippendorff's alpha inside its panel. */
            panel_alpha?: {
                [key: string]: number;
            };
            funnel?: components["schemas"]["Funnel"] | null;
        };
        /**
         * @description One candidate's numbers. `score` is the mean of its case scores, a case's
         *     score being the mean of its scored repeats, with a 95% interval [`low`,
         *     `high`]: Wilson when every case score is 0 or 1, else a bootstrap that
         *     resamples the cases; `interval` names the method.
         */
        CandidateSummary: {
            candidate: string;
            n: number;
            scored: number;
            passed: number;
            grader_errors: number;
            unscored: number;
            errors: number;
            skipped: number;
            reused: number;
            score: number | null;
            low: number | null;
            high: number | null;
            /** @description "wilson" or "bootstrap". */
            interval?: string;
            /** @description The mean spread across repeats. */
            noise?: number | null;
            code_scored: number;
            code_score: number | null;
            code_low: number | null;
            code_high: number | null;
            cost_usd: number;
            generated: number;
            gen_cost_per_item_usd: number;
            /** Format: int64 */
            latency_p50_ms: number;
            /** Format: int64 */
            latency_p95_ms: number;
        };
        /** @description The candidate minus the baseline over the cases both scored, with a 95% interval. */
        PairedDiff: {
            candidate: string;
            baseline: string;
            n: number;
            diff: number | null;
            low: number | null;
            high: number | null;
            flips?: components["schemas"]["Flip"][];
            holdout_flips?: number;
        };
        /** @description A case that passes on one side of a diff and fails on the other. */
        Flip: {
            case_id: string;
            split: components["schemas"]["EvalSplit"];
            /** @description The candidate that passes. */
            passes: string;
        };
        /** @description One pairwise judge's comparison of a candidate with the baseline. */
        PairwiseSummary: {
            judge: string;
            candidate: string;
            baseline: string;
            pairs: number;
            wins: number;
            losses: number;
            ties: number;
            flips: number;
            flip_rate: number | null;
            grader_errors: number;
        };
        /** @description What a backfill or online run did with the calls it read. */
        Funnel: {
            sampled: number;
            skipped_sampling: number;
            skipped_no_capture: number;
        };
        /** @description The gate's answer for a candidate against the run's baseline. */
        GateDecision: {
            answer: components["schemas"]["GateAnswer"];
            reasons?: string[];
            /** @description About how many more scored cases would settle it. */
            need_more?: number;
        };
        /** @description One output waiting for people's labels on one rubric. */
        LabelItem: {
            id: string;
            rubric: string;
            subject_key: string;
            result_id?: string;
            call_id?: string;
            trace_id?: string;
            session_id?: string;
            priority: number;
            reason: string;
            labels_needed: number;
            labels_done: number;
            labelers?: string[];
            locked_by?: string;
            /** Format: date-time */
            locked_until?: string | null;
            status: components["schemas"]["LabelStatus"];
            /** Format: date-time */
            created_at: string;
        };
        /** @description One rubric's counts of label items. */
        LabelQueue: {
            rubric: string;
            pending: number;
            done: number;
            skipped: number;
            locked: number;
        };
        /** @description An item to label, with its text. It never holds the judge's choice. */
        LabelTask: {
            id: string;
            rubric: string;
            reason: string;
            input: components["schemas"]["Request"];
            output: string;
            /** @description A trace or session item's transcript. */
            trace?: components["schemas"]["TraceTranscript"] | null;
            call_id?: string;
            run_id?: string;
            case_id?: string;
            operation?: string;
            variant?: string;
            model?: string;
            /** Format: date-time */
            locked_until: string;
        };
        /** @description One measurement of one judge version against people's labels. */
        Calibration: {
            id: string;
            judge: string;
            /** Format: int64 */
            judge_version: number;
            /** Format: int64 */
            rubric_version: number;
            /** Format: int64 */
            judge_model_version: number;
            run_id?: string;
            metrics: components["schemas"]["CalibrationMetrics"];
            status: components["schemas"]["JudgeStatus"];
            reason?: string;
            /** Format: date-time */
            created_at: string;
        };
        /** @description A calibration's numbers. `choice_keys` holds each criterion's choice keys as calibrated. */
        CalibrationMetrics: {
            criteria: components["schemas"]["CriterionMetrics"][];
            people_alpha: number | null;
            people_items: number;
            bias: components["schemas"]["CalibrationBias"];
            dev: components["schemas"]["CalibrationDev"];
            choice_keys: {
                [key: string]: string[];
            };
        };
        /**
         * @description One criterion's numbers on held-out labels. `confusion` rows are the
         *     people's choice and columns the judge's, both in `choices` order.
         */
        CriterionMetrics: {
            criterion: string;
            held_out: number;
            weighted: boolean;
            kappa: number | null;
            kappa_lower: number | null;
            kappa_upper: number | null;
            accuracy: number | null;
            choices: string[];
            confusion: number[][];
            precision: {
                [key: string]: number | null;
            };
            recall: {
                [key: string]: number | null;
            };
            codes?: {
                [key: string]: number | null;
            };
        };
        /** @description The bias checks. */
        CalibrationBias: {
            length_corr_diff: number | null;
            same_family: boolean | null;
            flip_rate: number | null;
        };
        /** @description The judge against people on dev labels. */
        CalibrationDev: {
            pairs: number;
            disagreements: number;
            grader_errors: number;
        };
        DatasetList: {
            datasets: components["schemas"]["Dataset"][];
        };
        PutDatasetRequest: {
            kind: components["schemas"]["DatasetKind"];
            subject?: components["schemas"]["EvalSubject"];
            operation?: string;
            rubric?: string;
            description?: string;
        };
        DatasetWrite: {
            dataset: components["schemas"]["Dataset"];
            /** @description The write's change, with `id` 0 on a dry run; null when nothing changed. */
            change: components["schemas"]["Change"] | null;
        };
        ChangeResult: {
            /** @description The write's change, with `id` 0 on a dry run; null when nothing changed. */
            change: components["schemas"]["Change"] | null;
        };
        CaseList: {
            cases: components["schemas"]["Case"][];
            /** @description Pass as `cursor` for the next page; absent on the last. */
            next_cursor?: string;
        };
        /**
         * @description Picks the recorded calls whose inputs become cases. `since` is
         *     required unless `trace` is set. `trace` and `trace_where` narrow the
         *     calls to those of the traces they name; set one of them at most.
         */
        FromCallsRequest: {
            /** @description Defaults to the dataset's operation. */
            operation?: string;
            variant?: string;
            tenant?: string;
            status?: string;
            experiment?: string;
            /** Format: date-time */
            since?: string;
            /** Format: date-time */
            until?: string;
            /** @description How many calls to take, 1 to 10000; 0 or absent takes every call found, up to 10000. */
            sample?: number;
            /**
             * @description "recorded" makes each call's output the case's expected answer.
             * @enum {string}
             */
            expected?: "" | "recorded";
            /** @description Only the calls of this trace. A sensitive trace is refused. */
            trace?: string;
            /**
             * @description Only the calls of the traces this trace filter matches, by trace
             *     start from `since` to `until`, at most 1000 traces read. Sensitive
             *     traces are skipped and counted in `skipped_sensitive_traces`.
             */
            trace_where?: string;
        };
        /** @description What adding cases from calls did, and how the calls read became cases. */
        FromCallsResult: {
            added: number;
            changed: number;
            unchanged: number;
            /** @description The distinct calls read. */
            calls: number;
            /** @description Calls with no usable capture - none kept, sensitive, expired, truncated or not decodable. */
            skipped_no_capture: number;
            /** @description Calls with privacy zdr. */
            skipped_zero_retention: number;
            /** @description The cases made. */
            sampled: number;
            /** @description True when the read stopped at 100000 rows, or `trace_where` matched more than 1000 traces. */
            capped: boolean;
            /** @description Traces `trace_where` matched that are sensitive, so no case is made from them. */
            skipped_sensitive_traces: number;
        };
        RevertDatasetRequest: {
            /**
             * Format: date-time
             * @description The time to put the cases back to; absent undoes the newest write.
             */
            to?: string;
        };
        RunList: {
            runs: components["schemas"]["EvalRun"][];
            /** @description Pass as `cursor` for the next page; absent on the last. */
            next_cursor?: string;
        };
        ResultList: {
            results: components["schemas"]["EvalResult"][];
            /** @description Pass as `cursor` for the next page; absent on the last. */
            next_cursor?: string;
        };
        CaseExplain: {
            case: components["schemas"]["Case"];
            results: components["schemas"]["EvalResult"][];
        };
        RunDiff: {
            /** @description The run's id, so a client can name the run in its next step. Always set. */
            run_id?: string;
            diffs: components["schemas"]["PairedDiff"][];
            /**
             * @description The same pairs on the code score, which the gate reads while a
             *     judge of the suite is below `gate`. Empty when the suite has no
             *     code scorer. Held-out flips are listed to people and admin keys
             *     only, as in `diffs`.
             */
            code_diffs: components["schemas"]["PairedDiff"][];
            pairwise: components["schemas"]["PairwiseSummary"][];
        };
        RescoreRequest: {
            cap_usd?: number;
            /** @description Ask every judge again, reusing no earlier verdict. */
            fresh?: boolean;
        };
        /**
         * @description One post of a client run, by the run's creator. Every result and call
         *     is checked before anything is written, and one failure refuses the
         *     whole post. A result the run already holds is left out with its call
         *     row, so a post sent twice writes nothing twice. A post with nothing in
         *     it keeps the run's heartbeat: a running client run with no post for 10
         *     minutes is stopped with reason `client_gone`.
         */
        PostResultsRequest: {
            results?: components["schemas"]["EvalResult"][];
            /**
             * @description The call rows of the runner results: one per runner result with a
             *     `gen_call_id`, with that `call_id` and vendor `runner.<runner>`.
             *     The server records each in its ledger with cost 0, cost source
             *     `subscription`, source `eval` and the run's tag, keeping only
             *     `started_at`, `vendor_model`, `status`, `error_kind`, `usage`,
             *     `latency_ms` and `finish_reason`.
             */
            calls?: components["schemas"]["CallRow"][];
            /** @description Earlier outputs to reuse; the answer's `reused` holds those found. A fresh run finds none. */
            reuse?: components["schemas"]["ReuseKey"][];
            /**
             * @description First take a `paused` run, or one `stopped` with reason
             *     `client_gone`, back to `running`. A running run stays as it is; any
             *     other answers 409.
             */
            resume?: boolean;
        };
        ReuseKey: {
            case_id: string;
            /** Format: date-time */
            case_valid_from?: string;
            config_hash: string;
            repeat: number;
        };
        PostResultsResponse: {
            inserted: number;
            /** @description The newest earlier result found for each reuse key, with its output. */
            reused: components["schemas"]["EvalResult"][];
        };
        FinishRunRequest: {
            /**
             * @description `stopped` needs a `stop_reason`, and `paused` a `stop_reason` and a
             *     `resume_at` in the future. A pause runs no end hook. `done` keeps
             *     only the `stop_reason` `precision`, when the precision stop rule
             *     ended the run.
             * @enum {string}
             */
            status: "done" | "failed" | "stopped" | "paused";
            stop_reason?: string;
            /** Format: date-time */
            resume_at?: string;
        };
        ImportRequest: {
            /** @description The file's text; base64 when `encoding` is base64. */
            file: string;
            /** @enum {string} */
            encoding?: "" | "base64";
            /** @description The mapping YAML of the json format. */
            map?: string;
            /**
             * Format: date-time
             * @description When the runs were made, in the tool they come from: each run's created_at and finished_at, and the
             *     created_at of its scores that carry none. A json mapping's run_at wins. After 2000-01-01T00:00:00Z and not
             *     after now. Admin keys only (403 `forbidden`), as is a file that dates its run. Eval import only.
             */
            at?: string;
            /** @description Who made the runs; their created_by. A json mapping's run_by wins. Admin keys only. Eval import only. */
            by?: string;
            /**
             * @description The runs' id in the tool they come from; with several runs, run i's is `<external_id>/<run name>`. A json
             *     mapping's run_id wins. A run whose external id the project holds is skipped. Eval import only.
             */
            external_id?: string;
        };
        ImportResult: {
            runs: components["schemas"]["EvalRun"][];
            results: number;
            scores: number;
            labels: number;
            /** @description The labelled examples a label import added or changed. */
            examples?: number;
            /** @description External ids of runs imported before; none was written again. */
            skipped: string[];
        };
        LangfuseImportRequest: {
            /**
             * Format: uri
             * @description The Langfuse base URL, like https://langfuse.example.com; a path under it is kept.
             */
            url: string;
            /** @description The name of the secret that holds the Langfuse public key. */
            public_key_secret: string;
            /** @description The name of the secret that holds the Langfuse secret key. */
            secret_key_secret: string;
            datasets?: string[];
            /** Format: date-time */
            since?: string;
            /** @description The operation the imported datasets belong to. */
            operation: string;
        };
        LangfuseImportResult: {
            /** @description The runs this import wrote, each of kind `import`. */
            runs: components["schemas"]["EvalRun"][];
            results: number;
            /** @description The scores written on results and on calls. */
            scores: number;
            datasets: number;
            /** @description The cases added or changed. */
            cases: number;
            /** @description The scores whose trace id and observation id no call carries as its `external_id`. */
            skipped_no_call: number;
            /** @description What a limit cut short, like `scores: 50000`, and the items skipped for having no input. */
            capped: string[];
        };
        CalibrationAnswer: {
            judge: string;
            /** Format: int64 */
            version: number;
            status: components["schemas"]["JudgeStatus"];
            reason?: string;
            /** @description The held-out labels each criterion needs for status `gate`, from the rubric's calibration bar (default 30). */
            min_labels?: number;
            /** @description The kappa lower bound each criterion needs for status `gate`, from the rubric's calibration bar (default 0.6). */
            min_kappa?: number;
            calibration: components["schemas"]["Calibration"] | null;
            history: components["schemas"]["Calibration"][];
        };
        LabelQueueList: {
            queues: components["schemas"]["LabelQueue"][];
        };
        /** @description The outputs to label - a run's results, or the operation's calls. */
        EnqueueLabelsRequest: {
            rubric: string;
            run?: string;
            calls?: components["schemas"]["EnqueueCalls"];
            traces?: components["schemas"]["TraceLabelSource"];
        };
        EnqueueCalls: {
            operation?: string;
            /** Format: date-time */
            since?: string;
            /** Format: date-time */
            until?: string;
            n?: number;
        };
        EnqueueLabelsResult: {
            added: number;
            /** @description Outputs already in the rubric's queue. */
            duplicates: number;
            /** @description Outputs that cannot be labelled - no stored output or capture, a sensitive operation or zero retention. */
            skipped: number;
        };
        NextLabelRequest: {
            rubric: string;
        };
        NextLabelAnswer: {
            item: components["schemas"]["LabelTask"] | null;
        };
        SubmitLabelRequest: {
            /** @description Criterion name to choice key. */
            choices: {
                [key: string]: string;
            };
            codes?: string[];
        };
        SubmitLabelAnswer: {
            judge: components["schemas"]["JudgeChoice"] | null;
        };
        /** @description What the judge chose on the same output. */
        JudgeChoice: {
            judge: string;
            /** Format: int64 */
            version: number;
            choices: {
                [key: string]: string;
            };
        };
        PostScoresRequest: {
            scores: components["schemas"]["ScoreInput"][];
        };
        /**
         * @description One score on a call, a trace (with or without one span of it) or a
         *     session: set exactly one of `call_id`, `trace_id` and `session_id`,
         *     and `span_id` only with `trace_id`. Set `value` or `choice`, not
         *     both. The comment is dropped when the target may be sensitive.
         */
        ScoreInput: {
            call_id?: string;
            /** @description A trace, 32 lowercase hex. */
            trace_id?: string;
            /**
             * @description A span of the trace, 16 lowercase hex. A span that became a
             *     ledger row also gives the score that row's call id.
             */
            span_id?: string;
            session_id?: string;
            name: string;
            value?: number;
            choice?: string;
            comment?: string;
            /**
             * @description A repeat with the same `external_id` replaces the app's score that
             *     holds it. An imported score or a score on a run result that holds
             *     it is never replaced: the request answers 409.
             */
            external_id?: string;
        };
        ScoreList: {
            scores: components["schemas"]["Score"][];
        };
        /**
         * @description The observability block of the settings object: where spans go, where
         *     notifications go, how OTLP ingest works, the trace link and the health
         *     channel. Only `admin` writes the settings, so only `admin` can send
         *     data out.
         */
        ObservabilitySettings: {
            /** @description The span exporters, by name. */
            exporters?: {
                [key: string]: components["schemas"]["ExporterSpec"];
            };
            /** @description The notification channels, by name. Alerts name them in `notify`. */
            channels?: {
                [key: string]: components["schemas"]["ChannelSpec"];
            };
            ingest?: components["schemas"]["IngestSettings"];
            /**
             * @description A link to one trace in the user's trace tool, holding `{trace_id}`,
             *     like `https://traces.example.com/trace/{trace_id}`. An http or https
             *     URL once `{trace_id}` is filled in. The app's "Open trace" uses it.
             */
            trace_url?: string;
            /** @description The channel of `channels` that health notifications go to. */
            health_channel?: string;
            traces?: components["schemas"]["TraceSettings"];
        };
        /**
         * @description One place spans go: an OTLP/HTTP traces endpoint, with what to send
         *     there. The endpoint passes the same URL check as `change_webhook_url`.
         */
        ExporterSpec: {
            /**
             * Format: uri
             * @description The traces URL, like `https://otel.example.com/v1/traces`.
             */
            endpoint: string;
            /**
             * @description Absent means `http/protobuf`.
             * @enum {string}
             */
            protocol?: "http/protobuf" | "http/json";
            /** @description A secret holding `k=v,k=v`, the `OTEL_EXPORTER_OTLP_HEADERS` format. */
            headers_ref?: string;
            /**
             * @description How much of a call's text a span carries: `ref` (the default),
             *     `none` or `full`. A sensitive call's text is never sent.
             * @enum {string}
             */
            content?: "ref" | "none" | "full";
            /** @description The share of clean calls kept, more than 0 and at most 1. 0 or absent means 1. */
            sample?: number;
            /** @description Only calls of these groups; empty means all. */
            groups?: string[];
            /** @description Only calls of these operations; empty means all. */
            operations?: string[];
            /** @description The spans' `service.name`. Absent means `bobr`. */
            service_name?: string;
            /** @description Also write `gen_ai.system` and the older usage attribute names. */
            legacy?: boolean;
            disabled?: boolean;
        };
        /**
         * @description Where notifications go: a `webhook` that gets the whole notification
         *     as JSON, signed with the secret `secret_ref` names, or a `slack`
         *     incoming webhook, whose URL is a secret named by `url_ref`.
         */
        ChannelSpec: {
            /** @enum {string} */
            type: "webhook" | "slack";
            /**
             * Format: uri
             * @description Webhook only, where to post. Set exactly one of `url` and `url_ref`.
             */
            url?: string;
            /** @description A secret holding the URL. A Slack URL always goes here. */
            url_ref?: string;
            /** @description Webhook only, the secret that signs each post (`X-Bobr-Signature`). */
            secret_ref?: string;
            disabled?: boolean;
        };
        /** @description How `POST /otlp/v1/traces` takes spans in. */
        IngestSettings: {
            /** @description Hosts whose spans are bobr's own calls, beside the host of `BOBR_PUBLIC_URL`. A host name, without a scheme, port or path. */
            gateway_hosts?: string[];
            /** @description The span attributes that name the operation, in order. Empty means the built-in list. */
            operation_attributes?: string[];
            /** @description Per project and process. 0 or absent means 60,000. */
            max_spans_per_minute?: number;
        };
        /**
         * @description The spec of an alert object. It fires when `measure`, over the last
         *     `window` of calls that `where` keeps, meets `condition` for `for`,
         *     and notifies the channels of `notify`.
         */
        AlertSpec: {
            /** @description A measure of the analytics catalog, like `error_rate`. */
            measure: string;
            /** @description The filter grammar, as in `POST /admin/v1/query`. */
            where?: string;
            /** @description A dimension that is not only a filter. Each value is its own series, the top 50. */
            by?: string;
            /** @description A duration from 1m to 24h, like `5m`. */
            window: string;
            condition: components["schemas"]["Condition"];
            /**
             * @description Empty compares the value itself. `previous` (the window before)
             *     and `week` (the same window a week earlier) make
             *     `condition.value` a percent change.
             * @enum {string}
             */
            compare?: "" | "previous" | "week";
            /** @description With fewer calls in the window, no decision. Absent means 20. */
            min_calls?: number;
            /** @description How long the condition must hold before the alert fires, a duration. Absent means at once. */
            for?: string;
            /** @description How often to notify again while it fires, a duration. Absent means never. */
            repeat?: string;
            /** @description Channel names of the settings' `observability.channels`. */
            notify?: string[];
            /**
             * @description Absent or empty means `warning`.
             * @enum {string}
             */
            severity?: "" | "warning" | "critical";
            /** Format: date-time */
            muted_until?: string | null;
            mute_reason?: string;
            disabled?: boolean;
        };
        /** @description What must hold of an alert's value for it to fire. */
        Condition: {
            /** @enum {string} */
            op: ">" | ">=" | "<" | "<=";
            value: number;
        };
        /** @description The `data` of an alert's notification. */
        AlertData: {
            /**
             * @description The new state.
             * @enum {string}
             */
            state: "firing" | "resolved";
            alert: string;
            /** @description The `by` value; absent without `by`. */
            series?: string;
            measure: string;
            value: number;
            threshold: number;
        };
        /** @description One analytics query. */
        QuerySpec: {
            /**
             * @description `attempts` (the default) reads one row per ledger row; `calls`
             *     one row per call, with its dimensions and status from its last
             *     attempt and its cost over every attempt. `traces` reads one row
             *     per trace summary and `spans` one row per span, each with its own
             *     measures and dimensions.
             * @enum {string}
             */
            grain?: "attempts" | "calls" | "traces" | "spans";
            /** @description Measures of the catalog, like `calls`, `cost_usd` or `latency_p95_ms`. */
            measures?: string[];
            /** @description At most two dimensions that are not only filters. */
            by?: string[];
            /**
             * @description The filter grammar: terms separated by spaces, all ANDed, each
             *     `key:value`, a leading `-` negating it. Commas OR values, a
             *     trailing `*` matches a prefix, and cost, latency, ttft, tokens,
             *     attempt and tier take `>`, `>=`, `<` and `<=`. For example
             *     `operation:support.* -status:ok cost:>0.01`.
             */
            where?: string;
            /** Format: date-time */
            since?: string;
            /** Format: date-time */
            until?: string;
            /** @description Only in a saved view: from that long ago until now, a whole number followed by m, h or d (a day is 24 hours). A view with a window takes no since or until. POST /admin/v1/query refuses it in its body. */
            window?: string;
            /**
             * @description A series over time, in UTC buckets. Absent means one row per key.
             * @enum {string}
             */
            interval?: "hour" | "day" | "week";
            /**
             * @description Also answer the earlier window, `previous` or a `week` before, and the change.
             * @enum {string}
             */
            compare?: "" | "previous" | "week";
            /** @description `<measure>` lowest first, `-<measure>` highest first, `delta:<measure>` most grown first. */
            order?: string;
            /** @description The top keys kept, the rest folded into `_other`. 0 or absent means 10. */
            limit?: number;
            /** @description Read the ledger, never the hourly rollups. */
            raw?: boolean;
            /** @description A saved view to run. Fields sent beside it override the view's. */
            saved?: string;
        };
        /**
         * @description The answer of a query. `columns` lists each `by` dimension (kind
         *     `key`), then the time bucket (kind `time`) when there is an interval,
         *     then each measure (kind `measure`).
         */
        QueryResult: {
            columns: components["schemas"]["Column"][];
            rows: components["schemas"]["QueryRow"][];
            totals: components["schemas"]["QueryRow"];
            /** @description The parsed `where`, so a client draws its filters without parsing it. */
            filters: components["schemas"]["Filter"][];
            /** @enum {string} */
            source: "raw" | "rollup" | "mixed";
            /** @description A percentile came from a rollup histogram. */
            approximate: boolean;
        };
        /**
         * @description One row. `keys` holds one value per key and time column (`_other` for
         *     the folded rest; a time key is the bucket's start in RFC 3339, UTC).
         *     `values` holds one value per measure, in the order of `measures`; a
         *     ratio or a percentile over no rows is 0.
         */
        QueryRow: {
            keys: string[];
            values: (number | null)[];
            /** @description With `compare`, the earlier window's values. */
            previous?: (number | null)[];
            /** @description With `compare`, value minus previous. */
            delta?: (number | null)[];
        };
        Column: {
            name: string;
            /** @enum {string} */
            kind: "key" | "time" | "measure";
            /** @description A measure's unit, `count`, `usd`, `ratio` or `ms`. */
            unit?: string;
            /** @description The measure's rows add up to the total. */
            additive?: boolean;
        };
        /** @description One parsed term of the filter grammar. */
        Filter: {
            /** @description A dimension name, aliases resolved. */
            key: string;
            /** @enum {string} */
            op: "eq" | "prefix" | "gt" | "gte" | "lt" | "lte";
            /** @description `eq` and `prefix`: any one matches. `gt` to `lte`: one number, as text. */
            values: string[];
            negate?: boolean;
        };
        /** @description A saved query and the page it opens. `owner` is empty for a shared view. A preset, which bobr ships and nobody saved, has no `updated_at`. */
        View: {
            project: string;
            name: string;
            owner: string;
            /** @enum {string} */
            page: "analytics" | "calls" | "traces";
            query: components["schemas"]["QuerySpec"];
            /** Format: date-time */
            updated_at?: string;
            updated_by: string;
        };
        /** @description The state of one series of one alert. `series` is empty without `by`. */
        AlertState: {
            project: string;
            alert: string;
            series: string;
            /** @enum {string} */
            state: "ok" | "pending" | "firing";
            /** Format: date-time */
            since: string;
            value: number;
            /** Format: int64 */
            calls: number;
            /** Format: date-time */
            last_notified_at?: string;
        };
        /** @description One state change of one series, with what each channel answered. */
        AlertEvent: {
            /** Format: int64 */
            id: number;
            project: string;
            alert: string;
            series: string;
            from: string;
            to: string;
            value: number;
            threshold: number;
            /** Format: date-time */
            at: string;
            /** @description Each channel's name and what it answered. */
            channels: {
                [key: string]: string;
            };
        };
        /** @description One exporter as one bobr process sees it. The counts are for the current UTC day. */
        ExportHealth: {
            project: string;
            exporter: string;
            /** @description The process's `service.instance.id`. */
            instance: string;
            /** Format: date-time */
            last_success_at?: string;
            /** Format: date-time */
            last_error_at?: string;
            last_error?: string;
            /** Format: int64 */
            sent: number;
            /** Format: int64 */
            dropped: number;
            /** Format: int64 */
            failed: number;
            /** Format: date-time */
            updated_at: string;
        };
        OtelStatus: {
            exporters: components["schemas"]["ExportHealth"][];
            ingest: components["schemas"]["IngestDay"];
        };
        /** @description One UTC day of the ingest funnel, a count per outcome. */
        IngestDay: {
            /** Format: date */
            day: string;
            /**
             * @description By outcome: accepted, duplicate, skipped_gateway,
             *     skipped_not_model, skipped_outer_span, text_dropped_sensitive,
             *     rejected_invalid, rejected_limit, and the trace store's
             *     span_stored, span_duplicate, span_dropped_sampled,
             *     span_dropped_limit, span_dropped_time,
             *     span_text_dropped_sensitive and score_imported.
             */
            counts: {
                [key: string]: number;
            };
        };
        /** @description What sending one test span to an exporter got back. */
        ExportTest: {
            exporter: string;
            /** @description A 2xx answer. */
            ok: boolean;
            /** @description The HTTP status; 0 when no answer came. */
            status: number;
            /** @description Why it failed. Never a URL, a header or a secret. */
            message?: string;
        };
        ReplayInput: {
            exporter: string;
            /** Format: date-time */
            since: string;
            /**
             * Format: date-time
             * @description Absent means now.
             */
            until?: string;
            /** @description The filter grammar, as in `POST /admin/v1/query`. */
            where?: string;
            dry_run?: boolean;
        };
        /** @description What a replay sent, or on a dry run would send. */
        ReplayResult: {
            exporter: string;
            /** Format: date-time */
            since: string;
            /** Format: date-time */
            until: string;
            dry_run: boolean;
            /** Format: int64 */
            calls: number;
            /** Format: int64 */
            spans: number;
        };
        /**
         * @description The OTLP error body, a `google.rpc.Status`: the gRPC code of the HTTP
         *     status (3 for 400, 413 and 415; 5 for 404; 8 for 429; 14 for 503;
         *     13 otherwise) and why.
         */
        OtlpStatus: {
            /** Format: int32 */
            code: number;
            message: string;
        };
        /** @description The OTLP JSON `ExportTraceServiceResponse`. */
        OtlpTraceResponse: {
            partialSuccess?: {
                /**
                 * @description The spans refused, an int64. OTLP JSON writes an int64 as a
                 *     decimal string, so a client must accept a string or a number.
                 */
                rejectedSpans?: number | string;
                errorMessage?: string;
            };
        };
        ViewList: {
            views: components["schemas"]["View"][];
        };
        ViewInput: {
            /** @enum {string} */
            page: "analytics" | "calls" | "traces";
            query: components["schemas"]["QuerySpec"];
        };
        ViewDeleted: {
            name: string;
            deleted: boolean;
        };
        AlertList: {
            alerts: components["schemas"]["AlertStatus"][];
        };
        /** @description An alert object and the state of each of its series. */
        AlertStatus: {
            name: string;
            /** Format: int64 */
            version: number;
            spec: components["schemas"]["AlertSpec"];
            states: components["schemas"]["AlertState"][];
            /** @description Past the first 100 alerts of the project by name, so the evaluator skips it. */
            over_limit?: boolean;
            /** @description Why `where` does not parse; the evaluator skips the alert while it is set. */
            where_error?: string;
        };
        AlertEventList: {
            events: components["schemas"]["AlertEvent"][];
        };
        ChannelTest: {
            channel: string;
            ok: boolean;
            /** @description The HTTP status the channel answered. */
            status: number;
        };
        AnalyticsRebuildInput: {
            /** Format: date-time */
            since: string;
            /**
             * Format: date-time
             * @description The end of the window. Left out, the server's now. At most 400 days after `since`.
             */
            until?: string;
        };
        AnalyticsRebuildResult: {
            /** Format: date-time */
            since: string;
            /** Format: date-time */
            until: string;
            /** @description The hours marked for recomputing. */
            hours: number;
        };
        /**
         * @description observability.traces: how the trace store keeps the spans apps send
         *     to `POST /otlp/v1/traces`.
         */
        TraceSettings: {
            /** @description When true, ingest keeps no spans and only turns model spans into ledger rows. */
            disabled?: boolean;
            /**
             * @description How long spans, summaries, comments and media rows are kept, 1 to
             *     3650. 0 or absent means 90. Text expires earlier when
             *     `capture_days` is shorter.
             */
            keep_days?: number;
            /** @description The share of traces whose spans are kept. Absent means 1; 0 keeps none. */
            sample?: number;
            /** @description Spans of a trace past this many are dropped and counted, 1 to 100,000. 0 or absent means 10,000. */
            max_spans_per_trace?: number;
            /**
             * @description Index the words of span and call text for the trace list's `text`,
             *     `input` and `output` keys. Off by default: the index holds the
             *     words unsealed, in Postgres, and costs space and write time.
             */
            search_text?: boolean;
        };
        /** @description One span an app sent, as the trace store keeps it. It never holds text. */
        SpanRecord: {
            /**
             * Format: uuid
             * @description Keys the span's text in the captures.
             */
            id: string;
            trace_id: string;
            span_id: string;
            /** @description Empty for a root span. */
            parent_span_id: string;
            name: string;
            /** @enum {string} */
            type: "span" | "generation" | "embedding" | "agent" | "tool" | "retriever" | "chain" | "evaluator" | "guardrail" | "event";
            /**
             * @description The OTel span kind; unspecified is `internal`.
             * @enum {string}
             */
            kind: "internal" | "server" | "client" | "producer" | "consumer";
            /** Format: date-time */
            started_at: string;
            /** Format: date-time */
            ended_at: string;
            /** Format: int64 */
            latency_ms: number;
            /** @enum {string} */
            status: "ok" | "error" | "unset";
            error_type?: string;
            /** @enum {string} */
            level: "debug" | "default" | "warning" | "error";
            service?: string;
            operation?: string;
            tool?: string;
            agent?: string;
            model?: string;
            /**
             * Format: uuid
             * @description The ledger row's id when the span became one.
             */
            call_id?: string;
            /** @description The app's own client span around a call to bobr. */
            via_gateway?: boolean;
            trace_name?: string;
            user_id?: string;
            session_id?: string;
            tenant?: string;
            environment?: string;
            release?: string;
            version?: string;
            tags?: string[];
            trace_metadata?: {
                [key: string]: string;
            };
            attributes?: {
                [key: string]: string;
            };
            events?: components["schemas"]["SpanEvent"][];
            /** @description The span has text in the captures. */
            has_text: boolean;
            /** @description A sensitive span keeps no text. */
            sensitive: boolean;
            /** @description The name of the key that sent the span. */
            caller?: string;
            /** Format: date-time */
            received_at: string;
        };
        /** @description One event of a span, with a short allow-list of attributes. */
        SpanEvent: {
            name: string;
            /** Format: date-time */
            at: string;
            attributes?: {
                [key: string]: string;
            };
        };
        /**
         * @description A span's text in the stored shape: each side an object keyed by the
         *     attribute the value came from. `output` also holds `status_message`
         *     and `exceptions` (`SpanException`). `truncated` is set when a side
         *     was cut to fit 1 MiB.
         */
        SpanText: {
            input?: {
                [key: string]: unknown;
            };
            output?: {
                [key: string]: unknown;
            };
            truncated?: boolean;
        };
        /** @description One exception event of a span, as its text holds it. */
        SpanException: {
            type?: string;
            message?: string;
            stacktrace?: string;
            /** Format: date-time */
            time: string;
        };
        /**
         * @description One trace, summed over its spans and its ledger rows. Cost and tokens
         *     come from every attempt of every call in the trace, never from spans.
         *     `stale` is set when the summary was built on the spot because the
         *     summary job has not run yet.
         */
        TraceSummary: {
            trace_id: string;
            name: string;
            root_span_id?: string;
            /** Format: date-time */
            started_at: string;
            /** Format: date-time */
            ended_at: string;
            /** Format: int64 */
            duration_ms: number;
            /** @enum {string} */
            status: "ok" | "error";
            /** Format: int64 */
            errors: number;
            /** Format: int64 */
            spans: number;
            /** Format: int64 */
            calls: number;
            cost_usd: number;
            /** Format: int64 */
            input_tokens: number;
            /** Format: int64 */
            cache_read_tokens: number;
            /** Format: int64 */
            cache_write_tokens: number;
            /** Format: int64 */
            reasoning_tokens: number;
            /** Format: int64 */
            output_tokens: number;
            /** Format: int64 */
            unpriced_calls: number;
            user_id?: string;
            session_id?: string;
            tenant?: string;
            environment?: string;
            release?: string;
            tags: string[];
            metadata: {
                [key: string]: string;
            };
            operations: string[];
            models: string[];
            names: string[];
            tools: string[];
            agents: string[];
            failed_steps: string[];
            /** @description The trace reached `max_spans_per_trace`, so later spans were dropped. */
            truncated: boolean;
            /** @description A span or ledger row of the trace is sensitive. */
            sensitive: boolean;
            /** Format: date-time */
            updated_at: string;
            stale?: boolean;
            /** @description The indexed text a positive text term matched, at most 20. Answered only with a text term. */
            matches?: components["schemas"]["TraceTextMatch"][];
        };
        /** @description One session, the traces and calls that share a session id. */
        SessionSummary: {
            session_id: string;
            /** Format: date-time */
            first_at: string;
            /** Format: date-time */
            last_at: string;
            /** Format: int64 */
            traces: number;
            /**
             * Format: int64
             * @description The calls in the session, in traces or not.
             */
            calls: number;
            cost_usd: number;
            /** Format: int64 */
            errors: number;
            user_id?: string;
        };
        /** @description One user id across its traces and sessions. */
        UserSummary: {
            user_id: string;
            /** Format: int64 */
            traces: number;
            /** Format: int64 */
            sessions: number;
            cost_usd: number;
            /** Format: int64 */
            errors: number;
            /** Format: date-time */
            first_at: string;
            /** Format: date-time */
            last_at: string;
        };
        /** @description A person's comment on a trace, a span of it, or a session. The text is sealed at rest. */
        TraceComment: {
            /** Format: uuid */
            id: string;
            trace_id?: string;
            span_id?: string;
            session_id?: string;
            author: string;
            text: string;
            /** Format: date-time */
            created_at: string;
        };
        /** @description One media item of a span's text, one copy per project by SHA-256. Its bytes are sealed. */
        TraceMedia: {
            /** Format: uuid */
            id: string;
            trace_id?: string;
            span_id?: string;
            content_type: string;
            /** Format: int64 */
            size: number;
            sha256: string;
            /** @enum {string} */
            source: "data_uri" | "upload";
            /** Format: date-time */
            created_at: string;
            /** Format: date-time */
            uploaded_at?: string;
            /** Format: date-time */
            expires_at: string;
        };
        /** @description What a trace deletion removed, or on a dry run would remove. An absent count is 0. */
        TraceDeletion: {
            /** Format: int64 */
            traces?: number;
            /** Format: int64 */
            spans?: number;
            /** Format: int64 */
            comments?: number;
            /** Format: int64 */
            media?: number;
            /** Format: int64 */
            scores?: number;
            /** Format: int64 */
            captures?: number;
        };
        TraceList: {
            traces: components["schemas"]["TraceSummary"][];
            /** @description Absent on the last page. */
            next_cursor?: string;
        };
        /** @description One trace with its spans, its gateway calls, its steps and the steps that failed. */
        TraceDetail: {
            trace: components["schemas"]["TraceSummary"];
            spans: components["schemas"]["TraceSpan"][];
            calls: components["schemas"]["CallNode"][];
            steps: components["schemas"]["TraceStep"][];
            failing: components["schemas"]["FailingStep"][];
        };
        /** @description A span with the sums over its subtree, from the ledger rows of the calls in it. */
        TraceSpan: components["schemas"]["SpanRecord"] & {
            cost_usd: number;
            /** Format: int64 */
            input_tokens: number;
            /** Format: int64 */
            cache_read_tokens: number;
            /** Format: int64 */
            cache_write_tokens: number;
            /** Format: int64 */
            reasoning_tokens: number;
            /** Format: int64 */
            output_tokens: number;
            /** Format: int64 */
            calls: number;
            /** @description With `text=true`, the span's input text, cut to 2,000 characters; never on a sensitive span. */
            input?: string;
            /** @description With `text=true`, the span's output text, cut to 2,000 characters; never on a sensitive span. */
            output?: string;
        };
        /**
         * @description One gateway call of a trace, with its attempts. Its fields come from
         *     the call's last attempt; cost and tokens are over every attempt.
         */
        CallNode: {
            node_id: string;
            parent_span_id: string;
            /** Format: uuid */
            call_id: string;
            operation: string;
            group?: string;
            variant?: string;
            model?: string;
            status: string;
            fell_back?: boolean;
            cache_status?: string;
            /** @description `name@version`, when the call used a prompt. */
            prompt?: string;
            experiment?: string;
            payer?: string;
            privacy?: string;
            cost_usd: number;
            /** Format: int64 */
            input_tokens: number;
            /** Format: int64 */
            cache_read_tokens: number;
            /** Format: int64 */
            cache_write_tokens: number;
            /** Format: int64 */
            reasoning_tokens: number;
            /** Format: int64 */
            output_tokens: number;
            /** Format: int64 */
            latency_ms: number;
            /** Format: int64 */
            ttft_ms?: number;
            attempts: components["schemas"]["CallNodeAttempt"][];
            /**
             * Format: date-time
             * @description When the call's first attempt started.
             */
            started_at: string;
            /** @description The last attempt's budget action, "" for none. */
            budget_action?: string;
            /** @description The budget behind `budget_action`. */
            budget_name?: string;
            /** @description With `text=true`, the call's request text, cut to 2,000 characters; never on a sensitive call. */
            input?: string;
            /** @description With `text=true`, the call's response text, cut to 2,000 characters; never on a sensitive call. */
            output?: string;
        } & {
            [key: string]: unknown;
        };
        /** @description One attempt of a call node, one ledger row. */
        CallNodeAttempt: {
            span_id: string;
            /** Format: uuid */
            row_id: string;
            tier: number;
            vendor: string;
            vendor_model: string;
            status: string;
            error_kind?: string;
            /** Format: int64 */
            latency_ms: number;
            cost_usd: number;
        };
        /** @description The spans of one type and name in a trace, summed. */
        TraceStep: {
            type: string;
            name: string;
            /** Format: int64 */
            count: number;
            /** Format: int64 */
            errors: number;
            /** Format: int64 */
            p95_ms: number;
            /** Format: int64 */
            total_ms: number;
            cost_usd: number;
        };
        /** @description A step of the trace that failed. `error_text` is never set on a sensitive step. */
        FailingStep: {
            /** @description A span id, or a call node's `node_id`. */
            id: string;
            /** @enum {string} */
            kind: "span" | "call";
            type: string;
            name: string;
            error_type: string;
            depth: number;
            error_text?: string;
        };
        /**
         * @description One span and its text. With `text_format` `span`, `input` and
         *     `output` are the stored shape (`SpanText`); with `call`, the capture's
         *     request and response strings; with `none`, null.
         */
        SpanDetail: {
            span: components["schemas"]["SpanRecord"];
            /** @enum {string} */
            text_format: "span" | "call" | "none";
            /** @description Any JSON, or null. */
            input: unknown;
            /** @description Any JSON, or null. */
            output: unknown;
            truncated: boolean;
            /** @description The ids of the span's media items. */
            media: string[];
        };
        TraceScoreList: {
            scores: Record<string, never>[];
        };
        TraceSendInput: {
            exporter: string;
            /** Format: date-time */
            since: string;
            /**
             * Format: date-time
             * @description Absent means now.
             */
            until?: string;
            /** @description The trace filter, as on `GET /admin/v1/traces`. */
            where?: string;
            dry_run?: boolean;
        };
        /** @description What a send sent, or on a dry run would send. */
        TraceSendResult: {
            exporter: string;
            /** Format: date-time */
            since: string;
            /** Format: date-time */
            until: string;
            /** Format: int64 */
            traces: number;
            /** Format: int64 */
            spans: number;
            dry_run: boolean;
        };
        TraceDeleteInput: {
            /** @description The trace filter, as on `GET /admin/v1/traces`. */
            where: string;
            /** Format: date-time */
            since: string;
            /**
             * Format: date-time
             * @description Absent means now.
             */
            until?: string;
            /** @description Stored on the `trace_deletion` change. */
            reason?: string;
            dry_run?: boolean;
        };
        SessionList: {
            sessions: components["schemas"]["SessionSummary"][];
            /** @description Absent on the last page. */
            next_cursor?: string;
        };
        /** @description One session, its traces, and its calls that are in no app span. */
        SessionDetail: {
            session: components["schemas"]["SessionSummary"];
            traces: components["schemas"]["SessionTrace"][];
            calls: components["schemas"]["CallRow"][];
        };
        /**
         * @description A trace of a session with its root span's text, each side cut to 2,000
         *     characters; null when there is none or the trace is sensitive.
         */
        SessionTrace: components["schemas"]["TraceSummary"] & {
            input: string | null;
            output: string | null;
        };
        UserList: {
            users: components["schemas"]["UserSummary"][];
            /** @description Absent on the last page. */
            next_cursor?: string;
        };
        UserDetail: {
            user: components["schemas"]["UserSummary"];
            sessions: components["schemas"]["SessionSummary"][];
        };
        CommentList: {
            comments: components["schemas"]["TraceComment"][];
        };
        /** @description A comment on a trace (`trace_id`, optionally `span_id`) or a session (`session_id`). */
        CommentInput: {
            trace_id?: string;
            span_id?: string;
            session_id?: string;
            text: string;
            /**
             * Format: date-time
             * @description When the comment was first made, elsewhere; its created_at. After 2000-01-01T00:00:00Z and not after now. Admin keys only (403 `forbidden`).
             */
            at?: string;
            /** @description Who made the comment; its author in place of the key's name. Admin keys only. */
            author?: string;
        };
        CommentDeleted: {
            /** Format: uuid */
            id: string;
            deleted: boolean;
        };
        /** @description The key's project in Langfuse's shape. */
        LangfuseProjects: {
            data: {
                id: string;
                name: string;
                metadata: {
                    [key: string]: unknown;
                };
                /** @description The Langfuse Python SDK's auth check needs it. */
                organization: {
                    id: string;
                    name: string;
                };
            }[];
        };
        /** @description One score in Langfuse's shape. Fields bobr does not read are ignored, not refused. */
        LangfuseScore: {
            id?: string;
            traceId?: string;
            observationId?: string;
            sessionId?: string;
            name?: string;
            value?: number | string;
            stringValue?: string;
            /** @enum {string} */
            dataType?: "NUMERIC" | "CATEGORICAL" | "BOOLEAN";
            comment?: string;
        } & {
            [key: string]: unknown;
        };
        LangfuseScoreResult: {
            id: string;
        };
        LangfuseAccepted: {
            /** @description `Accepted`. */
            message: string;
        };
        /** @description A list of scores of which some were refused. */
        LangfuseScoreBatchResult: {
            accepted: number;
            rejected: number;
            errors: {
                /** @description `scores[<i>]: <problem>`. */
                message: string;
            }[];
        };
        /** @description A Langfuse ingestion batch. */
        LangfuseIngestion: {
            batch: {
                id: string;
                /** @description The event type, like `trace-create` or `score-create`. */
                type: string;
                /** Format: date-time */
                timestamp: string;
                body: {
                    [key: string]: unknown;
                };
            }[];
        };
        /** @description What happened to each event of a batch. */
        LangfuseIngestionResult: {
            successes: {
                id: string;
                status: number;
            }[];
            errors: {
                id: string;
                status: number;
                message: string;
                error?: string;
            }[];
        };
        LangfuseMediaStart: {
            traceId: string;
            observationId?: string;
            contentType: string;
            /** Format: int64 */
            contentLength: number;
            /** @description The base64 SHA-256 of the bytes, as the Langfuse SDKs send it. */
            sha256Hash: string;
            /** @description `input`, `output` or `metadata`. */
            field: string;
        };
        LangfuseMediaStartResult: {
            mediaId: string;
            /** @description Null when the project already has the bytes. */
            uploadUrl: string | null;
        };
        LangfuseMediaPatch: {
            /** Format: date-time */
            uploadedAt: string;
            uploadHttpStatus: number;
            uploadHttpError?: string | null;
            /** Format: int64 */
            uploadTimeMs?: number | null;
        };
        SkillSummary: {
            /** @description The skill's folder name. */
            name: string;
            /** @description From the front matter of the skill's SKILL.md. */
            description: string;
            /** @description The server's version. */
            version: string;
            /**
             * @description Hex SHA-256 over the skill's files: each in path order as its
             *     path, a newline, its length in bytes, a newline and its content.
             */
            sha256: string;
        };
        Skill: components["schemas"]["SkillSummary"] & {
            files: {
                /** @description Relative to the skill's folder, `/` separated. */
                path: string;
                content: string;
            }[];
        };
        SkillList: {
            skills: components["schemas"]["SkillSummary"][];
        };
        /**
         * @description How a trace graph draws a trace - one node per step, or one per run of a step.
         * @enum {string}
         */
        GraphMode: "aggregated" | "expanded";
        /**
         * @description A graph edge's kind - a step to a step its runs started, or to the step that started next.
         * @enum {string}
         */
        GraphEdgeKind: "calls" | "next";
        /**
         * @description What one eval item is - a call or case, a whole trace, or a whole session. Absent means call.
         * @enum {string}
         */
        EvalSubject: "call" | "trace" | "session";
        /**
         * @description How a trace_tools scorer compares the tools a trace ran with its list. Absent means superset.
         * @enum {string}
         */
        ToolMatch: "superset" | "subset" | "unordered" | "strict" | "in_order" | "none";
        /**
         * @description The side of a capture a text search matched.
         * @enum {string}
         */
        TextSide: "input" | "output";
        /** @description A trace drawn as steps and edges. It holds no text. */
        TraceGraph: {
            trace_id: string;
            mode: components["schemas"]["GraphMode"];
            nodes: components["schemas"]["GraphNode"][];
            edges: components["schemas"]["GraphEdge"][];
            /** @description Nodes folded into "other <type>" nodes. */
            folded: number;
            /** @description The trace reached max_spans_per_trace, or a graph cap cut it. */
            truncated: boolean;
            /** @description The trace summary was built on the spot. */
            stale?: boolean;
        };
        /** @description One step (aggregated) or one run of a step (expanded). */
        GraphNode: {
            /** @description "type:name" when aggregated; the span id or call node id when expanded. */
            id: string;
            type: string;
            name: string;
            /** @description Runs. */
            count: number;
            /** @description Runs that failed. */
            errors: number;
            /** Format: int64 */
            total_ms: number;
            /** Format: int64 */
            p95_ms: number;
            /** @description The ledger rows placed on its runs. */
            cost_usd: number;
            /** Format: int64 */
            input_tokens: number;
            /** Format: int64 */
            output_tokens: number;
            /** @description The ledger rows under its runs; a step nested in itself counts once. */
            subtree_cost_usd: number;
            /** Format: date-time */
            first_started_at: string;
            /** @description The most runs under one run of its parent. */
            max_in_parent: number;
            /** @description The most runs in a row among its siblings. */
            max_in_a_row: number;
            /** @description max_in_parent is above 9 or max_in_a_row above 4. */
            loop: boolean;
            /** @description The first 20 runs in tree order. */
            span_ids: string[];
            /** @description On an "other <type>" node, how many nodes it holds. */
            folded?: number;
        };
        /** @description An edge between two graph nodes. */
        GraphEdge: {
            from: string;
            to: string;
            kind: components["schemas"]["GraphEdgeKind"];
            count: number;
            /** @description A next edge that closes a loop. */
            back: boolean;
            /** @description A calls edge whose child runs hold a failed step. */
            failing: boolean;
        };
        /** @description A trace or a session as an eval reads it - input, final output and steps. */
        TraceTranscript: {
            trace_id?: string;
            session_id?: string;
            name?: string;
            input: string;
            output: string;
            /**
             * Format: int64
             * @description The trace's, or a session's first start to last end.
             */
            duration_ms: number;
            /** @description The trace's ledger cost, or the sum of a session's traces. */
            cost_usd: number;
            steps: components["schemas"]["TranscriptStep"][];
            /** @description A session's traces; absent for a trace. */
            turns?: components["schemas"]["TranscriptTurn"][];
            steps_dropped?: number;
            truncated?: boolean;
        };
        /** @description One step below the root - a span, a call node, or a span and its one call node through bobr. */
        TranscriptStep: {
            /** @description The span id, or a call node's node id. */
            span_id: string;
            parent_span_id?: string;
            /** @description The root's children are 1. */
            depth: number;
            type: string;
            name: string;
            tool?: string;
            agent?: string;
            model?: string;
            /** @description ok, error or unset. */
            status: string;
            error_type?: string;
            /** Format: int64 */
            latency_ms: number;
            cost_usd: number;
            input?: string;
            output?: string;
        };
        /** @description One trace of a session. */
        TranscriptTurn: {
            trace_id: string;
            input?: string;
            output?: string;
            status: string;
            /** Format: date-time */
            started_at: string;
        };
        /** @description One indexed text a positive text term matched. It never holds the text. */
        TraceTextMatch: {
            /** @description Absent for a gateway call. */
            span_id?: string;
            /** @description The call id whose capture holds the text; absent for a span with no ledger row. */
            call_id?: string;
            /** @description The step's name - the span's name, or the call's operation. */
            name?: string;
            side: components["schemas"]["TextSide"];
        };
        /**
         * @description The limits of a trace_loops scorer (max_in_parent, max_in_a_row) or a
         *     trace_limits scorer (the other five).
         */
        TraceLimits: {
            max_in_parent?: number;
            max_in_a_row?: number;
            max_steps?: number;
            max_calls?: number;
            max_errors?: number;
            max_cost_usd?: number;
            /** Format: int64 */
            max_duration_ms?: number;
        };
        /** @description The traces to put on the label queue - by id, or by the trace filter over a time range. */
        TraceLabelSource: {
            trace_ids?: string[];
            /** @description The trace filter's base keys. */
            where?: string;
            /** Format: date-time */
            since?: string;
            /** Format: date-time */
            until?: string;
            n?: number;
        };
        /** @description The traces or sessions to make cases of - by id, or by the trace filter over a time range. */
        TraceCaseSource: {
            /** @description At most 100. Set `trace_ids` or `where`, not both. */
            trace_ids?: string[];
            /** @description The trace filter's base keys. Needs `since`. */
            where?: string;
            /** Format: date-time */
            since?: string;
            /** Format: date-time */
            until?: string;
            /** @description Cases to take, 1 to 500. Absent or 0 means 500. */
            sample?: number;
            /**
             * @description Absent or empty, or `recorded` to copy each output into the case's expected answer.
             * @enum {string}
             */
            expected?: "" | "recorded";
        };
        /** @description How many cases a write from traces added, changed and left unchanged, and the traces or sessions it skipped by reason. */
        TraceCaseCounts: {
            added: number;
            changed: number;
            unchanged: number;
            /** @description Skipped traces or sessions by reason - trace_sensitive, no_text or not_found. */
            skipped: {
                [key: string]: number;
            };
        };
        /** @description An answer of a Langfuse read route, in Langfuse's own shape. */
        LangfuseRead: {
            [key: string]: unknown;
        };
    };
    responses: {
        /** @description No valid credentials. Code `unauthorized`. */
        Unauthorized: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"];
            };
        };
        /** @description The caller's role is too low. Code `forbidden`. */
        Forbidden: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"];
            };
        };
        /** @description No such resource. Code `not_found`. */
        NotFound: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"];
            };
        };
        /** @description The request is malformed or fails validation. Code `invalid`. */
        Invalid: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"];
            };
        };
        /** @description The write conflicts with the stored state. Code `conflict`. */
        Conflict: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"];
            };
        };
        /**
         * @description An error of `POST /otlp/v1/traces`: an OTLP `google.rpc.Status`, in
         *     the encoding of the request (JSON when its `Content-Type` was
         *     neither).
         */
        OtlpError: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["OtlpStatus"];
                "application/x-protobuf": string;
            };
        };
        /**
         * @description The write conflicts with the stored state (code `conflict`), or a
         *     promotion check failed (code `check_failed`, with every check in
         *     `error.checks`).
         */
        CheckFailed: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"];
            };
        };
        /** @description An error in Langfuse's format. */
        LangfuseFailed: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["LangfuseError"];
            };
        };
        /** @description No such resource, or this route is not built yet on this server. Code `not_found`. */
        NotFoundOrNotBuilt: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"];
            };
        };
        /**
         * @description Every attempt failed or was refused. Code `vendor_error`, with `kind`
         *     set to the kind of the last error from a vendor the call was actually
         *     sent to, or of the last refusal when no vendor was sent to. The status
         *     follows `kind`, as on the OpenAI-compatible route: 400 for
         *     `bad_request`, `refused` and `context_length`, 429 for `rate_limit`,
         *     499 for `canceled`, 503 for `limited` and `circuit_open`, 504 for
         *     `timeout` and `expired`, and 502 for `server_error`, `auth`, `billing`,
         *     `empty_output`, `bad_output` and `unavailable`. A `budget` kind answers
         *     429 with code `budget_exceeded`, and a `privacy` kind 400 with code
         *     `privacy_unmet`. `Retry-After` is set
         *     when `kind` is rate_limit, limited or circuit_open. The message never
         *     holds an address or a key; for `auth` and `billing` it is fixed text,
         *     and the vendor's own words stay on the ledger row.
         */
        VendorFailed: {
            headers: {
                "X-Bobr-Call-Id": components["headers"]["CallId"];
                "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                "X-Bobr-Thinking-Override": components["headers"]["ThinkingOverride"];
                "X-Bobr-Attempts": components["headers"]["Attempts"];
                "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                "Retry-After": components["headers"]["RetryAfter"];
                "x-should-retry": components["headers"]["ShouldRetry"];
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"];
            };
        };
        /**
         * @description An error of a native-format call route. It carries `X-Bobr-Call-Id`
         *     and `x-should-retry` and leaves a ledger row, except the key check's
         *     503 `unavailable`. The code is `invalid` (400; 413 for a body over 32
         *     MiB), `not_found` (404: an unknown operation with no `model`, or an
         *     unknown model), `canceled` (499: the caller went away), `limited`
         *     (503: bobr holds too many request bodies, with `Retry-After: 1`),
         *     `unavailable` (503: bobr cannot check keys right now, with
         *     `Retry-After: 1`; or, with no `Retry-After`, the operation is stored
         *     in a form this server cannot read), `loop` (508: the call passed
         *     through more than 2 bobr gateways), `internal` (500),
         *     `rate_limited` (429 with kind `limited`: a rate limit is full for the
         *     call's bucket and the call could not wait; see `X-Bobr-Rate-Limit`),
         *     or `vendor_error`, whose status follows its `kind` as `VendorFailed`
         *     lists.
         */
        CallError: {
            headers: {
                "X-Bobr-Call-Id": components["headers"]["CallId"];
                "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                "X-Bobr-Thinking-Override": components["headers"]["ThinkingOverride"];
                "X-Bobr-Attempts": components["headers"]["Attempts"];
                "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                "Retry-After": components["headers"]["RetryAfter"];
                "x-should-retry": components["headers"]["ShouldRetry"];
                "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"];
            };
        };
        /**
         * @description An error in the OpenAI format. `error.code` is `unauthorized` (401)
         *     or `unavailable` (503: bobr cannot check keys right now), the key
         *     check's two answers, which carry no `X-Bobr-Call-Id`; `invalid` (400;
         *     413 for a body over 32 MiB), `not_found` (404), `limited` (503: bobr
         *     holds too many request bodies), `unavailable` (503: the operation is
         *     stored in a form this server cannot read), `canceled` (499), `loop`
         *     (508: the call passed through more than 2 bobr gateways), `internal`
         *     (500); or the error kind of the last error from a vendor the call was
         *     actually sent to (of the last refusal when none was): `bad_request`,
         *     `refused` and `context_length` (400), `rate_limit` (429), `canceled` (499),
         *     `limited` and `circuit_open` (503), `timeout` and `expired` (504),
         *     `server_error`, `auth`, `billing`, `empty_output`, `bad_output` and
         *     `unavailable` (502). A `budget` kind answers 429 with code
         *     `budget_exceeded`, and a `privacy` kind 400 with code `privacy_unmet`.
         *     A call a rate limit refused answers 429 with code `rate_limited` (see
         *     `X-Bobr-Rate-Limit`).
         */
        OpenAIError: {
            headers: {
                "X-Bobr-Call-Id": components["headers"]["CallId"];
                "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                "X-Bobr-Thinking-Override": components["headers"]["ThinkingOverride"];
                "X-Bobr-Attempts": components["headers"]["Attempts"];
                "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                "Retry-After": components["headers"]["RetryAfter"];
                "x-should-retry": components["headers"]["ShouldRetry"];
                "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["OpenAIError"];
            };
        };
        /**
         * @description An error in the Anthropic format, with the statuses of the OpenAI
         *     format's errors, except that a vendor error of kind `unavailable`
         *     answers 404, which Anthropic's SDK never retries. As there, `expired`
         *     answers 504, a `budget` kind 429 with code `budget_exceeded`, and a
         *     `privacy` kind 400 with code `privacy_unmet`. A call a rate limit
         *     refused answers 429 with `error.type` `rate_limit_error`.
         */
        AnthropicError: {
            headers: {
                "X-Bobr-Call-Id": components["headers"]["CallId"];
                "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                "X-Bobr-Thinking-Override": components["headers"]["ThinkingOverride"];
                "X-Bobr-Attempts": components["headers"]["Attempts"];
                "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                "Retry-After": components["headers"]["RetryAfter"];
                "x-should-retry": components["headers"]["ShouldRetry"];
                "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["AnthropicError"];
            };
        };
        /**
         * @description The request is malformed or fails validation, code `invalid`; or its
         *     operation says `no_batch`, code `batch_refused`.
         */
        BatchInvalid: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"];
            };
        };
        /**
         * @description The job's state does not allow it, `max_running_jobs` is reached or
         *     `max_stored_bytes` is full, code `conflict`; or the job's
         *     `max_cost_usd` refuses its start, code `budget_exceeded`.
         */
        BatchConflict: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"];
            };
        };
        /** @description The body is over its size limit. Code `invalid`. */
        BatchTooLarge: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["Error"];
            };
        };
        /**
         * @description An error of the OpenAI-compatible file and batch routes, in the OpenAI
         *     format. `error.code` is `unauthorized` (401), `forbidden` (403),
         *     `not_found` (404: another key's file or batch too), `invalid` (400;
         *     413 for a body over its limit), `batch_refused` (400: the operation
         *     says `no_batch`), `conflict` (409), `budget_exceeded` (409: the job's
         *     cost cap refuses its start), `unavailable` (503) or `internal` (500).
         */
        BatchOpenAIError: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/json": components["schemas"]["OpenAIError"];
            };
        };
    };
    parameters: {
        Kind: components["schemas"]["ObjectKind"];
        /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
        ObjectName: string;
        /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
        PromptName: string;
        /** @description A label name, 1-64 characters of a-z, 0-9, "_" and "-", not "latest" and not "v" and digits. */
        PromptLabel: string;
        /** @description The `ETag` of an earlier answer; the route answers 304 while it still holds. */
        IfNoneMatch: string;
        /**
         * @description A call's `call_id`: the value of `X-Bobr-Call-Id` and of `call_id` in a
         *     native response. It is also the `id` of the call's first attempt row.
         */
        CallID: string;
        /** @description Validate and answer what would happen, without writing. */
        DryRun: boolean;
        /** @description Page size. Default 50, max 500. */
        Limit: number;
        /** @description Only rows that started at or after this time. */
        Since: string;
        /** @description Only rows that started before this time. */
        Until: string;
        /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
        Reason: string;
        /**
         * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
         *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
         *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
         */
        OnBehalfOf: string;
        /**
         * @description When the written version was first made, elsewhere (an import from another tool), RFC 3339, after
         *     2000-01-01T00:00:00Z and not after now. Stored on the change as `origin_at`, cut to the microsecond;
         *     `created_at` stays the write's own time. Only an `admin` key may send it: below admin the write answers
         *     403 `forbidden`.
         */
        OriginAt: string;
        /**
         * @description Who first made the written version, like `git:alice`. Stored on the change as `origin_by`. Needs
         *     `X-Bobr-Origin-At`: without it the write answers 400 `invalid`. At most 256 bytes of valid UTF-8, with no
         *     control characters. Admin keys only.
         */
        OriginBy: string;
        /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
        OperationHeader: string;
        /** @description The caller's tenant, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
        TenantHeader: string;
        /** @description The entity the call is about, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
        EntityHeader: string;
        /** @description A stable key for variant assignment, so one unit always gets the same variant. At most 256 bytes of valid UTF-8, with no control characters. */
        UnitHeader: string;
        /**
         * @description A conversation or agent session. The route engine sends the calls of
         *     one session to the same vendor while it stays healthy, so the vendor's
         *     prompt cache stays warm. At most 256 bytes of valid UTF-8, with no
         *     control characters.
         */
        SessionHeader: string;
        /**
         * @description The eval run or climb this call belongs to; recorded on its rows as
         *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
         */
        RunHeader: string;
        /**
         * @description The variant to run instead of drawing one, including a variant of
         *     weight 0. An operation with no variant of that name answers 404
         *     `not_found`. Recorded on the rows as `variant_forced`. A call that
         *     names no operation answers 400. At most 256 bytes of valid UTF-8,
         *     with no control characters.
         */
        VariantHeader: string;
        /**
         * @description The prompt version the app rendered, `name@version`; recorded on the
         *     rows when the server's prompt store holds that version; a server
         *     without prompts ignores it. At most 256 bytes of valid UTF-8, with no
         *     control characters.
         */
        PromptHeader: string;
        /**
         * @description Comma-separated `no-cache`, `no-store`, `max-age=<seconds>`; unknown
         *     directives are ignored; with the response cache off it changes
         *     nothing.
         */
        CacheControlHeader: string;
        /** @description W3C trace context, version `00`; a malformed value counts as absent. */
        TraceParentHeader: string;
        /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
        TraceStateHeader: string;
        /**
         * @description The whole call's deadline, every attempt included; on `/v1/calls` the
         *     body's `deadline_ms` wins. Any other value than a whole number from 1
         *     to 600000 answers 400 `invalid`.
         */
        DeadlineHeader: number;
        /**
         * @description Streams: per attempt, the most milliseconds until the first content;
         *     the shorter of this and the route vendor's `timeout_ms` wins; a breach
         *     moves the call to the next vendor. After the first content a breach
         *     cannot happen. Any other value than a whole number from 1 to 600000
         *     answers 400 `invalid`. Other routes ignore a valid value and refuse a
         *     bad one.
         */
        FirstTokenDeadlineHeader: number;
        /**
         * @description Streams: per attempt, the longest gap between two chunks; the shorter
         *     of this and the server's idle timeout wins. It is counted from the
         *     vendor's first chunk; the wait for it is bounded by
         *     `X-Bobr-First-Token-Deadline-Ms`, the route vendor's `timeout_ms` and
         *     the server's idle timeout. A breach before the first content moves the
         *     call to the next vendor; after it, the stream ends with a `timeout`
         *     error event. Any other value than a whole number from 1 to 600000
         *     answers 400 `invalid`. Other routes ignore a valid value and refuse a
         *     bad one.
         */
        IdleDeadlineHeader: number;
        /**
         * @description The part of the call's deadline kept for the last tier of the model's
         *     route, over the model's `reserve_ms`; 0 keeps none. An attempt on an
         *     earlier tier ends that long before the deadline (for a stream, only
         *     before its first content), and one that would start later is
         *     skipped. It acts only with a deadline (`X-Bobr-Deadline-Ms`, or the
         *     body's `deadline_ms` on `/v1/calls`). Any other value than a whole
         *     number from 0 to 600000 answers 400 `invalid`.
         */
        ReserveHeader: number;
        /**
         * @description `1` asks for the call's attempts on its answer, in the
         *     `X-Bobr-Attempts` response header, cut to the newest that fit in
         *     2048 bytes, with their count in `X-Bobr-Attempts-Total`. A
         *     buffered answer carries them, an error included; a streamed answer
         *     lists every attempt in the closing SSE comment
         *     `: bobr-attempts <value>` instead. Absent asks for nothing. Any
         *     other value answers 400 `invalid`.
         */
        AttemptsHeader: "1";
        /**
         * @description The model this call runs, instead of the one the registry resolves:
         *     one of the models the operation's `picks` lists, else 400
         *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
         *     any case, picks that model, and `@<level>` after it (none, minimal,
         *     low, medium, high, max) sets the call's thinking level when the
         *     request and the model's own suffix name none; any other suffix is 400
         *     `invalid`. At most 256 bytes of valid UTF-8, with no control
         *     characters.
         */
        PickHeader: string;
        /**
         * @description What this call requires of its vendor, on top of what its operation
         *     and tenant require: comma-separated items, `zdr`, `no-training` and
         *     `region=<region>` once per allowed region, at most 16 items. Every
         *     route entry that does not meet it is left out; when none is left the
         *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
         *     value answers 400 `invalid`.
         */
        PrivacyHeader: string;
        /** @description The tenant, as `X-Bobr-Tenant` names it. */
        TenantName: string;
        /** @description The name of a vendor object. */
        VendorName: string;
        /** @description A lab, the part of a catalog identity before the slash. */
        CatalogLab: string;
        /** @description A model inside its lab, the part of a catalog identity after the slash. */
        CatalogModelName: string;
        CatalogID: number;
        /**
         * @description The lane this call runs on, instead of the one its settings choose:
         *     `flex` runs it on its model's flex route entries (a slower, cheaper
         *     service tier), `sync` on its sync entries. Absent, a call whose
         *     `deadline_ms` is at least its `flex.min_deadline_ms` runs on flex
         *     first.
         */
        LaneHeader: "flex" | "sync";
        /**
         * @description A repeat of a job create with the same key by the same creator
         *     answers 200 with the job the first create made, and stores nothing.
         */
        IdempotencyKey: string;
        /** @description A batch job's `id`. */
        BatchJobID: string;
        /** @description A batch chunk's `id`. */
        BatchChunkID: string;
        /** @description A file's `id`. */
        BatchFileID: string;
        /** @description A batch's `id`, its job's id. */
        OpenAIBatchID: string;
    };
    requestBodies: never;
    headers: {
        /** @description A tag of the answer's content; send it back in `If-None-Match`. */
        ETag: string;
        /** @description The call's `call_id` in the ledger. */
        CallId: string;
        /**
         * @description On GET /v1/realtime/{kind}, an answer that is not a 101: the body's
         *     `error.code`, for a websocket client that cannot read the body.
         */
        Error: string;
        /**
         * @description With `X-Bobr-Error`, the body's `error.kind` when it names one, such
         *     as `rate_limit`.
         */
        ErrorKind: string;
        /** @description The vendor that answered. */
        Vendor: string;
        /** @description bobr's model name. */
        Model: string;
        /** @description The operation variant the call ran. */
        Variant: string;
        /** @description The response cache result. */
        Cache: "off" | "hit" | "miss" | "partial" | "bypass" | "refresh";
        /** @description On a cache hit, the stored answer's age in whole seconds. */
        CacheAge: number;
        /** @description Why the response cache answered as it did: set for off, bypass, refresh and miss; empty on a hit. */
        CacheReason: string;
        /**
         * @description An RFC 8941 dictionary for the budget closest to its limit: `name`,
         *     `bucket`, `used`, `remaining`, `resets`, `action`; absent when no
         *     budget applies. `action` is `blocked`, `over`, `switched`,
         *     `rerouted` or `exempt` (a budget let the call through without
         *     counting it, and no budget acted on it), as the call row's
         *     `budget_action`.
         */
        Budget: string;
        /** @description The call's trace id - the caller's W3C trace id, else the call id without dashes. */
        TraceId: string;
        /**
         * @description bobr's own time for the call in milliseconds: before the first vendor
         *     attempt and after the last, less any time a rate limit held the call
         *     (`X-Bobr-Rate-Wait`). On a streamed answer it is a trailer, sent after
         *     the last event.
         */
        OverheadMs: number;
        /**
         * @description Sent when a rate limit held the call before it went to a vendor:
         *     how long it waited, in whole milliseconds. That time is left out
         *     of `X-Bobr-Overhead-Ms`.
         */
        RateWait: number;
        /**
         * @description Sent when a rate limit waited, refused or (in observe mode) would
         *     have acted, as an RFC 8941 dictionary: `name="per-tenant",
         *     bucket="tenant=acme", rpm=60, action=waited`. `bucket` is left out
         *     for a limit with no split_by; `action` is `waited`, `refused` or
         *     `observed`. When several limits acted it names the one with the
         *     longest wait; an observe limit is named only when no enforce limit
         *     waited or refused.
         */
        RateLimit: string;
        /**
         * @description Sent when the registry's thinking level replaced a different level
         *     the request asked for: `caller=<the request's level>,
         *     registry=<the registry's level>`, such as `caller=none,
         *     registry=low`. The registry's level is the one the call ran with.
         *     On every answer of the call, an error and a stream's start included.
         */
        ThinkingOverride: string;
        /**
         * @description Sent by the call routes when the call asked with
         *     `X-Bobr-Attempts: 1`: the call's attempts, in attempt order, as the
         *     base64url (RFC 4648 section 5, no padding) of a JSON array of
         *     `NativeAttempt` objects, the native answer's `attempts`. The value
         *     is at most 2048 bytes, so the answer's headers fit a proxy's
         *     default buffer (4 KiB in nginx): when every attempt does not fit,
         *     it holds the newest that do, the last attempt last, and
         *     `X-Bobr-Attempts-Total` says how many there were; it holds none
         *     (`W10`, an empty array) only when the last attempt alone is over
         *     2048 bytes. `GET /admin/v1/calls/{id}` lists them all. On success
         *     and on error answers alike; a call refused before any vendor lists
         *     its one refused attempt. The attempts hold no prompt, answer or
         *     vendor message. Left out on streamed answers, which end with the
         *     SSE comment `: bobr-attempts <value>`, encoded the same way but
         *     never cut, since it is in the body; a streamed call that fails
         *     before its first chunk answers as an error, which carries the
         *     header. `GET /v1/models` never sends it.
         */
        Attempts: string;
        /**
         * @description Sent with `X-Bobr-Attempts`, by the call routes, when the call
         *     asked with `X-Bobr-Attempts: 1`: how many attempts the call made.
         *     When it is more than `X-Bobr-Attempts` lists, the list was cut to
         *     the newest attempts, and `GET /admin/v1/calls/{id}` lists them all.
         */
        AttemptsTotal: number;
        /**
         * @description The call's cost in USD, as a decimal. Absent on streamed answers,
         *     whose headers go out before the cost is known.
         */
        Cost: string;
        /** @description "true" when an earlier attempt failed. */
        FellBack: "true" | "false";
        /**
         * @description Seconds to wait before trying again. Set when `kind` is rate_limit,
         *     limited or circuit_open: for rate_limit the vendor's wait, for limited
         *     and circuit_open the time until the gate lets the target be tried
         *     again. Also 1 on a 503 `limited` (bobr holds too many request bodies)
         *     and a 503 `unavailable` (bobr cannot check keys right now). Also on a
         *     429 `rate_limited`: when the rate limit has room again.
         */
        RetryAfter: number;
        /**
         * @description Whether sending the same call again can help. `true` only when bobr
         *     itself held the call back (`limited`, `circuit_open`, `rate_limited`):
         *     it waits out `Retry-After` and no vendor was billed. `false` on every other error
         *     of a call: bobr has already tried what its route allows. OpenAI's and
         *     Anthropic's own SDKs obey this header before their status rules.
         */
        ShouldRetry: "true" | "false";
        /**
         * @description Whose vendor key paid for the answering attempt: `operator` (the
         *     project's) or `tenant` (one the call's tenant stored). Left out on
         *     streamed answers.
         */
        Payer: "operator" | "tenant";
        /**
         * @description The privacy requirement the call ran with, in the form of the
         *     `X-Bobr-Privacy` request header; absent when it had none.
         */
        Privacy: string;
        /** @description The lane that served the call, `sync` or `flex`. */
        Lane: "sync" | "flex";
    };
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    getHealth: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The server is up. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Health"];
                };
            };
        };
    };
    getStatus: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Status of the server for the caller's project. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Status"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    createProject: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateProjectRequest"];
            };
        };
        responses: {
            /** @description The project and its first admin key. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CreateProjectResponse"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            409: components["responses"]["Conflict"];
        };
    };
    listObjects: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                kind: components["parameters"]["Kind"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The live objects of the kind. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Object"][];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    getObject: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                kind: components["parameters"]["Kind"];
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The object. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Object"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    putObject: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
                /**
                 * @description When the written version was first made, elsewhere (an import from another tool), RFC 3339, after
                 *     2000-01-01T00:00:00Z and not after now. Stored on the change as `origin_at`, cut to the microsecond;
                 *     `created_at` stays the write's own time. Only an `admin` key may send it: below admin the write answers
                 *     403 `forbidden`.
                 */
                "X-Bobr-Origin-At"?: components["parameters"]["OriginAt"];
                /**
                 * @description Who first made the written version, like `git:alice`. Stored on the change as `origin_by`. Needs
                 *     `X-Bobr-Origin-At`: without it the write answers 400 `invalid`. At most 256 bytes of valid UTF-8, with no
                 *     control characters. Admin keys only.
                 */
                "X-Bobr-Origin-By"?: components["parameters"]["OriginBy"];
            };
            path: {
                kind: components["parameters"]["Kind"];
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutObjectRequest"];
            };
        };
        responses: {
            /** @description The written object and its change, or `no_change`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WriteResult"] | components["schemas"]["NoChange"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    deleteObject: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
                /** @description Delete only when the stored version is this one. */
                expected_version?: number;
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                kind: components["parameters"]["Kind"];
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The deleted object and its change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            /**
             * @description The write conflicts with the stored state, or the object is still in
             *     use: another live object names it, and the message names each one,
             *     as `group support is still used by operation support.reply`. Code
             *     `conflict`.
             */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    patchObject: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                kind: components["parameters"]["Kind"];
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PatchObjectRequest"];
            };
        };
        responses: {
            /** @description The written object and its change, or `no_change`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WriteResult"] | components["schemas"]["NoChange"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    revertObject: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                kind: components["parameters"]["Kind"];
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The written object and its change, or `no_change`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WriteResult"] | components["schemas"]["NoChange"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    listChanges: {
        parameters: {
            query?: {
                kind?: components["schemas"]["Kind"];
                name?: string;
                /** @description Page size. Default 50, max 500. */
                limit?: components["parameters"]["Limit"];
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of changes, newest first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChangeList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    revertChange: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                id: number;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The written object and its change, or `no_change`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WriteResult"] | components["schemas"]["NoChange"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    setChangeOrigin: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: number;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": {
                    /**
                     * Format: date-time
                     * @description RFC 3339, after 2000-01-01T00:00:00Z and not after now.
                     */
                    origin_at: string;
                    /** @description Who first made the version, like `git:alice`. At most 256 bytes of valid UTF-8, with no control characters. */
                    origin_by?: string;
                };
            };
        };
        responses: {
            /** @description The change, with its origin. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Change"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    exportRegistry: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The YAML stream. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/yaml": string;
                    "application/json": components["schemas"]["ExportDocument"][];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    applyRegistry: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
                prune?: boolean;
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/yaml": string;
                "application/json": components["schemas"]["ExportDocument"][];
            };
        };
        responses: {
            /** @description The changes made, or that would be made. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Change"][];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            409: components["responses"]["Conflict"];
        };
    };
    listKeys: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The keys, revoked ones included. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["APIKey"][];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    createKey: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateKeyRequest"];
            };
        };
        responses: {
            /** @description A dry run. Nothing was stored. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["DryRunResult"];
                };
            };
            /** @description The new key, shown this one time. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CreateKeyResponse"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            409: components["responses"]["Conflict"];
        };
    };
    revokeKey: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The revoked key, with `revoked_at` set; or, on a dry run, the change it would make. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": (components["schemas"]["APIKey"] & {
                        warnings?: components["schemas"]["ReloadWarnings"];
                    }) | components["schemas"]["DryRunResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            /**
             * @description The key is the project's last admin key, which cannot be revoked.
             *     Code `conflict`.
             */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    listSecrets: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The secrets, without their values. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SecretList"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    putSecret: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutSecretRequest"];
            };
        };
        responses: {
            /** @description Stored; on a dry run, nothing was stored. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PutSecretResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    deleteSecret: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The delete's change, or on a dry run the change it would make. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SecretDeleteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            /**
             * @description The secret is still used, as `secret fake-a is still used by vendor
             *     fake-a (key_ref)`. Code `conflict`.
             */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    listCalls: {
        parameters: {
            query?: {
                operation?: string;
                group?: string;
                model?: string;
                vendor?: string;
                status?: "ok" | "error" | "refused";
                tenant?: string;
                /** @description Only calls of this eval run or climb (`X-Bobr-Run`). */
                run?: string;
                /** @description Only rows from this source. */
                source?: "gateway" | "ingest" | "import" | "playground" | "eval" | "otel";
                /** @description Only calls drawn for this A/B experiment. */
                experiment?: string;
                /** @description Only rows of this lane. */
                lane?: "sync" | "flex" | "batch";
                /** @description Only rows of this batch job. */
                job_id?: string;
                /** @description Only calls of this trace id. */
                trace_id?: string;
                /** @description `true`: only calls with a run tag. `false`: only calls without one. Absent: every call. */
                tagged?: boolean;
                /** @description Only attempts at this tier of the route; 0 is the first. */
                tier?: number;
                /** @description Only rows of this payer - `operator` (the project's vendor key) or `tenant` (a key the call's tenant stored). */
                payer?: "operator" | "tenant";
                /** @description Only rows that started at or after this time. */
                since?: components["parameters"]["Since"];
                /** @description Only rows that started before this time. */
                until?: components["parameters"]["Until"];
                /** @description Page size. Default 50, max 500. */
                limit?: components["parameters"]["Limit"];
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
                /**
                 * @description The filter grammar of `POST /admin/v1/query`'s `where`, ANDed with
                 *     the other parameters. An unknown key or a bad term answers 400
                 *     `invalid`.
                 */
                q?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of rows. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CallList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    getCall: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /**
                 * @description A call's `call_id`: the value of `X-Bobr-Call-Id` and of `call_id` in a
                 *     native response. It is also the `id` of the call's first attempt row.
                 */
                id: components["parameters"]["CallID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Every ledger row of the call, in attempt order. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CallDetail"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    getCapture: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /**
                 * @description A call's `call_id`: the value of `X-Bobr-Call-Id` and of `call_id` in a
                 *     native response. It is also the `id` of the call's first attempt row.
                 */
                id: components["parameters"]["CallID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The captured texts. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CaptureText"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    getSpend: {
        parameters: {
            query?: {
                /** @description The dimension each row sums. For `day`, the key is the UTC date as YYYY-MM-DD. For `tier`, the key is the tier number, 0 for the first tier. For `run`, `experiment` and `tenant`, rows without one sum under an empty key. */
                by?: "group" | "operation" | "model" | "vendor" | "tier" | "status" | "day" | "run" | "lane" | "experiment" | "source" | "variant" | "payer" | "tenant";
                /** @description Split every row by UTC day and set its `day`. Not allowed with `by=day` (`invalid`). */
                interval?: "day";
                /** @description Only rows that started at or after this time. */
                since?: components["parameters"]["Since"];
                /** @description Only rows that started before this time. */
                until?: components["parameters"]["Until"];
                group?: string;
                operation?: string;
                /** @description Only calls of this eval run or climb (`X-Bobr-Run`). */
                run?: string;
                /** @description Only rows from this source. */
                source?: "gateway" | "ingest" | "import" | "playground" | "eval" | "otel";
                /** @description `true`: only calls with a run tag. `false`: only calls without one. Absent: every call. */
                tagged?: boolean;
                /** @description `true`: only rows bobr wrote or an admin imported. `false`: only rows apps posted to `POST /v1/ledger/calls`. Absent: every row. Anything else is `invalid`. */
                trusted?: boolean;
                /** @description Only rows of this payer - `operator` (the project's vendor key) or `tenant` (a key the call's tenant stored). */
                payer?: "operator" | "tenant";
                /** @description Only calls of this tenant. */
                tenant?: string;
                /** @description The keys kept, the costliest first; the rest is the others row. Not used with `by=day`. */
                limit?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One row per key. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SpendReport"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    resolve: {
        parameters: {
            query?: {
                operation?: string;
                /**
                 * @description The model in the request body. It is used when the call names no operation, one the registry does
                 *     not know, or one still in group `unsorted`: there it beats the project defaults and the group, and
                 *     a model set on the operation, a variant or an override beats it. A model's alias stands for that
                 *     model, and an `@<level>` suffix is checked as on a call.
                 */
                model?: string;
                /** @description The kind of call, as the call's route would give it. */
                type?: components["schemas"]["OperationType"];
                tenant?: string;
                entity?: string;
                unit?: string;
                /**
                 * @description The variant to resolve instead of drawing one, as `X-Bobr-Variant`.
                 *     An operation with no variant of that name answers 404.
                 */
                variant?: string;
                /**
                 * @description The stable variant instead of a draw: `default` when its weight is
                 *     above 0, else the first variant with the highest weight. Not with
                 *     `variant`.
                 */
                fallback?: boolean;
                /** @description As `X-Bobr-Pick`, the model the call picks. */
                pick?: string;
                /** @description As `X-Bobr-Privacy`, the call's own privacy requirement, in the header's form. */
                privacy?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The resolved config. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Resolved"];
                };
            };
            /**
             * @description `invalid`: a malformed query. `privacy_unmet`: no route entry
             *     meets the privacy requirement. `pick_not_allowed`: the operation
             *     does not let the call pick that model. `tenant_key_required`: the
             *     operation runs only on tenant keys, and the tenant has none for
             *     the route.
             */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            401: components["responses"]["Unauthorized"];
            404: components["responses"]["NotFound"];
            /**
             * @description `unavailable`: the operation is stored in a form this server cannot
             *     read, such as one a newer version wrote. `GET /admin/v1/status`
             *     lists it under `skipped_objects`.
             */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    getMe: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The caller. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Principal"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    authLogin: {
        parameters: {
            query?: {
                /**
                 * @description The project to sign in to. Without it, the first project by name
                 *     whose `members` give the person a role.
                 */
                project?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Redirect to the identity provider. */
            302: {
                headers: {
                    Location?: string;
                    /** @description The sign-in state cookie (HttpOnly, Secure, SameSite=Lax). */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["Invalid"];
            404: components["responses"]["NotFound"];
        };
    };
    authCallback: {
        parameters: {
            query?: {
                /** @description Absent when the identity provider refused; the callback then redirects with `?error=unauthorized`. */
                code?: string;
                state?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description To the app root, signed in, or with `?error=unauthorized`, `?error=forbidden` or `?error=no_members`. */
            302: {
                headers: {
                    Location?: string;
                    /** @description On success, the session cookie `bobr_session`, HttpOnly, Secure and SameSite=Strict. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            404: components["responses"]["NotFound"];
        };
    };
    authLogout: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Signed out. Clears the session cookie. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
        };
    };
    chatCompletions: {
        parameters: {
            query?: never;
            header?: {
                /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation"?: components["parameters"]["OperationHeader"];
                /** @description The caller's tenant, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Tenant"?: components["parameters"]["TenantHeader"];
                /** @description The entity the call is about, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Entity"?: components["parameters"]["EntityHeader"];
                /** @description A stable key for variant assignment, so one unit always gets the same variant. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Unit"?: components["parameters"]["UnitHeader"];
                /**
                 * @description A conversation or agent session. The route engine sends the calls of
                 *     one session to the same vendor while it stays healthy, so the vendor's
                 *     prompt cache stays warm. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Session"?: components["parameters"]["SessionHeader"];
                /**
                 * @description The eval run or climb this call belongs to; recorded on its rows as
                 *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-Run"?: components["parameters"]["RunHeader"];
                /**
                 * @description The variant to run instead of drawing one, including a variant of
                 *     weight 0. An operation with no variant of that name answers 404
                 *     `not_found`. Recorded on the rows as `variant_forced`. A call that
                 *     names no operation answers 400. At most 256 bytes of valid UTF-8,
                 *     with no control characters.
                 */
                "X-Bobr-Variant"?: components["parameters"]["VariantHeader"];
                /**
                 * @description The prompt version the app rendered, `name@version`; recorded on the
                 *     rows when the server's prompt store holds that version; a server
                 *     without prompts ignores it. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Prompt"?: components["parameters"]["PromptHeader"];
                /**
                 * @description Comma-separated `no-cache`, `no-store`, `max-age=<seconds>`; unknown
                 *     directives are ignored; with the response cache off it changes
                 *     nothing.
                 */
                "X-Bobr-Cache-Control"?: components["parameters"]["CacheControlHeader"];
                /** @description W3C trace context, version `00`; a malformed value counts as absent. */
                traceparent?: components["parameters"]["TraceParentHeader"];
                /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
                tracestate?: components["parameters"]["TraceStateHeader"];
                /**
                 * @description The model this call runs, instead of the one the registry resolves:
                 *     one of the models the operation's `picks` lists, else 400
                 *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
                 *     any case, picks that model, and `@<level>` after it (none, minimal,
                 *     low, medium, high, max) sets the call's thinking level when the
                 *     request and the model's own suffix name none; any other suffix is 400
                 *     `invalid`. At most 256 bytes of valid UTF-8, with no control
                 *     characters.
                 */
                "X-Bobr-Pick"?: components["parameters"]["PickHeader"];
                /**
                 * @description What this call requires of its vendor, on top of what its operation
                 *     and tenant require: comma-separated items, `zdr`, `no-training` and
                 *     `region=<region>` once per allowed region, at most 16 items. Every
                 *     route entry that does not meet it is left out; when none is left the
                 *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
                 *     value answers 400 `invalid`.
                 */
                "X-Bobr-Privacy"?: components["parameters"]["PrivacyHeader"];
                /**
                 * @description The whole call's deadline, every attempt included; on `/v1/calls` the
                 *     body's `deadline_ms` wins. Any other value than a whole number from 1
                 *     to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Deadline-Ms"?: components["parameters"]["DeadlineHeader"];
                /**
                 * @description The part of the call's deadline kept for the last tier of the model's
                 *     route, over the model's `reserve_ms`; 0 keeps none. An attempt on an
                 *     earlier tier ends that long before the deadline (for a stream, only
                 *     before its first content), and one that would start later is
                 *     skipped. It acts only with a deadline (`X-Bobr-Deadline-Ms`, or the
                 *     body's `deadline_ms` on `/v1/calls`). Any other value than a whole
                 *     number from 0 to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Reserve-Ms"?: components["parameters"]["ReserveHeader"];
                /**
                 * @description Streams: per attempt, the most milliseconds until the first content;
                 *     the shorter of this and the route vendor's `timeout_ms` wins; a breach
                 *     moves the call to the next vendor. After the first content a breach
                 *     cannot happen. Any other value than a whole number from 1 to 600000
                 *     answers 400 `invalid`. Other routes ignore a valid value and refuse a
                 *     bad one.
                 */
                "X-Bobr-First-Token-Deadline-Ms"?: components["parameters"]["FirstTokenDeadlineHeader"];
                /**
                 * @description Streams: per attempt, the longest gap between two chunks; the shorter
                 *     of this and the server's idle timeout wins. It is counted from the
                 *     vendor's first chunk; the wait for it is bounded by
                 *     `X-Bobr-First-Token-Deadline-Ms`, the route vendor's `timeout_ms` and
                 *     the server's idle timeout. A breach before the first content moves the
                 *     call to the next vendor; after it, the stream ends with a `timeout`
                 *     error event. Any other value than a whole number from 1 to 600000
                 *     answers 400 `invalid`. Other routes ignore a valid value and refuse a
                 *     bad one.
                 */
                "X-Bobr-Idle-Deadline-Ms"?: components["parameters"]["IdleDeadlineHeader"];
                /**
                 * @description `1` asks for the call's attempts on its answer, in the
                 *     `X-Bobr-Attempts` response header, cut to the newest that fit in
                 *     2048 bytes, with their count in `X-Bobr-Attempts-Total`. A
                 *     buffered answer carries them, an error included; a streamed answer
                 *     lists every attempt in the closing SSE comment
                 *     `: bobr-attempts <value>` instead. Absent asks for nothing. Any
                 *     other value answers 400 `invalid`.
                 */
                "X-Bobr-Attempts"?: components["parameters"]["AttemptsHeader"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["OpenAIChatRequest"];
            };
        };
        responses: {
            /**
             * @description The completion. With `"stream": true`, a `text/event-stream` of
             *     `chat.completion.chunk` objects that ends with `data: [DONE]`, and
             *     no `X-Bobr-Cost` header: a stream's headers go out before its cost
             *     is known. A streamed answer carries `X-Bobr-Overhead-Ms` as a
             *     trailer after the last event, not as a header. A cache hit on a
             *     streamed call is replayed as a stream: one chunk with the stored
             *     content, one with the finish reason, then the usage chunk when
             *     asked for and `data: [DONE]`. A streamed call that asked with
             *     `X-Bobr-Attempts: 1` gets its attempts in an SSE comment instead
             *     of the header: `: bobr-attempts <value>`, the value encoded as the
             *     `X-Bobr-Attempts` header's, right before the stream's last event
             *     (`data: [DONE]`, or the error event of a stream that failed after
             *     its first chunk). It lists every attempt, those that failed before
             *     the stream began included. SSE clients skip comment lines.
             */
            200: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Vendor": components["headers"]["Vendor"];
                    "X-Bobr-Model": components["headers"]["Model"];
                    "X-Bobr-Variant": components["headers"]["Variant"];
                    "X-Bobr-Cache": components["headers"]["Cache"];
                    "X-Bobr-Cost": components["headers"]["Cost"];
                    "X-Bobr-Fell-Back": components["headers"]["FellBack"];
                    "X-Bobr-Cache-Age": components["headers"]["CacheAge"];
                    "X-Bobr-Cache-Reason": components["headers"]["CacheReason"];
                    "X-Bobr-Budget": components["headers"]["Budget"];
                    "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                    "X-Bobr-Overhead-Ms": components["headers"]["OverheadMs"];
                    "X-Bobr-Rate-Wait": components["headers"]["RateWait"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    "X-Bobr-Attempts": components["headers"]["Attempts"];
                    "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                    "X-Bobr-Payer": components["headers"]["Payer"];
                    "X-Bobr-Privacy": components["headers"]["Privacy"];
                    "X-Bobr-Thinking-Override": components["headers"]["ThinkingOverride"];
                    /**
                     * @description On a streamed answer: `X-Bobr-Overhead-Ms`, sent as a trailer
                     *     after the last event.
                     */
                    Trailer?: string;
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OpenAIChatCompletion"];
                    "text/event-stream": string;
                };
            };
            /**
             * @description The caller went away before the answer. Nobody reads this answer;
             *     it is the status in bobr's log, and the ledger row says `canceled`.
             */
            499: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                    "x-should-retry": components["headers"]["ShouldRetry"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OpenAIError"];
                };
            };
            default: components["responses"]["OpenAIError"];
        };
    };
    embeddings: {
        parameters: {
            query?: never;
            header?: {
                /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation"?: components["parameters"]["OperationHeader"];
                /** @description The caller's tenant, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Tenant"?: components["parameters"]["TenantHeader"];
                /** @description The entity the call is about, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Entity"?: components["parameters"]["EntityHeader"];
                /** @description A stable key for variant assignment, so one unit always gets the same variant. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Unit"?: components["parameters"]["UnitHeader"];
                /**
                 * @description The eval run or climb this call belongs to; recorded on its rows as
                 *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-Run"?: components["parameters"]["RunHeader"];
                /**
                 * @description The variant to run instead of drawing one, including a variant of
                 *     weight 0. An operation with no variant of that name answers 404
                 *     `not_found`. Recorded on the rows as `variant_forced`. A call that
                 *     names no operation answers 400. At most 256 bytes of valid UTF-8,
                 *     with no control characters.
                 */
                "X-Bobr-Variant"?: components["parameters"]["VariantHeader"];
                /**
                 * @description The prompt version the app rendered, `name@version`; recorded on the
                 *     rows when the server's prompt store holds that version; a server
                 *     without prompts ignores it. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Prompt"?: components["parameters"]["PromptHeader"];
                /**
                 * @description Comma-separated `no-cache`, `no-store`, `max-age=<seconds>`; unknown
                 *     directives are ignored; with the response cache off it changes
                 *     nothing.
                 */
                "X-Bobr-Cache-Control"?: components["parameters"]["CacheControlHeader"];
                /** @description W3C trace context, version `00`; a malformed value counts as absent. */
                traceparent?: components["parameters"]["TraceParentHeader"];
                /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
                tracestate?: components["parameters"]["TraceStateHeader"];
                /**
                 * @description The model this call runs, instead of the one the registry resolves:
                 *     one of the models the operation's `picks` lists, else 400
                 *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
                 *     any case, picks that model, and `@<level>` after it (none, minimal,
                 *     low, medium, high, max) sets the call's thinking level when the
                 *     request and the model's own suffix name none; any other suffix is 400
                 *     `invalid`. At most 256 bytes of valid UTF-8, with no control
                 *     characters.
                 */
                "X-Bobr-Pick"?: components["parameters"]["PickHeader"];
                /**
                 * @description What this call requires of its vendor, on top of what its operation
                 *     and tenant require: comma-separated items, `zdr`, `no-training` and
                 *     `region=<region>` once per allowed region, at most 16 items. Every
                 *     route entry that does not meet it is left out; when none is left the
                 *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
                 *     value answers 400 `invalid`.
                 */
                "X-Bobr-Privacy"?: components["parameters"]["PrivacyHeader"];
                /**
                 * @description The whole call's deadline, every attempt included; on `/v1/calls` the
                 *     body's `deadline_ms` wins. Any other value than a whole number from 1
                 *     to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Deadline-Ms"?: components["parameters"]["DeadlineHeader"];
                /**
                 * @description The part of the call's deadline kept for the last tier of the model's
                 *     route, over the model's `reserve_ms`; 0 keeps none. An attempt on an
                 *     earlier tier ends that long before the deadline (for a stream, only
                 *     before its first content), and one that would start later is
                 *     skipped. It acts only with a deadline (`X-Bobr-Deadline-Ms`, or the
                 *     body's `deadline_ms` on `/v1/calls`). Any other value than a whole
                 *     number from 0 to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Reserve-Ms"?: components["parameters"]["ReserveHeader"];
                /**
                 * @description `1` asks for the call's attempts on its answer, in the
                 *     `X-Bobr-Attempts` response header, cut to the newest that fit in
                 *     2048 bytes, with their count in `X-Bobr-Attempts-Total`. A
                 *     buffered answer carries them, an error included; a streamed answer
                 *     lists every attempt in the closing SSE comment
                 *     `: bobr-attempts <value>` instead. Absent asks for nothing. Any
                 *     other value answers 400 `invalid`.
                 */
                "X-Bobr-Attempts"?: components["parameters"]["AttemptsHeader"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["OpenAIEmbeddingRequest"];
            };
        };
        responses: {
            /** @description The embeddings, in input order. */
            200: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Vendor": components["headers"]["Vendor"];
                    "X-Bobr-Model": components["headers"]["Model"];
                    "X-Bobr-Variant": components["headers"]["Variant"];
                    "X-Bobr-Cost": components["headers"]["Cost"];
                    "X-Bobr-Fell-Back": components["headers"]["FellBack"];
                    "X-Bobr-Cache-Age": components["headers"]["CacheAge"];
                    "X-Bobr-Cache-Reason": components["headers"]["CacheReason"];
                    "X-Bobr-Budget": components["headers"]["Budget"];
                    "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                    "X-Bobr-Overhead-Ms": components["headers"]["OverheadMs"];
                    "X-Bobr-Rate-Wait": components["headers"]["RateWait"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    "X-Bobr-Attempts": components["headers"]["Attempts"];
                    "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                    "X-Bobr-Payer": components["headers"]["Payer"];
                    "X-Bobr-Privacy": components["headers"]["Privacy"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OpenAIEmbeddingResponse"];
                };
            };
            default: components["responses"]["OpenAIError"];
        };
    };
    rerank: {
        parameters: {
            query?: never;
            header?: {
                /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation"?: components["parameters"]["OperationHeader"];
                /** @description The caller's tenant, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Tenant"?: components["parameters"]["TenantHeader"];
                /** @description The entity the call is about, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Entity"?: components["parameters"]["EntityHeader"];
                /** @description A stable key for variant assignment, so one unit always gets the same variant. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Unit"?: components["parameters"]["UnitHeader"];
                /**
                 * @description The eval run or climb this call belongs to; recorded on its rows as
                 *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-Run"?: components["parameters"]["RunHeader"];
                /**
                 * @description The variant to run instead of drawing one, including a variant of
                 *     weight 0. An operation with no variant of that name answers 404
                 *     `not_found`. Recorded on the rows as `variant_forced`. A call that
                 *     names no operation answers 400. At most 256 bytes of valid UTF-8,
                 *     with no control characters.
                 */
                "X-Bobr-Variant"?: components["parameters"]["VariantHeader"];
                /**
                 * @description The prompt version the app rendered, `name@version`; recorded on the
                 *     rows when the server's prompt store holds that version; a server
                 *     without prompts ignores it. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Prompt"?: components["parameters"]["PromptHeader"];
                /**
                 * @description Comma-separated `no-cache`, `no-store`, `max-age=<seconds>`; unknown
                 *     directives are ignored; with the response cache off it changes
                 *     nothing.
                 */
                "X-Bobr-Cache-Control"?: components["parameters"]["CacheControlHeader"];
                /** @description W3C trace context, version `00`; a malformed value counts as absent. */
                traceparent?: components["parameters"]["TraceParentHeader"];
                /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
                tracestate?: components["parameters"]["TraceStateHeader"];
                /**
                 * @description The model this call runs, instead of the one the registry resolves:
                 *     one of the models the operation's `picks` lists, else 400
                 *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
                 *     any case, picks that model, and `@<level>` after it (none, minimal,
                 *     low, medium, high, max) sets the call's thinking level when the
                 *     request and the model's own suffix name none; any other suffix is 400
                 *     `invalid`. At most 256 bytes of valid UTF-8, with no control
                 *     characters.
                 */
                "X-Bobr-Pick"?: components["parameters"]["PickHeader"];
                /**
                 * @description What this call requires of its vendor, on top of what its operation
                 *     and tenant require: comma-separated items, `zdr`, `no-training` and
                 *     `region=<region>` once per allowed region, at most 16 items. Every
                 *     route entry that does not meet it is left out; when none is left the
                 *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
                 *     value answers 400 `invalid`.
                 */
                "X-Bobr-Privacy"?: components["parameters"]["PrivacyHeader"];
                /**
                 * @description The whole call's deadline, every attempt included; on `/v1/calls` the
                 *     body's `deadline_ms` wins. Any other value than a whole number from 1
                 *     to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Deadline-Ms"?: components["parameters"]["DeadlineHeader"];
                /**
                 * @description The part of the call's deadline kept for the last tier of the model's
                 *     route, over the model's `reserve_ms`; 0 keeps none. An attempt on an
                 *     earlier tier ends that long before the deadline (for a stream, only
                 *     before its first content), and one that would start later is
                 *     skipped. It acts only with a deadline (`X-Bobr-Deadline-Ms`, or the
                 *     body's `deadline_ms` on `/v1/calls`). Any other value than a whole
                 *     number from 0 to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Reserve-Ms"?: components["parameters"]["ReserveHeader"];
                /**
                 * @description `1` asks for the call's attempts on its answer, in the
                 *     `X-Bobr-Attempts` response header, cut to the newest that fit in
                 *     2048 bytes, with their count in `X-Bobr-Attempts-Total`. A
                 *     buffered answer carries them, an error included; a streamed answer
                 *     lists every attempt in the closing SSE comment
                 *     `: bobr-attempts <value>` instead. Absent asks for nothing. Any
                 *     other value answers 400 `invalid`.
                 */
                "X-Bobr-Attempts"?: components["parameters"]["AttemptsHeader"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RerankCallRequest"];
            };
        };
        responses: {
            /** @description The results, most relevant first. */
            200: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Vendor": components["headers"]["Vendor"];
                    "X-Bobr-Model": components["headers"]["Model"];
                    "X-Bobr-Variant": components["headers"]["Variant"];
                    "X-Bobr-Cost": components["headers"]["Cost"];
                    "X-Bobr-Fell-Back": components["headers"]["FellBack"];
                    "X-Bobr-Cache-Age": components["headers"]["CacheAge"];
                    "X-Bobr-Cache-Reason": components["headers"]["CacheReason"];
                    "X-Bobr-Budget": components["headers"]["Budget"];
                    "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                    "X-Bobr-Overhead-Ms": components["headers"]["OverheadMs"];
                    "X-Bobr-Rate-Wait": components["headers"]["RateWait"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    "X-Bobr-Attempts": components["headers"]["Attempts"];
                    "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                    "X-Bobr-Payer": components["headers"]["Payer"];
                    "X-Bobr-Privacy": components["headers"]["Privacy"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RerankResponse"];
                };
            };
            400: components["responses"]["CallError"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["CallError"];
            413: components["responses"]["CallError"];
            429: components["responses"]["VendorFailed"];
            499: components["responses"]["CallError"];
            502: components["responses"]["VendorFailed"];
            503: components["responses"]["CallError"];
            504: components["responses"]["VendorFailed"];
            508: components["responses"]["CallError"];
        };
    };
    cohereRerank: {
        parameters: {
            query?: never;
            header?: {
                /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation"?: components["parameters"]["OperationHeader"];
                /** @description The caller's tenant, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Tenant"?: components["parameters"]["TenantHeader"];
                /** @description The entity the call is about, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Entity"?: components["parameters"]["EntityHeader"];
                /** @description A stable key for variant assignment, so one unit always gets the same variant. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Unit"?: components["parameters"]["UnitHeader"];
                /**
                 * @description The eval run or climb this call belongs to; recorded on its rows as
                 *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-Run"?: components["parameters"]["RunHeader"];
                /**
                 * @description The variant to run instead of drawing one, including a variant of
                 *     weight 0. An operation with no variant of that name answers 404
                 *     `not_found`. Recorded on the rows as `variant_forced`. A call that
                 *     names no operation answers 400. At most 256 bytes of valid UTF-8,
                 *     with no control characters.
                 */
                "X-Bobr-Variant"?: components["parameters"]["VariantHeader"];
                /**
                 * @description The prompt version the app rendered, `name@version`; recorded on the
                 *     rows when the server's prompt store holds that version; a server
                 *     without prompts ignores it. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Prompt"?: components["parameters"]["PromptHeader"];
                /**
                 * @description Comma-separated `no-cache`, `no-store`, `max-age=<seconds>`; unknown
                 *     directives are ignored; with the response cache off it changes
                 *     nothing.
                 */
                "X-Bobr-Cache-Control"?: components["parameters"]["CacheControlHeader"];
                /** @description W3C trace context, version `00`; a malformed value counts as absent. */
                traceparent?: components["parameters"]["TraceParentHeader"];
                /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
                tracestate?: components["parameters"]["TraceStateHeader"];
                /**
                 * @description The model this call runs, instead of the one the registry resolves:
                 *     one of the models the operation's `picks` lists, else 400
                 *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
                 *     any case, picks that model, and `@<level>` after it (none, minimal,
                 *     low, medium, high, max) sets the call's thinking level when the
                 *     request and the model's own suffix name none; any other suffix is 400
                 *     `invalid`. At most 256 bytes of valid UTF-8, with no control
                 *     characters.
                 */
                "X-Bobr-Pick"?: components["parameters"]["PickHeader"];
                /**
                 * @description What this call requires of its vendor, on top of what its operation
                 *     and tenant require: comma-separated items, `zdr`, `no-training` and
                 *     `region=<region>` once per allowed region, at most 16 items. Every
                 *     route entry that does not meet it is left out; when none is left the
                 *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
                 *     value answers 400 `invalid`.
                 */
                "X-Bobr-Privacy"?: components["parameters"]["PrivacyHeader"];
                /**
                 * @description The whole call's deadline, every attempt included; on `/v1/calls` the
                 *     body's `deadline_ms` wins. Any other value than a whole number from 1
                 *     to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Deadline-Ms"?: components["parameters"]["DeadlineHeader"];
                /**
                 * @description The part of the call's deadline kept for the last tier of the model's
                 *     route, over the model's `reserve_ms`; 0 keeps none. An attempt on an
                 *     earlier tier ends that long before the deadline (for a stream, only
                 *     before its first content), and one that would start later is
                 *     skipped. It acts only with a deadline (`X-Bobr-Deadline-Ms`, or the
                 *     body's `deadline_ms` on `/v1/calls`). Any other value than a whole
                 *     number from 0 to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Reserve-Ms"?: components["parameters"]["ReserveHeader"];
                /**
                 * @description `1` asks for the call's attempts on its answer, in the
                 *     `X-Bobr-Attempts` response header, cut to the newest that fit in
                 *     2048 bytes, with their count in `X-Bobr-Attempts-Total`. A
                 *     buffered answer carries them, an error included; a streamed answer
                 *     lists every attempt in the closing SSE comment
                 *     `: bobr-attempts <value>` instead. Absent asks for nothing. Any
                 *     other value answers 400 `invalid`.
                 */
                "X-Bobr-Attempts"?: components["parameters"]["AttemptsHeader"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RerankCallRequest"];
            };
        };
        responses: {
            /** @description The results, most relevant first, in Cohere's v2 shape. */
            200: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Vendor": components["headers"]["Vendor"];
                    "X-Bobr-Model": components["headers"]["Model"];
                    "X-Bobr-Variant": components["headers"]["Variant"];
                    "X-Bobr-Cost": components["headers"]["Cost"];
                    "X-Bobr-Fell-Back": components["headers"]["FellBack"];
                    "X-Bobr-Cache-Age": components["headers"]["CacheAge"];
                    "X-Bobr-Cache-Reason": components["headers"]["CacheReason"];
                    "X-Bobr-Budget": components["headers"]["Budget"];
                    "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                    "X-Bobr-Overhead-Ms": components["headers"]["OverheadMs"];
                    "X-Bobr-Rate-Wait": components["headers"]["RateWait"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    "X-Bobr-Attempts": components["headers"]["Attempts"];
                    "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                    "X-Bobr-Payer": components["headers"]["Payer"];
                    "X-Bobr-Privacy": components["headers"]["Privacy"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CohereRerankResponse"];
                };
            };
            400: components["responses"]["CallError"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["CallError"];
            413: components["responses"]["CallError"];
            429: components["responses"]["VendorFailed"];
            499: components["responses"]["CallError"];
            502: components["responses"]["VendorFailed"];
            503: components["responses"]["CallError"];
            504: components["responses"]["VendorFailed"];
            508: components["responses"]["CallError"];
        };
    };
    listModels: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The models. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OpenAIModelList"];
                };
            };
            default: components["responses"]["OpenAIError"];
        };
    };
    messages: {
        parameters: {
            query?: never;
            header?: {
                /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation"?: components["parameters"]["OperationHeader"];
                /** @description The caller's tenant, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Tenant"?: components["parameters"]["TenantHeader"];
                /** @description The entity the call is about, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Entity"?: components["parameters"]["EntityHeader"];
                /** @description A stable key for variant assignment, so one unit always gets the same variant. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Unit"?: components["parameters"]["UnitHeader"];
                /**
                 * @description A conversation or agent session. The route engine sends the calls of
                 *     one session to the same vendor while it stays healthy, so the vendor's
                 *     prompt cache stays warm. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Session"?: components["parameters"]["SessionHeader"];
                /**
                 * @description The eval run or climb this call belongs to; recorded on its rows as
                 *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-Run"?: components["parameters"]["RunHeader"];
                /**
                 * @description The variant to run instead of drawing one, including a variant of
                 *     weight 0. An operation with no variant of that name answers 404
                 *     `not_found`. Recorded on the rows as `variant_forced`. A call that
                 *     names no operation answers 400. At most 256 bytes of valid UTF-8,
                 *     with no control characters.
                 */
                "X-Bobr-Variant"?: components["parameters"]["VariantHeader"];
                /**
                 * @description The prompt version the app rendered, `name@version`; recorded on the
                 *     rows when the server's prompt store holds that version; a server
                 *     without prompts ignores it. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Prompt"?: components["parameters"]["PromptHeader"];
                /**
                 * @description Comma-separated `no-cache`, `no-store`, `max-age=<seconds>`; unknown
                 *     directives are ignored; with the response cache off it changes
                 *     nothing.
                 */
                "X-Bobr-Cache-Control"?: components["parameters"]["CacheControlHeader"];
                /** @description W3C trace context, version `00`; a malformed value counts as absent. */
                traceparent?: components["parameters"]["TraceParentHeader"];
                /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
                tracestate?: components["parameters"]["TraceStateHeader"];
                /**
                 * @description The model this call runs, instead of the one the registry resolves:
                 *     one of the models the operation's `picks` lists, else 400
                 *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
                 *     any case, picks that model, and `@<level>` after it (none, minimal,
                 *     low, medium, high, max) sets the call's thinking level when the
                 *     request and the model's own suffix name none; any other suffix is 400
                 *     `invalid`. At most 256 bytes of valid UTF-8, with no control
                 *     characters.
                 */
                "X-Bobr-Pick"?: components["parameters"]["PickHeader"];
                /**
                 * @description What this call requires of its vendor, on top of what its operation
                 *     and tenant require: comma-separated items, `zdr`, `no-training` and
                 *     `region=<region>` once per allowed region, at most 16 items. Every
                 *     route entry that does not meet it is left out; when none is left the
                 *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
                 *     value answers 400 `invalid`.
                 */
                "X-Bobr-Privacy"?: components["parameters"]["PrivacyHeader"];
                /**
                 * @description The whole call's deadline, every attempt included; on `/v1/calls` the
                 *     body's `deadline_ms` wins. Any other value than a whole number from 1
                 *     to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Deadline-Ms"?: components["parameters"]["DeadlineHeader"];
                /**
                 * @description The part of the call's deadline kept for the last tier of the model's
                 *     route, over the model's `reserve_ms`; 0 keeps none. An attempt on an
                 *     earlier tier ends that long before the deadline (for a stream, only
                 *     before its first content), and one that would start later is
                 *     skipped. It acts only with a deadline (`X-Bobr-Deadline-Ms`, or the
                 *     body's `deadline_ms` on `/v1/calls`). Any other value than a whole
                 *     number from 0 to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Reserve-Ms"?: components["parameters"]["ReserveHeader"];
                /**
                 * @description `1` asks for the call's attempts on its answer, in the
                 *     `X-Bobr-Attempts` response header, cut to the newest that fit in
                 *     2048 bytes, with their count in `X-Bobr-Attempts-Total`. A
                 *     buffered answer carries them, an error included; a streamed answer
                 *     lists every attempt in the closing SSE comment
                 *     `: bobr-attempts <value>` instead. Absent asks for nothing. Any
                 *     other value answers 400 `invalid`.
                 */
                "X-Bobr-Attempts"?: components["parameters"]["AttemptsHeader"];
                "anthropic-version"?: string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AnthropicMessagesRequest"];
            };
        };
        responses: {
            /** @description The message. */
            200: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Vendor": components["headers"]["Vendor"];
                    "X-Bobr-Model": components["headers"]["Model"];
                    "X-Bobr-Variant": components["headers"]["Variant"];
                    "X-Bobr-Cache": components["headers"]["Cache"];
                    "X-Bobr-Cost": components["headers"]["Cost"];
                    "X-Bobr-Fell-Back": components["headers"]["FellBack"];
                    "X-Bobr-Cache-Age": components["headers"]["CacheAge"];
                    "X-Bobr-Cache-Reason": components["headers"]["CacheReason"];
                    "X-Bobr-Budget": components["headers"]["Budget"];
                    "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                    "X-Bobr-Overhead-Ms": components["headers"]["OverheadMs"];
                    "X-Bobr-Rate-Wait": components["headers"]["RateWait"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    "X-Bobr-Attempts": components["headers"]["Attempts"];
                    "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                    "X-Bobr-Payer": components["headers"]["Payer"];
                    "X-Bobr-Privacy": components["headers"]["Privacy"];
                    "X-Bobr-Thinking-Override": components["headers"]["ThinkingOverride"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AnthropicMessage"];
                };
            };
            default: components["responses"]["AnthropicError"];
        };
    };
    nativeCall: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description A conversation or agent session. The route engine sends the calls of
                 *     one session to the same vendor while it stays healthy, so the vendor's
                 *     prompt cache stays warm. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Session"?: components["parameters"]["SessionHeader"];
                /**
                 * @description The eval run or climb this call belongs to; recorded on its rows as
                 *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-Run"?: components["parameters"]["RunHeader"];
                /**
                 * @description The variant to run instead of drawing one, including a variant of
                 *     weight 0. An operation with no variant of that name answers 404
                 *     `not_found`. Recorded on the rows as `variant_forced`. A call that
                 *     names no operation answers 400. At most 256 bytes of valid UTF-8,
                 *     with no control characters.
                 */
                "X-Bobr-Variant"?: components["parameters"]["VariantHeader"];
                /**
                 * @description The prompt version the app rendered, `name@version`; recorded on the
                 *     rows when the server's prompt store holds that version; a server
                 *     without prompts ignores it. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Prompt"?: components["parameters"]["PromptHeader"];
                /**
                 * @description Comma-separated `no-cache`, `no-store`, `max-age=<seconds>`; unknown
                 *     directives are ignored; with the response cache off it changes
                 *     nothing.
                 */
                "X-Bobr-Cache-Control"?: components["parameters"]["CacheControlHeader"];
                /** @description W3C trace context, version `00`; a malformed value counts as absent. */
                traceparent?: components["parameters"]["TraceParentHeader"];
                /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
                tracestate?: components["parameters"]["TraceStateHeader"];
                /**
                 * @description The model this call runs, instead of the one the registry resolves:
                 *     one of the models the operation's `picks` lists, else 400
                 *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
                 *     any case, picks that model, and `@<level>` after it (none, minimal,
                 *     low, medium, high, max) sets the call's thinking level when the
                 *     request and the model's own suffix name none; any other suffix is 400
                 *     `invalid`. At most 256 bytes of valid UTF-8, with no control
                 *     characters.
                 */
                "X-Bobr-Pick"?: components["parameters"]["PickHeader"];
                /**
                 * @description What this call requires of its vendor, on top of what its operation
                 *     and tenant require: comma-separated items, `zdr`, `no-training` and
                 *     `region=<region>` once per allowed region, at most 16 items. Every
                 *     route entry that does not meet it is left out; when none is left the
                 *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
                 *     value answers 400 `invalid`.
                 */
                "X-Bobr-Privacy"?: components["parameters"]["PrivacyHeader"];
                /**
                 * @description The whole call's deadline, every attempt included; on `/v1/calls` the
                 *     body's `deadline_ms` wins. Any other value than a whole number from 1
                 *     to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Deadline-Ms"?: components["parameters"]["DeadlineHeader"];
                /**
                 * @description The part of the call's deadline kept for the last tier of the model's
                 *     route, over the model's `reserve_ms`; 0 keeps none. An attempt on an
                 *     earlier tier ends that long before the deadline (for a stream, only
                 *     before its first content), and one that would start later is
                 *     skipped. It acts only with a deadline (`X-Bobr-Deadline-Ms`, or the
                 *     body's `deadline_ms` on `/v1/calls`). Any other value than a whole
                 *     number from 0 to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Reserve-Ms"?: components["parameters"]["ReserveHeader"];
                /**
                 * @description `1` asks for the call's attempts on its answer, in the
                 *     `X-Bobr-Attempts` response header, cut to the newest that fit in
                 *     2048 bytes, with their count in `X-Bobr-Attempts-Total`. A
                 *     buffered answer carries them, an error included; a streamed answer
                 *     lists every attempt in the closing SSE comment
                 *     `: bobr-attempts <value>` instead. Absent asks for nothing. Any
                 *     other value answers 400 `invalid`.
                 */
                "X-Bobr-Attempts"?: components["parameters"]["AttemptsHeader"];
                /**
                 * @description The lane this call runs on, instead of the one its settings choose:
                 *     `flex` runs it on its model's flex route entries (a slower, cheaper
                 *     service tier), `sync` on its sync entries. Absent, a call whose
                 *     `deadline_ms` is at least its `flex.min_deadline_ms` runs on flex
                 *     first.
                 */
                "X-Bobr-Lane"?: components["parameters"]["LaneHeader"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["NativeCallRequest"];
            };
        };
        responses: {
            /** @description The response and where it came from. */
            200: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Vendor": components["headers"]["Vendor"];
                    "X-Bobr-Model": components["headers"]["Model"];
                    "X-Bobr-Variant": components["headers"]["Variant"];
                    "X-Bobr-Cache": components["headers"]["Cache"];
                    "X-Bobr-Cost": components["headers"]["Cost"];
                    "X-Bobr-Fell-Back": components["headers"]["FellBack"];
                    "X-Bobr-Cache-Age": components["headers"]["CacheAge"];
                    "X-Bobr-Cache-Reason": components["headers"]["CacheReason"];
                    "X-Bobr-Budget": components["headers"]["Budget"];
                    "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                    "X-Bobr-Overhead-Ms": components["headers"]["OverheadMs"];
                    "X-Bobr-Rate-Wait": components["headers"]["RateWait"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    "X-Bobr-Attempts": components["headers"]["Attempts"];
                    "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                    "X-Bobr-Payer": components["headers"]["Payer"];
                    "X-Bobr-Privacy": components["headers"]["Privacy"];
                    "X-Bobr-Thinking-Override": components["headers"]["ThinkingOverride"];
                    "X-Bobr-Lane": components["headers"]["Lane"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["NativeCallResponse"];
                };
            };
            400: components["responses"]["CallError"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["CallError"];
            413: components["responses"]["CallError"];
            429: components["responses"]["VendorFailed"];
            499: components["responses"]["CallError"];
            502: components["responses"]["VendorFailed"];
            503: components["responses"]["CallError"];
            504: components["responses"]["VendorFailed"];
            508: components["responses"]["CallError"];
        };
    };
    ingestCalls: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LedgerCallsRequest"];
            };
        };
        responses: {
            /** @description How many rows were stored and skipped. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LedgerWriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    createEvaluation: {
        parameters: {
            query?: never;
            header?: {
                /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation"?: components["parameters"]["OperationHeader"];
                /** @description The caller's tenant, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Tenant"?: components["parameters"]["TenantHeader"];
                /** @description The entity the call is about, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Entity"?: components["parameters"]["EntityHeader"];
                /** @description A stable key for variant assignment, so one unit always gets the same variant. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Unit"?: components["parameters"]["UnitHeader"];
                /**
                 * @description The eval run or climb this call belongs to; recorded on its rows as
                 *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-Run"?: components["parameters"]["RunHeader"];
                /**
                 * @description The variant to run instead of drawing one, including a variant of
                 *     weight 0. An operation with no variant of that name answers 404
                 *     `not_found`. Recorded on the rows as `variant_forced`. A call that
                 *     names no operation answers 400. At most 256 bytes of valid UTF-8,
                 *     with no control characters.
                 */
                "X-Bobr-Variant"?: components["parameters"]["VariantHeader"];
                /**
                 * @description The prompt version the app rendered, `name@version`; recorded on the
                 *     rows when the server's prompt store holds that version; a server
                 *     without prompts ignores it. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Prompt"?: components["parameters"]["PromptHeader"];
                /**
                 * @description Comma-separated `no-cache`, `no-store`, `max-age=<seconds>`; unknown
                 *     directives are ignored; with the response cache off it changes
                 *     nothing.
                 */
                "X-Bobr-Cache-Control"?: components["parameters"]["CacheControlHeader"];
                /** @description W3C trace context, version `00`; a malformed value counts as absent. */
                traceparent?: components["parameters"]["TraceParentHeader"];
                /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
                tracestate?: components["parameters"]["TraceStateHeader"];
                /**
                 * @description The model this call runs, instead of the one the registry resolves:
                 *     one of the models the operation's `picks` lists, else 400
                 *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
                 *     any case, picks that model, and `@<level>` after it (none, minimal,
                 *     low, medium, high, max) sets the call's thinking level when the
                 *     request and the model's own suffix name none; any other suffix is 400
                 *     `invalid`. At most 256 bytes of valid UTF-8, with no control
                 *     characters.
                 */
                "X-Bobr-Pick"?: components["parameters"]["PickHeader"];
                /**
                 * @description What this call requires of its vendor, on top of what its operation
                 *     and tenant require: comma-separated items, `zdr`, `no-training` and
                 *     `region=<region>` once per allowed region, at most 16 items. Every
                 *     route entry that does not meet it is left out; when none is left the
                 *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
                 *     value answers 400 `invalid`.
                 */
                "X-Bobr-Privacy"?: components["parameters"]["PrivacyHeader"];
                /**
                 * @description The whole call's deadline, every attempt included; on `/v1/calls` the
                 *     body's `deadline_ms` wins. Any other value than a whole number from 1
                 *     to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Deadline-Ms"?: components["parameters"]["DeadlineHeader"];
                /**
                 * @description The part of the call's deadline kept for the last tier of the model's
                 *     route, over the model's `reserve_ms`; 0 keeps none. An attempt on an
                 *     earlier tier ends that long before the deadline (for a stream, only
                 *     before its first content), and one that would start later is
                 *     skipped. It acts only with a deadline (`X-Bobr-Deadline-Ms`, or the
                 *     body's `deadline_ms` on `/v1/calls`). Any other value than a whole
                 *     number from 0 to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Reserve-Ms"?: components["parameters"]["ReserveHeader"];
                /**
                 * @description `1` asks for the call's attempts on its answer, in the
                 *     `X-Bobr-Attempts` response header, cut to the newest that fit in
                 *     2048 bytes, with their count in `X-Bobr-Attempts-Total`. A
                 *     buffered answer carries them, an error included; a streamed answer
                 *     lists every attempt in the closing SSE comment
                 *     `: bobr-attempts <value>` instead. Absent asks for nothing. Any
                 *     other value answers 400 `invalid`.
                 */
                "X-Bobr-Attempts"?: components["parameters"]["AttemptsHeader"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["EvaluationCallRequest"];
            };
        };
        responses: {
            /** @description The verdicts, one per item in request order. */
            200: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Vendor": components["headers"]["Vendor"];
                    "X-Bobr-Model": components["headers"]["Model"];
                    "X-Bobr-Variant": components["headers"]["Variant"];
                    "X-Bobr-Cost": components["headers"]["Cost"];
                    "X-Bobr-Fell-Back": components["headers"]["FellBack"];
                    "X-Bobr-Cache-Age": components["headers"]["CacheAge"];
                    "X-Bobr-Cache-Reason": components["headers"]["CacheReason"];
                    "X-Bobr-Budget": components["headers"]["Budget"];
                    "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                    "X-Bobr-Overhead-Ms": components["headers"]["OverheadMs"];
                    "X-Bobr-Rate-Wait": components["headers"]["RateWait"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    "X-Bobr-Attempts": components["headers"]["Attempts"];
                    "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                    "X-Bobr-Payer": components["headers"]["Payer"];
                    "X-Bobr-Privacy": components["headers"]["Privacy"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["EvaluationResponse"];
                };
            };
            400: components["responses"]["CallError"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["CallError"];
            413: components["responses"]["CallError"];
            429: components["responses"]["VendorFailed"];
            499: components["responses"]["CallError"];
            502: components["responses"]["VendorFailed"];
            503: components["responses"]["CallError"];
            504: components["responses"]["VendorFailed"];
            508: components["responses"]["CallError"];
        };
    };
    createTranscription: {
        parameters: {
            query?: never;
            header?: {
                /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation"?: components["parameters"]["OperationHeader"];
                /** @description The caller's tenant, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Tenant"?: components["parameters"]["TenantHeader"];
                /** @description The entity the call is about, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Entity"?: components["parameters"]["EntityHeader"];
                /** @description A stable key for variant assignment, so one unit always gets the same variant. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Unit"?: components["parameters"]["UnitHeader"];
                /**
                 * @description The eval run or climb this call belongs to; recorded on its rows as
                 *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-Run"?: components["parameters"]["RunHeader"];
                /**
                 * @description The variant to run instead of drawing one, including a variant of
                 *     weight 0. An operation with no variant of that name answers 404
                 *     `not_found`. Recorded on the rows as `variant_forced`. A call that
                 *     names no operation answers 400. At most 256 bytes of valid UTF-8,
                 *     with no control characters.
                 */
                "X-Bobr-Variant"?: components["parameters"]["VariantHeader"];
                /**
                 * @description The prompt version the app rendered, `name@version`; recorded on the
                 *     rows when the server's prompt store holds that version; a server
                 *     without prompts ignores it. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Prompt"?: components["parameters"]["PromptHeader"];
                /**
                 * @description Comma-separated `no-cache`, `no-store`, `max-age=<seconds>`; unknown
                 *     directives are ignored; with the response cache off it changes
                 *     nothing.
                 */
                "X-Bobr-Cache-Control"?: components["parameters"]["CacheControlHeader"];
                /** @description W3C trace context, version `00`; a malformed value counts as absent. */
                traceparent?: components["parameters"]["TraceParentHeader"];
                /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
                tracestate?: components["parameters"]["TraceStateHeader"];
                /**
                 * @description The model this call runs, instead of the one the registry resolves:
                 *     one of the models the operation's `picks` lists, else 400
                 *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
                 *     any case, picks that model, and `@<level>` after it (none, minimal,
                 *     low, medium, high, max) sets the call's thinking level when the
                 *     request and the model's own suffix name none; any other suffix is 400
                 *     `invalid`. At most 256 bytes of valid UTF-8, with no control
                 *     characters.
                 */
                "X-Bobr-Pick"?: components["parameters"]["PickHeader"];
                /**
                 * @description What this call requires of its vendor, on top of what its operation
                 *     and tenant require: comma-separated items, `zdr`, `no-training` and
                 *     `region=<region>` once per allowed region, at most 16 items. Every
                 *     route entry that does not meet it is left out; when none is left the
                 *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
                 *     value answers 400 `invalid`.
                 */
                "X-Bobr-Privacy"?: components["parameters"]["PrivacyHeader"];
                /**
                 * @description The whole call's deadline, every attempt included; on `/v1/calls` the
                 *     body's `deadline_ms` wins. Any other value than a whole number from 1
                 *     to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Deadline-Ms"?: components["parameters"]["DeadlineHeader"];
                /**
                 * @description The part of the call's deadline kept for the last tier of the model's
                 *     route, over the model's `reserve_ms`; 0 keeps none. An attempt on an
                 *     earlier tier ends that long before the deadline (for a stream, only
                 *     before its first content), and one that would start later is
                 *     skipped. It acts only with a deadline (`X-Bobr-Deadline-Ms`, or the
                 *     body's `deadline_ms` on `/v1/calls`). Any other value than a whole
                 *     number from 0 to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Reserve-Ms"?: components["parameters"]["ReserveHeader"];
                /**
                 * @description `1` asks for the call's attempts on its answer, in the
                 *     `X-Bobr-Attempts` response header, cut to the newest that fit in
                 *     2048 bytes, with their count in `X-Bobr-Attempts-Total`. A
                 *     buffered answer carries them, an error included; a streamed answer
                 *     lists every attempt in the closing SSE comment
                 *     `: bobr-attempts <value>` instead. Absent asks for nothing. Any
                 *     other value answers 400 `invalid`.
                 */
                "X-Bobr-Attempts"?: components["parameters"]["AttemptsHeader"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "multipart/form-data": components["schemas"]["TranscriptionForm"];
                "application/json": components["schemas"]["TranscriptionJSONRequest"];
            };
        };
        responses: {
            /** @description The transcript, in the response_format asked. */
            200: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Vendor": components["headers"]["Vendor"];
                    "X-Bobr-Model": components["headers"]["Model"];
                    "X-Bobr-Variant": components["headers"]["Variant"];
                    "X-Bobr-Cost": components["headers"]["Cost"];
                    "X-Bobr-Fell-Back": components["headers"]["FellBack"];
                    "X-Bobr-Cache-Age": components["headers"]["CacheAge"];
                    "X-Bobr-Cache-Reason": components["headers"]["CacheReason"];
                    "X-Bobr-Budget": components["headers"]["Budget"];
                    "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                    "X-Bobr-Overhead-Ms": components["headers"]["OverheadMs"];
                    "X-Bobr-Rate-Wait": components["headers"]["RateWait"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    "X-Bobr-Attempts": components["headers"]["Attempts"];
                    "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                    "X-Bobr-Payer": components["headers"]["Payer"];
                    "X-Bobr-Privacy": components["headers"]["Privacy"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Transcription"] | components["schemas"]["TranscriptionVerbose"];
                    "text/plain": string;
                };
            };
            default: components["responses"]["OpenAIError"];
        };
    };
    createSpeech: {
        parameters: {
            query?: never;
            header?: {
                /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation"?: components["parameters"]["OperationHeader"];
                /** @description The caller's tenant, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Tenant"?: components["parameters"]["TenantHeader"];
                /** @description The entity the call is about, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Entity"?: components["parameters"]["EntityHeader"];
                /** @description A stable key for variant assignment, so one unit always gets the same variant. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Unit"?: components["parameters"]["UnitHeader"];
                /**
                 * @description The eval run or climb this call belongs to; recorded on its rows as
                 *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-Run"?: components["parameters"]["RunHeader"];
                /**
                 * @description The variant to run instead of drawing one, including a variant of
                 *     weight 0. An operation with no variant of that name answers 404
                 *     `not_found`. Recorded on the rows as `variant_forced`. A call that
                 *     names no operation answers 400. At most 256 bytes of valid UTF-8,
                 *     with no control characters.
                 */
                "X-Bobr-Variant"?: components["parameters"]["VariantHeader"];
                /**
                 * @description The prompt version the app rendered, `name@version`; recorded on the
                 *     rows when the server's prompt store holds that version; a server
                 *     without prompts ignores it. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Prompt"?: components["parameters"]["PromptHeader"];
                /**
                 * @description Comma-separated `no-cache`, `no-store`, `max-age=<seconds>`; unknown
                 *     directives are ignored; with the response cache off it changes
                 *     nothing.
                 */
                "X-Bobr-Cache-Control"?: components["parameters"]["CacheControlHeader"];
                /** @description W3C trace context, version `00`; a malformed value counts as absent. */
                traceparent?: components["parameters"]["TraceParentHeader"];
                /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
                tracestate?: components["parameters"]["TraceStateHeader"];
                /**
                 * @description The model this call runs, instead of the one the registry resolves:
                 *     one of the models the operation's `picks` lists, else 400
                 *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
                 *     any case, picks that model, and `@<level>` after it (none, minimal,
                 *     low, medium, high, max) sets the call's thinking level when the
                 *     request and the model's own suffix name none; any other suffix is 400
                 *     `invalid`. At most 256 bytes of valid UTF-8, with no control
                 *     characters.
                 */
                "X-Bobr-Pick"?: components["parameters"]["PickHeader"];
                /**
                 * @description What this call requires of its vendor, on top of what its operation
                 *     and tenant require: comma-separated items, `zdr`, `no-training` and
                 *     `region=<region>` once per allowed region, at most 16 items. Every
                 *     route entry that does not meet it is left out; when none is left the
                 *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
                 *     value answers 400 `invalid`.
                 */
                "X-Bobr-Privacy"?: components["parameters"]["PrivacyHeader"];
                /**
                 * @description The whole call's deadline, every attempt included; on `/v1/calls` the
                 *     body's `deadline_ms` wins. Any other value than a whole number from 1
                 *     to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Deadline-Ms"?: components["parameters"]["DeadlineHeader"];
                /**
                 * @description The part of the call's deadline kept for the last tier of the model's
                 *     route, over the model's `reserve_ms`; 0 keeps none. An attempt on an
                 *     earlier tier ends that long before the deadline (for a stream, only
                 *     before its first content), and one that would start later is
                 *     skipped. It acts only with a deadline (`X-Bobr-Deadline-Ms`, or the
                 *     body's `deadline_ms` on `/v1/calls`). Any other value than a whole
                 *     number from 0 to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Reserve-Ms"?: components["parameters"]["ReserveHeader"];
                /**
                 * @description `1` asks for the call's attempts on its answer, in the
                 *     `X-Bobr-Attempts` response header, cut to the newest that fit in
                 *     2048 bytes, with their count in `X-Bobr-Attempts-Total`. A
                 *     buffered answer carries them, an error included; a streamed answer
                 *     lists every attempt in the closing SSE comment
                 *     `: bobr-attempts <value>` instead. Absent asks for nothing. Any
                 *     other value answers 400 `invalid`.
                 */
                "X-Bobr-Attempts"?: components["parameters"]["AttemptsHeader"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SpeechRequest"];
            };
        };
        responses: {
            /**
             * @description The audio bytes, with a Content-Length. The Content-Type is the
             *     vendor's, else the one of `response_format`: `audio/mpeg` for mp3
             *     (the default), `audio/opus`, `audio/aac`, `audio/flac`, `audio/wav`
             *     or `audio/pcm`.
             */
            200: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Vendor": components["headers"]["Vendor"];
                    "X-Bobr-Model": components["headers"]["Model"];
                    "X-Bobr-Variant": components["headers"]["Variant"];
                    "X-Bobr-Cost": components["headers"]["Cost"];
                    "X-Bobr-Fell-Back": components["headers"]["FellBack"];
                    "X-Bobr-Cache-Age": components["headers"]["CacheAge"];
                    "X-Bobr-Cache-Reason": components["headers"]["CacheReason"];
                    "X-Bobr-Budget": components["headers"]["Budget"];
                    "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                    "X-Bobr-Overhead-Ms": components["headers"]["OverheadMs"];
                    "X-Bobr-Rate-Wait": components["headers"]["RateWait"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    "X-Bobr-Attempts": components["headers"]["Attempts"];
                    "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                    "X-Bobr-Payer": components["headers"]["Payer"];
                    "X-Bobr-Privacy": components["headers"]["Privacy"];
                    [name: string]: unknown;
                };
                content: {
                    "application/octet-stream": string;
                };
            };
            default: components["responses"]["OpenAIError"];
        };
    };
    openRealtimeSocket: {
        parameters: {
            query?: never;
            header?: {
                /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation"?: components["parameters"]["OperationHeader"];
                /** @description The caller's tenant, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Tenant"?: components["parameters"]["TenantHeader"];
                /** @description The entity the call is about, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Entity"?: components["parameters"]["EntityHeader"];
                /** @description A stable key for variant assignment, so one unit always gets the same variant. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Unit"?: components["parameters"]["UnitHeader"];
                /**
                 * @description The eval run or climb this call belongs to; recorded on its rows as
                 *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-Run"?: components["parameters"]["RunHeader"];
                /** @description W3C trace context, version `00`; a malformed value counts as absent. */
                traceparent?: components["parameters"]["TraceParentHeader"];
                /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
                tracestate?: components["parameters"]["TraceStateHeader"];
                /**
                 * @description The model this call runs, instead of the one the registry resolves:
                 *     one of the models the operation's `picks` lists, else 400
                 *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
                 *     any case, picks that model, and `@<level>` after it (none, minimal,
                 *     low, medium, high, max) sets the call's thinking level when the
                 *     request and the model's own suffix name none; any other suffix is 400
                 *     `invalid`. At most 256 bytes of valid UTF-8, with no control
                 *     characters.
                 */
                "X-Bobr-Pick"?: components["parameters"]["PickHeader"];
                /**
                 * @description What this call requires of its vendor, on top of what its operation
                 *     and tenant require: comma-separated items, `zdr`, `no-training` and
                 *     `region=<region>` once per allowed region, at most 16 items. Every
                 *     route entry that does not meet it is left out; when none is left the
                 *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
                 *     value answers 400 `invalid`.
                 */
                "X-Bobr-Privacy"?: components["parameters"]["PrivacyHeader"];
                /**
                 * @description The whole call's deadline, every attempt included; on `/v1/calls` the
                 *     body's `deadline_ms` wins. Any other value than a whole number from 1
                 *     to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Deadline-Ms"?: components["parameters"]["DeadlineHeader"];
            };
            path: {
                kind: "listen" | "speak" | "agent";
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /**
             * @description The socket is open; frames flow both ways until either side
             *     closes. The vendor's own handshake headers that its adapter names
             *     (such as a request id) are copied here too. A socket a rate
             *     limit held, or that a limit in observe mode would have held,
             *     opens with `X-Bobr-Rate-Wait` and `X-Bobr-Rate-Limit`.
             */
            101: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Vendor": components["headers"]["Vendor"];
                    "X-Bobr-Model": components["headers"]["Model"];
                    "X-Bobr-Rate-Wait": components["headers"]["RateWait"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            /**
             * @description The socket did not open: an error in bobr's admin format, as
             *     `CallError` describes, with its code and kind in headers too.
             */
            default: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Error": components["headers"]["Error"];
                    "X-Bobr-Error-Kind": components["headers"]["ErrorKind"];
                    "Retry-After": components["headers"]["RetryAfter"];
                    "x-should-retry": components["headers"]["ShouldRetry"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    createOCR: {
        parameters: {
            query?: never;
            header?: {
                /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation"?: components["parameters"]["OperationHeader"];
                /** @description The caller's tenant, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Tenant"?: components["parameters"]["TenantHeader"];
                /** @description The entity the call is about, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Entity"?: components["parameters"]["EntityHeader"];
                /** @description A stable key for variant assignment, so one unit always gets the same variant. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Unit"?: components["parameters"]["UnitHeader"];
                /**
                 * @description The eval run or climb this call belongs to; recorded on its rows as
                 *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-Run"?: components["parameters"]["RunHeader"];
                /**
                 * @description The variant to run instead of drawing one, including a variant of
                 *     weight 0. An operation with no variant of that name answers 404
                 *     `not_found`. Recorded on the rows as `variant_forced`. A call that
                 *     names no operation answers 400. At most 256 bytes of valid UTF-8,
                 *     with no control characters.
                 */
                "X-Bobr-Variant"?: components["parameters"]["VariantHeader"];
                /**
                 * @description The prompt version the app rendered, `name@version`; recorded on the
                 *     rows when the server's prompt store holds that version; a server
                 *     without prompts ignores it. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Prompt"?: components["parameters"]["PromptHeader"];
                /**
                 * @description Comma-separated `no-cache`, `no-store`, `max-age=<seconds>`; unknown
                 *     directives are ignored; with the response cache off it changes
                 *     nothing.
                 */
                "X-Bobr-Cache-Control"?: components["parameters"]["CacheControlHeader"];
                /** @description W3C trace context, version `00`; a malformed value counts as absent. */
                traceparent?: components["parameters"]["TraceParentHeader"];
                /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
                tracestate?: components["parameters"]["TraceStateHeader"];
                /**
                 * @description The model this call runs, instead of the one the registry resolves:
                 *     one of the models the operation's `picks` lists, else 400
                 *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
                 *     any case, picks that model, and `@<level>` after it (none, minimal,
                 *     low, medium, high, max) sets the call's thinking level when the
                 *     request and the model's own suffix name none; any other suffix is 400
                 *     `invalid`. At most 256 bytes of valid UTF-8, with no control
                 *     characters.
                 */
                "X-Bobr-Pick"?: components["parameters"]["PickHeader"];
                /**
                 * @description What this call requires of its vendor, on top of what its operation
                 *     and tenant require: comma-separated items, `zdr`, `no-training` and
                 *     `region=<region>` once per allowed region, at most 16 items. Every
                 *     route entry that does not meet it is left out; when none is left the
                 *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
                 *     value answers 400 `invalid`.
                 */
                "X-Bobr-Privacy"?: components["parameters"]["PrivacyHeader"];
                /**
                 * @description The whole call's deadline, every attempt included; on `/v1/calls` the
                 *     body's `deadline_ms` wins. Any other value than a whole number from 1
                 *     to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Deadline-Ms"?: components["parameters"]["DeadlineHeader"];
                /**
                 * @description The part of the call's deadline kept for the last tier of the model's
                 *     route, over the model's `reserve_ms`; 0 keeps none. An attempt on an
                 *     earlier tier ends that long before the deadline (for a stream, only
                 *     before its first content), and one that would start later is
                 *     skipped. It acts only with a deadline (`X-Bobr-Deadline-Ms`, or the
                 *     body's `deadline_ms` on `/v1/calls`). Any other value than a whole
                 *     number from 0 to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Reserve-Ms"?: components["parameters"]["ReserveHeader"];
                /**
                 * @description `1` asks for the call's attempts on its answer, in the
                 *     `X-Bobr-Attempts` response header, cut to the newest that fit in
                 *     2048 bytes, with their count in `X-Bobr-Attempts-Total`. A
                 *     buffered answer carries them, an error included; a streamed answer
                 *     lists every attempt in the closing SSE comment
                 *     `: bobr-attempts <value>` instead. Absent asks for nothing. Any
                 *     other value answers 400 `invalid`.
                 */
                "X-Bobr-Attempts"?: components["parameters"]["AttemptsHeader"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["OCRCallRequest"];
            };
        };
        responses: {
            /** @description The pages' text, in page order. */
            200: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Vendor": components["headers"]["Vendor"];
                    "X-Bobr-Model": components["headers"]["Model"];
                    "X-Bobr-Variant": components["headers"]["Variant"];
                    "X-Bobr-Cost": components["headers"]["Cost"];
                    "X-Bobr-Fell-Back": components["headers"]["FellBack"];
                    "X-Bobr-Cache-Age": components["headers"]["CacheAge"];
                    "X-Bobr-Cache-Reason": components["headers"]["CacheReason"];
                    "X-Bobr-Budget": components["headers"]["Budget"];
                    "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                    "X-Bobr-Overhead-Ms": components["headers"]["OverheadMs"];
                    "X-Bobr-Rate-Wait": components["headers"]["RateWait"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    "X-Bobr-Attempts": components["headers"]["Attempts"];
                    "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                    "X-Bobr-Payer": components["headers"]["Payer"];
                    "X-Bobr-Privacy": components["headers"]["Privacy"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OCRCallResponse"];
                };
            };
            default: components["responses"]["OpenAIError"];
        };
    };
    createImage: {
        parameters: {
            query?: never;
            header?: {
                /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation"?: components["parameters"]["OperationHeader"];
                /** @description The caller's tenant, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Tenant"?: components["parameters"]["TenantHeader"];
                /** @description The entity the call is about, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Entity"?: components["parameters"]["EntityHeader"];
                /** @description A stable key for variant assignment, so one unit always gets the same variant. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Unit"?: components["parameters"]["UnitHeader"];
                /**
                 * @description The eval run or climb this call belongs to; recorded on its rows as
                 *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-Run"?: components["parameters"]["RunHeader"];
                /**
                 * @description The variant to run instead of drawing one, including a variant of
                 *     weight 0. An operation with no variant of that name answers 404
                 *     `not_found`. Recorded on the rows as `variant_forced`. A call that
                 *     names no operation answers 400. At most 256 bytes of valid UTF-8,
                 *     with no control characters.
                 */
                "X-Bobr-Variant"?: components["parameters"]["VariantHeader"];
                /**
                 * @description The prompt version the app rendered, `name@version`; recorded on the
                 *     rows when the server's prompt store holds that version; a server
                 *     without prompts ignores it. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Prompt"?: components["parameters"]["PromptHeader"];
                /**
                 * @description Comma-separated `no-cache`, `no-store`, `max-age=<seconds>`; unknown
                 *     directives are ignored; with the response cache off it changes
                 *     nothing.
                 */
                "X-Bobr-Cache-Control"?: components["parameters"]["CacheControlHeader"];
                /** @description W3C trace context, version `00`; a malformed value counts as absent. */
                traceparent?: components["parameters"]["TraceParentHeader"];
                /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
                tracestate?: components["parameters"]["TraceStateHeader"];
                /**
                 * @description The model this call runs, instead of the one the registry resolves:
                 *     one of the models the operation's `picks` lists, else 400
                 *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
                 *     any case, picks that model, and `@<level>` after it (none, minimal,
                 *     low, medium, high, max) sets the call's thinking level when the
                 *     request and the model's own suffix name none; any other suffix is 400
                 *     `invalid`. At most 256 bytes of valid UTF-8, with no control
                 *     characters.
                 */
                "X-Bobr-Pick"?: components["parameters"]["PickHeader"];
                /**
                 * @description What this call requires of its vendor, on top of what its operation
                 *     and tenant require: comma-separated items, `zdr`, `no-training` and
                 *     `region=<region>` once per allowed region, at most 16 items. Every
                 *     route entry that does not meet it is left out; when none is left the
                 *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
                 *     value answers 400 `invalid`.
                 */
                "X-Bobr-Privacy"?: components["parameters"]["PrivacyHeader"];
                /**
                 * @description The whole call's deadline, every attempt included; on `/v1/calls` the
                 *     body's `deadline_ms` wins. Any other value than a whole number from 1
                 *     to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Deadline-Ms"?: components["parameters"]["DeadlineHeader"];
                /**
                 * @description The part of the call's deadline kept for the last tier of the model's
                 *     route, over the model's `reserve_ms`; 0 keeps none. An attempt on an
                 *     earlier tier ends that long before the deadline (for a stream, only
                 *     before its first content), and one that would start later is
                 *     skipped. It acts only with a deadline (`X-Bobr-Deadline-Ms`, or the
                 *     body's `deadline_ms` on `/v1/calls`). Any other value than a whole
                 *     number from 0 to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Reserve-Ms"?: components["parameters"]["ReserveHeader"];
                /**
                 * @description `1` asks for the call's attempts on its answer, in the
                 *     `X-Bobr-Attempts` response header, cut to the newest that fit in
                 *     2048 bytes, with their count in `X-Bobr-Attempts-Total`. A
                 *     buffered answer carries them, an error included; a streamed answer
                 *     lists every attempt in the closing SSE comment
                 *     `: bobr-attempts <value>` instead. Absent asks for nothing. Any
                 *     other value answers 400 `invalid`.
                 */
                "X-Bobr-Attempts"?: components["parameters"]["AttemptsHeader"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ImageCallRequest"];
            };
        };
        responses: {
            /** @description The images, in the order the vendor answered them. */
            200: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Vendor": components["headers"]["Vendor"];
                    "X-Bobr-Model": components["headers"]["Model"];
                    "X-Bobr-Variant": components["headers"]["Variant"];
                    "X-Bobr-Cost": components["headers"]["Cost"];
                    "X-Bobr-Fell-Back": components["headers"]["FellBack"];
                    "X-Bobr-Cache-Age": components["headers"]["CacheAge"];
                    "X-Bobr-Cache-Reason": components["headers"]["CacheReason"];
                    "X-Bobr-Budget": components["headers"]["Budget"];
                    "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                    "X-Bobr-Overhead-Ms": components["headers"]["OverheadMs"];
                    "X-Bobr-Rate-Wait": components["headers"]["RateWait"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    "X-Bobr-Attempts": components["headers"]["Attempts"];
                    "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                    "X-Bobr-Payer": components["headers"]["Payer"];
                    "X-Bobr-Privacy": components["headers"]["Privacy"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ImageCallResponse"];
                };
            };
            default: components["responses"]["OpenAIError"];
        };
    };
    editImage: {
        parameters: {
            query?: never;
            header?: {
                /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation"?: components["parameters"]["OperationHeader"];
                /** @description The caller's tenant, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Tenant"?: components["parameters"]["TenantHeader"];
                /** @description The entity the call is about, for overrides and the ledger. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Entity"?: components["parameters"]["EntityHeader"];
                /** @description A stable key for variant assignment, so one unit always gets the same variant. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Unit"?: components["parameters"]["UnitHeader"];
                /**
                 * @description The eval run or climb this call belongs to; recorded on its rows as
                 *     `run`. At most 256 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-Run"?: components["parameters"]["RunHeader"];
                /**
                 * @description The variant to run instead of drawing one, including a variant of
                 *     weight 0. An operation with no variant of that name answers 404
                 *     `not_found`. Recorded on the rows as `variant_forced`. A call that
                 *     names no operation answers 400. At most 256 bytes of valid UTF-8,
                 *     with no control characters.
                 */
                "X-Bobr-Variant"?: components["parameters"]["VariantHeader"];
                /**
                 * @description The prompt version the app rendered, `name@version`; recorded on the
                 *     rows when the server's prompt store holds that version; a server
                 *     without prompts ignores it. At most 256 bytes of valid UTF-8, with no
                 *     control characters.
                 */
                "X-Bobr-Prompt"?: components["parameters"]["PromptHeader"];
                /**
                 * @description Comma-separated `no-cache`, `no-store`, `max-age=<seconds>`; unknown
                 *     directives are ignored; with the response cache off it changes
                 *     nothing.
                 */
                "X-Bobr-Cache-Control"?: components["parameters"]["CacheControlHeader"];
                /** @description W3C trace context, version `00`; a malformed value counts as absent. */
                traceparent?: components["parameters"]["TraceParentHeader"];
                /** @description W3C vendor trace state, kept with a valid `traceparent`, at most 512 bytes. */
                tracestate?: components["parameters"]["TraceStateHeader"];
                /**
                 * @description The model this call runs, instead of the one the registry resolves:
                 *     one of the models the operation's `picks` lists, else 400
                 *     `pick_not_allowed`. It wins over a stored pick. A model's alias, in
                 *     any case, picks that model, and `@<level>` after it (none, minimal,
                 *     low, medium, high, max) sets the call's thinking level when the
                 *     request and the model's own suffix name none; any other suffix is 400
                 *     `invalid`. At most 256 bytes of valid UTF-8, with no control
                 *     characters.
                 */
                "X-Bobr-Pick"?: components["parameters"]["PickHeader"];
                /**
                 * @description What this call requires of its vendor, on top of what its operation
                 *     and tenant require: comma-separated items, `zdr`, `no-training` and
                 *     `region=<region>` once per allowed region, at most 16 items. Every
                 *     route entry that does not meet it is left out; when none is left the
                 *     call answers 400 `privacy_unmet` and nothing is sent. A malformed
                 *     value answers 400 `invalid`.
                 */
                "X-Bobr-Privacy"?: components["parameters"]["PrivacyHeader"];
                /**
                 * @description The whole call's deadline, every attempt included; on `/v1/calls` the
                 *     body's `deadline_ms` wins. Any other value than a whole number from 1
                 *     to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Deadline-Ms"?: components["parameters"]["DeadlineHeader"];
                /**
                 * @description The part of the call's deadline kept for the last tier of the model's
                 *     route, over the model's `reserve_ms`; 0 keeps none. An attempt on an
                 *     earlier tier ends that long before the deadline (for a stream, only
                 *     before its first content), and one that would start later is
                 *     skipped. It acts only with a deadline (`X-Bobr-Deadline-Ms`, or the
                 *     body's `deadline_ms` on `/v1/calls`). Any other value than a whole
                 *     number from 0 to 600000 answers 400 `invalid`.
                 */
                "X-Bobr-Reserve-Ms"?: components["parameters"]["ReserveHeader"];
                /**
                 * @description `1` asks for the call's attempts on its answer, in the
                 *     `X-Bobr-Attempts` response header, cut to the newest that fit in
                 *     2048 bytes, with their count in `X-Bobr-Attempts-Total`. A
                 *     buffered answer carries them, an error included; a streamed answer
                 *     lists every attempt in the closing SSE comment
                 *     `: bobr-attempts <value>` instead. Absent asks for nothing. Any
                 *     other value answers 400 `invalid`.
                 */
                "X-Bobr-Attempts"?: components["parameters"]["AttemptsHeader"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ImageEditCallRequest"];
            };
        };
        responses: {
            /** @description The images, in the order the vendor answered them. */
            200: {
                headers: {
                    "X-Bobr-Call-Id": components["headers"]["CallId"];
                    "X-Bobr-Vendor": components["headers"]["Vendor"];
                    "X-Bobr-Model": components["headers"]["Model"];
                    "X-Bobr-Variant": components["headers"]["Variant"];
                    "X-Bobr-Cost": components["headers"]["Cost"];
                    "X-Bobr-Fell-Back": components["headers"]["FellBack"];
                    "X-Bobr-Cache-Age": components["headers"]["CacheAge"];
                    "X-Bobr-Cache-Reason": components["headers"]["CacheReason"];
                    "X-Bobr-Budget": components["headers"]["Budget"];
                    "X-Bobr-Trace-Id": components["headers"]["TraceId"];
                    "X-Bobr-Overhead-Ms": components["headers"]["OverheadMs"];
                    "X-Bobr-Rate-Wait": components["headers"]["RateWait"];
                    "X-Bobr-Rate-Limit": components["headers"]["RateLimit"];
                    "X-Bobr-Attempts": components["headers"]["Attempts"];
                    "X-Bobr-Attempts-Total": components["headers"]["AttemptsTotal"];
                    "X-Bobr-Payer": components["headers"]["Payer"];
                    "X-Bobr-Privacy": components["headers"]["Privacy"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ImageCallResponse"];
                };
            };
            default: components["responses"]["OpenAIError"];
        };
    };
    listCallVerdicts: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /**
                 * @description A call's `call_id`: the value of `X-Bobr-Call-Id` and of `call_id` in a
                 *     native response. It is also the `id` of the call's first attempt row.
                 */
                id: components["parameters"]["CallID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /**
             * @description The call's verdict rows, one per item and question, ordered by
             *     item id, then question id. A call with none (sensitive, failed,
             *     not an evaluation, unknown, or another project's) answers an empty
             *     list.
             */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CallVerdicts"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    testVendor: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The vendor's name. */
                name: string;
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["VendorTestRequest"];
            };
        };
        responses: {
            /** @description The result of each sample. `passed` is true when every sample passed. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["VendorTestAnswer"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listAdapters: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Every adapter registered in this binary, sorted by name. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AdapterInfo"][];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listPresets: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Every vendor preset, sorted by name. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Preset"][];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    getVerdictDrift: {
        parameters: {
            query: {
                /** @description The operation. */
                operation: string;
                /** @description One question id. Empty is every question. */
                question?: string;
                /** @description How many days the report shows, ending today (UTC). */
                days?: number;
                /** @description The answers both sides need for a flag. */
                min?: number;
                /**
                 * @description How far a value must move from its baseline, or from another
                 *     vendor's, to be flagged. A score question's value is its mean
                 *     level index, not 0 to 1.
                 */
                threshold?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /**
             * @description One row per question, kind, vendor and day shown that has
             *     answers, sorted by question, kind, vendor and day.
             */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        rows: components["schemas"]["DriftRow"][];
                    };
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    importCalls: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/x-ndjson": string;
            };
        };
        responses: {
            /** @description How many rows were stored and skipped. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LedgerWriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    listDatasets: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Every dataset, with its counts of live cases. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["DatasetList"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    getDataset: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The dataset's name. */
                name: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The dataset, with its counts of live cases. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Dataset"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    putDataset: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description The dataset's name. */
                name: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutDatasetRequest"];
            };
        };
        responses: {
            /** @description The dataset and the write's change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["DatasetWrite"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    deleteDataset: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description The dataset's name. */
                name: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The delete's change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChangeResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listCases: {
        parameters: {
            query?: {
                /** @description The cases as they were at this time. Absent means now. */
                as_of?: string;
                split?: components["schemas"]["EvalSplit"];
                include_holdout?: boolean;
                /** @description Answer the cases after this case id. */
                cursor?: string;
                /** @description Page size, 1 to 5000. Absent means 100. */
                limit?: number;
            };
            header?: never;
            path: {
                /** @description The dataset's name. */
                name: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The cases, by id. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CaseList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    putCases: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
                /**
                 * @description Date the write at this RFC 3339 time, for history from another tool: the cases' valid_from, the
                 *     valid_to of rows it closes and its change row. The dataset's created_at becomes at when it holds no
                 *     case yet or was created after at. Admin keys only (403 `forbidden`). After 2000-01-01T00:00:00Z and not
                 *     after now. A dataset holding a case valid after at answers 409 `conflict`.
                 */
                at?: string;
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description The dataset's name. */
                name: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/x-ndjson": string;
                "application/json": components["schemas"]["Case"][];
            };
        };
        responses: {
            /** @description How many cases were added, changed and left unchanged. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CaseCounts"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    deleteCase: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description The dataset's name. */
                name: string;
                /** @description The case's id. */
                case: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The delete's change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChangeResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    addCasesFromCalls: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description The dataset's name. */
                name: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["FromCallsRequest"];
            };
        };
        responses: {
            /** @description How many cases were added, changed and left unchanged, and how the calls read became cases. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["FromCallsResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    revertDataset: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description The dataset's name. */
                name: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RevertDatasetRequest"];
            };
        };
        responses: {
            /** @description How many cases the revert added, changed, removed and left unchanged. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CaseCounts"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listRuns: {
        parameters: {
            query?: {
                suite?: string;
                kind?: components["schemas"]["RunKind"];
                status?: components["schemas"]["RunStatus"];
                /** @description Answer the runs older than the run with this id. */
                cursor?: string;
                /** @description Page size. Default 50, max 200. */
                limit?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The runs. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RunList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    startRun: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["StartRun"];
            };
        };
        responses: {
            /** @description The run, as started. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["EvalRun"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    getRun: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The run, with its summary once it has ended. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["EvalRun"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    stopRun: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The run, stopped. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["EvalRun"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listResults: {
        parameters: {
            query?: {
                candidate?: string;
                split?: components["schemas"]["EvalSplit"];
                status?: components["schemas"]["ResultStatus"];
                /** @description Answer the results after the result with this id. */
                cursor?: string;
                /** @description Page size, 1 to 1000. Absent means 1000. */
                limit?: number;
            };
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The results, by case id, then candidate, then repeat. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ResultList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    postResults: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PostResultsRequest"];
            };
        };
        responses: {
            /** @description How many results were inserted, and the earlier outputs found for the reuse keys. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PostResultsResponse"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    explainResult: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
                /** @description The case's id. */
                case: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The case and every result of it in the run. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CaseExplain"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    diffRun: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The paired diffs on the score and on the code score, and the pairwise judges' comparisons. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RunDiff"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    gateRun: {
        parameters: {
            query?: {
                /** @description The candidate to decide against the run's baseline. */
                candidate?: string;
            };
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The gate's answer. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["GateDecision"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    rescoreRun: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["RescoreRequest"];
            };
        };
        responses: {
            /** @description The rescore run, as started. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["EvalRun"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    finishRun: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["FinishRunRequest"];
            };
        };
        responses: {
            /** @description The run, ended, with its summary. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["EvalRun"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    exportRun: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The run's id. */
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The run, its cases and its results, one JSON object per line. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/x-ndjson": string;
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    importResults: {
        parameters: {
            query: {
                format: "bobr" | "json" | "promptfoo" | "inspect";
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ImportRequest"];
            };
        };
        responses: {
            /** @description The runs made and how many results, scores and labels were read. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ImportResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    importLabels: {
        parameters: {
            query?: {
                format?: "csv" | "ndjson";
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ImportRequest"];
            };
        };
        responses: {
            /** @description How many labels were read. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ImportResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    importLangfuse: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LangfuseImportRequest"];
            };
        };
        responses: {
            /** @description The runs made and how many datasets, cases, results and scores were written. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseImportResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            /**
             * @description `unavailable`: Langfuse could not be read, such as an answer
             *     outside 2xx or a network error. Nothing was written.
             */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    getCalibration: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The judge's name. */
                name: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The judge's status, its latest calibration and the ones before it. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CalibrationAnswer"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    calibrateJudge: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The judge's name. */
                name: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The calibration finished while the request waited. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CalibrationAnswer"];
                };
            };
            /** @description The calibration run is still going. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["EvalRun"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listLabelQueues: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Each rubric's counts of label items. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LabelQueueList"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    enqueueLabels: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["EnqueueLabelsRequest"];
            };
        };
        responses: {
            /** @description How many items were added. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["EnqueueLabelsResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    nextLabel: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["NextLabelRequest"];
            };
        };
        responses: {
            /** @description The item, locked for the caller, or null when none is free. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["NextLabelAnswer"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    submitLabel: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The label item's id. */
                item: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SubmitLabelRequest"];
            };
        };
        responses: {
            /** @description The judge's choices on the same output, shown once the label is in. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SubmitLabelAnswer"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    skipLabel: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The label item's id. */
                item: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Skipped. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    postScores: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PostScoresRequest"];
            };
        };
        responses: {
            /** @description The scores as stored. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ScoreList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            /**
             * @description A score's `external_id` belongs to an imported score or a score on
             *     a run result, which a posted score cannot replace. Nothing of the
             *     request is stored. Code `conflict`.
             */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    listCallScores: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /**
                 * @description A call's `call_id`: the value of `X-Bobr-Call-Id` and of `call_id` in a
                 *     native response. It is also the `id` of the call's first attempt row.
                 */
                id: components["parameters"]["CallID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The call's scores. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ScoreList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listExperiments: {
        parameters: {
            query?: {
                /** @description Only experiments on this operation. */
                operation?: string;
                /** @description Only experiments in this state. */
                state?: components["schemas"]["ExperimentState"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The experiments. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ExperimentList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            /** @description The database is down, or a report query ran past its timeout. Code `unavailable`. */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    getExperiment: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The experiment. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ExperimentDetail"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    startExperiment: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["WeightsRequest"];
            };
        };
        responses: {
            /** @description The written objects and their changes. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ABWriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    rampExperiment: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["WeightsRequest"];
            };
        };
        responses: {
            /** @description The written objects and their changes. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ABWriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    stopExperiment: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The written objects and their changes. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ABWriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    concludeExperiment: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ConcludeRequest"];
            };
        };
        responses: {
            /** @description The written objects and their changes. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ABWriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    getExperimentReport: {
        parameters: {
            query?: {
                /** @description The phase; the current one when left out. */
                phase?: number;
                /** @description Compute the report now instead of reading the newest stored one. */
                fresh?: boolean;
            };
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The report. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Report"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            /** @description The database is down, or a report query ran past its timeout. Code `unavailable`. */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    getExperimentHistory: {
        parameters: {
            query: {
                /** @description The phase; the current one when left out. */
                phase?: number;
                metric: string;
            };
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The hourly points, oldest first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReportHistory"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    replayExperiment: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ReplayRequest"];
            };
        };
        responses: {
            /** @description The run that replays the phase. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReplayResponse"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    planExperiment: {
        parameters: {
            query: {
                /** @description A call metric, such as cost_per_call. */
                metric: string;
                /** @description The smallest relative change worth finding. */
                mde: number;
                alpha?: number;
                power?: number;
                /** @description The share of the operation's traffic the test gets, both arms together. */
                share?: number;
                /** @description Read the baseline from calls at or after this time: an RFC 3339 time, a number of days back from now such as 14d, or a duration back from now such as 36h. 14 days back when left out. */
                since?: string;
                /** @description Read the baseline from this variant's calls; every variant when left out. */
                variant?: string;
                unit?: components["schemas"]["UnitKind"];
            };
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The plan. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Plan"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    addVariant: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["Variant"];
            };
        };
        responses: {
            /** @description The written objects and their changes. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ABWriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    removeVariant: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
                /** @description The variant's name. */
                variant: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The written objects and their changes. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ABWriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    setVariant: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
                /** @description The variant's name. */
                variant: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["VariantPatch"];
            };
        };
        responses: {
            /** @description The written objects and their changes. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ABWriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    postOutcomes: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PostOutcomesRequest"];
            };
        };
        responses: {
            /** @description How many outcomes were stored and skipped. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PostOutcomesResponse"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            /** @description The database is down. Code `unavailable`. */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    listOutcomes: {
        parameters: {
            query?: {
                name?: string;
                unit?: string;
                tenant?: string;
                entity?: string;
                /** @description Only outcomes that happened at or after this time. */
                since?: string;
                /** @description Page size. Default 100, max 500. */
                limit?: number;
                /** @description The `next_cursor` of the previous page. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of outcomes. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OutcomeList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    importABArchive: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/x-ndjson": string;
            };
        };
        responses: {
            /** @description What the import wrote, or with dry_run would write. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ABArchiveImportResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    listABArchive: {
        parameters: {
            query?: {
                /** @description Only this tenant's experiments. */
                tenant?: string;
                /** @description Only experiments of this kind. */
                kind?: string;
                /** @description Page size. Default 50, max 500. */
                limit?: components["parameters"]["Limit"];
                /** @description The next_cursor of the page before. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of archived experiments. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ABArchivePage"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    getABArchive: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The archived experiment's name, with "/" sent as %2F. */
                name: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The archived experiment. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ABArchiveDetail"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    mcp: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["JSONRPCMessage"];
            };
        };
        responses: {
            /**
             * @description The JSON-RPC response. A tool call whose admin request failed is a
             *     result with `isError: true`, not a JSON-RPC error. A 2025-era
             *     request gets 200 for every JSON-RPC error but `-32700` and `-32600`.
             */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["JSONRPCMessage"];
                };
            };
            /** @description Accepted a notification, which gets no answer; no body. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /**
             * @description A JSON-RPC error: `-32700` (not JSON), `-32600` (not a valid
             *     request, a batch, or an unsupported `MCP-Protocol-Version`),
             *     `-32602` (bad params, a missing `_meta` field, an unknown tool),
             *     `-32020` (a header differs from the body) or `-32022` (an
             *     unsupported protocol version, with `data.supported`). Or, in the
             *     admin error format, code `invalid`: the body is larger than 16 MiB.
             */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["JSONRPCMessage"] | components["schemas"]["Error"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            /** @description A JSON-RPC `-32601` error, a method this revision does not have. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["JSONRPCMessage"];
                };
            };
        };
    };
    putTenantKey: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description The tenant, as `X-Bobr-Tenant` names it. */
                tenant: components["parameters"]["TenantName"];
                /** @description The name of a vendor object. */
                vendor: components["parameters"]["VendorName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["TenantKeyPut"];
            };
        };
        responses: {
            /** @description The stored key and its change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TenantKeyWrite"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    deleteTenantKey: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description The tenant, as `X-Bobr-Tenant` names it. */
                tenant: components["parameters"]["TenantName"];
                /** @description The name of a vendor object. */
                vendor: components["parameters"]["VendorName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The revoked key and its change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TenantKeyWrite"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    patchTenantKey: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description The tenant, as `X-Bobr-Tenant` names it. */
                tenant: components["parameters"]["TenantName"];
                /** @description The name of a vendor object. */
                vendor: components["parameters"]["VendorName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["TenantKeyModePatch"];
            };
        };
        responses: {
            /** @description The key and its change, null when the mode was already set. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TenantKeyWrite"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listTenantKeys: {
        parameters: {
            query?: {
                /** @description Only keys for this vendor. */
                vendor?: string;
                /** @description Keys per page. Default 100, max 500. */
                limit?: number;
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
            };
            header?: never;
            path: {
                /** @description The tenant, as `X-Bobr-Tenant` names it. */
                tenant: components["parameters"]["TenantName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of keys. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TenantKeyList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listProjectTenantKeys: {
        parameters: {
            query?: {
                /** @description Only keys for this vendor. */
                vendor?: string;
                /** @description Keys per page. Default 100, max 500. */
                limit?: number;
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of keys. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TenantKeyList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listPicks: {
        parameters: {
            query?: {
                tenant?: string;
                entity?: string;
                operation?: string;
                group?: string;
                /** @description Picks per page. Default 100, max 500. */
                limit?: number;
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of picks. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PickList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    putPick: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PickPut"];
            };
        };
        responses: {
            /** @description The stored pick and its change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PickWrite"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    deletePick: {
        parameters: {
            query?: {
                operation?: string;
                group?: string;
                tenant?: string;
                entity?: string;
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The removed pick and its change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PickWrite"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    privacyCheck: {
        parameters: {
            query?: {
                operation?: string;
                tenant?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The requirements and the unmet ones. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PrivacyCheck"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    catalogStatus: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The catalog's status. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CatalogStatus"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    catalogModels: {
        parameters: {
            query?: {
                q?: string;
                lab?: string;
                /** @description A catalog family, `<lab>/<line>`. */
                family?: string;
                /** @description Only models with an offer of this catalog provider. */
                provider?: string;
                status?: "ga" | "preview" | "deprecated" | "retired";
                /** @description Page size. Default 50, max 500. */
                limit?: components["parameters"]["Limit"];
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of models. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CatalogModelList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    catalogModel: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A lab, the part of a catalog identity before the slash. */
                lab: components["parameters"]["CatalogLab"];
                /** @description A model inside its lab, the part of a catalog identity after the slash. */
                model: components["parameters"]["CatalogModelName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The model. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CatalogModelDetail"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    importCatalogModel: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description A lab, the part of a catalog identity before the slash. */
                lab: components["parameters"]["CatalogLab"];
                /** @description A model inside its lab, the part of a catalog identity after the slash. */
                model: components["parameters"]["CatalogModelName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CatalogImport"];
            };
        };
        responses: {
            /** @description The written model and its change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    catalogFamily: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A lab, the part of a catalog identity before the slash. */
                lab: components["parameters"]["CatalogLab"];
                /** @description The product line inside the lab, the part of `<lab>/<line>` after the slash. */
                line: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The family. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CatalogFamily"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    catalogSources: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The sources. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CatalogSourceList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    putCatalogSource: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CatalogSourcePatch"];
            };
        };
        responses: {
            /** @description The written object and its change, or `no_change`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WriteResult"] | components["schemas"]["NoChange"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    catalogSync: {
        parameters: {
            query?: {
                /** @description A source to run; repeat it for several. None means every source that is on. */
                source?: string[];
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The runs, the moves and the notices the sync made. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CatalogSyncResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
            /** @description A source ran less than a minute ago. Code `limited`. */
            429: {
                headers: {
                    /** @description Seconds until the source may run again. */
                    "Retry-After"?: number;
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    catalogRuns: {
        parameters: {
            query?: {
                source?: string;
                /** @description Page size. Default 50, max 500. */
                limit?: components["parameters"]["Limit"];
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of runs, newest first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CatalogRunList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    catalogRun: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["CatalogID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The run and its diff. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CatalogRunDetail"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    catalogDiff: {
        parameters: {
            query: {
                /** @description An RFC 3339 time, or a run id for the changes of the runs after it. */
                since: string;
                /** @description Page size. Default 50, max 500. */
                limit?: components["parameters"]["Limit"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The changes. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CatalogDiff"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    catalogListings: {
        parameters: {
            query?: {
                vendor?: string;
                /** @description true for matched ids only, false for unmatched ones only; absent for both. */
                matched?: boolean;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The listings. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ListingList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    catalogReview: {
        parameters: {
            query?: {
                /** @description Absent means all. */
                status?: "open" | "accepted" | "rejected" | "closed" | "all";
                kind?: "unmatched" | "conflict" | "tie" | "hold" | "probe" | "guard";
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The items. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReviewList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    acceptReview: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                id: components["parameters"]["CatalogID"];
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["ReviewAccept"];
            };
        };
        responses: {
            /** @description The item, and the change and run accepting it made. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReviewResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    rejectReview: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
                /** @description Reopen a rejected `unmatched` item instead of rejecting. */
                undo?: boolean;
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                id: components["parameters"]["CatalogID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The item. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReviewResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    catalogRetiring: {
        parameters: {
            query?: {
                within_days?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The retiring models, soonest first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RetiringList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    catalogEstimate: {
        parameters: {
            query: {
                /** @description A model of the project. */
                from: string;
                /** @description A model of the project. */
                to: string;
                /** @description Only calls whose family is this one. */
                family?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The estimate. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Estimate"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    catalogDrift: {
        parameters: {
            query?: {
                days?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The rows. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["DriftList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    familyStatus: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The family's status. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["FamilyStatus"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    familyMoves: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The moves. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["MoveList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    moveFamily: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["FamilyMoveBody"];
            };
        };
        responses: {
            /** @description The move, its change and its notice. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["FamilyMoveResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    revertFamily: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["FamilyRevertBody"];
            };
        };
        responses: {
            /** @description The reverted move, its change and its notice. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["FamilyMoveResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    listNotices: {
        parameters: {
            query?: {
                type?: string;
                /** @description Only rows that started at or after this time. */
                since?: components["parameters"]["Since"];
                /** @description Page size. Default 50, max 500. */
                limit?: components["parameters"]["Limit"];
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of notices, newest first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["NoticeList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    getNotice: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["CatalogID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The notice. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Notice"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listPrompts: {
        parameters: {
            query?: {
                /** @description Only prompts whose name starts with this. */
                prefix?: string;
                /** @description Only prompts with this label. */
                label?: string;
                /** @description Only prompts whose newest version has this tag. */
                tag?: string;
                /** @description Only prompts whose name or description holds this text. */
                q?: string;
                /** @description Add each prompt's `version` and `spec`. */
                full?: boolean;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The prompts, by name. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PromptList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    getPrompt: {
        parameters: {
            query?: {
                version?: number;
                /** @description A label, or `latest`. Not with `version`. */
                label?: string;
                /** @description Add `resolved`, the template with its includes expanded. */
                resolve?: boolean;
            };
            header?: never;
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The version. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PromptVersionDetail"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listPromptVersions: {
        parameters: {
            query?: {
                /** @description Only versions below this one. */
                before?: number;
                /** @description Page size. Default 50, max 500. */
                limit?: components["parameters"]["Limit"];
            };
            header?: never;
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of versions. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PromptVersionList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    diffPrompt: {
        parameters: {
            query: {
                from: number;
                to: number;
            };
            header?: never;
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The diff. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PromptDiff"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    getPromptStats: {
        parameters: {
            query?: {
                /** @description An RFC 3339 time, or `<n>h` or `<n>d` back from now. Default `7d`. */
                since?: string;
            };
            header?: never;
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The stats. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PromptStatsReport"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    setPromptLabel: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
                /** @description A label name, 1-64 characters of a-z, 0-9, "_" and "-", not "latest" and not "v" and digits. */
                label: components["parameters"]["PromptLabel"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SetPromptLabelRequest"];
            };
        };
        responses: {
            /** @description The written `prompt_labels` object and its change, or `no_change`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PromptLabelResult"] | components["schemas"]["NoChange"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["CheckFailed"];
        };
    };
    deletePromptLabel: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
                /** @description A label name, 1-64 characters of a-z, 0-9, "_" and "-", not "latest" and not "v" and digits. */
                label: components["parameters"]["PromptLabel"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The written object and its change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    checkPrompt: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CheckPromptRequest"];
            };
        };
        responses: {
            /** @description The check results. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CheckPromptResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    renderPrompt: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["RenderPromptRequest"];
            };
        };
        responses: {
            /** @description The rendered prompt. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["RenderPromptResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    pushPrompts: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PushPromptsRequest"];
            };
        };
        responses: {
            /** @description One result per prompt, and the changes written. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PushPromptsResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["CheckFailed"];
        };
    };
    importPromptArchive: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/x-ndjson": string;
            };
        };
        responses: {
            /** @description What the import wrote, or with dry_run would write. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PromptArchiveImportResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    bindPrompt: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["BindPromptRequest"];
            };
        };
        responses: {
            /** @description The written operation and its change, or `no_change`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["WriteResult"] | components["schemas"]["NoChange"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    createPlaygroundRun: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PlaygroundRunRequest"];
            };
        };
        responses: {
            /** @description One result per column, in order. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["PlaygroundRunResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    fetchPrompt: {
        parameters: {
            query?: {
                label?: string;
                version?: number;
            };
            header?: {
                /** @description The `ETag` of an earlier answer; the route answers 304 while it still holds. */
                "If-None-Match"?: components["parameters"]["IfNoneMatch"];
            };
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The prompt. */
            200: {
                headers: {
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ResolvedPrompt"];
                };
            };
            /** @description The prompt has not changed since the `ETag` sent; no body. */
            304: {
                headers: {
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    fetchPrompts: {
        parameters: {
            query?: {
                label?: string;
                /** @description Only prompts whose name starts with this. */
                prefix?: string;
            };
            header?: {
                /** @description The `ETag` of an earlier answer; the route answers 304 while it still holds. */
                "If-None-Match"?: components["parameters"]["IfNoneMatch"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The prompts, by name. */
            200: {
                headers: {
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["FetchedPromptList"];
                };
            };
            /** @description No prompt of the set has changed since the `ETag` sent; no body. */
            304: {
                headers: {
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    langfuseGetPrompt: {
        parameters: {
            query?: {
                label?: string;
                version?: number;
                resolve?: boolean;
            };
            header?: {
                /** @description The `ETag` of an earlier answer; the route answers 304 while it still holds. */
                "If-None-Match"?: components["parameters"]["IfNoneMatch"];
            };
            path: {
                /** @description A prompt name, 1-256 characters of segments of a-z, 0-9, ".", "_" and "-", each starting with a letter or digit, joined by "/" and sent as %2F, with no "..". */
                name: components["parameters"]["PromptName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The prompt. */
            200: {
                headers: {
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfusePrompt"];
                };
            };
            /** @description The prompt has not changed since the `ETag` sent; no body. */
            304: {
                headers: {
                    ETag: components["headers"]["ETag"];
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
            404: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseListPrompts: {
        parameters: {
            query?: {
                name?: string;
                label?: string;
                tag?: string;
                page?: number;
                limit?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of prompts. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfusePromptList"];
                };
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
        };
    };
    otlpTraces: {
        parameters: {
            query?: never;
            header?: {
                /** @description `gzip` when the body is gzipped; none or `identity` when it is not. */
                "Content-Encoding"?: "gzip" | "identity";
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/x-protobuf": string;
                "application/json": Record<string, never>;
            };
        };
        responses: {
            /**
             * @description Taken in. `partialSuccess` counts the spans that were refused, with
             *     why. The answer is in the encoding of the request.
             */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OtlpTraceResponse"];
                    "application/x-protobuf": string;
                };
            };
            /**
             * @description The body is not an OTLP trace export or not gzip, or it holds more
             *     than 10,000 spans, more than 1,000,000 OTLP objects (spans,
             *     events, links, attributes and their values), or more spans than
             *     the project takes in a minute; send smaller batches. gRPC code 3
             *     (`INVALID_ARGUMENT`).
             */
            400: components["responses"]["OtlpError"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            /** @description OTLP ingest is not built in this server. gRPC code 5 (`NOT_FOUND`). */
            404: components["responses"]["OtlpError"];
            /**
             * @description The body is larger than 8 MiB as sent, or 64 MiB once unzipped.
             *     gRPC code 3 (`INVALID_ARGUMENT`).
             */
            413: components["responses"]["OtlpError"];
            /**
             * @description `Content-Type` is not `application/x-protobuf` or
             *     `application/json`, or `Content-Encoding` is not `gzip` or none.
             *     gRPC code 3 (`INVALID_ARGUMENT`).
             */
            415: components["responses"]["OtlpError"];
            /**
             * @description The project sent more spans this minute than its limit
             *     (`observability.ingest.max_spans_per_minute`, 60,000 by default).
             *     Nothing of the request was taken; send it again after
             *     `Retry-After`. gRPC code 8 (`RESOURCE_EXHAUSTED`).
             */
            429: {
                headers: {
                    /** @description Seconds to wait before trying again. */
                    "Retry-After"?: number;
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OtlpStatus"];
                    "application/x-protobuf": string;
                };
            };
            /**
             * @description The server was already ingesting two requests for a second (with
             *     `Retry-After: 1`), or the database did not take the spans in time
             *     (no `Retry-After`); either is gRPC code 14, `UNAVAILABLE`, in the
             *     request's encoding: nothing of the request was taken; send it
             *     again. Or bobr cannot check keys
             *     right now (code
             *     `unavailable` with `Retry-After`, as on every route).
             */
            503: {
                headers: {
                    /** @description Seconds to wait before trying again, when set. */
                    "Retry-After"?: number;
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OtlpStatus"] | components["schemas"]["Error"];
                    "application/x-protobuf": string;
                };
            };
        };
    };
    query: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["QuerySpec"];
            };
        };
        responses: {
            /** @description The result. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["QueryResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            /** @description The saved view `saved` names does not exist. Code `not_found`. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
            /** @description The project has too many queries running. Try again after `Retry-After`. */
            429: {
                headers: {
                    /** @description Seconds to wait before trying again. */
                    "Retry-After"?: number;
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    listViews: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The views. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ViewList"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    getView: {
        parameters: {
            query?: {
                /**
                 * @description `true`: the shared view of this name, or the preset. `false` or
                 *     absent: the caller's own; GET falls back to the shared view, then
                 *     the preset.
                 */
                shared?: boolean;
            };
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The view. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["View"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    putView: {
        parameters: {
            query?: {
                /**
                 * @description `true`: the shared view of this name, or the preset. `false` or
                 *     absent: the caller's own; GET falls back to the shared view, then
                 *     the preset.
                 */
                shared?: boolean;
            };
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ViewInput"];
            };
        };
        responses: {
            /** @description The view as stored. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["View"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    deleteView: {
        parameters: {
            query?: {
                /**
                 * @description `true`: the shared view of this name, or the preset. `false` or
                 *     absent: the caller's own; GET falls back to the shared view, then
                 *     the preset.
                 */
                shared?: boolean;
            };
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Deleted. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ViewDeleted"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listAlerts: {
        parameters: {
            query?: {
                /** @description Only this alert. No live alert of that name answers 404. */
                name?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The alerts. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AlertList"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listAlertEvents: {
        parameters: {
            query?: {
                /** @description Page size. Default 50, max 500. */
                limit?: components["parameters"]["Limit"];
                /** @description Only events with an id below this one. */
                before?: number;
            };
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of events. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AlertEventList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    testChannel: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The channel took the notification. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChannelTest"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            /** @description The channel did not take the notification. Code `channel_failed`. */
            502: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    otelStatus: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The status. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OtelStatus"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    testExporter: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description What the exporter answered. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ExportTest"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    otelReplay: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ReplayInput"];
            };
        };
        responses: {
            /** @description A dry run, with what would be sent. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReplayResult"];
                };
            };
            /** @description The replay started; it goes on after this answer. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReplayResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    rebuildAnalytics: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["AnalyticsRebuildInput"];
            };
        };
        responses: {
            /** @description The hours marked. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AnalyticsRebuildResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    metrics: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The metrics. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "text/plain": string;
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    listTraces: {
        parameters: {
            query?: {
                /** @description The trace filter, like `status:error tool:refund env:staging`. */
                q?: string;
                /** @description Only traces that started at or after this time. */
                since?: string;
                /** @description Only traces that started before this time. */
                until?: string;
                /** @description The order of the page. `-` sorts highest or newest first. */
                order?: "-started_at" | "started_at" | "-cost_usd" | "-duration_ms" | "-errors";
                /** @description Page size. */
                limit?: number;
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of traces. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TraceList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    getTrace: {
        parameters: {
            query?: {
                /** @description Add each step's input and output, cut to 2,000 characters a side. */
                text?: boolean;
            };
            header?: never;
            path: {
                /** @description The trace id, 32 lowercase hex. */
                trace_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The trace. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TraceDetail"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    deleteTrace: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description The trace id, 32 lowercase hex. */
                trace_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description What was deleted, or on a dry run what would be. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TraceDeletion"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    getSpan: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The trace id, 32 lowercase hex. */
                trace_id: string;
                /** @description The span id, 16 lowercase hex. */
                span_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The span. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SpanDetail"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    getTraceOTLP: {
        parameters: {
            query?: {
                content?: "none" | "ref" | "full";
            };
            header?: never;
            path: {
                /** @description The trace id, 32 lowercase hex. */
                trace_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The trace. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": Record<string, never>;
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listTraceScores: {
        parameters: {
            query?: {
                /** @description Only the scores of this span, 16 lowercase hex. */
                span?: string;
            };
            header?: never;
            path: {
                /** @description The trace id, 32 lowercase hex. */
                trace_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The scores. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TraceScoreList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    sendTraces: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["TraceSendInput"];
            };
        };
        responses: {
            /** @description A dry run, with what would be sent. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TraceSendResult"];
                };
            };
            /** @description The send started; it goes on after this answer. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TraceSendResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    deleteTraces: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["TraceDeleteInput"];
            };
        };
        responses: {
            /** @description What was deleted, or on a dry run what would be. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TraceDeletion"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    listSessions: {
        parameters: {
            query?: {
                /** @description The session filter, the trace filter's grammar over the keys `user`, `env` (`environment`), `tag` and `cost`. */
                q?: string;
                /** @description Only sessions active at or after this time. */
                since?: string;
                /** @description Only sessions active before this time. */
                until?: string;
                /** @description Page size. */
                limit?: number;
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of sessions. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SessionList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    getSession: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                session_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The session. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SessionDetail"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listSessionScores: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                session_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The scores. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TraceScoreList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    listUsers: {
        parameters: {
            query?: {
                /** @description Only users active at or after this time. */
                since?: string;
                /** @description Only users active before this time. */
                until?: string;
                /** @description Page size. */
                limit?: number;
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of users. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UserList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    getUser: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                user_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The user. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["UserDetail"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listComments: {
        parameters: {
            query?: {
                /** @description A trace id, 32 lowercase hex. */
                trace?: string;
                /** @description A span id of that trace, 16 lowercase hex. */
                span?: string;
                /** @description A session id. */
                session?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The comments, oldest first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CommentList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    postComment: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CommentInput"];
            };
        };
        responses: {
            /** @description The comment as stored. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TraceComment"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    deleteComment: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Deleted. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CommentDeleted"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    getMedia: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The bytes. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/octet-stream": string;
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    langfuseOTLP: {
        parameters: {
            query?: never;
            header?: {
                /** @description `gzip` when the body is gzipped. */
                "Content-Encoding"?: "gzip";
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/x-protobuf": string;
                "application/json": Record<string, never>;
            };
        };
        responses: {
            /** @description Taken in, as on `POST /otlp/v1/traces`. The answer is in the encoding of the request. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OtlpTraceResponse"];
                    "application/x-protobuf": string;
                };
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
            404: components["responses"]["LangfuseFailed"];
            413: components["responses"]["LangfuseFailed"];
            429: components["responses"]["LangfuseFailed"];
            503: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseProjects: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The project. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseProjects"];
                };
            };
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseListScores: {
        parameters: {
            query?: {
                /** @description The page, from 1. Absent means 1. */
                page?: number;
                /** @description Rows per page, at most 100. Absent means 50. */
                limit?: number;
                userId?: string;
                name?: string;
                source?: string;
                dataType?: string;
                /** @description Only scores made at or after this time. */
                fromTimestamp?: string;
                /** @description Only scores made before this time. */
                toTimestamp?: string;
                environment?: string[];
                value?: number;
                /** @description How `value` compares: `<`, `>`, `<=`, `>=`, `!=` or `=`. */
                operator?: string;
                /** @description Score ids, comma-separated. */
                scoreIds?: string;
                traceTags?: string[];
                traceId?: string;
                sessionId?: string;
                observationId?: string;
                datasetRunId?: string;
                configId?: string;
                queueId?: string;
                /** @description The field groups to answer, comma-separated. */
                fields?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The answer in Langfuse's shape. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseRead"];
                };
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseScores: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LangfuseScore"] | components["schemas"]["LangfuseScore"][];
            };
        };
        responses: {
            /** @description One score object was stored. `id` is the score's own id, else the stored score's. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseScoreResult"];
                };
            };
            /** @description A list of scores, every one stored. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseAccepted"];
                };
            };
            /** @description A list of scores, some refused; the valid ones were stored. */
            207: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseScoreBatchResult"];
                };
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
            /**
             * @description A score's id, as external id `langfuse:<id>`, belongs to an
             *     imported score or a score on a run result, which a posted score
             *     cannot replace. Nothing of the request is stored. In Langfuse's
             *     format.
             */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseError"];
                };
            };
            413: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseIngestion: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LangfuseIngestion"];
            };
        };
        responses: {
            /** @description What happened to each event. */
            207: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseIngestionResult"];
                };
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
            413: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseMediaStart: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LangfuseMediaStart"];
            };
        };
        responses: {
            /** @description The media id, and the upload URL when the bytes are new. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseMediaStartResult"];
                };
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
            404: components["responses"]["LangfuseFailed"];
            413: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseMediaUpload: {
        parameters: {
            query: {
                project: string;
                expires: string;
                token: string;
            };
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/octet-stream": string;
            };
        };
        responses: {
            /** @description Stored; no body. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
            404: components["responses"]["LangfuseFailed"];
            413: components["responses"]["LangfuseFailed"];
            503: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseMediaPatch: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["LangfuseMediaPatch"];
            };
        };
        responses: {
            /** @description Recorded; no body. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
            404: components["responses"]["LangfuseFailed"];
            413: components["responses"]["LangfuseFailed"];
        };
    };
    getCacheStats: {
        parameters: {
            query?: {
                /** @description Only this operation; left out, every operation. */
                operation?: string;
                /** @description Only rows that started at or after this time. */
                since?: components["parameters"]["Since"];
                /** @description Only rows that started before this time. */
                until?: components["parameters"]["Until"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The numbers per operation. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CacheStats"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFoundOrNotBuilt"];
        };
    };
    purgeCache: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CachePurgeRequest"];
            };
        };
        responses: {
            /** @description What was deleted, or on a dry run what would be. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CachePurgeResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFoundOrNotBuilt"];
        };
    };
    getCacheReport: {
        parameters: {
            query?: {
                /** @description Only this operation; left out, every operation. */
                operation?: string;
                /** @description Only rows that started at or after this time. */
                since?: components["parameters"]["Since"];
                /** @description Only rows that started before this time. */
                until?: components["parameters"]["Until"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The report. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CacheReport"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFoundOrNotBuilt"];
        };
    };
    refreshCache: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CacheWindowRequest"];
            };
        };
        responses: {
            /** @description The rows written and the alerts raised. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CacheRefreshResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFoundOrNotBuilt"];
        };
    };
    simulateCache: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CacheSimulateRequest"];
            };
        };
        responses: {
            /** @description The baseline and each plan's run. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CacheSimulateResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFoundOrNotBuilt"];
            /** @description One simulation at a time per project, 10 a minute. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    listCachePlans: {
        parameters: {
            query?: {
                /** @description Only this operation; left out, every operation. */
                operation?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The active plans. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        plans: components["schemas"]["CachePlanRecord"][];
                    };
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFoundOrNotBuilt"];
        };
    };
    listCachePlanHistory: {
        parameters: {
            query: {
                operation: string;
                /** @description Only this variant; left out, every variant. */
                variant?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The plans, newest first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        plans: components["schemas"]["CachePlanRecord"][];
                    };
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFoundOrNotBuilt"];
        };
    };
    computeCachePlans: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CachePlansComputeRequest"];
            };
        };
        responses: {
            /** @description The plans in force after the run. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        plans: components["schemas"]["CachePlanRecord"][];
                    };
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFoundOrNotBuilt"];
        };
    };
    listCacheCalibrations: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The fits. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        calibrations: components["schemas"]["CacheCalibration"][];
                    };
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFoundOrNotBuilt"];
        };
    };
    calibrateCache: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CacheCalibrateRequest"];
            };
        };
        responses: {
            /** @description The fits, stored or, on a dry run, only computed. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        calibrations: components["schemas"]["CacheCalibration"][];
                    };
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFoundOrNotBuilt"];
        };
    };
    predictCache: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CachePredictRequest"];
            };
        };
        responses: {
            /** @description One prediction per lane asked. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        lanes: components["schemas"]["LanePrediction"][];
                    };
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFoundOrNotBuilt"];
            /** @description One prediction at a time per project, 10 a minute. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Error"];
                };
            };
        };
    };
    getCallCache: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /**
                 * @description A call's `call_id`: the value of `X-Bobr-Call-Id` and of `call_id` in a
                 *     native response. It is also the `id` of the call's first attempt row.
                 */
                id: components["parameters"]["CallID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The explanation. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CacheExplanation"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFoundOrNotBuilt"];
        };
    };
    listCacheAlerts: {
        parameters: {
            query?: {
                /** @description Only this operation; left out, every operation. */
                operation?: string;
                /** @description Only rows that started at or after this time. */
                since?: components["parameters"]["Since"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The alerts, newest first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": {
                        alerts: components["schemas"]["CacheAlert"][];
                    };
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFoundOrNotBuilt"];
        };
    };
    listSkills: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Every skill. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SkillList"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    getSkill: {
        parameters: {
            query?: {
                /** @description Only this file, by its path in the skill's folder. 404 when the skill has no such file. */
                file?: string;
            };
            header?: never;
            path: {
                /** @description The skill's folder name. */
                name: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The skill. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Skill"];
                };
            };
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listBudgets: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The project's budgets. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BudgetList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    getBudget: {
        parameters: {
            query?: {
                /** @description One bucket only, such as `tenant=t1`. */
                bucket?: string;
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
                /** @description Buckets per page. Default 100, max 1000. */
                limit?: number;
            };
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The budget, with one page of its buckets. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BudgetStatus"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    explainBudget: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The explanation. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BudgetExplain"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    recountBudget: {
        parameters: {
            query?: never;
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description 1-128 characters of a-z, 0-9, ".", "_" and "-", starting with a letter or digit; a prompt or prompt_labels name is 1-256 characters of such segments joined by "/", sent as %2F. The settings object is named "project". */
                name: components["parameters"]["ObjectName"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The budget and the definition being counted. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BudgetRecountResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    previewBudget: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["BudgetSpec"];
            };
        };
        responses: {
            /** @description The preview, the current window first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BudgetPreview"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    checkBudgets: {
        parameters: {
            query: {
                operation: string;
                tenant?: string;
                entity?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The budgets the call would add to. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BudgetCheck"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listBudgetAlerts: {
        parameters: {
            query?: {
                /** @description Only this budget's alerts. */
                budget?: string;
                /** @description Only alerts of this kind. */
                kind?: components["schemas"]["BudgetAlertKind"];
                /** @description Only alerts with an id below this one, the `next_before` of the previous page. */
                before?: number;
                /** @description Alerts per page. Default 100, max 1000. */
                limit?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of alerts, newest first. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BudgetAlertList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listCapacity: {
        parameters: {
            query?: {
                /** @description Only the members of this model's pools. */
                model?: string;
                /** @description Only this vendor's members. */
                vendor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The members and the holds. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CapacityList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    resetCapacity: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CapacityReset"];
            };
        };
        responses: {
            /** @description The change, with `id` 0 on a dry run. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BudgetWriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    releaseHold: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["HoldRelease"];
            };
        };
        responses: {
            /** @description The change, with `id` 0 on a dry run. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BudgetWriteResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    putBills: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["BillsImport"];
            };
        };
        responses: {
            /** @description How many bills were stored, and the change. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BillsImportResult"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    reconcileBills: {
        parameters: {
            query?: {
                /** @description Only days on or after this one, YYYY-MM-DD. Default 31 days before `until`. */
                since?: string;
                /** @description Only days before this one, YYYY-MM-DD. Default tomorrow (UTC), so today is in. At most 366 days after `since`. */
                until?: string;
                /** @description Only this vendor. */
                vendor?: string;
                /** @description The share of the larger of the bill and the ledger cost a day's difference may reach before it is flagged. Default 0.05; 0 also means 0.05. */
                tolerance?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One row per vendor and day. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BillReconcileList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    listBatchJobs: {
        parameters: {
            query?: {
                /** @description Only jobs in this state. */
                state?: components["schemas"]["BatchJobState"];
                /** @description Only jobs of this operation. */
                operation?: string;
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
                /** @description Page size. Default 50, max 500. */
                limit?: components["parameters"]["Limit"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of jobs. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchJobPage"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    createBatchJob: {
        parameters: {
            query?: never;
            header?: {
                /**
                 * @description A repeat of a job create with the same key by the same creator
                 *     answers 200 with the job the first create made, and stores nothing.
                 */
                "Idempotency-Key"?: components["parameters"]["IdempotencyKey"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["BatchJobCreate"];
            };
        };
        responses: {
            /** @description The job an earlier create with the same `Idempotency-Key` made. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchJob"];
                };
            };
            /** @description The new draft job. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchJob"];
                };
            };
            400: components["responses"]["BatchInvalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["BatchConflict"];
            413: components["responses"]["BatchTooLarge"];
        };
    };
    getBatchJob: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The job. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchJob"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    addBatchRows: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["BatchRowsIn"];
            };
        };
        responses: {
            /** @description How many rows were added and how many skipped. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchRowsAdded"];
                };
            };
            400: components["responses"]["BatchInvalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["BatchConflict"];
            413: components["responses"]["BatchTooLarge"];
        };
    };
    startBatchJob: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The started job. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchJob"];
                };
            };
            400: components["responses"]["BatchInvalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["BatchConflict"];
        };
    };
    closeBatchJob: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The closed job. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchJob"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["BatchConflict"];
        };
    };
    cancelBatchJob: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["BatchCancel"];
            };
        };
        responses: {
            /** @description The job, canceling or canceled. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchJob"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["BatchConflict"];
            413: components["responses"]["BatchTooLarge"];
        };
    };
    batchJobResults: {
        parameters: {
            query?: {
                /** @description Only rows in this state. */
                state?: components["schemas"]["RowState"];
                /** @description Opaque, the `next_cursor` of the previous page. */
                after?: string;
                /** @description Page size. Default 1,000, max 1,000. */
                limit?: number;
            };
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of results. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchResultPage"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    planBatch: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["BatchJobCreate"];
            };
        };
        responses: {
            /** @description The plan. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchPlan"];
                };
            };
            400: components["responses"]["BatchInvalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            413: components["responses"]["BatchTooLarge"];
        };
    };
    listBatchJobsAdmin: {
        parameters: {
            query?: {
                /** @description Only jobs in this state. */
                state?: components["schemas"]["BatchJobState"];
                /** @description Only jobs of this operation. */
                operation?: string;
                /** @description Opaque, the `next_cursor` of the previous page. */
                cursor?: string;
                /** @description Page size. Default 50, max 500. */
                limit?: components["parameters"]["Limit"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of jobs. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchJobPage"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
        };
    };
    getBatchJobAdmin: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The job. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchJob"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    explainBatchJob: {
        parameters: {
            query?: {
                /** @description One row of the job, by the caller's own id; at most 256 bytes of plain text. */
                custom_id?: string;
            };
            header?: never;
            path: {
                /** @description A batch job's `id`. */
                id: components["parameters"]["BatchJobID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The explanation. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchExplain"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    batchTargets: {
        parameters: {
            query?: {
                /** @description Only the targets of this model. */
                model?: string;
                /** @description Only the targets of this vendor. */
                vendor?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The targets. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchTargetList"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    repollBatchChunk: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description A batch chunk's `id`. */
                id: components["parameters"]["BatchChunkID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The chunk, as it is after the repoll. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchChunkRepoll"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
            409: components["responses"]["Conflict"];
        };
    };
    uploadFile: {
        parameters: {
            query?: never;
            header: {
                /** @description The registry operation the draft job runs. Required on an upload. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation": string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "multipart/form-data": {
                    /** @enum {string} */
                    purpose: "batch";
                    /**
                     * Format: binary
                     * @description The JSONL file, one request per line.
                     */
                    file: string;
                };
            };
        };
        responses: {
            /** @description The file. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchFile"];
                };
            };
            default: components["responses"]["BatchOpenAIError"];
        };
    };
    getFile: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A file's `id`. */
                id: components["parameters"]["BatchFileID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The file. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchFile"];
                };
            };
            default: components["responses"]["BatchOpenAIError"];
        };
    };
    deleteFile: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A file's `id`. */
                id: components["parameters"]["BatchFileID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The file is deleted. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["BatchFileDeleted"];
                };
            };
            default: components["responses"]["BatchOpenAIError"];
        };
    };
    getFileContent: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A file's `id`. */
                id: components["parameters"]["BatchFileID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The file's lines. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/jsonl": string;
                };
            };
            403: components["responses"]["BatchOpenAIError"];
            default: components["responses"]["BatchOpenAIError"];
        };
    };
    listBatches: {
        parameters: {
            query?: {
                /** @description The `last_id` of the previous page. */
                after?: string;
                /** @description Page size. Default 20, max 100. */
                limit?: number;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description One page of batches. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OpenAIBatchList"];
                };
            };
            default: components["responses"]["BatchOpenAIError"];
        };
    };
    createBatch: {
        parameters: {
            query?: never;
            header?: {
                /** @description The registry operation this call is. At most 256 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Operation"?: components["parameters"]["OperationHeader"];
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["OpenAIBatchCreate"];
            };
        };
        responses: {
            /** @description The batch. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OpenAIBatch"];
                };
            };
            default: components["responses"]["BatchOpenAIError"];
        };
    };
    getBatch: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch's `id`, its job's id. */
                id: components["parameters"]["OpenAIBatchID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The batch. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OpenAIBatch"];
                };
            };
            default: components["responses"]["BatchOpenAIError"];
        };
    };
    cancelBatch: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description A batch's `id`, its job's id. */
                id: components["parameters"]["OpenAIBatchID"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The batch, `cancelling` or `cancelled`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["OpenAIBatch"];
                };
            };
            default: components["responses"]["BatchOpenAIError"];
        };
    };
    getTraceGraph: {
        parameters: {
            query?: {
                /** @description How the graph draws the trace. Absent means `aggregated`. */
                mode?: components["schemas"]["GraphMode"];
            };
            header?: never;
            path: {
                /** @description The trace id, 32 lowercase hex. */
                trace_id: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The graph. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TraceGraph"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    addCasesFromTraces: {
        parameters: {
            query?: {
                /** @description Validate and answer what would happen, without writing. */
                dry_run?: components["parameters"]["DryRun"];
            };
            header: {
                /** @description Why this write is made. Stored on the change. At most 1,000 bytes of valid UTF-8, with no control characters. */
                "X-Bobr-Reason": components["parameters"]["Reason"];
                /**
                 * @description The issue or person the change is for. Stored on the change. Required for the `change` role: a `change`
                 *     key's write without it answers 400 `invalid`, and a signed-in person's write without it is for their own
                 *     email. At most 1,000 bytes of valid UTF-8, with no control characters.
                 */
                "X-Bobr-On-Behalf-Of"?: components["parameters"]["OnBehalfOf"];
            };
            path: {
                /** @description The dataset's name. */
                name: string;
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["TraceCaseSource"];
            };
        };
        responses: {
            /** @description How many cases were added, changed and left unchanged, and the traces or sessions skipped by reason. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TraceCaseCounts"];
                };
            };
            400: components["responses"]["Invalid"];
            401: components["responses"]["Unauthorized"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["NotFound"];
        };
    };
    langfuseListTraces: {
        parameters: {
            query?: {
                /** @description The page, from 1. Absent means 1. */
                page?: number;
                /** @description Rows per page, at most 100. Absent means 50. */
                limit?: number;
                userId?: string;
                name?: string;
                sessionId?: string;
                tags?: string[];
                version?: string;
                release?: string;
                environment?: string[];
                /** @description Only traces that started at or after this time. */
                fromTimestamp?: string;
                /** @description Only traces that started before this time. */
                toTimestamp?: string;
                orderBy?: string;
                /** @description The field groups to answer, comma-separated. */
                fields?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The answer in Langfuse's shape. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseRead"];
                };
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseGetTrace: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                traceId: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The answer in Langfuse's shape. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseRead"];
                };
            };
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
            404: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseListObservations: {
        parameters: {
            query?: {
                /** @description The page, from 1. Absent means 1. */
                page?: number;
                /** @description Rows per page, at most 100. Absent means 50. */
                limit?: number;
                name?: string;
                userId?: string;
                type?: string;
                traceId?: string;
                version?: string;
                parentObservationId?: string;
                level?: string;
                environment?: string[];
                /** @description Only observations that started at or after this time. */
                fromStartTime?: string;
                /** @description Only observations that started before this time. */
                toStartTime?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The answer in Langfuse's shape. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseRead"];
                };
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseGetObservation: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                observationId: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The answer in Langfuse's shape. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseRead"];
                };
            };
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
            404: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseListSessions: {
        parameters: {
            query?: {
                /** @description The page, from 1. Absent means 1. */
                page?: number;
                /** @description Rows per page, at most 100. Absent means 50. */
                limit?: number;
                /** @description Only sessions that started at or after this time. */
                fromTimestamp?: string;
                /** @description Only sessions that started before this time. */
                toTimestamp?: string;
                environment?: string[];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The answer in Langfuse's shape. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseRead"];
                };
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseGetSession: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The answer in Langfuse's shape. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseRead"];
                };
            };
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
            404: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseListScoresV2Path: {
        parameters: {
            query?: {
                /** @description The page, from 1. Absent means 1. */
                page?: number;
                /** @description Rows per page, at most 100. Absent means 50. */
                limit?: number;
                userId?: string;
                name?: string;
                source?: string;
                dataType?: string;
                /** @description Only scores made at or after this time. */
                fromTimestamp?: string;
                /** @description Only scores made before this time. */
                toTimestamp?: string;
                environment?: string[];
                value?: number;
                /** @description How `value` compares: `<`, `>`, `<=`, `>=`, `!=` or `=`. */
                operator?: string;
                /** @description Score ids, comma-separated. */
                scoreIds?: string;
                traceTags?: string[];
                traceId?: string;
                sessionId?: string;
                observationId?: string;
                datasetRunId?: string;
                configId?: string;
                queueId?: string;
                /** @description The field groups to answer, comma-separated. */
                fields?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The answer in Langfuse's shape. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseRead"];
                };
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseListObservationsV2: {
        parameters: {
            query?: {
                /** @description Opaque, the cursor of the previous page. */
                cursor?: string;
                /** @description Rows per page, at most 1000. Absent means 50. */
                limit?: number;
                /** @description The field groups to answer, comma-separated. */
                fields?: string;
                /** @description The metadata keys to answer in full, comma-separated. */
                expandMetadata?: string;
                /** @description A JSON list of Langfuse filter conditions. */
                filter?: string;
                name?: string;
                userId?: string;
                type?: string;
                traceId?: string;
                version?: string;
                parentObservationId?: string;
                level?: string;
                environment?: string[];
                /** @description Only observations that started at or after this time. */
                fromStartTime?: string;
                /** @description Only observations that started before this time. */
                toStartTime?: string;
                sessionId?: string;
                isRootObservation?: boolean;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The answer in Langfuse's shape. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseRead"];
                };
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
        };
    };
    langfuseListScoresV3: {
        parameters: {
            query?: {
                /** @description Opaque, the cursor of the previous page. */
                cursor?: string;
                /** @description Rows per page, at most 100. Absent means 50. */
                limit?: number;
                /** @description The field groups to answer, comma-separated. */
                fields?: string;
                id?: string;
                name?: string;
                environment?: string[];
                authorUserId?: string;
                source?: string;
                dataType?: string;
                value?: number;
                valueMin?: number;
                valueMax?: number;
                traceId?: string;
                sessionId?: string;
                observationId?: string;
                experimentId?: string;
                /** @description Only scores made at or after this time. */
                fromTimestamp?: string;
                /** @description Only scores made before this time. */
                toTimestamp?: string;
                configId?: string;
                queueId?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The answer in Langfuse's shape. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["LangfuseRead"];
                };
            };
            400: components["responses"]["LangfuseFailed"];
            401: components["responses"]["LangfuseFailed"];
            403: components["responses"]["LangfuseFailed"];
        };
    };
    changeWebhook: {
        parameters: {
            query?: never;
            header: {
                /** @description The change id, the same on every try of that change. */
                "X-Bobr-Delivery": string;
                /** @description "sha256=" and the hex HMAC-SHA256 of the raw body. Absent when the settings name no webhook_secret_ref. */
                "X-Bobr-Signature"?: string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["Change"];
            };
        };
        responses: {
            /** @description Received. */
            "2XX": {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
        };
    };
}
