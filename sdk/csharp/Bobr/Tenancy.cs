// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Collections.Frozen;
using System.Text.Encodings.Web;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.Json.Serialization;
using System.Text.RegularExpressions;

namespace Bobr;

// Tenancy holds the final codes and the header form of a call's privacy requirement.
static partial class Tenancy
{
    // FinalCodes are bobr's answers that end a call for good: privacy_unmet (no vendor meets the call's requirement),
    // pick_not_allowed, tenant_key_required and tenant_key_rejected (the tenant's own key was refused). For these,
    // Retryable is always false, whatever x-should-retry says, and an answer with one is never the gateway being down:
    // falling back would send the prompt to a vendor that does not meet the requirement, or on the app's key.
    internal static readonly FrozenSet<string> FinalCodes =
        new[] { "privacy_unmet", "pick_not_allowed", "tenant_key_required", "tenant_key_rejected" }.ToFrozenSet();

    // PrivacyHeader is the header form of need: zdr, no-training, then region=<label> for each region in the order
    // given, joined by ", "; "" when it requires nothing. A region that is not 1 to 64 characters of a-z, 0-9 and -,
    // starting with a letter or digit, throws invalid before anything is sent: a comma or = in a label would change
    // the header's meaning. bobr checks the rest. The message quotes the region as JSON, as TypeScript does.
    internal static string PrivacyHeader(PrivacyNeed? need)
    {
        if (need is null)
        {
            return "";
        }
        var items = new List<string>();
        if (need.Zdr)
        {
            items.Add("zdr");
        }
        if (need.NoTraining)
        {
            items.Add("no-training");
        }
        foreach (var region in need.Regions ?? [])
        {
            if (region is null || !RegionLabel().IsMatch(region))
            {
                throw new BobrException("invalid", $"privacy region {JsonSerializer.Serialize(region, Quote)} must be lowercase letters, digits and dashes", 0);
            }
            items.Add("region=" + region);
        }
        return string.Join(", ", items);
    }

    // \z, not $: in .NET, $ also matches before a final \n, so "eu\n" would pass.
    [GeneratedRegex(@"^[a-z0-9][a-z0-9-]{0,63}\z")]
    private static partial Regex RegionLabel();

    // Quote writes a string as JSON escapes it, and nothing more, as JSON.stringify does: a control character is escaped.
    static readonly JsonSerializerOptions Quote = new() { Encoder = JavaScriptEncoder.UnsafeRelaxedJsonEscaping };

    // Segment is a tenant or a vendor as one path segment, escaped: a tenant may hold / or spaces. An empty name, "." or
    // ".." throws invalid before anything is sent: .NET drops a dot segment from the path, so the request would reach
    // another route (/admin/v1/tenants/../keys/<id> is /admin/v1/keys/<id>, an API key). Escaping the dots does not
    // help: the URL standard reads %2e%2e as "..".
    internal static string Segment(string what, string? name) =>
        name is null or "" or "." or ".."
            ? throw new BobrException("invalid", $"{what} must not be empty, . or ..", 0)
            : Uri.EscapeDataString(name);

    // Query is "?name=value&..." for the items with a value, escaped, or "" when none has one.
    internal static string Query(params (string Name, string? Value)[] items)
    {
        var set = items.Where(i => !string.IsNullOrEmpty(i.Value)).Select(i => i.Name + "=" + Uri.EscapeDataString(i.Value!)).ToList();
        return set.Count == 0 ? "" : "?" + string.Join("&", set);
    }

    // Read is bobr's JSON answer as T; one that is not that shape is a bad_response.
    internal static T Read<T>(JsonElement answer)
    {
        try
        {
            return answer.Deserialize<T>() ?? throw new JsonException("the answer is null");
        }
        catch (JsonException e)
        {
            throw new BobrException("bad_response", "bobr's answer could not be read: " + e.Message, 200);
        }
    }
}

// AdminSend is how the helpers reach bobr: one request with the client's key, never retried and never sent to a
// vendor. It answers bobr's JSON object, or throws a BobrException (R4).
internal delegate Task<JsonElement> AdminSend(HttpMethod method, string pathAndQuery, JsonNode? body, Audit? audit, CancellationToken cancellationToken);

/// <summary>Why an admin write is made (X-Bobr-Reason, required), who it acts for, and whether it is a dry run.</summary>
public sealed record Audit(string Reason, string? OnBehalfOf = null, bool DryRun = false);

/// <summary>A tenant's key for one vendor, as bobr lists it. It never holds the key: Hint is its last 4 characters.</summary>
public sealed record TenantKey
{
    [JsonPropertyName("id")] public string Id { get; init; } = "";
    [JsonPropertyName("tenant")] public string Tenant { get; init; } = "";
    [JsonPropertyName("vendor")] public string Vendor { get; init; } = "";
    [JsonPropertyName("hint")] public string Hint { get; init; } = "";

    /// <summary>ok or unverified.</summary>
    [JsonPropertyName("verified")] public string Verified { get; init; } = "";

    /// <summary>fallback (the operator's key serves when this one fails) or exclusive (this key or an error).</summary>
    [JsonPropertyName("mode")] public string Mode { get; init; } = "";

    /// <summary>The key's own claims: zdr, no_training, regions and evidence, as bobr sent them.</summary>
    [JsonPropertyName("privacy")] public JsonElement? Privacy { get; init; }

    [JsonPropertyName("created_at")] public string CreatedAt { get; init; } = "";
    [JsonPropertyName("created_by")] public string CreatedBy { get; init; } = "";
    [JsonPropertyName("revoked_at")] public string? RevokedAt { get; init; }

    /// <summary>What the ledger says about the key over 30 days, as bobr sent it, when bobr has it.</summary>
    [JsonPropertyName("health")] public JsonElement? Health { get; init; }
}

/// <summary>bobr's answer to a set, a mode change or a revoke. Change is null when nothing changed.</summary>
public sealed record TenantKeyWrite
{
    [JsonPropertyName("tenant_key")] public TenantKey? TenantKey { get; init; }
    [JsonPropertyName("change")] public JsonElement? Change { get; init; }
}

/// <summary>One page of live tenant keys.</summary>
public sealed record TenantKeyList
{
    [JsonPropertyName("keys")] public IReadOnlyList<TenantKey> Keys { get; init; } = [];
    [JsonPropertyName("next_cursor")] public string NextCursor { get; init; } = "";
}

/// <summary>A stored pick: a model for a tenant, an entity or both, on an operation or a group.</summary>
public sealed record StoredPick
{
    [JsonPropertyName("operation")] public string? Operation { get; init; }
    [JsonPropertyName("group")] public string? Group { get; init; }
    [JsonPropertyName("tenant")] public string? Tenant { get; init; }
    [JsonPropertyName("entity")] public string? Entity { get; init; }
    [JsonPropertyName("model")] public string Model { get; init; } = "";
    [JsonPropertyName("set_at")] public string? SetAt { get; init; }
    [JsonPropertyName("set_by")] public string? SetBy { get; init; }
}

/// <summary>One page of stored picks.</summary>
public sealed record PickList
{
    [JsonPropertyName("picks")] public IReadOnlyList<StoredPick> Picks { get; init; } = [];
    [JsonPropertyName("next_cursor")] public string NextCursor { get; init; } = "";
}

/// <summary>What a tenant's key offers: Zdr and NoTraining "account" when the tenant's account has them.</summary>
public sealed record TenantKeyClaims(string? Zdr = null, string? NoTraining = null, IReadOnlyList<string>? Regions = null, string? Evidence = null);

/// <summary>The scope of a pick: exactly one of Operation and Group on a write, and a Tenant, an Entity or both.</summary>
public sealed record PickScope(string? Operation = null, string? Group = null, string? Tenant = null, string? Entity = null);

/// <summary>
/// Sets, lists and revokes tenants' own vendor keys. A key goes only in the body of the one request that sets it: the
/// client keeps no copy and never puts it in an exception.
/// </summary>
public sealed class TenantKeys
{
    readonly AdminSend _send;

    internal TenantKeys(AdminSend send) => _send = send;

    static string KeyPath(string tenant, string vendor) =>
        $"/admin/v1/tenants/{Tenancy.Segment("tenant", tenant)}/keys/{Tenancy.Segment("vendor", vendor)}";

    /// <summary>
    /// Stores the tenant's key for a vendor (PUT /admin/v1/tenants/&lt;tenant&gt;/keys/&lt;vendor&gt;). Verify false stores it
    /// unchecked; mode is fallback or exclusive (bobr keeps the replaced key's when null). Needs the admin role or
    /// the tenant_keys grant; bobr checks it.
    /// </summary>
    public async Task<TenantKeyWrite> SetAsync(string tenant, string vendor, string key, Audit audit, bool? verify = null,
        TenantKeyClaims? claims = null, string? mode = null, CancellationToken cancellationToken = default)
    {
        var path = KeyPath(tenant, vendor);
        var body = new JsonObject { ["key"] = key };
        if (verify is { } v)
        {
            body["verify"] = v;
        }
        if (mode is not null)
        {
            body["mode"] = mode;
        }
        if (claims is not null)
        {
            var privacy = new JsonObject();
            if (claims.Zdr is not null)
            {
                privacy["zdr"] = claims.Zdr;
            }
            if (claims.NoTraining is not null)
            {
                privacy["no_training"] = claims.NoTraining;
            }
            if (claims.Regions is not null)
            {
                privacy["regions"] = new JsonArray(claims.Regions.Select(r => (JsonNode?)r).ToArray());
            }
            if (claims.Evidence is not null)
            {
                privacy["evidence"] = claims.Evidence;
            }
            body["privacy"] = privacy;
        }
        try
        {
            return Tenancy.Read<TenantKeyWrite>(await _send(HttpMethod.Put, path, body, audit ?? new Audit(""), cancellationToken));
        }
        catch (BobrException e) when (!string.IsNullOrEmpty(key) && e.Message.Contains(key, StringComparison.Ordinal))
        {
            // bobr never echoes a key; a proxy in front of it might. The key stays out of the exception either way.
            throw new BobrException(e.Code, e.Message.Replace(key, "<the key>", StringComparison.Ordinal), e.Status, e.RetryAfter, e.CallId, e.Retryable);
        }
    }

    /// <summary>Changes the live key's mode in place (PATCH): fallback or exclusive. Any other mode is refused before sending.</summary>
    public async Task<TenantKeyWrite> SetModeAsync(string tenant, string vendor, string mode, Audit audit, CancellationToken cancellationToken = default)
    {
        if (mode is not ("fallback" or "exclusive"))
        {
            throw new BobrException("invalid", "mode must be fallback or exclusive", 0);
        }
        var body = new JsonObject { ["mode"] = mode };
        return Tenancy.Read<TenantKeyWrite>(await _send(HttpMethod.Patch, KeyPath(tenant, vendor), body, audit ?? new Audit(""), cancellationToken));
    }

    /// <summary>One page of live keys: one tenant's, or with no tenant every tenant's of the project.</summary>
    public async Task<TenantKeyList> ListAsync(string? tenant = null, string? vendor = null, int? limit = null, string? cursor = null,
        CancellationToken cancellationToken = default)
    {
        var path = string.IsNullOrEmpty(tenant) ? "/admin/v1/tenant-keys" : $"/admin/v1/tenants/{Tenancy.Segment("tenant", tenant)}/keys";
        var query = Tenancy.Query(("vendor", vendor), ("limit", limit?.ToString(System.Globalization.CultureInfo.InvariantCulture)), ("cursor", cursor));
        return Tenancy.Read<TenantKeyList>(await _send(HttpMethod.Get, path + query, null, null, cancellationToken));
    }

    /// <summary>Revokes the tenant's live key for a vendor (DELETE).</summary>
    public async Task<TenantKeyWrite> RevokeAsync(string tenant, string vendor, Audit audit, CancellationToken cancellationToken = default) =>
        Tenancy.Read<TenantKeyWrite>(await _send(HttpMethod.Delete, KeyPath(tenant, vendor), null, audit ?? new Audit(""), cancellationToken));
}

/// <summary>
/// Stores, lists and deletes picks: a model from an operation's or a group's allow-list, for a tenant, an entity or
/// both. A stored pick never fails a call: one that is no longer allowed is ignored.
/// </summary>
public sealed class Picks
{
    readonly AdminSend _send;

    internal Picks(AdminSend send) => _send = send;

    // Target is the operation or the group a pick write names, and refuses anything but exactly one.
    static (string Field, string Name) Target(PickScope? scope) => (scope?.Operation, scope?.Group) switch
    {
        ({ Length: > 0 } op, null or "") => ("operation", op),
        (null or "", { Length: > 0 } group) => ("group", group),
        _ => throw new BobrException("invalid", "set exactly one of operation and group", 0),
    };

    /// <summary>Stores a pick (PUT /admin/v1/picks) and answers bobr's JSON.</summary>
    public async Task<JsonElement> SetAsync(PickScope scope, string model, Audit audit, CancellationToken cancellationToken = default)
    {
        var (field, name) = Target(scope);
        var body = new JsonObject { [field] = name };
        foreach (var (key, value) in new[] { ("tenant", scope.Tenant), ("entity", scope.Entity), ("model", model) })
        {
            if (!string.IsNullOrEmpty(value))
            {
                body[key] = value;
            }
        }
        return await _send(HttpMethod.Put, "/admin/v1/picks", body, audit ?? new Audit(""), cancellationToken);
    }

    /// <summary>One page of stored picks (GET /admin/v1/picks), narrowed by the filter's fields that are set.</summary>
    public async Task<PickList> ListAsync(PickScope? filter = null, int? limit = null, string? cursor = null, CancellationToken cancellationToken = default)
    {
        var query = Tenancy.Query(("tenant", filter?.Tenant), ("entity", filter?.Entity), ("operation", filter?.Operation), ("group", filter?.Group),
            ("limit", limit?.ToString(System.Globalization.CultureInfo.InvariantCulture)), ("cursor", cursor));
        return Tenancy.Read<PickList>(await _send(HttpMethod.Get, "/admin/v1/picks" + query, null, null, cancellationToken));
    }

    /// <summary>Deletes one stored pick (DELETE /admin/v1/picks with its scope in the query) and answers bobr's JSON.</summary>
    public async Task<JsonElement> DeleteAsync(PickScope scope, Audit audit, CancellationToken cancellationToken = default)
    {
        var (field, name) = Target(scope);
        var query = Tenancy.Query((field, name), ("tenant", scope.Tenant), ("entity", scope.Entity));
        return await _send(HttpMethod.Delete, "/admin/v1/picks" + query, null, audit ?? new Audit(""), cancellationToken);
    }
}
