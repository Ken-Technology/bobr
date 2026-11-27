// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Globalization;
using System.Net.Http.Headers;
using System.Runtime.CompilerServices;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.RegularExpressions;

namespace Bobr;

// OpenAi reads and writes OpenAI's chat completions format, which bobr's gateway and an openai vendor both speak.
static partial class OpenAi
{
    internal const string CallIdHeader = "X-Bobr-Call-Id";

    // ChatBody is the request body: the caller's fields (R2), with the registry's settings winning when given (R8).
    internal static JsonObject ChatBody(CallRequest request, ResolvedSettings? settings, string? model, string maxTokensKey)
    {
        var body = new JsonObject();
        if (!string.IsNullOrEmpty(model))
        {
            body["model"] = model;
        }
        body["messages"] = new JsonArray(request.Messages.Select(m => (JsonNode)new JsonObject { ["role"] = m.Role, ["content"] = m.Content }).ToArray());
        if ((settings is { MaxTokens: > 0 } s ? s.MaxTokens : request.MaxTokens) is int maxTokens and > 0)
        {
            body[maxTokensKey] = maxTokens;
        }
        if ((settings?.Temperature ?? request.Temperature) is { } temperature)
        {
            body["temperature"] = temperature;
        }
        var thinking = settings is { Thinking: { Length: > 0 } level } ? level : request.Thinking;
        if (!string.IsNullOrEmpty(thinking))
        {
            body["reasoning_effort"] = thinking == "max" ? "xhigh" : thinking;
        }
        return body;
    }

    internal static ByteArrayContent JsonContent(string json)
    {
        var content = new ByteArrayContent(Encoding.UTF8.GetBytes(json));
        content.Headers.ContentType = new MediaTypeHeaderValue("application/json");
        return content;
    }

    // ReadResult reads a chat completion (R2), with the bobr headers when there are some. A root that is not a JSON
    // object throws JsonException.
    internal static CallResult ReadResult(JsonElement root, HttpResponseHeaders? headers, string via)
    {
        if (root.ValueKind != JsonValueKind.Object)
        {
            throw new JsonException("the answer is not a JSON object");
        }
        var choice = First(Get(root, "choices"));
        return FromHeaders(headers, via) with
        {
            Text = ContentText(Get(Get(choice, "message"), "content")),
            FinishReason = Str(Get(choice, "finish_reason")),
            Usage = ReadUsage(Get(root, "usage")),
        };
    }

    // FromHeaders is a result with what bobr's headers say, and every other member empty.
    internal static CallResult FromHeaders(HttpResponseHeaders? headers, string via) => new()
    {
        Text = "",
        FinishReason = "",
        Usage = Usage.Zero,
        CallId = Header(headers, CallIdHeader),
        Vendor = Header(headers, "X-Bobr-Vendor"),
        Model = Header(headers, "X-Bobr-Model"),
        Variant = Header(headers, "X-Bobr-Variant"),
        CostUsd = double.TryParse(Header(headers, "X-Bobr-Cost"), NumberStyles.Float, CultureInfo.InvariantCulture, out var cost) && double.IsFinite(cost) ? cost : null,
        FellBack = Header(headers, "X-Bobr-Fell-Back") == "true",
        Via = via,
        TraceId = Header(headers, "X-Bobr-Trace-Id"),
        Payer = Header(headers, "X-Bobr-Payer"),
        Privacy = Header(headers, "X-Bobr-Privacy"),
        Cache = ReadCache(headers),
        Budget = ParseBudget(Header(headers, "X-Bobr-Budget")),
    };

    // ParseBudget is R17: X-Bobr-Budget as a BudgetMark. No header, or one that does not parse, is null, never an error:
    // name and bucket are strings, action a token or a string, used and remaining numbers, resets a whole number, and a
    // key the SDK does not know is skipped whatever follows it: a flag, parameters or a list (R14).
    internal static BudgetMark? ParseBudget(string? value)
    {
        if (value is null || SfMembers(value) is not { } members)
        {
            return null;
        }
        string name = "", bucket = "", action = "";
        double? used = null, remaining = null;
        long? resets = null;
        foreach (var member in members)
        {
            var end = member.IndexOfAny(['=', ';']); // the key runs up to its value or its first parameter
            var key = end < 0 ? member : member[..end];
            if (!SfKey().IsMatch(key))
            {
                return null;
            }
            if (key is not ("name" or "bucket" or "used" or "remaining" or "resets" or "action"))
            {
                continue;
            }
            if (end < 0 || member[end] != '=' || SfValue(member[(end + 1)..]) is not { } v)
            {
                return null;
            }
            var (s, quoted) = v;
            switch (key)
            {
                case "name" or "bucket" when !quoted:
                case "action" when !quoted && !SfToken().IsMatch(s):
                case "used" or "remaining" when quoted || !SfNumber().IsMatch(s):
                case "resets" when quoted || !SfWhole().IsMatch(s):
                    return null;
                case "name":
                    name = s;
                    break;
                case "bucket":
                    bucket = s;
                    break;
                case "action":
                    action = s;
                    break;
                case "used" or "remaining":
                    var n = double.Parse(s, NumberStyles.AllowLeadingSign | NumberStyles.AllowDecimalPoint, CultureInfo.InvariantCulture);
                    if (!double.IsFinite(n))
                    {
                        return null; // too many digits for a double
                    }
                    if (key == "used")
                    {
                        used = n;
                    }
                    else
                    {
                        remaining = n;
                    }
                    break;
                case "resets":
                    resets = long.Parse(s, NumberStyles.AllowLeadingSign, CultureInfo.InvariantCulture);
                    break;
            }
        }
        return name.Length > 0 && action.Length > 0 && used is { } u && remaining is { } r ? new BudgetMark(name, bucket, u, r, resets, action) : null;
    }

    // SfMembers splits a header value into its members on the commas outside double quotes, each trimmed of spaces and
    // tabs. An empty member or a quote left open does not parse: null.
    static List<string>? SfMembers(string value)
    {
        var members = new List<string>();
        var (start, quoted) = (0, false);
        for (var i = 0; i < value.Length; i++)
        {
            if (quoted && value[i] == '\\')
            {
                i++; // the escaped character
            }
            else if (value[i] == '"')
            {
                quoted = !quoted;
            }
            else if (!quoted && value[i] == ',')
            {
                members.Add(value[start..i].Trim(' ', '\t'));
                start = i + 1;
            }
        }
        members.Add(value[start..].Trim(' ', '\t'));
        return quoted || members.Contains("") ? null : members;
    }

    // SfValue reads a member's value: a string in double quotes, with \" and \\ unescaped and nothing after the closing
    // quote, or a bare value (a token or a number). null when it does not parse.
    static (string Value, bool Quoted)? SfValue(string value)
    {
        if (!value.StartsWith('"'))
        {
            return SfBare().IsMatch(value) ? (value, false) : null;
        }
        var s = new StringBuilder();
        for (var i = 1; i < value.Length; i++)
        {
            var c = value[i];
            if (c == '\\')
            {
                if (i + 1 == value.Length || value[i + 1] is not ('"' or '\\'))
                {
                    return null;
                }
                s.Append(value[++i]);
            }
            else if (c == '"')
            {
                return i == value.Length - 1 ? (s.ToString(), true) : null;
            }
            else if (c < ' ' || c > '~')
            {
                return null;
            }
            else
            {
                s.Append(c);
            }
        }
        return null;
    }

    // Of R17: a member's key, a bare value (anything printable but a space or a quote), an action token, a number, and a
    // whole number of at most 15 digits. \z, not $: $ would also match before a last newline.
    [GeneratedRegex(@"^[a-z*][a-z0-9_.*-]*\z")]
    private static partial Regex SfKey();

    [GeneratedRegex(@"^[!#-~]+\z")]
    private static partial Regex SfBare();

    [GeneratedRegex(@"^[A-Za-z*][!#$%&'*+.^_`|~0-9A-Za-z:/-]*\z")]
    private static partial Regex SfToken();

    [GeneratedRegex(@"^-?[0-9]+(\.[0-9]+)?\z")]
    private static partial Regex SfNumber();

    [GeneratedRegex(@"^-?[0-9]{1,15}\z")]
    private static partial Regex SfWhole();

    // CacheControl is the X-Bobr-Cache-Control value of a call's cache options (R2): no-cache, no-store and
    // max-age=<n>, in that order, joined by ", ". max-age goes only from 0 to 31536000, as the gateway ignores any
    // other. "" when nothing is set: then no header goes.
    internal static string CacheControl(CacheOptions? o)
    {
        var directives = new List<string>(3);
        if (o is { NoCache: true })
        {
            directives.Add("no-cache");
        }
        if (o is { NoStore: true })
        {
            directives.Add("no-store");
        }
        if (o?.MaxAgeSeconds is int n and >= 0 and <= 31536000)
        {
            directives.Add("max-age=" + n.ToString(CultureInfo.InvariantCulture));
        }
        return string.Join(", ", directives);
    }

    // ReadCache is what the response cache did, from bobr's headers (R2): the status trimmed, or off when there is none
    // (a direct call reads no headers); the reason; the age when it is a whole number of digits, else 0.
    static CacheResult ReadCache(HttpResponseHeaders? headers)
    {
        var status = Header(headers, "X-Bobr-Cache").Trim();
        var age = Header(headers, "X-Bobr-Cache-Age").Trim();
        return new CacheResult(
            status.Length > 0 ? status : "off",
            Header(headers, "X-Bobr-Cache-Reason"),
            age.Length > 0 && age.All(char.IsAsciiDigit) && int.TryParse(age, NumberStyles.None, CultureInfo.InvariantCulture, out var n) ? n : 0);
    }

    // ContentText is a message content: a string, or the text parts of an array joined.
    static string ContentText(JsonElement content) => content.ValueKind switch
    {
        JsonValueKind.String => content.GetString()!,
        JsonValueKind.Array => string.Concat(content.EnumerateArray().Select(part => Str(Get(part, "text")))),
        _ => "",
    };

    // ReadUsage is R10: an OpenAI usage object as six disjoint counts, none below 0, a missing field read as 0.
    internal static Usage ReadUsage(JsonElement usage)
    {
        var read = Num(Get(Get(usage, "prompt_tokens_details"), "cached_tokens"));
        var write = Num(Get(Get(usage, "prompt_tokens_details"), "cache_write_tokens"));
        var reasoning = Num(Get(Get(usage, "completion_tokens_details"), "reasoning_tokens"));
        return new Usage(
            Math.Max(0, Num(Get(usage, "prompt_tokens")) - read - write), Math.Max(0, read), Math.Max(0, write), 0,
            Math.Max(0, reasoning), Math.Max(0, Num(Get(usage, "completion_tokens")) - reasoning));
    }

    // ErrorFrom is R4: the error an answer that is not a success stands for.
    internal static async Task<BobrException> ErrorFrom(HttpResponseMessage response, CancellationToken cancellationToken)
    {
        var status = (int)response.StatusCode;
        var (code, message) = ($"http_{status}", $"{status} {response.ReasonPhrase}".TrimEnd());
        try
        {
            var error = Get(JsonSerializer.Deserialize<JsonElement>(await response.Content.ReadAsStringAsync(cancellationToken)), "error");
            if (Str(Get(error, "code")) is { Length: > 0 } c)
            {
                code = c;
            }
            if (Str(Get(error, "message")) is { Length: > 0 } m)
            {
                message = m;
            }
        }
        catch (Exception e) when (e is JsonException or IOException or HttpRequestException or InvalidOperationException)
        {
            // No JSON body, or one in a charset .NET does not know: the status gives the code and the message.
        }
        var retryAfter = response.Headers.RetryAfter?.Delta is { } delta && delta > TimeSpan.Zero ? delta : TimeSpan.Zero;
        return new BobrException(code, message, status, retryAfter, Header(response.Headers, CallIdHeader),
            !Tenancy.FinalCodes.Contains(code) && Header(response.Headers, "x-should-retry") == "true");
    }

    // ErrorMessage is error.message of a JSON error body, or "".
    internal static string ErrorMessage(string body)
    {
        try
        {
            return Str(Get(Get(JsonSerializer.Deserialize<JsonElement>(body), "error"), "message"));
        }
        catch (JsonException)
        {
            return "";
        }
    }

    // MaxLine is the longest stream line ReadSse reads, in characters: the reference driver's 16 MiB.
    internal const int MaxLine = 16 << 20;

    // ReadSse is R3's reader: each data: line that holds JSON is one chunk, until data: [DONE].
    // Any other line is skipped. A body that ends before [DONE] is a stream_error, and so is one whose
    // connection breaks, with the transport error's type and text in the message, and one with a line
    // longer than MaxLine, so a body with no line break never grows a buffer without end.
    internal static async IAsyncEnumerable<JsonElement> ReadSse(Stream body, string callId, [EnumeratorCancellation] CancellationToken cancellationToken)
    {
        using var reader = new LineReader(body);
        while (true)
        {
            string? line;
            try
            {
                line = await reader.ReadLineAsync(cancellationToken);
            }
            catch (Exception e) when (e is IOException or HttpRequestException)
            {
                throw new BobrException("stream_error", $"the stream broke before data: [DONE]: {e.GetType().Name}: {e.Message}", 200, callId: callId);
            }
            catch (InvalidDataException)
            {
                throw new BobrException("stream_error", "a stream line is longer than 16 MiB", 200, callId: callId);
            }
            if (line is null)
            {
                break;
            }
            if (!line.StartsWith("data:", StringComparison.Ordinal))
            {
                continue; // blank, a comment, event:, id:, retry:
            }
            var data = line.StartsWith("data: ", StringComparison.Ordinal) ? line[6..] : line[5..];
            if (data == "[DONE]")
            {
                yield break;
            }
            JsonElement chunk;
            try
            {
                chunk = JsonSerializer.Deserialize<JsonElement>(data);
            }
            catch (JsonException)
            {
                continue;
            }
            yield return chunk;
        }
        throw new BobrException("stream_error", "the stream ended before data: [DONE]", 200, callId: callId);
    }

    // LineReader reads a body's lines as StreamReader.ReadLineAsync does (a line ends at \n, \r\n or \r), but
    // throws InvalidDataException for a line longer than MaxLine instead of holding all of it.
    sealed class LineReader(Stream body) : IDisposable
    {
        readonly StreamReader _reader = new(body, Encoding.UTF8);
        readonly char[] _buffer = new char[64 << 10];
        readonly StringBuilder _line = new();
        int _next, _end;
        bool _afterCr; // the last line ended at \r, so a \n right after it ends no line

        // ReadLineAsync is the next line without its line break, or null at the end of the body.
        public async Task<string?> ReadLineAsync(CancellationToken cancellationToken)
        {
            _line.Clear();
            while (true)
            {
                if (_next == _end)
                {
                    (_next, _end) = (0, await _reader.ReadAsync(_buffer, cancellationToken));
                    if (_end == 0)
                    {
                        return _line.Length > 0 ? _line.ToString() : null;
                    }
                }
                if (_afterCr)
                {
                    _afterCr = false;
                    if (_buffer[_next] == '\n')
                    {
                        _next++;
                        continue;
                    }
                }
                var rest = _buffer.AsSpan(_next, _end - _next);
                var stop = rest.IndexOfAny('\r', '\n');
                var take = stop < 0 ? rest.Length : stop;
                if (_line.Length + take > MaxLine)
                {
                    throw new InvalidDataException("a stream line is longer than MaxLine");
                }
                _line.Append(rest[..take]);
                _next += take;
                if (stop >= 0)
                {
                    _afterCr = _buffer[_next++] == '\r';
                    return _line.ToString();
                }
            }
        }

        public void Dispose() => _reader.Dispose();
    }

    internal static string Header(HttpResponseHeaders? headers, string name) =>
        headers is not null && headers.TryGetValues(name, out var values) ? values.FirstOrDefault() ?? "" : "";

    // Get is a member of an object, or an undefined element when there is none.
    internal static JsonElement Get(JsonElement element, string name) =>
        element.ValueKind == JsonValueKind.Object && element.TryGetProperty(name, out var value) ? value : default;

    internal static JsonElement First(JsonElement element) =>
        element.ValueKind == JsonValueKind.Array && element.GetArrayLength() > 0 ? element[0] : default;

    internal static string Str(JsonElement element) => element.ValueKind == JsonValueKind.String ? element.GetString()! : "";

    internal static long Num(JsonElement element) =>
        element.ValueKind != JsonValueKind.Number ? 0 : element.TryGetInt64(out var n) ? n : (long)element.GetDouble();
}
