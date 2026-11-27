// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Globalization;
using System.Net;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.RegularExpressions;

namespace Bobr;

/// <summary>
/// A prompt fetched from bobr, or the fallback a get returned while bobr was down. Render it with
/// <see cref="RenderText"/> (a text prompt) or <see cref="RenderMessages"/> (a chat prompt).
/// </summary>
public sealed class Prompt
{
    readonly ResolvedPrompt _source; // what renders: bobr's prompt, or the fallback's

    // A prompt as bobr served it, asked by label (label) or by version (label "").
    internal Prompt(ResolvedPrompt prompt, string label, bool isFallback = false)
    {
        _source = prompt;
        Label = label;
        IsFallback = isFallback;
    }

    // Fallback is P5's prompt for a cold cache with bobr down: version 0, hash "", and every variable it uses required.
    internal static Prompt Fallback(string name, string label, PromptQuery query)
    {
        var chat = query.Fallback is null;
        var messages = chat ? query.FallbackMessages!.Select(m => new PromptMessage { Role = m.Role, Content = m.Content }).ToList() : [];
        var text = chat ? "" : query.Fallback!;
        var used = PromptTemplate.Used(chat ? messages.Select(m => m.Content ?? "") : [text]);
        return new Prompt(new ResolvedPrompt
        {
            Name = name, Label = label, Type = chat ? "chat" : "text", Text = text, Messages = messages,
            Variables = used.Select(n => new PromptVariable { Name = n, Required = true }).ToList(),
        }, label, isFallback: true);
    }

    public string Name => _source.Name;

    /// <summary>The version; 0 for a fallback.</summary>
    public long Version => _source.Version;

    /// <summary>The label asked ("production" when neither a label nor a version was), "" when a version was asked.</summary>
    public string Label { get; }

    /// <summary>"text" or "chat", read as a plain string (R14).</summary>
    public string Type => _source.Type;

    /// <summary>A text prompt's template; "" for a chat prompt.</summary>
    public string Text => _source.Text ?? "";

    /// <summary>A chat prompt's messages and placeholders; empty for a text prompt.</summary>
    public IReadOnlyList<PromptMessage> Messages => _source.Messages;

    /// <summary>bobr's list of the prompt's variables; for a fallback, every variable it uses, each required.</summary>
    public IReadOnlyList<PromptVariable> Variables => _source.Variables;

    /// <summary>bobr's hash of the version; "" for a fallback.</summary>
    public string Hash => _source.Hash;

    /// <summary>True when bobr was down, nothing was cached, and this is the fallback the get was given.</summary>
    public bool IsFallback { get; }

    /// <summary>The prompt as bobr sent it; null for a fallback.</summary>
    public ResolvedPrompt? Raw => IsFallback ? null : _source;

    /// <summary>Renders a text prompt. Values are strings, numbers or booleans, inserted as they are and never scanned again.</summary>
    /// <exception cref="BobrException">invalid: a required variable is missing, a value is not a string, number or boolean,
    /// or the prompt's type is neither text nor chat.</exception>
    /// <exception cref="InvalidOperationException">The prompt is a chat prompt.</exception>
    public string RenderText(IReadOnlyDictionary<string, object?>? variables = null) => Type != "chat"
        ? (string)PromptTemplate.RenderPrompt(_source, variables ?? PromptTemplate.Empty)
        : throw new InvalidOperationException($"prompt {Name} is a chat prompt: render it with RenderMessages");

    /// <summary>Renders a chat prompt's messages, its placeholders left out.</summary>
    /// <exception cref="BobrException">invalid: a required variable is missing, a value is not a string, number or boolean,
    /// or the prompt's type is neither text nor chat.</exception>
    /// <exception cref="InvalidOperationException">The prompt is a text prompt.</exception>
    public IReadOnlyList<Message> RenderMessages(IReadOnlyDictionary<string, object?>? variables = null) => Type != "text"
        ? (IReadOnlyList<Message>)PromptTemplate.RenderPrompt(_source, variables ?? PromptTemplate.Empty)
        : throw new InvalidOperationException($"prompt {Name} is a text prompt: render it with RenderText");
}

/// <summary>
/// Gets prompts from bobr and keeps them: in memory per exact name and label or version, fresh for the prompt
/// time-to-live and then served while one background refresh runs, and on disk with <see cref="BobrOptions.CacheDir"/>.
/// A get never fails because bobr is down when the client ever held the prompt or was given a fallback.
/// </summary>
public sealed class Prompts
{
    readonly BobrClient _client;
    readonly string? _dir;
    readonly TimeSpan _ttl;
    readonly Lock _lock = new(); // guards _entries and _refreshing
    readonly Dictionary<string, Entry> _entries = [];
    readonly Dictionary<string, Task> _refreshing = []; // P2: the refresh in flight, by key

    sealed record Entry(ResolvedPrompt Prompt, string? ETag, DateTimeOffset At);

    internal Prompts(BobrClient client, string? cacheDir, TimeSpan ttl)
    {
        _client = client;
        _dir = cacheDir;
        _ttl = ttl;
        LoadDir();
    }

    /// <summary>
    /// Gets a prompt by label or version (P1). A copy younger than the time-to-live is returned with no request; an
    /// older one is returned at once while one refresh runs in the background (P2). With nothing cached it asks bobr
    /// and waits. While bobr is down it returns the fallback, if the query has one (P5).
    /// </summary>
    /// <exception cref="BobrException">invalid (both a label and a version), gateway_unreachable (bobr down, nothing
    /// cached, no fallback), timeout, or bobr's own error, such as not_found for an unknown prompt or label.</exception>
    /// <exception cref="ArgumentException">The name is null or empty.</exception>
    public async Task<Prompt> GetAsync(string name, PromptQuery? query = null, CancellationToken cancellationToken = default)
    {
        ArgumentException.ThrowIfNullOrEmpty(name);
        query ??= new PromptQuery();
        if (!string.IsNullOrEmpty(query.Label) && query.Version is not null)
        {
            throw new BobrException("invalid", $"prompt {name}: set a label or a version, not both", 0);
        }
        var label = query.Version is not null ? "" : string.IsNullOrEmpty(query.Label) ? "production" : query.Label;
        var (key, path) = query.Version is { } version
            ? ($"{name}@v{version.ToString(CultureInfo.InvariantCulture)}", $"/v1/prompts/{Uri.EscapeDataString(name)}?version={version.ToString(CultureInfo.InvariantCulture)}")
            : ($"{name}@{label}", $"/v1/prompts/{Uri.EscapeDataString(name)}?label={Uri.EscapeDataString(label)}");
        Entry? entry;
        lock (_lock)
        {
            if (_entries.TryGetValue(key, out entry) && DateTimeOffset.UtcNow - entry.At >= _ttl)
            {
                StartRefresh(key, path, entry.ETag);
            }
        }
        if (entry is not null)
        {
            return new Prompt(entry.Prompt, label);
        }

        var (response, failure) = await _client.SendAsync(_client.ToBobr(HttpMethod.Get, path, null), cancellationToken);
        if (BobrClient.Down(response, failure) is { } down)
        {
            response?.Dispose();
            if (query.Fallback is not null || query.FallbackMessages is not null)
            {
                return Prompt.Fallback(name, label, query); // never cached
            }
            throw new BobrException("gateway_unreachable", $"bobr at {_client.Url} did not answer ({down}), and no copy of prompt {name} is cached", 0);
        }
        using (response)
        {
            if (response!.StatusCode != HttpStatusCode.OK)
            {
                throw await OpenAi.ErrorFrom(response, cancellationToken);
            }
            var prompt = ReadPrompt(await ReadBodyAsync(response, cancellationToken));
            await StoreAsync(key, prompt, OpenAi.Header(response.Headers, "ETag"));
            return new Prompt(prompt, label);
        }
    }

    /// <summary>
    /// Gets every prompt at a label in one request and caches each under its name and that label (P3), so later gets
    /// send nothing. It returns how many it stored. A failure stores nothing.
    /// </summary>
    /// <exception cref="BobrException">gateway_unreachable (no answer), timeout, or bobr's error.</exception>
    public async Task<int> PreloadAsync(string label = "production", CancellationToken cancellationToken = default)
    {
        label = string.IsNullOrEmpty(label) ? "production" : label;
        var (response, failure) = await _client.SendAsync(_client.ToBobr(HttpMethod.Get, "/v1/prompts?label=" + Uri.EscapeDataString(label), null), cancellationToken);
        if (response is null)
        {
            throw new BobrException("gateway_unreachable", $"no answer from bobr at {_client.Url}: {failure}", 0);
        }
        List<ResolvedPrompt> prompts;
        using (response)
        {
            if (response.StatusCode != HttpStatusCode.OK)
            {
                throw await OpenAi.ErrorFrom(response, cancellationToken);
            }
            var body = await ReadBodyAsync(response, cancellationToken);
            try
            {
                prompts = [.. OpenAi.Get(body, "prompts").EnumerateArray().Select(ReadPrompt)];
            }
            catch (InvalidOperationException e)
            {
                throw new BobrException("bad_response", "bobr's answer is not a prompt list: " + e.Message, 200);
            }
        }
        foreach (var prompt in prompts)
        {
            await StoreAsync($"{prompt.Name}@{label}", prompt, ETag(prompt));
        }
        return prompts.Count;
    }

    // IdleAsync completes when every refresh in flight is done. It never faults: a refresh never does.
    internal Task IdleAsync()
    {
        lock (_lock)
        {
            return Task.WhenAll(_refreshing.Values.ToArray());
        }
    }

    // StartRefresh starts P2's refresh of key unless one is in flight; the caller holds _lock. It runs on the thread pool,
    // never on a caller's token, and the client's timeout bounds it whole, the body included. A 304 restarts the
    // copy's time-to-live, a 200 replaces it, and anything else, an exception included, keeps it.
    void StartRefresh(string key, string path, string? etag)
    {
        if (_refreshing.ContainsKey(key))
        {
            return;
        }
        _refreshing[key] = Task.Run(async () =>
        {
            try
            {
                using var timeout = new CancellationTokenSource(_client.RequestTimeout);
                var request = _client.ToBobr(HttpMethod.Get, path, null);
                if (!string.IsNullOrEmpty(etag))
                {
                    request.Headers.TryAddWithoutValidation("If-None-Match", etag);
                }
                var (response, _) = await _client.SendAsync(request, timeout.Token);
                using (response)
                {
                    if (response?.StatusCode == HttpStatusCode.NotModified)
                    {
                        lock (_lock)
                        {
                            if (_entries.TryGetValue(key, out var e) && e.ETag == etag)
                            {
                                _entries[key] = e with { At = DateTimeOffset.UtcNow };
                            }
                        }
                    }
                    else if (response?.StatusCode == HttpStatusCode.OK)
                    {
                        var prompt = ReadPrompt(await ReadBodyAsync(response, timeout.Token));
                        await StoreAsync(key, prompt, OpenAi.Header(response.Headers, "ETag"));
                    }
                }
            }
            catch (Exception)
            {
                // The copy stays.
            }
            finally
            {
                lock (_lock)
                {
                    _refreshing.Remove(key);
                }
            }
        });
    }

    // ReadBodyAsync reads a 200 answer's JSON; one that cannot be read is a bad_response.
    static async Task<JsonElement> ReadBodyAsync(HttpResponseMessage response, CancellationToken cancellationToken)
    {
        try
        {
            return JsonSerializer.Deserialize<JsonElement>(await response.Content.ReadAsStringAsync(cancellationToken));
        }
        catch (Exception e) when (e is JsonException or IOException or HttpRequestException or InvalidOperationException)
        {
            throw new BobrException("bad_response", "bobr's answer could not be read: " + e.Message, 200);
        }
    }

    // ReadPrompt reads one ResolvedPrompt; one with no name, version or hash is a bad_response.
    static ResolvedPrompt ReadPrompt(JsonElement json)
    {
        try
        {
            var prompt = ResolvedPrompt.Parse(json);
            if (prompt.Name.Length > 0 && prompt.Version > 0 && prompt.Hash.Length > 0)
            {
                return prompt;
            }
        }
        catch (JsonException)
        {
            // Not a prompt: refused below.
        }
        throw new BobrException("bad_response", "bobr's answer is not a prompt with a name, a version and a hash", 200);
    }

    // StoreAsync keeps a prompt from a 200 answer under key, and with a folder writes its file (P4): named by the SHA-256
    // of the key, so no prompt name reaches a path. A failed write is ignored.
    async Task StoreAsync(string key, ResolvedPrompt prompt, string etag)
    {
        var entry = new Entry(prompt, etag.Length > 0 ? etag : null, DateTimeOffset.UtcNow);
        lock (_lock)
        {
            _entries[key] = entry;
        }
        if (_dir is null)
        {
            return;
        }
        try
        {
            if (!Directory.Exists(_dir))
            {
                if (OperatingSystem.IsWindows())
                {
                    Directory.CreateDirectory(_dir);
                }
                else
                {
                    Directory.CreateDirectory(_dir, UnixFileMode.UserRead | UnixFileMode.UserWrite | UnixFileMode.UserExecute);
                }
            }
        }
        catch (Exception)
        {
            return;
        }
        var file = new JsonObject
        {
            ["key"] = key,
            ["etag"] = etag,
            ["fetched_at"] = entry.At.UtcDateTime.ToString("O", CultureInfo.InvariantCulture),
            ["prompt"] = JsonNode.Parse(prompt.Raw.GetRawText()),
        };
        await BobrClient.ReplaceFileAsync(FilePath(_dir, key), file.ToJsonString());
    }

    // ETag is the ETag bobr's GET /v1/prompts/{name} sends with prompt, which a preload stores it under (P3): the first
    // 16 hex characters of the SHA-256 of "<version> <hash>", quoted.
    internal static string ETag(ResolvedPrompt prompt) =>
        "\"" + Convert.ToHexStringLower(SHA256.HashData(Encoding.UTF8.GetBytes($"{prompt.Version.ToString(CultureInfo.InvariantCulture)} {prompt.Hash}")))[..16] + "\"";

    static string FilePath(string dir, string key) => Path.Combine(dir, Convert.ToHexStringLower(SHA256.HashData(Encoding.UTF8.GetBytes(key))) + ".json");

    // LoadDir loads every *.json file of the folder (P4), its time-to-live counted from fetched_at; one fetched later
    // than now is stale. A missing, unreadable or invalid file is ignored, and on Unix so is one with any group or
    // other permission: another local user could have planted it.
    void LoadDir()
    {
        if (_dir is null)
        {
            return;
        }
        string[] files;
        try
        {
            files = Directory.GetFiles(_dir, "*.json");
        }
        catch (Exception)
        {
            return;
        }
        foreach (var path in files)
        {
            try
            {
                if (!OperatingSystem.IsWindows() && (File.GetUnixFileMode(path) & BobrClient.OthersMayUse) != 0)
                {
                    continue;
                }
                using var doc = JsonDocument.Parse(File.ReadAllBytes(path));
                var root = doc.RootElement;
                var key = root.GetProperty("key").GetString();
                var at = root.GetProperty("fetched_at").GetDateTimeOffset();
                var prompt = ReadPrompt(root.GetProperty("prompt"));
                if (string.IsNullOrEmpty(key))
                {
                    continue;
                }
                var etag = OpenAi.Str(OpenAi.Get(root, "etag"));
                _entries[key] = new Entry(prompt, etag.Length > 0 ? etag : null, at > DateTimeOffset.UtcNow ? DateTimeOffset.MinValue : at);
            }
            catch (Exception)
            {
                // Not a prompt file this client wrote.
            }
        }
    }
}

// PromptTemplate is the template language every bobr SDK shares (core.ScanTemplate in Go, pinned by
// sdk/testcases/prompts/render.json): "{{ name }}" is a variable, a value is inserted as it is and never scanned
// again, and there is no logic. Errors name variables, never their values.
static partial class PromptTemplate
{
    internal static readonly IReadOnlyDictionary<string, object?> Empty = new Dictionary<string, object?>();

    // Spaces inside the braces are U+0020 only, and a name is ASCII: as the Go scanner reads them.
    [GeneratedRegex(@"\{\{ *([A-Za-z0-9_]+) *\}\}", RegexOptions.CultureInvariant, matchTimeoutMilliseconds: 10_000)]
    private static partial Regex VariablePattern();

    // Render renders one template: one left-to-right scan, each value inserted as it is.
    internal static string Render(string template, IReadOnlyList<PromptVariable> declared, IReadOnlyDictionary<string, object?> values) =>
        Fill(template, Check([template], declared, values));

    // RenderPrompt renders a text prompt to its text, or a chat prompt to its messages without placeholders (P6).
    internal static object RenderPrompt(ResolvedPrompt prompt, IReadOnlyDictionary<string, object?> values)
    {
        var text = Check(Templates(prompt), prompt.Variables, values);
        return prompt.Type == "text"
            ? Fill(prompt.Text ?? "", text)
            : prompt.Messages.Where(m => string.IsNullOrEmpty(m.Placeholder)).Select(m => new Message(m.Role ?? "", Fill(m.Content ?? "", text))).ToList();
    }

    // FillMessages is P8, the gateway's fill step on the direct path: a text prompt is one system message before the
    // caller's messages; a chat prompt's system messages go first, then the caller's leading system and developer
    // messages, then the prompt's other messages with the placeholder "messages" holding the rest of the caller's
    // (after them when there is no such placeholder). Other placeholders are dropped.
    internal static IReadOnlyList<Message> FillMessages(ResolvedPrompt prompt, IReadOnlyDictionary<string, object?> values, IReadOnlyList<Message> messages)
    {
        var text = Check(Templates(prompt), prompt.Variables, values);
        if (prompt.Type == "text")
        {
            return [new Message("system", Fill(prompt.Text ?? "", text)), .. messages];
        }
        var lead = messages.TakeWhile(m => m.Role is "system" or "developer").Count();
        var (system, rest) = (new List<Message>(), new List<Message>());
        var placed = false;
        foreach (var m in prompt.Messages)
        {
            if (m.Placeholder == "messages")
            {
                rest.AddRange(messages.Skip(lead));
                placed = true;
            }
            else if (string.IsNullOrEmpty(m.Placeholder))
            {
                (m.Role == "system" ? system : rest).Add(new Message(m.Role ?? "", Fill(m.Content ?? "", text)));
            }
        }
        if (!placed)
        {
            rest.AddRange(messages.Skip(lead));
        }
        return [.. system, .. messages.Take(lead), .. rest];
    }

    // JsonValue is a value as the template inserts it: a string as it is, a number or boolean as JSON writes it.
    internal static string JsonValue(string name, object? value) => Text(value) ?? throw BadValues([name]);

    // VariablesJson is a call's variables as bobr_variables (P7), each value as JSON writes it. A value that is not a
    // string, number or boolean is refused before anything is sent, by the rule the direct call renders with (P6), so a
    // value the gateway takes never fails the direct call while the gateway is down.
    internal static JsonObject VariablesJson(IReadOnlyDictionary<string, object?> values)
    {
        var bad = values.Where(v => Text(v.Value) is null).Select(v => v.Key).ToList();
        if (bad.Count > 0)
        {
            throw BadValues(bad);
        }
        var json = new JsonObject();
        foreach (var (name, value) in values)
        {
            json[name] = JsonSerializer.SerializeToNode(value);
        }
        return json;
    }

    // Used is the names of the variables the templates use, in order of first use, each once.
    internal static List<string> Used(IEnumerable<string> templates)
    {
        var (names, seen) = (new List<string>(), new HashSet<string>());
        foreach (Match m in templates.SelectMany(t => VariablePattern().Matches(t)))
        {
            if (seen.Add(m.Groups[1].Value))
            {
                names.Add(m.Groups[1].Value);
            }
        }
        return names;
    }

    // Templates is a prompt's templates: a text prompt's text, or a chat prompt's message contents. Another type is
    // refused, as the gateway refuses it.
    static IEnumerable<string> Templates(ResolvedPrompt prompt) => prompt.Type switch
    {
        "text" => [prompt.Text ?? ""],
        "chat" => prompt.Messages.Select(m => m.Content ?? ""),
        _ => throw new BobrException("invalid", $"prompt {prompt.Name} has unknown type \"{prompt.Type}\"", 0),
    };

    // Check checks the values against the variables (P6) and returns the text of each variable a template may hold:
    // the value given, else the declared default, else "" for an optional variable. A value that is not a string, number
    // or boolean is an error; so is every required variable with neither, declared or only used, named in one message.
    static Dictionary<string, string> Check(IEnumerable<string> templates, IReadOnlyList<PromptVariable> declared, IReadOnlyDictionary<string, object?> values)
    {
        var text = new Dictionary<string, string>();
        var bad = new List<string>();
        foreach (var (name, value) in values)
        {
            if (Text(value) is { } s)
            {
                text[name] = s;
            }
            else
            {
                bad.Add(name);
            }
        }
        if (bad.Count > 0)
        {
            throw BadValues(bad);
        }
        var missing = new List<string>();
        var listed = new HashSet<string>();
        foreach (var v in declared)
        {
            if (!listed.Add(v.Name) || text.ContainsKey(v.Name))
            {
                continue;
            }
            if (!string.IsNullOrEmpty(v.Default))
            {
                text[v.Name] = v.Default;
            }
            else if (v.Required == false)
            {
                text[v.Name] = "";
            }
            else
            {
                missing.Add(v.Name);
            }
        }
        missing.AddRange(Used(templates).Where(name => !listed.Contains(name) && !text.ContainsKey(name)));
        if (missing.Count > 0)
        {
            throw new BobrException("invalid", "missing variables: " + string.Join(", ", missing), 0);
        }
        return text;
    }

    static string Fill(string template, Dictionary<string, string> text) =>
        VariablePattern().Replace(template, m => text.GetValueOrDefault(m.Groups[1].Value, ""));

    // BadValues is the gateway's refusal of values that are not strings, numbers or booleans, the names sorted.
    static BobrException BadValues(List<string> names)
    {
        names.Sort(StringComparer.Ordinal);
        return new BobrException("invalid", $"variables {string.Join(", ", names)} must be strings, numbers or booleans", 0);
    }

    // Text is a value as the template inserts it, or null when it is not a string, number or boolean.
    static string? Text(object? value) => value switch
    {
        string s => s,
        bool b => b ? "true" : "false",
        sbyte or byte or short or ushort or int or uint or long or ulong => ((IFormattable)value).ToString(null, CultureInfo.InvariantCulture),
        double d => Number(d),
        float f => Number(double.Parse(f.ToString("R", CultureInfo.InvariantCulture), CultureInfo.InvariantCulture)),
        decimal m => Number((double)m),
        JsonElement { ValueKind: JsonValueKind.String } e => e.GetString(),
        JsonElement { ValueKind: JsonValueKind.True } => "true",
        JsonElement { ValueKind: JsonValueKind.False } => "false",
        JsonElement { ValueKind: JsonValueKind.Number } e => e.TryGetDouble(out var n) ? Number(n) : null,
        JsonNode node => Text(JsonSerializer.SerializeToElement(node)),
        _ => null,
    };

    // Number writes a double as JavaScript and Go's encoding/json write it: plain digits for a decimal exponent from
    // -6 to 21, else d[.ddd]e+x or e-x; -0 is 0. NaN and the infinities have no JSON form: null.
    static string? Number(double d)
    {
        if (!double.IsFinite(d))
        {
            return null;
        }
        if (d == 0)
        {
            return "0";
        }
        var r = Math.Abs(d).ToString("R", CultureInfo.InvariantCulture); // the shortest form that reads back as d
        var e = r.IndexOfAny(['E', 'e']);
        var mantissa = e < 0 ? r : r[..e];
        var point = mantissa.IndexOf('.');
        var digits = mantissa.Replace(".", "");
        var n = (point < 0 ? mantissa.Length : point) + (e < 0 ? 0 : int.Parse(r[(e + 1)..], NumberStyles.AllowLeadingSign, CultureInfo.InvariantCulture));
        var trimmed = digits.TrimStart('0');
        n -= digits.Length - trimmed.Length; // the value is 0.<s> times 10^n
        var s = trimmed.TrimEnd('0');
        var k = s.Length;
        var text = n switch
        {
            _ when k <= n && n <= 21 => s + new string('0', n - k),
            > 0 and <= 21 => s[..n] + "." + s[n..],
            > -6 and <= 0 => "0." + new string('0', -n) + s,
            _ => (k == 1 ? s : s[..1] + "." + s[1..]) + "e" + (n - 1 >= 0 ? "+" : "-") + Math.Abs(n - 1).ToString(CultureInfo.InvariantCulture),
        };
        return d < 0 ? "-" + text : text;
    }
}
